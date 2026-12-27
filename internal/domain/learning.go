package domain

import (
	"context"
	"math"
	"sort"
	"time"
)

// The learning model. A learner's knowledge of each topic is estimated from
// their latest answers in it (Beta–Bernoulli: a uniform prior updated by right
// and wrong answers), and the exam is modelled as twenty questions drawn
// across the topic groups in the proportions the official tickets use. From
// the two follows the number that matters to a learner: the chance of getting
// at least the pass mark right today.

// MasteryWindow is how many of a learner's latest answers per topic count.
// Old answers fade out of the estimate as new ones come in, so a topic that
// has been studied since shows the progress.
const MasteryWindow = 30

// TopicAnswers is a learner's record in one topic (category).
type TopicAnswers struct {
	Category string
	Answered int
	Correct  int
}

// Mastery is the estimated probability of answering a question of the topic
// right: (correct+1)/(answered+2). With no answers it is 0.5 — unknown.
func (t TopicAnswers) Mastery() float64 {
	return float64(t.Correct+1) / float64(t.Answered+2)
}

// GroupMastery is the learner's estimate for one topic group.
type GroupMastery struct {
	Key      string  `json:"key"`
	Title    string  `json:"title"`
	Answered int     `json:"answered"`
	Correct  int     `json:"correct"`
	Mastery  float64 `json:"mastery"` // 0..1
	// Weight is the group's share of exam questions (0..1).
	Weight float64 `json:"weight"`
	Level  string  `json:"level"` // unknown | weak | fair | strong
}

// TopicMastery is the estimate for one topic, for picking what to study.
type TopicMastery struct {
	Category string  `json:"category"`
	Group    string  `json:"group"`
	Title    string  `json:"title"`
	Answered int     `json:"answered"`
	Correct  int     `json:"correct"`
	Mastery  float64 `json:"mastery"`
}

// Mastery levels. Coarse on purpose: a label a learner reads, not the exam
// bar (that is what the pass chance is for).
const (
	LevelUnknown = "unknown"
	LevelWeak    = "weak"
	LevelFair    = "fair"
	LevelStrong  = "strong"
)

// MinAnswersForLevel: fewer answers than this in a group and its level is
// reported as unknown rather than guessed.
const MinAnswersForLevel = 2

func MasteryLevel(answered int, mastery float64) string {
	switch {
	case answered < MinAnswersForLevel:
		return LevelUnknown
	case mastery >= 0.8:
		return LevelStrong
	case mastery >= 0.5:
		return LevelFair
	default:
		return LevelWeak
	}
}

// GroupShrinkage is how many answers' worth of weight a group's estimate
// gives the learner's overall rate. A group seen twice is mostly judged by
// how the learner does overall; one seen thirty times by itself. Without it a
// perfect 16/16 placement test would read as 75% per group — two answers say
// little about a group alone, but sixteen right in a row say a lot.
const GroupShrinkage = 4.0

// GroupsFromTopics pools topic records into the eight groups, in syllabus
// order, each weighted by its share of the exam and its estimate shrunk
// toward the learner's overall rate.
func GroupsFromTopics(topics []TopicAnswers, weights map[string]float64) []GroupMastery {
	byGroup := map[string]*GroupMastery{}
	for _, g := range TopicGroups {
		byGroup[g.Key] = &GroupMastery{Key: g.Key, Title: g.Title, Weight: weights[g.Key]}
	}
	var total, correct int
	for _, t := range topics {
		topic, ok := TopicByKey(t.Category)
		if !ok {
			continue
		}
		g := byGroup[topic.Group]
		g.Answered += t.Answered
		g.Correct += t.Correct
		total += t.Answered
		correct += t.Correct
	}
	overall := TopicAnswers{Answered: total, Correct: correct}.Mastery()
	out := make([]GroupMastery, 0, len(TopicGroups))
	for _, g := range TopicGroups {
		gm := byGroup[g.Key]
		gm.Mastery = round3((float64(gm.Correct) + GroupShrinkage*overall) / (float64(gm.Answered) + GroupShrinkage))
		gm.Level = MasteryLevel(gm.Answered, gm.Mastery)
		out = append(out, *gm)
	}
	return out
}

// ExamComposition turns group weights into whole question counts summing to
// total, by largest remainder — the expected make-up of one exam.
func ExamComposition(weights map[string]float64, total int) map[string]int {
	type share struct {
		key  string
		frac float64
	}
	sum := 0.0
	for _, w := range weights {
		sum += w
	}
	counts := map[string]int{}
	if sum <= 0 || total <= 0 {
		return counts
	}
	var shares []share
	assigned := 0
	for k, w := range weights {
		exact := w / sum * float64(total)
		whole := int(math.Floor(exact))
		counts[k] = whole
		assigned += whole
		shares = append(shares, share{k, exact - float64(whole)})
	}
	sort.Slice(shares, func(i, j int) bool {
		if shares[i].frac != shares[j].frac {
			return shares[i].frac > shares[j].frac
		}
		return shares[i].key < shares[j].key
	})
	for i := 0; assigned < total && i < len(shares); i++ {
		counts[shares[i].key]++
		assigned++
	}
	return counts
}

// PassProbability is the chance of at least pass right answers out of an
// exam with the given composition, each group answered with its mastery.
// The count of right answers is a sum of binomials (Poisson-binomial), so the
// distribution is built exactly by dynamic programming over the questions.
func PassProbability(groups []GroupMastery, composition map[string]int, pass int) float64 {
	dist := []float64{1}
	for _, g := range groups {
		n := composition[g.Key]
		for i := 0; i < n; i++ {
			next := make([]float64, len(dist)+1)
			for k, p := range dist {
				next[k] += p * (1 - g.Mastery)
				next[k+1] += p * g.Mastery
			}
			dist = next
		}
	}
	prob := 0.0
	for k := pass; k < len(dist); k++ {
		prob += dist[k]
	}
	return math.Min(1, math.Max(0, prob))
}

func round3(x float64) float64 { return math.Round(x*1000) / 1000 }

// LearningProfile is what the app shows about a learner's knowledge.
type LearningProfile struct {
	Groups []GroupMastery `json:"groups"`
	Topics []TopicMastery `json:"topics"`
	// PassProbability is nil until there is enough evidence to state one
	// (a finished diagnostic, or enough answers across the groups).
	PassProbability *float64 `json:"passProbability"`
	// Focus: the topics the next lesson draws its new questions from.
	Focus      []TopicMastery     `json:"focus"`
	Diagnostic *DiagnosticSummary `json:"diagnostic"`
	// TrapQuestionCount is how many trap questions are ready for this learner;
	// 0 while there are too few answers to tell, and clients then hide the set.
	TrapQuestionCount int `json:"trapQuestionCount"`
	// TwinPairCount is how many pairs of twin questions there are.
	TwinPairCount int `json:"twinPairCount"`
}

// FirstAnswers is how learners did on one question the first time they met it.
type FirstAnswers struct {
	QuestionID int64
	PublicID   string
	Learners   int
	Wrong      int
}

// DiagnosticSummary is the stored result of a placement test.
type DiagnosticSummary struct {
	SessionID       string         `json:"sessionId"`
	CompletedAt     time.Time      `json:"completedAt"`
	Correct         int            `json:"correct"`
	Total           int            `json:"total"`
	Groups          []GroupMastery `json:"groups"`
	PassProbability float64        `json:"passProbability"`
	Level           string         `json:"level"` // beginner | intermediate | advanced
}

// BotUser links a learner to the Telegram chat the bot may write to.
type BotUser struct {
	TelegramID   int64
	UserID       int64
	ChatID       int64
	Username     string
	LanguageCode string
	StartSource  string
	BlockedAt    *time.Time
}

// ReminderTarget is a learner due a study reminder now.
type ReminderTarget struct {
	UserID        int64
	ChatID        int64
	FirstName     string
	DueMistakes   int
	StreakDays    int
	DailyGoal     int
	AnsweredToday int
	HasDiagnostic bool
	// Locale is what the learner chose in the app ("" if never); TelegramLang
	// is their Telegram language. Together they pick the reminder language.
	Locale       string
	TelegramLang string
}

type LearningRepository interface {
	// TopicAnswers returns, per category, the learner's latest window answers
	// across practice and mock exams.
	TopicAnswers(ctx context.Context, userID int64, window int) ([]TopicAnswers, error)
	// GroupExamWeights returns each topic group's share of the questions in
	// the pack's official tickets.
	GroupExamWeights(ctx context.Context, packID string) (map[string]float64, error)
	// SessionAnswers returns one session's questions with what was answered.
	SessionAnswers(ctx context.Context, sessionID int64) ([]SessionAnswer, error)
	SaveDiagnostic(ctx context.Context, userID, sessionID int64, d *DiagnosticSummary) error
	LatestDiagnostic(ctx context.Context, userID int64) (*DiagnosticSummary, error)
	// RecentlyCorrect returns ids of questions the learner answered right
	// since the given time, in practice or a mock exam, so a lesson does not
	// repeat what is fresh.
	RecentlyCorrect(ctx context.Context, userID int64, since time.Time) (map[int64]bool, error)
	// FirstAnswers returns, for each published question of the pack that
	// anyone has answered, how many learners did and how many of them were
	// wrong the first time. Each learner counts once per question.
	FirstAnswers(ctx context.Context, packID string) ([]FirstAnswers, error)
	// QuestionRecords returns every published question of the pack with the
	// learner's answers to it, across practice and mock exams.
	QuestionRecords(ctx context.Context, userID int64, packID string) ([]QuestionRecord, error)
	// SaveQuestion reports false when there is no such published question.
	SaveQuestion(ctx context.Context, userID int64, questionID string) (bool, error)
	UnsaveQuestion(ctx context.Context, userID int64, questionID string) error
	// SavedQuestions returns when each saved question was saved.
	SavedQuestions(ctx context.Context, userID int64) (map[int64]time.Time, error)
}

// SessionAnswer is one question of a session and its outcome.
type SessionAnswer struct {
	QuestionID int64
	Category   string
	Answered   bool
	Correct    bool
}

type BotRepository interface {
	UpsertBotUser(ctx context.Context, u *BotUser) error
	MarkBlocked(ctx context.Context, telegramID int64) error
	SetPhone(ctx context.Context, userID int64, phone string) error
	// SetReminder turns the daily reminder on at hh:mm (Tashkent) or off.
	SetReminder(ctx context.Context, userID int64, on bool, hhmm string) error
	// DueReminders lists learners whose reminder time is hhmm, who have not
	// studied today and have not been reminded today.
	DueReminders(ctx context.Context, hhmm string, today string) ([]ReminderTarget, error)
	MarkReminded(ctx context.Context, userID int64, today string) error
	// PreferredLocale is the locale the learner chose in the app, "" if none.
	PreferredLocale(ctx context.Context, userID int64) (string, error)
}
