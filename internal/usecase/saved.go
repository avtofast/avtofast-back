package usecase

import (
	"context"
	"errors"
	"slices"

	"github.com/avtofast/avtofast-back/internal/domain"
)

// ErrQuestionNotFound: there is no published question with this id.
var ErrQuestionNotFound = errors.New("question not found")

// SaveQuestion saves a question for the learner, or takes it off. Doing
// either twice changes nothing.
func (u *LearningUsecase) SaveQuestion(ctx context.Context, userID int64, questionID string, saved bool) error {
	if u.learnRepo == nil {
		return ErrLearningUnavailable
	}
	if !saved {
		return u.learnRepo.UnsaveQuestion(ctx, userID, questionID)
	}
	found, err := u.learnRepo.SaveQuestion(ctx, userID, questionID)
	if err == nil && !found {
		return ErrQuestionNotFound
	}
	return err
}

// savedRecords are the learner's saved questions, latest first, with their
// answers to each.
func (u *LearningUsecase) savedRecords(ctx context.Context, userID int64, packID string) ([]domain.QuestionRecord, error) {
	if u.learnRepo == nil {
		return nil, ErrLearningUnavailable
	}
	savedAt, err := u.learnRepo.SavedQuestions(ctx, userID)
	if err != nil || len(savedAt) == 0 {
		return nil, err
	}
	records, err := u.learnRepo.QuestionRecords(ctx, userID, packID)
	if err != nil {
		return nil, err
	}
	var out []domain.QuestionRecord
	for _, r := range records {
		if at, ok := savedAt[r.QuestionID]; ok {
			r.SavedAt = at
			out = append(out, r)
		}
	}
	slices.SortStableFunc(out, func(a, b domain.QuestionRecord) int { return b.SavedAt.Compare(a.SavedAt) })
	return out, nil
}

// SavedList is the saved questions in the learner's language, latest first.
func (u *LearningUsecase) SavedList(ctx context.Context, userID int64, packID, locale string) ([]domain.SavedQuestion, error) {
	records, err := u.savedRecords(ctx, userID, packID)
	if err != nil {
		return nil, err
	}
	qs, err := u.inOrder(ctx, records)
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]domain.QuestionRecord, len(records))
	for _, r := range records {
		byID[r.QuestionID] = r
	}
	out := make([]domain.SavedQuestion, 0, len(qs))
	for _, q := range qs {
		r := byID[q.ID]
		out = append(out, domain.SavedQuestion{
			ID: q.PublicID, Category: q.Category, Prompt: q.Translation(locale).Prompt, State: r.State(), SavedAt: r.SavedAt,
		})
	}
	return out, nil
}

// SavedForPractice draws from the saved questions: the one asked for, if any,
// then the longest unseen.
func (u *LearningUsecase) SavedForPractice(ctx context.Context, userID int64, packID, first string, size int) ([]*domain.Question, error) {
	records, err := u.savedRecords(ctx, userID, packID)
	if err != nil {
		return nil, err
	}
	if len(records) == 0 {
		return nil, ErrNoQuestionsInState
	}
	slices.SortStableFunc(records, func(a, b domain.QuestionRecord) int {
		if (a.PublicID == first) != (b.PublicID == first) {
			if a.PublicID == first {
				return -1
			}
			return 1
		}
		return a.LastAt.Compare(b.LastAt)
	})
	return u.inOrder(ctx, records[:min(len(records), size)])
}
