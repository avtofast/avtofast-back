package usecase

import (
	"errors"
	"testing"

	"github.com/avtofast/avtofast-back/internal/domain"
)

func fieldsOf(err error) map[string]string {
	var ve *ValidationError
	if errors.As(err, &ve) {
		return ve.Fields
	}
	return nil
}

func TestValidateDraft(t *testing.T) {
	good := domain.QuestionDraft{Category: "speed", Prompt: "Aholi punktida tezlik?", Choices: []string{"60", "70"}, CorrectIndex: 1}
	if err := validateDraft(good); err != nil {
		t.Fatalf("a valid question was rejected: %v", fieldsOf(err))
	}

	bad := func(mut func(*domain.QuestionDraft), field string) {
		t.Helper()
		d := good
		d.Choices = append([]string(nil), good.Choices...)
		mut(&d)
		if f := fieldsOf(validateDraft(d)); f[field] == "" {
			t.Errorf("expected a %q error, got %v", field, f)
		}
	}
	bad(func(d *domain.QuestionDraft) { d.Category = "nope" }, "category")
	bad(func(d *domain.QuestionDraft) { d.Prompt = "ha" }, "prompt")
	bad(func(d *domain.QuestionDraft) { d.Choices = []string{"faqat bitta"} }, "choices")
	bad(func(d *domain.QuestionDraft) { d.Choices = []string{"a", " "} }, "choices")
	bad(func(d *domain.QuestionDraft) { d.CorrectIndex = 2 }, "correctIndex")
	bad(func(d *domain.QuestionDraft) { s := "https://evil.example/x.png"; d.ImageURL = &s }, "imageUrl")
	bad(func(d *domain.QuestionDraft) { s := "/medias/../../etc/passwd"; d.ImageURL = &s }, "imageUrl")
}

func TestValidatePlan(t *testing.T) {
	good := domain.Plan{Code: "month", Title: "Oylik", DurationDays: 30, PriceUZS: 119000}
	if err := validatePlan(good); err != nil {
		t.Fatalf("a valid plan was rejected: %v", fieldsOf(err))
	}
	for field, p := range map[string]domain.Plan{
		"code":         {Code: "Month!", Title: "x", DurationDays: 1},
		"title":        {Code: "m", Title: "", DurationDays: 1},
		"durationDays": {Code: "mm", Title: "x", DurationDays: 0},
		"priceUzs":     {Code: "mm", Title: "x", DurationDays: 1, PriceUZS: -1},
	} {
		if f := fieldsOf(validatePlan(p)); f[field] == "" {
			t.Errorf("expected a %q error, got %v", field, f)
		}
	}
}
