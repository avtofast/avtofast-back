package domain

import "testing"

func TestExamPayloadHidesTheAnswer(t *testing.T) {
	q := &Question{
		PublicID:        "q1",
		CorrectChoiceID: "b",
		Translations: map[string]QuestionTranslationData{
			LocaleUzLatn: {Prompt: "Savol?", Explanation: "Chunki qoida shunday."},
		},
	}
	p := q.ToExamPayload(LocaleUzLatn)
	if p.CorrectChoiceID != "" || p.Explanation != "" {
		t.Fatalf("exam payload leaks the answer: %+v", p)
	}
	if p.Prompt != "Savol?" {
		t.Fatalf("exam payload lost the prompt: %q", p.Prompt)
	}
}
