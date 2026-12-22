package usecase

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/avtofast/avtofast-back/internal/domain"
)

// Trap questions ("Qopqonli savollar"): the ones learners most often get wrong
// the first time they meet them.
const (
	// trapMinLearners: with fewer learners than this, a question's share of
	// wrong answers is chance, so it is not ranked at all.
	trapMinLearners = 20
	// trapMinQuestions: the set opens only once it can fill one session.
	trapMinQuestions = 20
	// trapSetSize caps the set, so it stays the hardest part of the bank and
	// does not become the whole bank once every question has been answered.
	trapSetSize = 200
	trapsTTL    = time.Hour
)

// ErrNoTrapQuestions: too few answers to know the hard questions yet, or this
// learner has just answered all of them right.
var ErrNoTrapQuestions = errors.New("no trap questions are ready")

// rankTraps orders questions by the share of learners who got them wrong at
// the first try. It returns nothing until enough questions can be judged.
func rankTraps(stats []domain.FirstAnswers) []domain.FirstAnswers {
	ranked := make([]domain.FirstAnswers, 0, len(stats))
	for _, s := range stats {
		if s.Learners >= trapMinLearners && s.Wrong > 0 {
			ranked = append(ranked, s)
		}
	}
	if len(ranked) < trapMinQuestions {
		return nil
	}
	slices.SortFunc(ranked, func(a, b domain.FirstAnswers) int {
		return cmp.Or(
			// a.Wrong/a.Learners against b.Wrong/b.Learners, without rounding.
			cmp.Compare(b.Wrong*a.Learners, a.Wrong*b.Learners),
			// The same share says more when more learners are behind it.
			cmp.Compare(b.Learners, a.Learners),
			cmp.Compare(a.QuestionID, b.QuestionID),
		)
	})
	return ranked[:min(len(ranked), trapSetSize)]
}

// rankedTraps is the same for every learner and reads every answer given, so
// it is worked out at most once an hour.
func (u *LearningUsecase) rankedTraps(ctx context.Context, packID string) ([]domain.FirstAnswers, error) {
	u.mu.Lock()
	ranked, ok := u.traps[packID]
	fresh := ok && time.Since(u.trapsAt[packID]) < trapsTTL
	u.mu.Unlock()
	if fresh {
		return ranked, nil
	}
	stats, err := u.learnRepo.FirstAnswers(ctx, packID)
	if err != nil {
		return nil, err
	}
	ranked = rankTraps(stats)
	u.mu.Lock()
	u.traps[packID] = ranked
	u.trapsAt[packID] = time.Now()
	u.mu.Unlock()
	return ranked, nil
}

// trapsFor is the ranking without what this learner recently answered right.
func (u *LearningUsecase) trapsFor(ctx context.Context, userID int64, packID string) ([]domain.FirstAnswers, error) {
	if u.learnRepo == nil {
		return nil, nil
	}
	ranked, err := u.rankedTraps(ctx, packID)
	if err != nil || len(ranked) == 0 {
		return nil, err
	}
	known, err := u.learnRepo.RecentlyCorrect(ctx, userID, time.Now().AddDate(0, 0, -recentlyCorrectDays))
	if err != nil {
		return nil, err
	}
	out := make([]domain.FirstAnswers, 0, len(ranked))
	for _, s := range ranked {
		if !known[s.QuestionID] {
			out = append(out, s)
		}
	}
	return out, nil
}

// TrapQuestions returns the hardest questions for this learner, hardest first.
func (u *LearningUsecase) TrapQuestions(ctx context.Context, userID int64, packID string, size int) ([]*domain.Question, error) {
	traps, err := u.trapsFor(ctx, userID, packID)
	if err != nil {
		return nil, err
	}
	traps = traps[:min(len(traps), size)]
	if len(traps) == 0 {
		return nil, ErrNoTrapQuestions
	}
	ids := make([]string, len(traps))
	rank := make(map[int64]int, len(traps))
	for i, s := range traps {
		ids[i] = s.PublicID
		rank[s.QuestionID] = i
	}
	qs, err := u.contentRepo.GetQuestionsByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	if len(qs) == 0 {
		return nil, ErrNoTrapQuestions
	}
	// The bank returns them in its own order.
	slices.SortFunc(qs, func(a, b *domain.Question) int { return cmp.Compare(rank[a.ID], rank[b.ID]) })
	return qs, nil
}
