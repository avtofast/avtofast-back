package wlcm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The expected values were computed with openssl, not with this package.
func TestSignMatchesTheDocumentedFormula(t *testing.T) {
	assert.Equal(t, "8791e9a2363b549ed80ce86869011b5c66e13433e40c62f57e87515f67854c69", Sign("secret", "get", "/api/v1/integrations/me", "1793102400000", nil))
	assert.Equal(t, "b3b881f7bd2b63016f6da533bb1640f393df7b1a52dde6df4e2b9435df6e5ed3", Sign("secret", "POST", "/api/v1/integrations/checkout", "1793102400000", []byte(`{"amount":120000}`)))
}

const paidEvent = `{"external_id":"pay_1","order_id":123,"payment_id":456,"amount":"50000.00","state":2,"provider":"payme","timestamp":1793102400000,"signature":"1dae1e88530792b111b26a14e4d905680507d3fe67c8bb3b5e423a57c5e4d695"}`

func TestParseEvent(t *testing.T) {
	ev, err := ParseEvent("hook", []byte(paidEvent), "")
	require.NoError(t, err)
	assert.Equal(t, int64(123), ev.OrderID.Int())
	assert.Equal(t, int64(456), ev.PaymentID.Int())
	assert.Equal(t, Amount(50000), ev.Amount)
	assert.Equal(t, domain.PaymentPaid, Status(ev.State.Int()))

	_, err = ParseEvent("other", []byte(paidEvent), "")
	assert.ErrorIs(t, err, ErrSignature)
	_, err = ParseEvent("", []byte(paidEvent), "")
	assert.ErrorIs(t, err, ErrSignature, "no secret must never mean no check")
	_, err = ParseEvent("hook", []byte(`{}`), "")
	assert.ErrorIs(t, err, ErrSignature)
	_, err = ParseEvent("hook", []byte(`not json`), "")
	assert.Error(t, err)
}

func TestGatewaySignsWhatItSends(t *testing.T) {
	var sent CheckoutRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Header.Get("X-API-Key") != "key" ||
			r.Header.Get("X-Signature") != Sign("secret", r.Method, r.URL.RequestURI(), r.Header.Get("X-Timestamp"), body) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodPost {
			_ = json.Unmarshal(body, &sent)
			w.WriteHeader(http.StatusCreated)
			fmt.Fprint(w, `{"order_id":7,"external_id":"pay_1","state":0,"checkout_url":"https://pay.example/7","message":null}`)
			return
		}
		assert.Equal(t, "/api/v1/integrations/orders/7/status", r.URL.Path)
		fmt.Fprint(w, `{"order_id":7,"external_order_id":"pay_1","payment_id":9,"amount":49000.00,"status":"paid","state":2,"is_paid":true}`)
	}))
	defer srv.Close()

	g := Gateway{NewClient(srv.URL, "key", "secret")}
	order, page, err := g.Checkout(context.Background(), domain.Payment{PublicID: "pay_1", AmountUZS: 49000, Provider: "payme"}, "https://app/x")
	require.NoError(t, err)
	assert.Equal(t, int64(7), order)
	assert.Equal(t, "https://pay.example/7", page)
	assert.Equal(t, int64(4900000), sent.Amount, "checkout takes tiyin")

	ev, err := g.OrderStatus(context.Background(), 7)
	require.NoError(t, err)
	assert.Equal(t, domain.PaymentEvent{OrderID: 7, GatewayPaymentID: 9, Status: domain.PaymentPaid, AmountUZS: 49000}, ev)

	_, _, err = Gateway{NewClient(srv.URL, "key", "wrong")}.Checkout(context.Background(), domain.Payment{}, "")
	assert.ErrorContains(t, err, "401")
}
