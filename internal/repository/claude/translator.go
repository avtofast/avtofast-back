package claude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
	"github.com/avtofast/avtofast-back/internal/domain"
)

// The bank is the official Uzbek text of the theory exam. A translation is
// read by learners who will sit that exam, so it must say exactly what the
// Uzbek says — no more, no less — in the words the Russian edition of the
// Rules uses.
const translatorPrompt = `You translate questions of the official driving-licence theory exam bank of the Republic of Uzbekistan from Uzbek (Latin script) into %s.

Learners study these translations to pass the exam, and a translation that shifts the meaning of a rule teaches them the wrong rule. So:
- Translate exactly: keep every condition, exception, number, distance, speed, vehicle category and negation. Do not add, drop, soften or explain anything.
- Use the terminology of the %s edition of the Rules (for Russian: "Правила дорожного движения Республики Узбекистан", ПДД): "transport vositasi" → "транспортное средство", "haydovchi" → "водитель", "chorraha" → "перекрёсток", "asosiy yo'l" → "главная дорога", "quvib o'tish" → "обгон", "to'xtab turish" → "стоянка", "to'xtash" → "остановка", "piyodalar o'tish joyi" → "пешеходный переход", "temir yo'l kesishmasi" → "железнодорожный переезд", "tartibga soluvchi" → "регулировщик".
- Clause and sign references keep their numbers: "YHQ 105-band" → "п. 105 ПДД", "2.4-belgi" → "знак 2.4", "1-ilova" → "Приложение 1", "16-bob" → "глава 16", "MJtK 128-modda" → "ст. 128 КоАО".
- Keep the answer choices in the same order and the same count; translate each one on its own. Keep short choices short.
- Write natural, plain %s, as an exam would phrase it. No Markdown.`

var translationSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"prompt":      map[string]any{"type": "string"},
		"choices":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		"explanation": map[string]any{"type": "string"},
	},
	"required":             []string{"prompt", "choices", "explanation"},
	"additionalProperties": false,
}

var languageNames = map[string]string{
	domain.LocaleRu: "Russian",
	// Karakalpak's official Latin alphabet (2016): á, ó, ú, ǵ, ń, ı.
	domain.LocaleKaa: "Karakalpak (Latin script)",
}

type Translator struct {
	client anthropic.Client
	model  string
}

func NewTranslator(apiKey, model string) *Translator {
	opts := []option.RequestOption{option.WithRequestTimeout(120 * time.Second), option.WithMaxRetries(3)}
	// Without a key the SDK resolves credentials itself (ANTHROPIC_AUTH_TOKEN
	// or an `ant auth login` profile).
	if apiKey != "" {
		opts = append(opts, option.WithAPIKey(apiKey))
	}
	return &Translator{client: anthropic.NewClient(opts...), model: model}
}

// renderSource lays the question out for translation.
func renderSource(src domain.TranslationSource) string {
	var b strings.Builder
	fmt.Fprintf(&b, "<question>\n%s\n</question>\n<choices>\n", escapeTags(src.Text.Prompt))
	for i, c := range src.Text.Choices {
		fmt.Fprintf(&b, "<choice n=\"%d\">%s</choice>\n", i+1, escapeTags(c))
	}
	fmt.Fprintf(&b, "</choices>\n<explanation>\n%s\n</explanation>", escapeTags(src.Text.Explanation))
	return b.String()
}

func (t *Translator) Translate(ctx context.Context, locale string, src domain.TranslationSource) (*domain.TranslationText, error) {
	lang, ok := languageNames[locale]
	if !ok {
		return nil, fmt.Errorf("translator: unsupported locale %q", locale)
	}
	resp, err := t.client.Beta.Messages.New(ctx, anthropic.BetaMessageNewParams{
		Model:     anthropic.Model(t.model),
		MaxTokens: 16000,
		System:    []anthropic.BetaTextBlockParam{{Text: fmt.Sprintf(translatorPrompt, lang, lang, lang)}},
		Messages:  []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(renderSource(src)))},
		OutputConfig: anthropic.BetaOutputConfigParam{
			Effort: anthropic.BetaOutputConfigEffortMedium,
			Format: anthropic.BetaJSONOutputFormatParam{Schema: translationSchema},
		},
		// A safety classifier may decline a request; the server then retries
		// it on a fallback model inside the same call.
		Fallbacks: anthropic.BetaFallbacksParamOfDefault(),
		Betas:     []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01},
	})
	if err != nil {
		var apiErr *anthropic.Error
		if errors.As(err, &apiErr) {
			return nil, fmt.Errorf("translator: HTTP %d: %w", apiErr.StatusCode, err)
		}
		return nil, fmt.Errorf("translator: %w", err)
	}
	switch resp.StopReason {
	case anthropic.BetaStopReasonRefusal:
		return nil, errors.New("translator: declined")
	case anthropic.BetaStopReasonMaxTokens:
		return nil, errors.New("translator: response hit max_tokens")
	}

	var text strings.Builder
	for _, block := range resp.Content {
		if tb, ok := block.AsAny().(anthropic.BetaTextBlock); ok {
			text.WriteString(tb.Text)
		}
	}
	return ParseTranslation(text.String(), src)
}

// ParseTranslation decodes the model's JSON and checks it is a translation
// of src: the same number of choices, nothing left empty.
func ParseTranslation(raw string, src domain.TranslationSource) (*domain.TranslationText, error) {
	var out domain.TranslationText
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, fmt.Errorf("translator: malformed output: %w", err)
	}
	if len(out.Choices) != len(src.Text.Choices) {
		return nil, fmt.Errorf("translator: %d choices for %d", len(out.Choices), len(src.Text.Choices))
	}
	if strings.TrimSpace(out.Prompt) == "" {
		return nil, errors.New("translator: empty question")
	}
	for i, c := range out.Choices {
		if strings.TrimSpace(c) == "" {
			return nil, fmt.Errorf("translator: choice %d is empty", i+1)
		}
	}
	if strings.TrimSpace(src.Text.Explanation) != "" && strings.TrimSpace(out.Explanation) == "" {
		return nil, errors.New("translator: explanation dropped")
	}
	return &out, nil
}
