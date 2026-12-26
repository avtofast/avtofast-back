package usecase

import (
	"context"
	"errors"
	"math/rand/v2"
	"slices"

	"github.com/avtofast/avtofast-back/internal/domain"
)

// ErrNoQuestionsInState: the learner has no question left in the state asked
// for, such as no new ones once the whole bank is done.
var ErrNoQuestionsInState = errors.New("no questions in this state")

// Coverage is how much of the bank the learner has worked through.
func (u *LearningUsecase) Coverage(ctx context.Context, userID int64, packID string) (*domain.Coverage, error) {
	if u.learnRepo == nil {
		return nil, ErrLearningUnavailable
	}
	records, err := u.learnRepo.QuestionRecords(ctx, userID, packID)
	if err != nil {
		return nil, err
	}
	return domain.NewCoverage(records), nil
}

// StateQuestions draws questions in one state, of one topic when a category
// is given. New ones come at random; the others longest unseen first, so that
// session after session goes through all of them.
func (u *LearningUsecase) StateQuestions(ctx context.Context, userID int64, packID string, state domain.QuestionState, category string, size int) ([]*domain.Question, error) {
	if u.learnRepo == nil {
		return nil, ErrLearningUnavailable
	}
	records, err := u.learnRepo.QuestionRecords(ctx, userID, packID)
	if err != nil {
		return nil, err
	}
	records = slices.DeleteFunc(records, func(r domain.QuestionRecord) bool {
		return r.State() != state || (category != "" && r.Category != category)
	})
	if len(records) == 0 {
		return nil, ErrNoQuestionsInState
	}
	if state == domain.QuestionNew {
		rand.Shuffle(len(records), func(i, j int) { records[i], records[j] = records[j], records[i] })
	} else {
		slices.SortStableFunc(records, func(a, b domain.QuestionRecord) int { return a.LastAt.Compare(b.LastAt) })
	}
	return u.inOrder(ctx, records[:min(len(records), size)])
}

// inOrder loads the records' questions, in the records' order.
func (u *LearningUsecase) inOrder(ctx context.Context, records []domain.QuestionRecord) ([]*domain.Question, error) {
	ids := make([]string, len(records))
	rank := make(map[int64]int, len(records))
	for i, r := range records {
		ids[i] = r.PublicID
		rank[r.QuestionID] = i
	}
	return u.questionsInOrder(ctx, ids, rank)
}

// questionsInOrder loads questions and puts them in rank order: the bank
// returns them in its own.
func (u *LearningUsecase) questionsInOrder(ctx context.Context, ids []string, rank map[int64]int) ([]*domain.Question, error) {
	qs, err := u.contentRepo.GetQuestionsByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(qs, func(a, b *domain.Question) int { return rank[a.ID] - rank[b.ID] })
	return qs, nil
}
