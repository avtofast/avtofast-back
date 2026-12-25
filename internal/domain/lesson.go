package domain

// LessonPartSize is how many questions of the day's lesson are done at one
// sitting. A longer lesson is several parts, each finished on its own.
const LessonPartSize = 20

// LessonStatus is how far the learner is with today's lesson. Only answers
// given in lessons count; tickets and topic tests are the daily goal's.
type LessonStatus struct {
	Answered int `json:"answered"`
	Target   int `json:"target"`
	PartSize int `json:"partSize"`
}

func NewLessonStatus(answered, dailyGoal int) LessonStatus {
	return LessonStatus{Answered: answered, Target: min(dailyGoal, MaxDailyGoal), PartSize: LessonPartSize}
}

// NextPart is how many questions to give now: what is left of the part under
// way, or a whole extra one when the day's lesson is done.
func (l LessonStatus) NextPart() int {
	if l.Answered >= l.Target {
		return l.PartSize
	}
	return min(l.PartSize-l.Answered%l.PartSize, l.Target-l.Answered)
}
