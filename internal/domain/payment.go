package domain

import (
	"context"
	"errors"
	"time"
)

// What a payment for Premium can be.
const (
	PaymentPending   = "pending"
	PaymentPaid      = "paid"
	PaymentCancelled = "cancelled"
	PaymentRefunded  = "refunded"
)

var ErrPaymentNotFound = errors.New("payment not found")

// Payment is one attempt to buy a plan. The price and the days are the
// plan's at the moment of buying.
type Payment struct {
	ID           int64
	PublicID     string
	UserID       int64
	PlanID       int64
	PlanCode     string
	DurationDays int
	AmountUZS    int64
	Provider     string
	Status       string
	// OrderID and GatewayPaymentID are the gateway's numbers; 0 until known.
	// An order can see several payments: one that fell through, then another.
	OrderID          int64
	GatewayPaymentID int64
	CreatedAt        time.Time
}

// PaymentEvent is what the gateway says happened to an order.
type PaymentEvent struct {
	OrderID          int64
	GatewayPaymentID int64
	Status           string // PaymentPaid or PaymentCancelled
	AmountUZS        int64
}

var (
	ErrPaymentOrderMismatch = errors.New("the event is about another order")
	ErrPaymentAmountTooLow  = errors.New("less was paid than the plan costs")
)

// Next is the status after an event. The gateway repeats events and may
// deliver them out of order, so the same event twice changes nothing.
func (p Payment) Next(ev PaymentEvent) (string, error) {
	if p.OrderID == 0 || p.OrderID != ev.OrderID {
		return p.Status, ErrPaymentOrderMismatch
	}
	same := p.GatewayPaymentID == ev.GatewayPaymentID
	switch ev.Status {
	case PaymentPaid:
		switch p.Status {
		case PaymentPaid, PaymentRefunded:
			return p.Status, nil
		case PaymentCancelled:
			// A late "paid" for the very payment that was cancelled; another
			// payment for the same order is a new try and counts.
			if same {
				return p.Status, nil
			}
		}
		// More is fine: the gateway may add its commission on top.
		if ev.AmountUZS < p.AmountUZS {
			return p.Status, ErrPaymentAmountTooLow
		}
		return PaymentPaid, nil
	case PaymentCancelled:
		switch {
		case p.Status == PaymentPending:
			return PaymentCancelled, nil
		case p.Status == PaymentPaid && same:
			return PaymentRefunded, nil
		}
	}
	return p.Status, nil
}

type PaymentRepository interface {
	CreatePayment(ctx context.Context, p *Payment) error
	SetPaymentOrder(ctx context.Context, publicID string, orderID int64) error
	GetPayment(ctx context.Context, publicID string) (*Payment, error)
	// ApplyPaymentEvent moves the payment on and, in the same transaction,
	// gives or takes back the Premium days.
	ApplyPaymentEvent(ctx context.Context, publicID string, ev PaymentEvent) (*Payment, error)
	// PendingPayments are the ones still waiting, created after since.
	PendingPayments(ctx context.Context, since time.Time, limit int) ([]Payment, error)
}

// PaymentGateway takes the money.
type PaymentGateway interface {
	Checkout(ctx context.Context, p Payment, returnURL string) (orderID int64, checkoutURL string, err error)
	// OrderStatus asks what happened to an order; Status is PaymentPending
	// while nothing has.
	OrderStatus(ctx context.Context, orderID int64) (PaymentEvent, error)
}
