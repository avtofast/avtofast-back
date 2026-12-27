package usecase

import (
	"context"
	"errors"
	"math"
	"math/rand/v2"
	"sort"
	"sync"
	"time"

	"github.com/avtofast/avtofast-back/internal/config"
	"github.com/avtofast/avtofast-back/internal/domain"
)

// The learning engine: what the learner knows (per topic and group), what
// they should study next, and the placement test that starts it all.
//
// Method, in short: testing beats re-reading and spaced beats massed
// (Dunlosky et al., 2013). So every lesson is questions, not reading; due
// mistakes come back on schedule; new questions come from the weakest topics;
// and a few questions from elsewhere are mixed in, because interleaving topics
// is what the exam itself does.

// Lesson make-up for "Bugungi dars".
const (
	lessonReviewShare   = 0.3 // due mistakes
	lessonFocusShare    = 0.5 // weakest topics
	lessonFocusTopics   = 2
	recentlyCorrectDays = 3 // a question answered right this recently is not repeated
	diagnosticPerGroup  = 2
	// A pass chance is stated only on this much evidence (or a placement test).
	minAnswersForPassChance = 16
	weightsTTL              = time.Hour
)

var (
	ErrLearningUnavailable = errors.New("the learning engine needs the database")
	ErrNotDiagnostic       = errors.New("this session is not a placement test")
)

type LearningUsecase struct {
	learnRepo   domain.LearningRepository // nil without Postgres
	userRepo    domain.UserRepository     // for the daily goal
	contentRepo domain.ContentRepository
	mistakeRepo domain.MistakeRepository
	practice    domain.PracticeRepository
	cfg         *config.Config

	mu        sync.Mutex
	weights   map[string]map[string]float64
	weightsAt map[string]time.Time
	traps     map[string][]domain.FirstAnswers
	trapsAt   map[string]time.Time
}

func NewLearningUsecase(
	learnRepo domain.LearningRepository,
	userRepo domain.UserRepository,
	contentRepo domain.ContentRepository,
	mistakeRepo domain.MistakeRepository,
	practice domain.PracticeRepository,
	cfg *config.Config,
) *LearningUsecase {
	return &LearningUsecase{
		learnRepo:   learnRepo,
		userRepo:    userRepo,
		contentRepo: contentRepo,
		mistakeRepo: mistakeRepo,
		practice:    practice,
		cfg:         cfg,
		weights:     map[string]map[string]float64{},
		weightsAt:   map[string]time.Time{},
		traps:       map[string][]domain.FirstAnswers{},
		trapsAt:     map[string]time.Time{},
	}
}

// examWeights: each group's share of exam questions, from the official
// tickets; equal shares when the pack has none. Cached, as tickets change
// only on import.
func (u *LearningUsecase) examWeights(ctx context.Context, packID string) map[string]float64 {
	u.mu.Lock()
	if w, ok := u.weights[packID]; ok && time.Since(u.weightsAt[packID]) < weightsTTL {
		u.mu.Unlock()
		return w
	}
	u.mu.Unlock()

	var w map[string]float64
	if u.learnRepo != nil {
		w, _ = u.learnRepo.GroupExamWeights(ctx, packID)
	}
	if len(w) == 0 {
		w = map[string]float64{}
		for _, g := range domain.TopicGroups {
			w[g.Key] = 1.0 / float64(len(domain.TopicGroups))
		}
	}
	u.mu.Lock()
	u.weights[packID] = w
	u.weightsAt[packID] = time.Now()
	u.mu.Unlock()
	return w
}

func (u *LearningUsecase) passChance(ctx context.Context, packID string, groups []domain.GroupMastery) float64 {
	comp := domain.ExamComposition(u.examWeights(ctx, packID), u.cfg.Rules.ExamQuestionCount)
	return math.Round(domain.PassProbability(groups, comp, u.cfg.Rules.ExamPassCount)*100) / 100
}

// Profile is the learner's knowledge as the app shows it.
func (u *LearningUsecase) Profile(ctx context.Context, userID int64, packID string) (*domain.LearningProfile, error) {
	var answers []domain.TopicAnswers
	var diag *domain.DiagnosticSummary
	if u.learnRepo != nil {
		var err error
		if answers, err = u.learnRepo.TopicAnswers(ctx, userID, domain.MasteryWindow); err != nil {
			return nil, err
		}
		if diag, err = u.learnRepo.LatestDiagnostic(ctx, userID); err != nil {
			return nil, err
		}
	}

	groups := domain.GroupsFromTopics(answers, u.examWeights(ctx, packID))
	topics := topicMasteries(answers, groups)
	profile := &domain.LearningProfile{Groups: groups, Topics: topics, Focus: focusTopics(topics, lessonFocusTopics), Diagnostic: diag, TwinPairCount: len(twinEntries)}

	total := 0
	for _, a := range answers {
		total += a.Answered
	}
	if diag != nil || total >= minAnswersForPassChance {
		p := u.passChance(ctx, packID, groups)
		profile.PassProbability = &p
	}
	// An extra on this profile: if it fails, the set just stays hidden.
	if traps, err := u.trapsFor(ctx, userID, packID); err == nil {
		profile.TrapQuestionCount = len(traps)
	}
	return profile, nil
}

// topicMasteries estimates every syllabus topic, each shrunk toward its
// group's estimate the way groups are shrunk toward the learner's overall.
func topicMasteries(answers []domain.TopicAnswers, groups []domain.GroupMastery) []domain.TopicMastery {
	byCat := map[string]domain.TopicAnswers{}
	for _, a := range answers {
		byCat[a.Category] = a
	}
	groupMastery := map[string]float64{}
	for _, g := range groups {
		groupMastery[g.Key] = g.Mastery
	}
	out := make([]domain.TopicMastery, 0, len(domain.Topics))
	for _, t := range domain.Topics {
		a := byCat[t.Key]
		m := (float64(a.Correct) + domain.GroupShrinkage*groupMastery[t.Group]) / (float64(a.Answered) + domain.GroupShrinkage)
		out = append(out, domain.TopicMastery{
			Category: t.Key, Group: t.Group, Title: t.Title,
			Answered: a.Answered, Correct: a.Correct, Mastery: math.Round(m*1000) / 1000,
		})
	}
	return out
}

// focusTopics: the weakest topics, least-practised first among equals, so a
// lesson works on what costs the most points.
func focusTopics(topics []domain.TopicMastery, n int) []domain.TopicMastery {
	sorted := append([]domain.TopicMastery(nil), topics...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].Mastery != sorted[j].Mastery {
			return sorted[i].Mastery < sorted[j].Mastery
		}
		return sorted[i].Answered < sorted[j].Answered
	})
	if len(sorted) > n {
		sorted = sorted[:n]
	}
	return sorted
}

// DiagnosticQuestions: the placement test. Two questions from each topic
// group, from two different topics where the group has them, so every part
// of the exam is sampled once the test is done.
func (u *LearningUsecase) DiagnosticQuestions(ctx context.Context, userID int64, packID string) ([]*domain.Question, error) {
	var out []*domain.Question
	for _, g := range domain.TopicGroups {
		var cats []string
		for _, t := range domain.Topics {
			if t.Group == g.Key {
				cats = append(cats, t.Key)
			}
		}
		rand.Shuffle(len(cats), func(i, j int) { cats[i], cats[j] = cats[j], cats[i] })
		picked := 0
		seen := map[int64]bool{}
		// One from each topic first; then, if the group ran short, more
		// from whichever topics have questions.
		for pass := 0; pass < 2 && picked < diagnosticPerGroup; pass++ {
			for _, c := range cats {
				if picked >= diagnosticPerGroup {
					break
				}
				qs, err := u.contentRepo.GetRandomQuestions(ctx, packID, 1, c)
				if err != nil || len(qs) == 0 || seen[qs[0].ID] {
					continue
				}
				seen[qs[0].ID] = true
				out = append(out, qs[0])
				picked++
			}
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no questions available for a placement test")
	}
	rand.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
	return out, nil
}

// LessonStatus says how far the learner is with today's lesson.
func (u *LearningUsecase) LessonStatus(ctx context.Context, userID int64) (domain.LessonStatus, error) {
	_, status, err := u.lessonToday(ctx, userID)
	return status, err
}

// lessonToday gives today's lesson answers with it.
func (u *LearningUsecase) lessonToday(ctx context.Context, userID int64) ([]int64, domain.LessonStatus, error) {
	goal, _ := u.userRepo.GetOnboarding(ctx, userID)
	answered, err := u.practice.LessonAnswers(ctx, userID, domain.StartOfDay(time.Now()))
	if err != nil {
		return nil, domain.LessonStatus{}, err
	}
	return answered, domain.NewLessonStatus(len(answered), goal.DailyGoal()), nil
}

// LessonQuestions: "Bugungi dars" — due mistakes, then the weakest topics,
// then a mix from the rest, shuffled together. The day's lesson is as long as
// the learner's daily goal and is given a part at a time: without a size this
// is the next part. A question answered in today's lesson does not come back
// in it. The status is the lesson's before this part.
func (u *LearningUsecase) LessonQuestions(ctx context.Context, userID int64, packID string, size int) ([]*domain.Question, *domain.LessonStatus, error) {
	answered, status, err := u.lessonToday(ctx, userID)
	if err != nil {
		return nil, nil, err
	}
	if size <= 0 || size > domain.MaxDailyGoal {
		size = status.NextPart()
	}
	picked := map[int64]bool{}
	for _, id := range answered {
		picked[id] = true
	}
	var out []*domain.Question
	add := func(qs []*domain.Question, limit int) {
		for _, q := range qs {
			if len(out) >= size || limit <= 0 {
				return
			}
			if q == nil || picked[q.ID] {
				continue
			}
			picked[q.ID] = true
			out = append(out, q)
			limit--
		}
	}

	// 1. Reviews that are due.
	reviewN := int(math.Round(float64(size) * lessonReviewShare))
	if due, _, err := u.mistakeRepo.GetDueMistakes(ctx, userID, true, "", "", reviewN); err == nil && len(due) > 0 {
		var ids []string
		for _, m := range due {
			ids = append(ids, m.Question.ID)
		}
		if qs, err := u.contentRepo.GetQuestionsByIDs(ctx, ids); err == nil {
			add(qs, reviewN)
		}
	}

	// 2. New work in the weakest topics, skipping what was just got right.
	var fresh map[int64]bool
	if u.learnRepo != nil {
		fresh, _ = u.learnRepo.RecentlyCorrect(ctx, userID, time.Now().AddDate(0, 0, -recentlyCorrectDays))
	}
	profile, err := u.Profile(ctx, userID, packID)
	if err == nil {
		focusN := int(math.Round(float64(size) * lessonFocusShare))
		perTopic := (focusN + len(profile.Focus) - 1) / max(1, len(profile.Focus))
		for _, t := range profile.Focus {
			qs, err := u.contentRepo.GetRandomQuestions(ctx, packID, perTopic*2, t.Category)
			if err != nil {
				continue
			}
			add(withoutFresh(qs, fresh), perTopic)
		}
	}

	// 3. Interleaving: the rest from across the syllabus.
	// A draw can bring back mostly what is already taken, and a part must be
	// whole, so it is drawn again, the last time with what is fresh.
	for try := 0; try < 4 && len(out) < size; try++ {
		qs, err := u.contentRepo.GetRandomQuestions(ctx, packID, (size-len(out))*3, "")
		if err != nil {
			break
		}
		if try < 3 {
			qs = withoutFresh(qs, fresh)
		}
		add(qs, size-len(out))
	}
	if len(out) == 0 {
		return nil, nil, errors.New("no questions available for a lesson")
	}
	rand.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
	return out, &status, nil
}

func withoutFresh(qs []*domain.Question, fresh map[int64]bool) []*domain.Question {
	if len(fresh) == 0 {
		return qs
	}
	out := qs[:0:0]
	for _, q := range qs {
		if !fresh[q.ID] {
			out = append(out, q)
		}
	}
	// Better a recently-seen question than a short lesson.
	if len(out) == 0 {
		return qs
	}
	return out
}

// CompleteDiagnostic scores a finished placement test and keeps the result.
// Unanswered questions ("Bilmayman") count as not known.
func (u *LearningUsecase) CompleteDiagnostic(ctx context.Context, userID int64, sessionPublicID string) (*domain.DiagnosticSummary, error) {
	if u.learnRepo == nil {
		return nil, ErrLearningUnavailable
	}
	session, err := u.practice.GetSessionByPublicID(ctx, sessionPublicID)
	if err != nil || session == nil || session.UserID != userID {
		return nil, errors.New("session not found")
	}
	if session.Mode != domain.PracticeModeDiagnostic {
		return nil, ErrNotDiagnostic
	}
	answers, err := u.learnRepo.SessionAnswers(ctx, session.ID)
	if err != nil {
		return nil, err
	}

	byCat := map[string]*domain.TopicAnswers{}
	correct := 0
	for _, a := range answers {
		t := byCat[a.Category]
		if t == nil {
			t = &domain.TopicAnswers{Category: a.Category}
			byCat[a.Category] = t
		}
		t.Answered++
		if a.Correct {
			t.Correct++
			correct++
		}
	}
	var topics []domain.TopicAnswers
	for _, t := range byCat {
		topics = append(topics, *t)
	}
	groups := domain.GroupsFromTopics(topics, u.examWeights(ctx, session.PackID))

	level := "beginner"
	if ratio := float64(correct) / float64(max(1, len(answers))); ratio >= 0.8 {
		level = "advanced"
	} else if ratio >= 0.5 {
		level = "intermediate"
	}

	summary := &domain.DiagnosticSummary{
		SessionID:       session.PublicID,
		CompletedAt:     time.Now().UTC(),
		Correct:         correct,
		Total:           len(answers),
		Groups:          groups,
		PassProbability: u.passChance(ctx, session.PackID, groups),
		Level:           level,
	}
	if err := u.learnRepo.SaveDiagnostic(ctx, userID, session.ID, summary); err != nil {
		return nil, err
	}
	return summary, nil
}
