package domain

import (
	"context"
	"errors"
	"time"
)

// States of a card payment.
const (
	CardWaiting  = "waiting" // the learner has the card, no receipt yet
	CardReview   = "review"  // the receipt is in, an admin has to look
	CardApproved = "approved"
	CardRejected = "rejected"
)

var (
	ErrCardPaymentNotFound = errors.New("card payment not found")
	// ErrCardPaymentDecided: it is already in a state the change cannot leave.
	ErrCardPaymentDecided = errors.New("card payment already decided")
	// ErrReceiptInReview: the learner's receipt is with an admin; a second
	// request or receipt has to wait for the answer.
	ErrReceiptInReview = errors.New("a receipt is already in review")
)

// PaymentCard is the card learners transfer to.
type PaymentCard struct {
	Number string `json:"number"` // 16 digits
	Holder string `json:"holder"`
}

// Receipt is the learner's proof: a photo or PDF kept by Telegram.
type Receipt struct {
	FileID   string
	UniqueID string // the same for the same file, whoever sends it
	Mime     string
}

type CardPayment struct {
	ID           string          `json:"id"`
	UserID       int64           `json:"-"`
	User         AdminResultUser `json:"user"`
	Username     string          `json:"username"` // Telegram, may be empty
	Phone        *string         `json:"phone"`
	PlanCode     string          `json:"planCode"`
	DurationDays int             `json:"durationDays"`
	AmountUZS    int64           `json:"amountUzs"`
	Status       string          `json:"status"`
	ReceiptMime  string          `json:"receiptMime"` // empty: no receipt
	ReceiptAt    *time.Time      `json:"receiptAt"`
	// ReceiptReused: the same file was sent for another payment too.
	ReceiptReused bool       `json:"receiptReused"`
	RejectReason  string     `json:"rejectReason"`
	DecidedAt     *time.Time `json:"decidedAt"`
	CreatedAt     time.Time  `json:"createdAt"`
	// PremiumUntil is when the learner's Premium ends now.
	PremiumUntil *time.Time `json:"premiumUntil"`

	ReceiptFile string `json:"-"`
	// Where and in which language to tell the learner.
	ChatID       int64  `json:"-"`
	Locale       string `json:"-"`
	TelegramLang string `json:"-"`
}

type CardPaymentRepository interface {
	// Card is nil until an admin has set one: nothing is sold before that.
	Card(ctx context.Context) (*PaymentCard, error)
	SetCard(ctx context.Context, card PaymentCard) error

	// Request opens the learner's request for a plan, or moves the one still
	// waiting for a receipt to it.
	Request(ctx context.Context, userID int64, plan Plan) (*CardPayment, error)
	// AttachReceipt puts the receipt on the learner's request and sends it to
	// review. A rejected one is reopened. ErrCardPaymentNotFound: they have
	// not picked a tariff.
	AttachReceipt(ctx context.Context, userID int64, r Receipt) (*CardPayment, error)

	// Latest is the learner's newest request, nil without one.
	Latest(ctx context.Context, userID int64) (*CardPayment, error)
	Get(ctx context.Context, publicID string) (*CardPayment, error)
	List(ctx context.Context, status string, limit, offset int) ([]CardPayment, int, error)
	Counts(ctx context.Context) (map[string]int, error)
	// Approve gives the days exactly once and records the revenue.
	Approve(ctx context.Context, publicID string, adminID int64) (*CardPayment, error)
	Reject(ctx context.Context, publicID string, adminID int64, reason string) (*CardPayment, error)

	// AdminChats are the Telegram chats of the admins.
	AdminChats(ctx context.Context) ([]int64, error)
}
