// Package wlcm is a client for the WLCM payment gateway (docs.wlcm.uz): one
// integration in front of Payme, Click and Uzum.
package wlcm

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const DefaultBaseURL = "https://api.wlcm.uz"

// Payment states as WLCM numbers them.
const (
	StateSuccess                = 2
	StateCancelledBeforePayment = -1
	StateCancelled              = -2
)

type Client struct {
	base   string
	key    string
	secret string
	http   *http.Client
}

func NewClient(base, apiKey, apiSecret string) *Client {
	if base == "" {
		base = DefaultBaseURL
	}
	return &Client{base: strings.TrimRight(base, "/"), key: apiKey, secret: apiSecret, http: &http.Client{Timeout: 20 * time.Second}}
}

// APIError is an answer other than 2xx.
type APIError struct {
	Status int
	Body   string
}

func (e *APIError) Error() string { return fmt.Sprintf("wlcm: %d %s", e.Status, e.Body) }

// Sign is the X-Signature of a request: HMAC-SHA256 over the method, the path
// with its sorted query, the timestamp and the SHA-256 of the exact body.
func Sign(secret, method, canonicalPath, timestamp string, body []byte) string {
	sum := sha256.Sum256(body)
	return sign(secret, strings.Join([]string{strings.ToUpper(method), canonicalPath, timestamp, hex.EncodeToString(sum[:])}, "\n"))
}

func sign(secret, message string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(message))
	return hex.EncodeToString(mac.Sum(nil))
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values, in, out any) error {
	var body []byte
	if in != nil {
		var err error
		if body, err = json.Marshal(in); err != nil {
			return err
		}
	}
	if len(query) > 0 {
		path += "?" + query.Encode() // Encode sorts the keys
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	ts := strconv.FormatInt(time.Now().UnixMilli(), 10)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Key", c.key)
	req.Header.Set("X-Timestamp", ts)
	req.Header.Set("X-Signature", Sign(c.secret, method, path, ts, body))
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return &APIError{Status: resp.StatusCode, Body: string(raw[:min(len(raw), 500)])}
	}
	if out == nil || len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("wlcm: unreadable answer to %s: %w", path, err)
	}
	return nil
}

type CheckoutRequest struct {
	ExternalID string `json:"external_id"`
	// Amount is in tiyin, unlike everywhere else in this API.
	Amount          int64  `json:"amount"`
	PaymentProvider string `json:"payment_provider"`
	ReturnURL       string `json:"return_url"`
}

type Checkout struct {
	OrderID     int64  `json:"order_id"`
	ExternalID  string `json:"external_id"`
	CheckoutURL string `json:"checkout_url"`
	Message     string `json:"message"`
}

// CreateCheckout opens an order and returns the page the learner pays on.
func (c *Client) CreateCheckout(ctx context.Context, req CheckoutRequest) (*Checkout, error) {
	var out Checkout
	if err := c.do(ctx, http.MethodPost, "/api/v1/integrations/checkout", nil, req, &out); err != nil {
		return nil, err
	}
	if out.OrderID == 0 || !strings.HasPrefix(out.CheckoutURL, "https://") {
		return nil, fmt.Errorf("wlcm: checkout without an order or a page: %q", out.Message)
	}
	return &out, nil
}

type OrderStatus struct {
	OrderID    int64  `json:"order_id"`
	ExternalID string `json:"external_order_id"`
	PaymentID  int64  `json:"payment_id"`
	Amount     Amount `json:"amount"`
	State      int    `json:"state"`
	IsPaid     bool   `json:"is_paid"`
}

func (c *Client) OrderStatus(ctx context.Context, orderID int64) (*OrderStatus, error) {
	var out OrderStatus
	err := c.do(ctx, http.MethodGet, fmt.Sprintf("/api/v1/integrations/orders/%d/status", orderID), nil, nil, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// Me is the account the keys belong to: the first thing to check with new keys.
func (c *Client) Me(ctx context.Context) (json.RawMessage, error) {
	var out json.RawMessage
	return out, c.do(ctx, http.MethodGet, "/api/v1/integrations/me", nil, nil, &out)
}

type Webhook struct {
	ID       int64  `json:"id"`
	URL      string `json:"url"`
	IsActive bool   `json:"is_active"`
}

const webhooksPath = "/api/v1/partners/me/webhooks"

// Webhooks lists the addresses WLCM reports to. The list comes either bare or
// inside "results".
func (c *Client) Webhooks(ctx context.Context) ([]Webhook, error) {
	var raw json.RawMessage
	if err := c.do(ctx, http.MethodGet, webhooksPath, nil, nil, &raw); err != nil {
		return nil, err
	}
	var list []Webhook
	if json.Unmarshal(raw, &list) == nil {
		return list, nil
	}
	var page struct {
		Results []Webhook `json:"results"`
	}
	return page.Results, json.Unmarshal(raw, &page)
}

func (c *Client) CreateWebhook(ctx context.Context, address, secret string) (*Webhook, error) {
	var out Webhook
	return &out, c.do(ctx, http.MethodPost, webhooksPath, nil, map[string]string{"url": address, "secret_key": secret}, &out)
}

// Event is the payment webhook's body.
type Event struct {
	ExternalID string `json:"external_id"`
	OrderID    Number `json:"order_id"`
	PaymentID  Number `json:"payment_id"`
	Amount     Amount `json:"amount"`
	State      Number `json:"state"`
	Provider   string `json:"provider"`
	Timestamp  Number `json:"timestamp"`
	Signature  string `json:"signature"`
}

var ErrSignature = errors.New("wlcm: wrong webhook signature")

// ParseEvent reads a webhook and checks it was signed with our secret. The
// signature covers the order, the payment, the state and the time only: the
// amount and external_id must still be compared with our own record. header is
// X-Webhook-Signature, for a body that came without its own signature.
func ParseEvent(secret string, body []byte, header string) (*Event, error) {
	var ev Event
	if err := json.Unmarshal(body, &ev); err != nil {
		return nil, err
	}
	if secret == "" || ev.OrderID == "" || ev.PaymentID == "" || ev.State == "" || ev.Timestamp == "" {
		return nil, ErrSignature
	}
	got := ev.Signature
	if got == "" {
		got = header
	}
	want := sign(secret, fmt.Sprintf("%s:%s:%s:%s", ev.OrderID, ev.PaymentID, ev.State, ev.Timestamp))
	if !hmac.Equal([]byte(want), []byte(strings.ToLower(got))) {
		return nil, ErrSignature
	}
	return &ev, nil
}

// Number is an integer kept as it was written, because it is part of what was
// signed. WLCM's own examples send it bare; a quoted one reads the same.
type Number string

func (n *Number) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "null" {
		s = ""
	}
	if s != "" {
		if _, err := strconv.ParseInt(s, 10, 64); err != nil {
			return fmt.Errorf("not an integer: %s", b)
		}
	}
	*n = Number(s)
	return nil
}

func (n Number) Int() int64 {
	v, _ := strconv.ParseInt(string(n), 10, 64)
	return v
}

// Amount is money in so'm, sent as a number or as a string ("49000.00").
type Amount int64

func (a *Amount) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" {
		*a = 0
		return nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.Abs(v) > 1e15 {
		return fmt.Errorf("not an amount: %s", b)
	}
	*a = Amount(math.Floor(v))
	return nil
}
