// Command import-translations stores Prepdrive's own Cyrillic-Uzbek and
// Russian versions of the question bank as official translations.
//
// Prepdrive publishes every exam ticket in each language as separate
// questions, in the same order within a ticket. This command reads the raw
// ticket dumps (cmd/scraper and cmd/prepdrive-dump save them as
// data/prepdrive/<lang>/test-templates/<n>.json), pairs each Uzbek question
// with its counterparts by position, pairs their options by meaning (see
// align), and saves the result with review_status "official".
//
//	go run ./cmd/import-translations -dry-run   # what would change
//	go run ./cmd/import-translations
//
// -fill-cyrillic then writes the questions Prepdrive has no Cyrillic version
// of in Cyrillic by transliteration (pkg/translit), as "machine" so an admin
// looks them over.
//
// A translation an admin approved is never overwritten. Questions whose
// versions differ in substance (another number of options, a different
// correct answer) are skipped and listed; cmd/translate can fill them in.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/avtofast/avtofast-back/internal/config"
	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/internal/repository/postgres"
	"github.com/avtofast/avtofast-back/pkg/translit"
)

type pdOption struct {
	ID          int64  `json:"id"`
	Text        string `json:"option_text"`
	IsCorrect   bool   `json:"is_correct"`
	OrderNumber int64  `json:"order_number"`
}

type pdQuestion struct {
	ID      int64 `json:"id"`
	Content []struct {
		Content string `json:"content"`
	} `json:"question_content"`
	Options      []pdOption `json:"options"`
	Explanations []struct {
		Text string `json:"text"`
	} `json:"explanations"`
	CorrectOptionIDs []int64 `json:"correct_option_ids"`
}

func (q *pdQuestion) prompt() string {
	var parts []string
	for _, c := range q.Content {
		if s := strings.TrimSpace(c.Content); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, "\n\n")
}

func (q *pdQuestion) explanation() string {
	var parts []string
	for _, e := range q.Explanations {
		if s := strings.TrimSpace(e.Text); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, "\n\n")
}

// options in their entry order, and the index of the correct one (-1 when
// there is not exactly one).
func (q *pdQuestion) options() ([]string, int) {
	opts := append([]pdOption(nil), q.Options...)
	sort.SliceStable(opts, func(i, j int) bool { return opts[i].OrderNumber < opts[j].OrderNumber })
	correct := map[int64]bool{}
	for _, id := range q.CorrectOptionIDs {
		correct[id] = true
	}
	texts, idx := make([]string, len(opts)), -1
	for i, o := range opts {
		texts[i] = strings.TrimSpace(o.Text)
		if o.IsCorrect || correct[o.ID] {
			if idx >= 0 {
				return texts, -1
			}
			idx = i
		}
	}
	return texts, idx
}

// target is one language to import: Prepdrive's directory name for it, our
// locale, and how its options are compared with the Uzbek ones.
type target struct {
	dir    string
	locale string
	sim    func(a, b string) float64
	// sameText: the language shares words with Uzbek, so a ticket position
	// can be checked by comparing prompts.
	sameText bool
}

var targets = []target{
	{dir: "uz-Cyrl", locale: domain.LocaleUzCyrl, sim: textSim, sameText: true},
	{dir: "ru", locale: domain.LocaleRu, sim: markerSim},
}

func main() {
	dir := flag.String("dir", "./data/prepdrive", "Prepdrive dumps (data/prepdrive/<lang>/test-templates)")
	pack := flag.String("pack", "uz-theory-2026-09", "question pack")
	dryRun := flag.Bool("dry-run", false, "report only, write nothing")
	verbose := flag.Bool("v", false, "list every skipped question")
	fillCyrillic := flag.Bool("fill-cyrillic", false, "transliterate the Uzbek text where no Cyrillic version exists")
	updateUz := flag.Bool("update-uz", false, "also take Prepdrive's corrections of the Uzbek (Latin) text")
	flag.Parse()

	cfg, _ := config.Load("config/config.yaml")
	ctx := context.Background()
	db, err := postgres.NewPool(ctx, cfg)
	if err != nil {
		fail("database: %v", err)
	}
	defer db.Close()
	repo := postgres.NewTranslationRepository(db)
	bank, err := repo.Bank(ctx, *pack)
	if err != nil {
		fail("load bank: %v", err)
	}

	uz, err := loadTickets(filepath.Join(*dir, "uz"))
	if err != nil {
		fail("%v", err)
	}
	if *updateUz {
		n := updateUzbek(ctx, repo, bank, uz, *dryRun, *verbose)
		fmt.Printf("%s: %d questions updated to Prepdrive's current wording\n", domain.LocaleUzLatn, n)
	}
	for _, t := range targets {
		other, err := loadTickets(filepath.Join(*dir, t.dir))
		if err != nil {
			fail("%v", err)
		}
		if err := reorder(uz, other, reordered[t.dir]); err != nil {
			fail("%s: %v", t.dir, err)
		}
		r := importLocale(ctx, repo, bank, uz, other, t, *dryRun)
		fmt.Printf("%s: %d saved, %d already approved by an admin (kept), %d not in the bank (new questions), %d skipped\n",
			t.locale, r.saved, r.approved, r.notInBank, len(r.skipped))
		if len(r.skipped) > 0 {
			reasons := map[string]int{}
			for _, s := range r.skipped {
				reasons[s.reason]++
			}
			for reason, n := range reasons {
				fmt.Printf("    %4d  %s\n", n, reason)
			}
			if *verbose {
				for _, s := range r.skipped {
					fmt.Printf("    pd_%d: %s\n", s.id, s.reason)
				}
			}
		}
	}
	if *fillCyrillic {
		todo, err := repo.Untranslated(ctx, *pack, domain.LocaleUzCyrl, 10000)
		if err != nil {
			fail("untranslated: %v", err)
		}
		for _, src := range todo {
			text := domain.TranslationText{Prompt: translit.ToCyrillic(src.Text.Prompt), Explanation: translit.ToCyrillic(src.Text.Explanation)}
			for _, c := range src.Text.Choices {
				text.Choices = append(text.Choices, translit.ToCyrillic(c))
			}
			if !*dryRun {
				if err := repo.SaveTranslation(ctx, src.QuestionID, domain.LocaleUzCyrl, text, src.ChoiceIDs, domain.TranslationMachine, nil); err != nil {
					fail("save %s: %v", src.PublicID, err)
				}
			}
		}
		fmt.Printf("%s: %d transliterated from Uzbek (Latin), to review\n", domain.LocaleUzCyrl, len(todo))
	}
	if *dryRun {
		fmt.Println("dry run: nothing was written")
	}
}

type skip struct {
	id     int64
	reason string
}

type result struct {
	saved, approved, notInBank int
	skipped                    []skip
}

func importLocale(ctx context.Context, repo *postgres.TranslationRepository, bank map[string]*postgres.BankQuestion,
	uz, other map[int][]pdQuestion, t target, dryRun bool) result {
	var r result
	seen := map[int64]bool{}
	for _, n := range sortedKeys(uz) {
		ours, theirs := uz[n], other[n]
		if len(ours) != len(theirs) {
			for _, q := range ours {
				r.skipped = append(r.skipped, skip{q.ID, fmt.Sprintf("ticket %d differs in length", n)})
			}
			continue
		}
		for i := range ours {
			u, x := &ours[i], &theirs[i]
			if seen[u.ID] {
				continue
			}
			seen[u.ID] = true
			bq := bank["pd_"+strconv.FormatInt(u.ID, 10)]
			if bq == nil {
				r.notInBank++
				continue
			}
			text, reason := translate(bq, u, x, t)
			if reason != "" {
				r.skipped = append(r.skipped, skip{u.ID, reason})
				continue
			}
			if bq.Status[t.locale] == domain.TranslationApproved {
				r.approved++
				continue
			}
			if !dryRun {
				ids := make([]string, len(bq.Choices))
				for k, c := range bq.Choices {
					ids[k] = c.ID
				}
				if err := repo.SaveTranslation(ctx, bq.ID, t.locale, *text, ids, domain.TranslationOfficial, nil); err != nil {
					fail("save pd_%d: %v", u.ID, err)
				}
			}
			r.saved++
		}
	}
	return r
}

// translate builds the translation of bank question bq from Prepdrive's
// Uzbek version u and its counterpart x, in the bank's choice order. A
// non-empty reason says why it cannot.
func translate(bq *postgres.BankQuestion, u, x *pdQuestion, t target) (*domain.TranslationText, string) {
	toUz, reason := bankToUzbek(bq, u, true)
	if reason != "" {
		return nil, reason
	}
	uOpts, uCorrect := u.options()
	xOpts, xCorrect := x.options()
	if uCorrect < 0 || xCorrect < 0 {
		return nil, "not exactly one correct answer"
	}
	if len(uOpts) != len(xOpts) {
		return nil, "different number of options"
	}
	if t.sameText && textSim(u.prompt(), x.prompt()) < 0.6 {
		return nil, "ticket position holds another question"
	}
	if strings.TrimSpace(x.prompt()) == "" {
		return nil, "empty prompt"
	}

	toX := align(uOpts, xOpts, uCorrect, xCorrect, t.sim)
	if toX == nil {
		return nil, "options could not be paired"
	}

	out := &domain.TranslationText{Prompt: x.prompt(), Explanation: x.explanation(), Choices: make([]string, len(toUz))}
	for k := range toUz {
		out.Choices[k] = xOpts[toX[toUz[k]]]
		if out.Choices[k] == "" {
			return nil, "empty option"
		}
	}
	return out, ""
}

// bankToUzbek pairs the bank's choices, as imported, with Prepdrive's
// current Uzbek options: toUz[k] is the option for the bank's choice k.
//
// strict refuses pairs that no longer read alike; without it a pairing that
// keeps the correct answer is taken (for taking Prepdrive's corrections).
func bankToUzbek(bq *postgres.BankQuestion, u *pdQuestion, strict bool) ([]int, string) {
	uOpts, uCorrect := u.options()
	if uCorrect < 0 {
		return nil, "not exactly one correct answer"
	}
	if len(uOpts) != len(bq.Choices) {
		return nil, "Uzbek options changed since import"
	}
	bankTexts := make([]string, len(bq.Choices))
	bankCorrect := -1
	for k, c := range bq.Choices {
		bankTexts[k] = c.Text
		if c.ID == bq.CorrectChoiceID {
			bankCorrect = k
		}
	}
	toUz := align(bankTexts, uOpts, bankCorrect, uCorrect, textSim)
	if toUz == nil {
		return nil, "Uzbek options changed since import"
	}
	// Prepdrive sometimes corrects a wording after we imported it; a pair
	// that still means the same keeps well above this.
	for k, j := range toUz {
		if strict && textSim(bankTexts[k], uOpts[j]) < 0.5 {
			return nil, "Uzbek options changed since import"
		}
	}
	return toUz, ""
}

func updateUzbek(ctx context.Context, repo *postgres.TranslationRepository, bank map[string]*postgres.BankQuestion,
	uz map[int][]pdQuestion, dryRun, verbose bool) int {
	n := 0
	seen := map[int64]bool{}
	for _, k := range sortedKeys(uz) {
		for i := range uz[k] {
			u := &uz[k][i]
			bq := bank["pd_"+strconv.FormatInt(u.ID, 10)]
			if bq == nil || seen[u.ID] {
				continue
			}
			seen[u.ID] = true
			toUz, reason := bankToUzbek(bq, u, false)
			if reason != "" {
				continue
			}
			text := uzbekUpdate(bq, u, toUz, bq.Prompt, bq.Explanation)
			if text == nil {
				continue
			}
			if verbose {
				fmt.Printf("    pd_%d: Uzbek text updated\n", u.ID)
			}
			if !dryRun {
				ids := make([]string, len(bq.Choices))
				for j, c := range bq.Choices {
					ids[j] = c.ID
				}
				if err := repo.SaveTranslation(ctx, bq.ID, domain.LocaleUzLatn, *text, ids, domain.TranslationOfficial, nil); err != nil {
					fail("save pd_%d: %v", u.ID, err)
				}
				// Later steps pair options against the bank's text.
				for j := range bq.Choices {
					bq.Choices[j].Text = text.Choices[j]
				}
			}
			n++
		}
	}
	return n
}

// uzbekUpdate is Prepdrive's current Uzbek text in the bank's choice order,
// or nil when it matches what the bank holds.
func uzbekUpdate(bq *postgres.BankQuestion, u *pdQuestion, toUz []int, bankPrompt, bankExplanation string) *domain.TranslationText {
	uOpts, _ := u.options()
	out := &domain.TranslationText{Prompt: u.prompt(), Explanation: u.explanation(), Choices: make([]string, len(toUz))}
	changed := norm(out.Prompt) != norm(bankPrompt) || norm(out.Explanation) != norm(bankExplanation)
	for k, j := range toUz {
		out.Choices[k] = uOpts[j]
		if norm(uOpts[j]) != norm(bq.Choices[k].Text) {
			changed = true
		}
	}
	if !changed || out.Prompt == "" {
		return nil
	}
	return out
}

func norm(s string) string { return strings.Join(strings.Fields(s), " ") }

func loadTickets(dir string) (map[int][]pdQuestion, error) {
	files, err := filepath.Glob(filepath.Join(dir, "test-templates", "*.json"))
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("no tickets in %s/test-templates — run cmd/prepdrive-dump -lang … first", dir)
	}
	out := map[int][]pdQuestion{}
	for _, f := range files {
		n, err := strconv.Atoi(strings.TrimSuffix(filepath.Base(f), ".json"))
		if err != nil {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		var body struct {
			Data *struct {
				Questions []pdQuestion `json:"questions"`
			} `json:"data"`
		}
		if err := json.Unmarshal(b, &body); err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		if body.Data != nil {
			out[n] = body.Data.Questions
		}
	}
	return out, nil
}

// reordered lists the tickets whose questions Prepdrive publishes in another
// order than in Uzbek: language → ticket → Uzbek question ID → its
// counterpart's ID. Pairing those by position gives a question the text of
// another one.
var reordered = map[string]map[int]map[int64]int64{
	"ru": {61: {
		5966: 5968, 5959: 5957, 5956: 5954, 5953: 5951, 5982: 5981, 5974: 5976, 2803: 791,
		5977: 5970, 6003: 6021, 5971: 5973, 6012: 6010, 6009: 6007, 6026: 6027, 6019: 6014,
		6015: 6017, 6018: 5949, 5950: 5964, 5965: 5986, 5969: 5961, 5962: 5960,
	}},
}

// reorder puts the listed tickets of other into the Uzbek order. It fails
// when a ticket no longer holds the listed questions, rather than guess.
func reorder(uz, other map[int][]pdQuestion, tickets map[int]map[int64]int64) error {
	for n, pair := range tickets {
		byID := map[int64]pdQuestion{}
		for _, q := range other[n] {
			byID[q.ID] = q
		}
		out := make([]pdQuestion, 0, len(uz[n]))
		for _, q := range uz[n] {
			x, ok := byID[pair[q.ID]]
			if !ok {
				return fmt.Errorf("ticket %d changed: no counterpart for question %d", n, q.ID)
			}
			out = append(out, x)
		}
		other[n] = out
	}
	return nil
}

func sortedKeys(m map[int][]pdQuestion) []int {
	keys := make([]int, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	return keys
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
