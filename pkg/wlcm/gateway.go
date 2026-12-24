package wlcm

import (
	"context"

	"github.com/avtofast/avtofast-back/internal/domain"
)

const tiyinPerSum = 100

// Gateway is the client as the billing code sees it.
type Gateway struct{ *Client }

func (g Gateway) Checkout(ctx context.Context, p domain.Payment, returnURL string) (int64, string, error) {
	c, err := g.CreateCheckout(ctx, CheckoutRequest{
		ExternalID:      p.PublicID,
		Amount:          p.AmountUZS * tiyinPerSum,
		PaymentProvider: p.Provider,
		ReturnURL:       returnURL,
	})
	if err != nil {
		return 0, "", err
	}
	return c.OrderID, c.CheckoutURL, nil
}

func (g Gateway) OrderStatus(ctx context.Context, orderID int64) (domain.PaymentEvent, error) {
	s, err := g.Client.OrderStatus(ctx, orderID)
	if err != nil {
		return domain.PaymentEvent{}, err
	}
	return domain.PaymentEvent{
		OrderID:          s.OrderID,
		GatewayPaymentID: s.PaymentID,
		Status:           Status(int64(s.State)),
		AmountUZS:        int64(s.Amount),
	}, nil
}

// Status is our word for a WLCM state.
func Status(state int64) string {
	switch state {
	case StateSuccess:
		return domain.PaymentPaid
	case StateCancelled, StateCancelledBeforePayment:
		return domain.PaymentCancelled
	}
	return domain.PaymentPending
}
