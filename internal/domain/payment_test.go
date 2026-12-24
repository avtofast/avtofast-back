package domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestPaymentNext(t *testing.T) {
	at := func(status string, gatewayPayment int64) Payment {
		return Payment{OrderID: 1, AmountUZS: 49000, Status: status, GatewayPaymentID: gatewayPayment}
	}
	paid := func(id int64) PaymentEvent {
		return PaymentEvent{OrderID: 1, GatewayPaymentID: id, Status: PaymentPaid, AmountUZS: 49000}
	}
	cancelled := func(id int64) PaymentEvent {
		return PaymentEvent{OrderID: 1, GatewayPaymentID: id, Status: PaymentCancelled, AmountUZS: 49000}
	}
	for _, c := range []struct {
		name string
		p    Payment
		ev   PaymentEvent
		want string
	}{
		{"paid", at(PaymentPending, 0), paid(5), PaymentPaid},
		{"paid, repeated", at(PaymentPaid, 5), paid(5), PaymentPaid},
		{"given up", at(PaymentPending, 0), cancelled(5), PaymentCancelled},
		{"second try after giving up", at(PaymentCancelled, 5), paid(6), PaymentPaid},
		{"cancel overtook its own paid", at(PaymentCancelled, 5), paid(5), PaymentCancelled},
		{"the failed try's cancel arrives late", at(PaymentPaid, 6), cancelled(5), PaymentPaid},
		{"money returned", at(PaymentPaid, 5), cancelled(5), PaymentRefunded},
		{"old paid after the refund", at(PaymentRefunded, 5), paid(5), PaymentRefunded},
	} {
		got, err := c.p.Next(c.ev)
		assert.NoError(t, err, c.name)
		assert.Equal(t, c.want, got, c.name)
	}

	less := paid(5)
	less.AmountUZS = 48999
	got, err := at(PaymentPending, 0).Next(less)
	assert.ErrorIs(t, err, ErrPaymentAmountTooLow)
	assert.Equal(t, PaymentPending, got)

	other := paid(5)
	other.OrderID = 2
	_, err = at(PaymentPending, 0).Next(other)
	assert.ErrorIs(t, err, ErrPaymentOrderMismatch)
	_, err = Payment{Status: PaymentPending}.Next(PaymentEvent{Status: PaymentPaid})
	assert.ErrorIs(t, err, ErrPaymentOrderMismatch, "an order we never got a number for")
}
