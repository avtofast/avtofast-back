package domain

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"
)

// WebLoginPrefix starts the /start payload of a browser sign-in link.
const WebLoginPrefix = "login_"

// WebLoginHash is how a link's secret is stored.
func WebLoginHash(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

// Web login link states.
const (
	WebLoginPending  = "pending"
	WebLoginApproved = "approved"
	WebLoginRejected = "rejected"
	WebLoginConsumed = "consumed"
)

// WebLoginTTL is how long a browser waits for the learner to confirm in
// Telegram.
const WebLoginTTL = 10 * time.Minute

type WebLoginLink struct {
	ID        int64
	Status    string
	UserID    *int64
	UserAgent string
	ExpiresAt time.Time
}

type WebLoginRepository interface {
	CreateLink(ctx context.Context, codeHash, userAgent string, expiresAt time.Time) error
	LinkByHash(ctx context.Context, codeHash string) (*WebLoginLink, error)
	LinkByID(ctx context.Context, id int64) (*WebLoginLink, error)
	// Decide approves (with the confirming account) or rejects a pending,
	// unexpired link. Reports whether it changed anything.
	Decide(ctx context.Context, id int64, approve bool, userID int64) (bool, error)
	// Consume hands an approved link's account to the browser, once.
	Consume(ctx context.Context, codeHash string) (userID int64, ok bool, err error)
}
