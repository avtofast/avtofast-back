package domain

import (
	"context"
	"time"
)

// SupportQuestion is one message a learner wrote to the team through the bot.
type SupportQuestion struct {
	ID     int64
	UserID int64
	// Where the learner wrote it: the answer goes there, as a reply to it.
	ChatID    int64
	MessageID int64
	// The learner's language: chosen in the app, else their Telegram's.
	Locale       string
	TelegramLang string
}

// SupportRepository keeps who is writing to the team, and which message in an
// admin's chat stands for which question.
type SupportRepository interface {
	// Open: until then, what the learner writes to the bot is for the team.
	Open(ctx context.Context, userID int64, until time.Time) error
	Close(ctx context.Context, userID int64) error
	IsOpen(ctx context.Context, userID int64) (bool, error)
	// Ask records a question. more says the learner's last one was moments ago.
	Ask(ctx context.Context, q *SupportQuestion) (more bool, err error)
	AddCopy(ctx context.Context, questionID, chatID, messageID int64) error
	// ByCopy is the question a message in an admin's chat stands for, or nil.
	ByCopy(ctx context.Context, chatID, messageID int64) (*SupportQuestion, error)
	Answered(ctx context.Context, questionID, adminID int64) error
}
