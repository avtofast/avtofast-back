package bot

import (
	"strings"
	"testing"

	"github.com/avtofast/avtofast-back/internal/domain"
)

func TestStartSource(t *testing.T) {
	cases := map[string]string{
		"/start":                            "",
		"/start instagram":                  "instagram",
		"/start Telegram_Ads-2026":          "telegram_ads-2026",
		"/start <script>":                   "",
		"/start " + strings.Repeat("a", 65): "",
	}
	for in, want := range cases {
		if got := StartSource(in); got != want {
			t.Errorf("StartSource(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWelcomeEscapesTheName(t *testing.T) {
	got := WelcomeText(langUz, "<b>Ali</b>")
	if strings.Contains(got, "<b>Ali</b>") || !strings.Contains(got, "&lt;b&gt;Ali") {
		t.Fatalf("name was not escaped: %q", got)
	}
}

func TestReminderTextFollowsWhatIsWaiting(t *testing.T) {
	noDiag := ReminderText(domain.ReminderTarget{FirstName: "Ali"})
	if !strings.Contains(noDiag, "Ali, bilim darajangizni") {
		t.Fatalf("no-diagnostic reminder: %q", noDiag)
	}
	if b := ReminderButton(domain.ReminderTarget{}); !strings.Contains(b, "Diagnostika") {
		t.Fatalf("no-diagnostic button: %q", b)
	}

	due := ReminderText(domain.ReminderTarget{FirstName: "Ali", HasDiagnostic: true, DueMistakes: 7, StreakDays: 4})
	if !strings.Contains(due, "<b>7 ta savol</b>") || !strings.Contains(due, "4 kunlik seriyangizni") {
		t.Fatalf("due reminder: %q", due)
	}

	lesson := ReminderText(domain.ReminderTarget{FirstName: "Telegram User 5", HasDiagnostic: true, DailyGoal: 20})
	if strings.Contains(lesson, "Telegram User") || !strings.Contains(lesson, "20 ta savol") {
		t.Fatalf("lesson reminder: %q", lesson)
	}
}

func TestWebLoginPayload(t *testing.T) {
	if got := webLoginCode("/start login_AbC-123_x"); got != "AbC-123_x" {
		t.Fatalf("webLoginCode = %q", got)
	}
	if got := webLoginCode("/start instagram"); got != "" {
		t.Fatalf("a source tag is not a login code: %q", got)
	}
	if got := StartSource("/start login_AbC"); got != "" {
		t.Fatalf("a login payload must not be stored as a source: %q", got)
	}
}

func TestDescribeUserAgent(t *testing.T) {
	cases := map[string]string{
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36":               "Chrome, Windows",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Safari/604.1": "Safari, iPhone",
		"Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0":                                                    "Firefox, Linux",
		"": "Brauzer",
	}
	for ua, want := range cases {
		if got := DescribeUserAgent(ua); got != want {
			t.Errorf("DescribeUserAgent(%q) = %q, want %q", ua, got, want)
		}
	}
}

func TestBotSpeaksTheLearnersLanguage(t *testing.T) {
	if got := langOf("", "ru-RU"); got != langRu {
		t.Fatalf("Russian Telegram without a choice → %s", got)
	}
	if got := langOf("uz-Latn-UZ", "ru"); got != langUz {
		t.Fatalf("a choice in the app outranks Telegram → %s", got)
	}
	if got := langOf("ru", "uz"); got != langRu {
		t.Fatalf("chosen Russian → %s", got)
	}
	ru := ReminderText(domain.ReminderTarget{FirstName: "Ali", HasDiagnostic: true, DueMistakes: 3, Locale: "ru"})
	if !strings.Contains(ru, "ждут повторения") {
		t.Fatalf("Russian reminder: %q", ru)
	}
	for key := range texts[langUz] {
		if _, ok := texts[langRu][key]; !ok {
			t.Errorf("Russian is missing %q", key)
		}
	}
}

func TestCyrillicLanguage(t *testing.T) {
	if got := langOf("uz-Cyrl-UZ", "ru"); got != langOz {
		t.Fatalf("langOf(uz-Cyrl-UZ) = %q, want oz", got)
	}
	if got := tr(langOz, "btn_lesson"); got != "📚 Бугунги дарс" {
		t.Fatalf("tr(oz, btn_lesson) = %q", got)
	}
	if got := tr(langOz, "rem_due", 3); !strings.HasPrefix(got, "<b>3 та савол</b>") {
		t.Fatalf("tr(oz, rem_due) = %q", got)
	}
}
