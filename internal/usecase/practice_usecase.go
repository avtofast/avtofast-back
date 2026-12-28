package usecase

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/pkg/id"
)

type PracticeUsecase struct {
	practiceRepo domain.PracticeRepository
	contentRepo  domain.ContentRepository
	mistakeRepo  domain.MistakeRepository
	dashRepo     domain.DashboardRepository
	entRepo      domain.EntitlementRepository
	// ticketRepo is nil when tickets are not stored (the in-memory backend);
	// asking for a ticket then fails rather than serving something else.
	ticketRepo domain.TicketRepository
	// signRepo serves sign practice; nil without Postgres.
	signRepo domain.RoadSignRepository
	planner  QuestionPlanner
	// explainers and access serve the spoken and filmed explanations; nil
	// without them.
	explainers domain.ExplainerCatalog
	access     ExplainerGate
	// wrongs says why each wrong option is wrong, by question. It opens
	// together with the recordings and films.
	wrongs map[string]wrongTexts
}

// ExplainerGate decides who may open the spoken and filmed explanations.
type ExplainerGate interface {
	ExplainerAccess(ctx context.Context, userID int64) (domain.ExplainerAccess, error)
	OpenedExplainers(ctx context.Context, userID int64, questionIDs []string) (map[string]bool, error)
	OpenExplainer(ctx context.Context, userID int64, questionID string) (domain.ExplainerAccess, error)
}

// SetExplainers adds to the questions the spoken and filmed explanations and
// the reasons why the wrong options are wrong, where there are any.
func (u *PracticeUsecase) SetExplainers(explainers domain.ExplainerCatalog, access ExplainerGate) {
	u.explainers, u.access = explainers, access
}

// addExplainers puts the recordings, the films and the reasons why the wrong
// options are wrong on the questions. What the learner has not opened yet only
// says that it is there; OpenExplainer gives it out. Questions work without them, so an access check that fails
// leaves them out rather than stopping the session.
func (u *PracticeUsecase) addExplainers(ctx context.Context, userID int64, locale string, questions []domain.ClientQuestionPayload) {
	if u.explainers == nil || u.access == nil {
		return
	}
	access, err := u.access.ExplainerAccess(ctx, userID)
	if err != nil {
		return
	}
	ids := make([]string, len(questions))
	for i := range questions {
		ids[i] = questions[i].ID
	}
	wrongs, err := u.whyWrong(ctx, ids, locale)
	if err != nil {
		return
	}
	premium := access.State == domain.ExplainerPremium
	var opened map[string]bool
	if !premium {
		if opened, err = u.access.OpenedExplainers(ctx, userID, ids); err != nil {
			return
		}
	}
	for i := range questions {
		q := &questions[i]
		audio, video := u.explainers.AudioURL(q.ID, locale), u.explainers.VideoURL(q.ID, locale)
		wrong := wrongs[q.ID]
		if !premium && !opened[q.ID] {
			q.AudioLocked, q.ExplainerVideoLocked, q.WhyWrongLocked = audio != "", video != "", wrong != nil
			continue
		}
		if audio != "" {
			q.AudioURL = audio
		}
		q.ExplainerVideoURL = video
		q.WhyWrong = wrong
	}
}

// OpenedExplainer is one question's explanations, and what the learner can
// still open after it.
type OpenedExplainer struct {
	AudioURL string `json:"audioUrl,omitempty"`
	VideoURL string `json:"videoUrl,omitempty"`
	// WhyWrong is why each wrong option is wrong, by its ID.
	WhyWrong map[string]string      `json:"whyWrong,omitempty"`
	Access   domain.ExplainerAccess `json:"access"`
}

// ErrNoExplainer: this question has nothing to open in this language.
var ErrNoExplainer = errors.New("this question has no explanation to open")

// OpenExplainer opens a question's explanations for good. Without Premium it
// takes one off the free allowance; ErrExplainerLocked when none is left.
func (u *PracticeUsecase) OpenExplainer(ctx context.Context, userID int64, questionID, locale string) (*OpenedExplainer, error) {
	if u.explainers == nil || u.access == nil {
		return nil, ErrNoExplainer
	}
	if locale == "" {
		locale = domain.LocaleUzLatn
	}
	res := &OpenedExplainer{AudioURL: u.explainers.AudioURL(questionID, locale), VideoURL: u.explainers.VideoURL(questionID, locale)}
	wrongs, err := u.whyWrong(ctx, []string{questionID}, locale)
	if err != nil {
		return nil, err
	}
	res.WhyWrong = wrongs[questionID]
	if res.AudioURL == "" && res.VideoURL == "" && res.WhyWrong == nil {
		return nil, ErrNoExplainer
	}
	if res.Access, err = u.access.OpenExplainer(ctx, userID, questionID); err != nil {
		return nil, err
	}
	return res, nil
}

// QuestionPlanner chooses the questions for the sessions the learning engine
// composes: the placement test, the daily lesson, the trap questions, and the
// learner's own questions by state.
type QuestionPlanner interface {
	DiagnosticQuestions(ctx context.Context, userID int64, packID string) ([]*domain.Question, error)
	// LessonQuestions gives the next part of today's lesson, or size
	// questions when a size is asked for, and says how far the learner was.
	LessonQuestions(ctx context.Context, userID int64, packID string, size int) ([]*domain.Question, *domain.LessonStatus, error)
	// LessonStatus says how far the learner is with today's lesson.
	LessonStatus(ctx context.Context, userID int64) (domain.LessonStatus, error)
	// TrapQuestions returns ErrNoTrapQuestions rather than filling the set
	// with questions that are not known to be hard.
	TrapQuestions(ctx context.Context, userID int64, packID string, size int) ([]*domain.Question, error)
	// StateQuestions returns ErrNoQuestionsInState when there are none.
	StateQuestions(ctx context.Context, userID int64, packID string, state domain.QuestionState, category string, size int) ([]*domain.Question, error)
	// SavedForPractice returns ErrNoQuestionsInState when nothing is saved.
	SavedForPractice(ctx context.Context, userID int64, packID, first string, size int) ([]*domain.Question, error)
	// Twins returns the pairs and their questions, two by two.
	Twins(ctx context.Context, userID int64, packID, locale string, pairs int) ([]*domain.Question, []domain.TwinPair, error)
	// NumberQuestions returns ErrNoQuestionsInState for a group there is not.
	NumberQuestions(ctx context.Context, userID int64, packID, locale, group string, size int) ([]*domain.Question, error)
}

// questionStates: the practice modes that serve the learner's own questions in
// one state.
var questionStates = map[string]domain.QuestionState{
	domain.PracticeModeNew:   domain.QuestionNew,
	domain.PracticeModeWrong: domain.QuestionWrong,
	domain.PracticeModeOnce:  domain.QuestionOnce,
}

// SetPlanner enables diagnostic and lesson sessions.
func (u *PracticeUsecase) SetPlanner(p QuestionPlanner) {
	u.planner = p
}

// SetRoadSignRepository enables practising the questions behind one sign.
func (u *PracticeUsecase) SetRoadSignRepository(repo domain.RoadSignRepository) {
	u.signRepo = repo
}

// SetTicketRepository enables ticket sessions.
func (u *PracticeUsecase) SetTicketRepository(repo domain.TicketRepository) {
	u.ticketRepo = repo
}

func NewPracticeUsecase(
	practiceRepo domain.PracticeRepository,
	contentRepo domain.ContentRepository,
	mistakeRepo domain.MistakeRepository,
	dashRepo domain.DashboardRepository,
	entRepo domain.EntitlementRepository,
) *PracticeUsecase {
	return &PracticeUsecase{
		practiceRepo: practiceRepo,
		contentRepo:  contentRepo,
		mistakeRepo:  mistakeRepo,
		dashRepo:     dashRepo,
		entRepo:      entRepo,
		wrongs:       wrongEntries,
	}
}

type CreatePracticeSessionRequest struct {
	Mode     string  `json:"mode"`
	PackID   string  `json:"packId"`
	Locale   string  `json:"locale"`
	Category *string `json:"category"`
	// TestIndex asks for one numbered test of a category: a fixed slice of the
	// bank rather than a random draw, so Test 7 is the same twenty questions on
	// every attempt and on every device. 1-based. Ignored without a category.
	TestIndex *int `json:"testIndex"`
	// TicketNumber asks for one exam ticket: its questions, in its order.
	// Category and question count are ignored with it.
	TicketNumber *int `json:"ticketNumber"`
	// SignCode asks for the questions that cite one road sign ("3.27").
	SignCode      *string `json:"signCode"`
	QuestionCount int     `json:"questionCount"`
	// QuestionID is the question a "saved" session starts from.
	QuestionID string `json:"questionId"`
	// NumberGroup keeps a "numbers" session to one group, such as "speed".
	NumberGroup string `json:"numberGroup"`
	// Resume asks for the learner's own unfinished lesson, numbered test or
	// ticket if the one asked for was left halfway, rather than a new one.
	Resume bool `json:"resume"`
}

type PracticeSessionResponse struct {
	ID           string `json:"id"`
	Mode         string `json:"mode"`
	PackVersion  string `json:"packVersion"`
	TestIndex    *int   `json:"testIndex,omitempty"`
	TicketNumber *int   `json:"ticketNumber,omitempty"`
	// Lesson is how far today's lesson was when this part of it began.
	Lesson *domain.LessonStatus `json:"lesson,omitempty"`
	// Twins are the pairs of a "twins" session, in the order of its questions.
	Twins []domain.TwinPair `json:"twins,omitempty"`
	// Answers are the ones already given, when the session goes on from where
	// it was left.
	Answers   []domain.GivenAnswer           `json:"answers,omitempty"`
	Questions []domain.ClientQuestionPayload `json:"questions"`
}

func (u *PracticeUsecase) CreateSession(ctx context.Context, userID int64, req CreatePracticeSessionRequest) (*PracticeSessionResponse, error) {
	// A lesson without a size is the next part of today's, which the planner
	// knows.
	if req.Mode == domain.PracticeModeLesson {
		req.QuestionCount = min(max(req.QuestionCount, 0), domain.MaxDailyGoal)
	} else if req.QuestionCount <= 0 || req.QuestionCount > 50 {
		req.QuestionCount = 10
	}
	if req.Locale == "" {
		req.Locale = domain.LocaleUzLatn
	}

	pack, err := u.contentRepo.GetPackByID(ctx, req.PackID)
	if err != nil || pack == nil {
		return nil, errors.New("question pack not found")
	}

	if req.Resume {
		left, err := u.leftHalfway(ctx, userID, req)
		if err != nil {
			return nil, err
		}
		if left != "" {
			return u.ResumeSession(ctx, userID, left, req.Locale)
		}
	}

	if req.Mode == domain.PracticeModeDiagnostic || req.Mode == domain.PracticeModeLesson || req.Mode == domain.PracticeModeTraps {
		if u.planner == nil {
			return nil, errors.New("the learning engine is not available")
		}
		var qs []*domain.Question
		var lesson *domain.LessonStatus
		switch req.Mode {
		case domain.PracticeModeDiagnostic:
			qs, err = u.planner.DiagnosticQuestions(ctx, userID, req.PackID)
		case domain.PracticeModeTraps:
			qs, err = u.planner.TrapQuestions(ctx, userID, req.PackID, req.QuestionCount)
		default:
			qs, lesson, err = u.planner.LessonQuestions(ctx, userID, req.PackID, req.QuestionCount)
		}
		if err != nil {
			return nil, err
		}
		req.Category, req.TestIndex, req.TicketNumber, req.SignCode = nil, nil, nil, nil
		res, err := u.persistSession(ctx, userID, req, pack, qs, nil)
		if err != nil {
			return nil, err
		}
		res.Lesson = lesson
		return res, nil
	}

	if req.Mode == domain.PracticeModeSaved {
		if u.planner == nil {
			return nil, errors.New("the learning engine is not available")
		}
		qs, err := u.planner.SavedForPractice(ctx, userID, req.PackID, req.QuestionID, req.QuestionCount)
		if err != nil {
			return nil, err
		}
		req.Category, req.TestIndex, req.TicketNumber, req.SignCode = nil, nil, nil, nil
		return u.persistSession(ctx, userID, req, pack, qs, nil)
	}

	if req.Mode == domain.PracticeModeTwins {
		if u.planner == nil {
			return nil, errors.New("the learning engine is not available")
		}
		qs, twins, err := u.planner.Twins(ctx, userID, req.PackID, req.Locale, max(req.QuestionCount/2, 1))
		if err != nil {
			return nil, err
		}
		req.Category, req.TestIndex, req.TicketNumber, req.SignCode = nil, nil, nil, nil
		res, err := u.persistSession(ctx, userID, req, pack, qs, nil)
		if err != nil {
			return nil, err
		}
		res.Twins = twins
		return res, nil
	}

	if req.Mode == domain.PracticeModeNumbers {
		if u.planner == nil {
			return nil, errors.New("the learning engine is not available")
		}
		qs, err := u.planner.NumberQuestions(ctx, userID, req.PackID, req.Locale, req.NumberGroup, req.QuestionCount)
		if err != nil {
			return nil, err
		}
		req.Category, req.TestIndex, req.TicketNumber, req.SignCode = nil, nil, nil, nil
		return u.persistSession(ctx, userID, req, pack, qs, nil)
	}

	if state, ok := questionStates[req.Mode]; ok {
		if u.planner == nil {
			return nil, errors.New("the learning engine is not available")
		}
		category := ""
		if req.Category != nil {
			category = *req.Category
		}
		qs, err := u.planner.StateQuestions(ctx, userID, req.PackID, state, category, req.QuestionCount)
		if err != nil {
			return nil, err
		}
		req.TestIndex, req.TicketNumber, req.SignCode = nil, nil, nil
		return u.persistSession(ctx, userID, req, pack, qs, nil)
	}

	if number := req.TicketNumber; number != nil {
		if u.ticketRepo == nil {
			return nil, errors.New("tickets are not available")
		}
		ticketQuestions, err := u.ticketRepo.GetTicketQuestions(ctx, req.PackID, *number)
		if err != nil {
			return nil, err
		}
		if len(ticketQuestions) == 0 {
			return nil, errors.New("no such ticket")
		}
		// A ticket spans topics; it is filed under none.
		req.Category = nil
		return u.persistSession(ctx, userID, req, pack, ticketQuestions, nil)
	}

	if code := req.SignCode; code != nil {
		if u.signRepo == nil {
			return nil, errors.New("road signs are not available")
		}
		signQuestions, err := u.signRepo.SignQuestions(ctx, *code)
		if err != nil {
			return nil, err
		}
		if len(signQuestions) == 0 {
			return nil, errors.New("no questions cite this sign")
		}
		if len(signQuestions) > 50 {
			signQuestions = signQuestions[:50]
		}
		req.Category = nil
		return u.persistSession(ctx, userID, req, pack, signQuestions, nil)
	}

	var cat string
	if req.Category != nil {
		cat = *req.Category
	}

	// A numbered test is answered entirely from the slice: no mistake-review
	// fill, no random top-up. Either the learner gets exactly that test or the
	// request fails, because a "Test 7" that quietly contained something else
	// would make its score meaningless.
	if testIndex := req.TestIndex; testIndex != nil {
		if cat == "" {
			return nil, errors.New("testIndex requires a category")
		}
		if *testIndex < 1 {
			return nil, errors.New("testIndex is 1-based")
		}
		slice, err := u.contentRepo.GetQuestionSlice(
			ctx, req.PackID, cat,
			(*testIndex-1)*domain.QuestionsPerTest, domain.QuestionsPerTest,
		)
		if err != nil {
			return nil, err
		}
		if len(slice) == 0 {
			return nil, errors.New("no such test in this category")
		}
		return u.persistSession(ctx, userID, req, pack, slice, testIndex)
	}

	if req.Mode == domain.PracticeModeMistakeReview {
		questions, err := u.dueMistakes(ctx, userID, cat, req.QuestionCount)
		if err != nil {
			return nil, err
		}
		return u.persistSession(ctx, userID, req, pack, questions, nil)
	}

	questions, _ := u.contentRepo.GetRandomQuestions(ctx, req.PackID, req.QuestionCount, cat)
	if len(questions) == 0 {
		return nil, errors.New("no questions available for the selected criteria")
	}

	return u.persistSession(ctx, userID, req, pack, questions, nil)
}

// dueMistakes: the learner's own mistakes whose review has come, most urgent
// first, and nothing else. Clients show how many there are before they start,
// so the set is never filled up with other questions.
func (u *PracticeUsecase) dueMistakes(ctx context.Context, userID int64, category string, size int) ([]*domain.Question, error) {
	due, _, err := u.mistakeRepo.GetDueMistakes(ctx, userID, true, category, "", size)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(due))
	rank := make(map[string]int, len(due))
	for i, m := range due {
		ids[i] = m.Question.ID
		rank[m.Question.ID] = i
	}
	questions, err := u.contentRepo.GetQuestionsByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	if len(questions) == 0 {
		return nil, ErrNoQuestionsInState
	}
	// The bank returns them in its own order.
	slices.SortFunc(questions, func(a, b *domain.Question) int { return rank[a.PublicID] - rank[b.PublicID] })
	return questions, nil
}

func (u *PracticeUsecase) persistSession(
	ctx context.Context,
	userID int64,
	req CreatePracticeSessionRequest,
	pack *domain.QuestionPack,
	questions []*domain.Question,
	testIndex *int,
) (*PracticeSessionResponse, error) {
	session := &domain.PracticeSession{
		PublicID:       id.New(id.PrefixPractice),
		UserID:         userID,
		Mode:           req.Mode,
		PackID:         req.PackID,
		PackVersion:    pack.Version,
		Locale:         req.Locale,
		Category:       req.Category,
		TestIndex:      testIndex,
		TicketNumber:   req.TicketNumber,
		Status:         domain.ExamStatusInProgress,
		TotalQuestions: len(questions),
		CreatedAt:      time.Now().UTC(),
		Questions:      questions,
	}

	if err := u.practiceRepo.CreateSession(ctx, session); err != nil {
		return nil, err
	}

	return u.sessionResponse(ctx, userID, session, req.Locale), nil
}

// sessionResponse is a session as the client gets it, in one language.
func (u *PracticeUsecase) sessionResponse(ctx context.Context, userID int64, session *domain.PracticeSession, locale string) *PracticeSessionResponse {
	questions := session.Questions
	// A placement test is a test: the answer comes from the server after
	// the choice, never with the question.
	clientQuestions := make([]domain.ClientQuestionPayload, 0, len(questions))
	for _, q := range questions {
		if session.Mode == domain.PracticeModeDiagnostic {
			clientQuestions = append(clientQuestions, q.ToExamPayload(locale))
		} else {
			clientQuestions = append(clientQuestions, q.ToClientPayload(locale))
		}
	}

	if session.Mode != domain.PracticeModeDiagnostic {
		u.addExplainers(ctx, userID, locale, clientQuestions)
	}

	return &PracticeSessionResponse{
		ID:           session.PublicID,
		Mode:         session.Mode,
		PackVersion:  session.PackVersion,
		TestIndex:    session.TestIndex,
		TicketNumber: session.TicketNumber,
		Questions:    clientQuestions,
	}
}

// unfinishedDays: a session left longer ago than this is not offered again.
const unfinishedDays = 7

// How far back a session is looked for to be finished when a new one begins.
const earlierDays = 90

// ErrSessionNotFound: no such session of this learner's, or it is finished.
var ErrSessionNotFound = errors.New("session not found")

// Unfinished is what the learner left halfway and can go on with.
type Unfinished struct {
	// Test is the last test of any kind but a lesson, unless it is finished:
	// one left before another was done is not brought up again.
	Test   *domain.RecentSession `json:"test"`
	Lesson *domain.RecentSession `json:"lesson"`
}

func (u *PracticeUsecase) recent(ctx context.Context, userID int64, packID string) ([]domain.RecentSession, error) {
	return u.practiceRepo.RecentSessions(ctx, userID, packID, time.Now().AddDate(0, 0, -unfinishedDays))
}

func (u *PracticeUsecase) Unfinished(ctx context.Context, userID int64, packID string) (*Unfinished, error) {
	list, err := u.recent(ctx, userID, packID)
	if err != nil {
		return nil, err
	}
	last := func(lesson bool) *domain.RecentSession {
		for i := range list {
			if (list[i].Mode == domain.PracticeModeLesson) != lesson {
				continue
			}
			if list[i].Finished {
				return nil
			}
			return &list[i]
		}
		return nil
	}
	return &Unfinished{Test: last(false), Lesson: last(true)}, nil
}

// leftHalfway finds the unfinished session that is the very one asked for. A
// random draw is never that: only a lesson, a numbered test and a ticket are.
func (u *PracticeUsecase) leftHalfway(ctx context.Context, userID int64, req CreatePracticeSessionRequest) (string, error) {
	list, err := u.recent(ctx, userID, req.PackID)
	if err != nil {
		return "", err
	}
	same := func(a, b *int) bool { return a != nil && b != nil && *a == *b }
	for _, s := range list {
		if s.Finished {
			continue
		}
		switch {
		case req.Mode == domain.PracticeModeLesson:
			if s.Mode == domain.PracticeModeLesson {
				return s.ID, nil
			}
		case req.TicketNumber != nil:
			if same(s.TicketNumber, req.TicketNumber) {
				return s.ID, nil
			}
		case req.Category != nil && s.Category != nil && *s.Category == *req.Category && same(s.TestIndex, req.TestIndex):
			return s.ID, nil
		}
	}
	return "", nil
}

// ResumeSession gives a session left halfway with the answers already given,
// in the language the learner reads now.
func (u *PracticeUsecase) ResumeSession(ctx context.Context, userID int64, publicID, locale string) (*PracticeSessionResponse, error) {
	session, err := u.practiceRepo.GetSessionByPublicID(ctx, publicID)
	if err != nil {
		return nil, err
	}
	if session == nil || session.UserID != userID || session.Status != domain.ExamStatusInProgress || session.Mode == domain.PracticeModeDiagnostic {
		return nil, ErrSessionNotFound
	}
	if locale == "" {
		locale = session.Locale
	}
	if locale != session.Locale {
		// The verdicts on the answers to come are in the session's language.
		if err := u.practiceRepo.SetSessionLocale(ctx, session.ID, locale); err != nil {
			return nil, err
		}
	}
	answers, err := u.practiceRepo.SessionAnswers(ctx, session.ID)
	if err != nil {
		return nil, err
	}
	res := u.sessionResponse(ctx, userID, session, locale)
	res.Answers = answers
	switch session.Mode {
	case domain.PracticeModeLesson:
		if u.planner != nil {
			status, err := u.planner.LessonStatus(ctx, userID)
			if err != nil {
				return nil, err
			}
			res.Lesson = &status
		}
	case domain.PracticeModeTwins:
		res.Twins = twinsOf(session.Questions, locale)
	}
	return res, nil
}

// finishEarlier completes what was left halfway before the given session, when
// this is the first answer in it: the learner has gone on to something else,
// and the answers given there are credited like those of any closed session. A
// lesson ends only an earlier lesson, a test only earlier tests.
func (u *PracticeUsecase) finishEarlier(ctx context.Context, userID int64, session *domain.PracticeSession) {
	if session.Status != domain.ExamStatusInProgress || session.Mode == domain.PracticeModeDiagnostic {
		return
	}
	if answered, _, err := u.practiceRepo.GetSessionTally(ctx, session.ID); err != nil || answered != 1 {
		return
	}
	list, err := u.practiceRepo.RecentSessions(ctx, userID, session.PackID, time.Now().AddDate(0, 0, -earlierDays))
	if err != nil {
		return
	}
	lesson := session.Mode == domain.PracticeModeLesson
	for _, s := range list {
		if !s.Finished && s.ID != session.PublicID && (s.Mode == domain.PracticeModeLesson) == lesson {
			_, _ = u.CompleteSession(ctx, userID, s.ID)
		}
	}
}

func (u *PracticeUsecase) SubmitAnswer(ctx context.Context, userID int64, sessionPublicID string, sub domain.PracticeAnswerSubmission) (*domain.PracticeAnswerResult, error) {
	session, err := u.practiceRepo.GetSessionByPublicID(ctx, sessionPublicID)
	// Another learner's session is reported as missing, not as forbidden,
	// so session ids cannot be probed.
	if err != nil || session == nil || session.UserID != userID {
		return nil, errors.New("session not found")
	}

	var targetQ *domain.Question
	for _, q := range session.Questions {
		if q.PublicID == sub.QuestionID {
			targetQ = q
			break
		}
	}
	if targetQ == nil {
		// Fallback to fetch question
		targetQ, _ = u.contentRepo.GetQuestionByID(ctx, sub.QuestionID)
		if targetQ == nil {
			return nil, errors.New("question not found in session")
		}
	}

	isCorrect := targetQ.CorrectChoiceID == sub.SelectedChoiceID
	now := time.Now().UTC()
	if sub.AnsweredAt.IsZero() {
		sub.AnsweredAt = now
	}

	_ = u.practiceRepo.SaveAnswer(ctx, session.ID, targetQ.ID, sub.SelectedChoiceID, isCorrect, sub.ElapsedMs, sub.AnsweredAt)
	_ = u.mistakeRepo.UpsertMistake(ctx, userID, targetQ.ID, isCorrect)
	// A test may be left halfway and finished another day; today counts now.
	_ = u.dashRepo.TouchStreak(ctx, userID)
	u.finishEarlier(ctx, userID, session)

	// Entitlement check for full explanation
	ent, _ := u.entRepo.GetByUserID(ctx, userID)
	explanationAccess := "full"
	if ent != nil && ent.Tier == domain.TierFree && !isCorrect {
		// For free users, full explanations can still be provided or limited based on access rules
		explanationAccess = "full"
	}

	tr := targetQ.Translation(session.Locale)
	xp := xpPerIncorrectAnswer
	if isCorrect {
		xp = xpPerCorrectAnswer
	}

	var nextRev *time.Time
	if !isCorrect {
		nr := now.Add(24 * time.Hour)
		nextRev = &nr
	}

	return &domain.PracticeAnswerResult{
		QuestionID:        targetQ.PublicID,
		IsCorrect:         isCorrect,
		CorrectChoiceID:   targetQ.CorrectChoiceID,
		Explanation:       tr.Explanation,
		Reference:         targetQ.Source.Reference,
		ExplanationAccess: explanationAccess,
		XpAwarded:         xp,
		ReviewScheduledAt: nextRev,
	}, nil
}

type CompletePracticeSessionResult struct {
	SessionID     string `json:"sessionId"`
	Status        string `json:"status"`
	XP            int    `json:"xpAwarded"`
	StreakDays    int    `json:"streakDays"`
	AnsweredCount int    `json:"answeredCount"`
	CorrectCount  int    `json:"correctCount"`
}

// XP per answer. A wrong answer still pays, because the thing being rewarded
// is showing up; it pays less, because the thing being measured is knowing.
const (
	xpPerCorrectAnswer   = 12
	xpPerIncorrectAnswer = 2
)

func (u *PracticeUsecase) CompleteSession(ctx context.Context, userID int64, sessionPublicID string) (*CompletePracticeSessionResult, error) {
	session, err := u.practiceRepo.GetSessionByPublicID(ctx, sessionPublicID)
	// Another learner's session is reported as missing, not as forbidden,
	// so session ids cannot be probed.
	if err != nil || session == nil || session.UserID != userID {
		return nil, errors.New("session not found")
	}

	if session.Status == domain.ExamStatusCompleted {
		// Completing twice must not pay twice — the mobile client retries a
		// failed completion, and the idempotency key only covers a repeat of
		// the same request, not a second attempt with a fresh key.
		return &CompletePracticeSessionResult{
			SessionID:     sessionPublicID,
			Status:        "completed",
			AnsweredCount: session.AnsweredCount,
			CorrectCount:  session.CorrectCount,
		}, nil
	}

	// What the learner actually answered, not what they were handed: a
	// session abandoned after three of ten questions scores three.
	answered, correct, err := u.practiceRepo.GetSessionTally(ctx, session.ID)
	if err != nil {
		return nil, err
	}

	stats, _ := u.dashRepo.GetUserStats(ctx, userID)
	if stats == nil {
		stats = &domain.UserStats{UserID: userID, Level: 1}
	}

	xpGain := correct*xpPerCorrectAnswer + (answered-correct)*xpPerIncorrectAnswer
	stats.XP += xpGain
	stats.Level = stats.XP/200 + 1
	stats.TotalAnswered += answered
	stats.TotalCorrect += correct
	if answered > 0 {
		stats.StreakDays = nextStreak(stats.StreakDays, stats.LastActivityDate, time.Now().UTC())
	}

	_ = u.dashRepo.UpdateUserStats(ctx, stats)
	_ = u.practiceRepo.CompleteSession(ctx, session.ID, answered, correct, time.Now().UTC())

	return &CompletePracticeSessionResult{
		SessionID:     sessionPublicID,
		Status:        "completed",
		XP:            xpGain,
		StreakDays:    stats.StreakDays,
		AnsweredCount: answered,
		CorrectCount:  correct,
	}, nil
}

// nextStreak advances the daily streak.
//
// Same day: unchanged, so two sessions in one evening are still one day.
// Yesterday: one more. Anything older, or no record at all: the streak starts
// again at one.
func nextStreak(current int, lastActivity *string, now time.Time) int {
	if lastActivity == nil || *lastActivity == "" {
		return 1
	}
	last, err := time.Parse("2006-01-02", *lastActivity)
	if err != nil {
		return 1
	}
	// Both days are calendar dates in the learner's zone; lastActivity is
	// written by Postgres as CURRENT_DATE, which the pool also runs in it.
	local := now.In(domain.LearnerZone)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
	switch days := int(today.Sub(last.UTC()).Hours() / 24); {
	case days <= 0:
		if current < 1 {
			return 1
		}
		return current
	case days == 1:
		return current + 1
	default:
		return 1
	}
}
