// Package telegram is a minimal Telegram Bot API client: the handful of
// methods the Avtofast bot uses, over plain HTTPS and JSON.
package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const apiBase = "https://api.telegram.org"

type Client struct {
	token string
	base  string
	http  *http.Client
}

func NewClient(token string) *Client {
	base := apiBase
	// A local stand-in, so a development bot never touches the real one.
	if v := os.Getenv("TELEGRAM_API_BASE"); v != "" {
		base = strings.TrimRight(v, "/")
	}
	// Long polling holds a request open for up to the poll timeout; the
	// client timeout must outlast it.
	return &Client{token: token, base: base, http: &http.Client{Timeout: 70 * time.Second}}
}

// APIError is an error Telegram returned. Code 403 means the user blocked
// the bot (or never started it); 429 means slow down.
type APIError struct {
	Code        int
	Description string
	RetryAfter  int
}

func (e *APIError) Error() string {
	return fmt.Sprintf("telegram: %d %s", e.Code, e.Description)
}

// IsForbidden: the chat cannot be written to any more.
func IsForbidden(err error) bool {
	apiErr, ok := err.(*APIError)
	return ok && apiErr.Code == http.StatusForbidden
}

func (c *Client) call(ctx context.Context, method string, payload, out any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf("%s/bot%s/%s", c.base, c.token, method), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		// The URL carries the token; never let it reach a log through the error.
		return fmt.Errorf("telegram: %s request failed", method)
	}
	defer resp.Body.Close()

	var envelope struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		ErrorCode   int             `json:"error_code"`
		Description string          `json:"description"`
		Parameters  *struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&envelope); err != nil {
		return fmt.Errorf("telegram: %s: unreadable response (HTTP %d)", method, resp.StatusCode)
	}
	if !envelope.OK {
		apiErr := &APIError{Code: envelope.ErrorCode, Description: envelope.Description}
		if envelope.Parameters != nil {
			apiErr.RetryAfter = envelope.Parameters.RetryAfter
		}
		return apiErr
	}
	if out != nil {
		return json.Unmarshal(envelope.Result, out)
	}
	return nil
}

// --- Types (only the fields the bot reads) ---

type User struct {
	ID           int64  `json:"id"`
	IsBot        bool   `json:"is_bot"`
	FirstName    string `json:"first_name"`
	LastName     string `json:"last_name,omitempty"`
	Username     string `json:"username,omitempty"`
	LanguageCode string `json:"language_code,omitempty"`
}

type Chat struct {
	ID   int64  `json:"id"`
	Type string `json:"type"`
}

type Contact struct {
	PhoneNumber string `json:"phone_number"`
	FirstName   string `json:"first_name"`
	UserID      int64  `json:"user_id,omitempty"`
}

// PhotoSize is one size of a photo; Telegram lists them smallest first.
type PhotoSize struct {
	FileID       string `json:"file_id"`
	FileUniqueID string `json:"file_unique_id"`
	FileSize     int64  `json:"file_size,omitempty"`
}

type Document struct {
	FileID       string `json:"file_id"`
	FileUniqueID string `json:"file_unique_id"`
	MimeType     string `json:"mime_type,omitempty"`
	FileSize     int64  `json:"file_size,omitempty"`
}

type Message struct {
	MessageID int64       `json:"message_id"`
	From      *User       `json:"from,omitempty"`
	Chat      Chat        `json:"chat"`
	Text      string      `json:"text,omitempty"`
	Contact   *Contact    `json:"contact,omitempty"`
	Photo     []PhotoSize `json:"photo,omitempty"`
	Document  *Document   `json:"document,omitempty"`

	ReplyToMessage *Message `json:"reply_to_message,omitempty"`
}

type CallbackQuery struct {
	ID      string   `json:"id"`
	From    User     `json:"from"`
	Message *Message `json:"message,omitempty"`
	Data    string   `json:"data,omitempty"`
}

type Update struct {
	UpdateID      int64          `json:"update_id"`
	Message       *Message       `json:"message,omitempty"`
	CallbackQuery *CallbackQuery `json:"callback_query,omitempty"`
}

type WebAppInfo struct {
	URL string `json:"url"`
}

// CopyText is what a button puts on the clipboard.
type CopyText struct {
	Text string `json:"text"`
}

type InlineButton struct {
	Text         string      `json:"text"`
	CallbackData string      `json:"callback_data,omitempty"`
	URL          string      `json:"url,omitempty"`
	WebApp       *WebAppInfo `json:"web_app,omitempty"`
	CopyText     *CopyText   `json:"copy_text,omitempty"`
}

type InlineKeyboard struct {
	InlineKeyboard [][]InlineButton `json:"inline_keyboard"`
}

type KeyboardButton struct {
	Text           string `json:"text"`
	RequestContact bool   `json:"request_contact,omitempty"`
}

type ReplyKeyboard struct {
	Keyboard        [][]KeyboardButton `json:"keyboard"`
	ResizeKeyboard  bool               `json:"resize_keyboard"`
	OneTimeKeyboard bool               `json:"one_time_keyboard"`
}

type RemoveKeyboard struct {
	RemoveKeyboard bool `json:"remove_keyboard"`
}

type BotCommand struct {
	Command     string `json:"command"`
	Description string `json:"description"`
}

// --- Methods ---

func (c *Client) GetMe(ctx context.Context) (*User, error) {
	var u User
	if err := c.call(ctx, "getMe", map[string]any{}, &u); err != nil {
		return nil, err
	}
	return &u, nil
}

// GetUpdates long-polls for updates after offset.
func (c *Client) GetUpdates(ctx context.Context, offset int64, timeoutSec int) ([]Update, error) {
	var updates []Update
	err := c.call(ctx, "getUpdates", map[string]any{
		"offset":          offset,
		"timeout":         timeoutSec,
		"allowed_updates": []string{"message", "callback_query"},
	}, &updates)
	return updates, err
}

// SendMessage sends HTML-formatted text; markup may be nil.
func (c *Client) SendMessage(ctx context.Context, chatID int64, text string, markup any) error {
	_, err := c.Send(ctx, chatID, text, markup, 0)
	return err
}

// Send is SendMessage for a message to come back to: it returns the message's
// id. replyTo is the message it answers, 0 for none.
func (c *Client) Send(ctx context.Context, chatID int64, text string, markup any, replyTo int64) (int64, error) {
	payload := map[string]any{
		"chat_id":                  chatID,
		"text":                     text,
		"parse_mode":               "HTML",
		"disable_web_page_preview": true,
	}
	if markup != nil {
		payload["reply_markup"] = markup
	}
	return c.sent(ctx, "sendMessage", payload, replyTo)
}

// Copy repeats a message of any kind as it is, and returns the copy's id.
func (c *Client) Copy(ctx context.Context, toChat, fromChat, messageID, replyTo int64) (int64, error) {
	return c.sent(ctx, "copyMessage", map[string]any{"chat_id": toChat, "from_chat_id": fromChat, "message_id": messageID}, replyTo)
}

func (c *Client) sent(ctx context.Context, method string, payload map[string]any, replyTo int64) (int64, error) {
	if replyTo != 0 {
		// The message may be gone by now; the answer still goes out.
		payload["reply_parameters"] = map[string]any{"message_id": replyTo, "allow_sending_without_reply": true}
	}
	var m struct {
		MessageID int64 `json:"message_id"`
	}
	err := c.call(ctx, method, payload, &m)
	return m.MessageID, err
}

// CopyMessage repeats a message in another chat, with its photo or file.
func (c *Client) CopyMessage(ctx context.Context, toChat, fromChat, messageID int64, caption string, markup any) error {
	payload := map[string]any{
		"chat_id": toChat, "from_chat_id": fromChat, "message_id": messageID, "caption": caption, "parse_mode": "HTML",
	}
	if markup != nil {
		payload["reply_markup"] = markup
	}
	return c.call(ctx, "copyMessage", payload, nil)
}

// Download fetches a file a user sent to the bot, up to max bytes.
func (c *Client) Download(ctx context.Context, fileID string, max int64) ([]byte, error) {
	var f struct {
		FilePath string `json:"file_path"`
	}
	if err := c.call(ctx, "getFile", map[string]any{"file_id": fileID}, &f); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/file/bot%s/%s", c.base, c.token, f.FilePath), nil)
	if err != nil {
		return nil, fmt.Errorf("telegram: bad file path")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("telegram: file download failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("telegram: file download: HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, fmt.Errorf("telegram: file download failed")
	}
	if int64(len(data)) > max {
		return nil, fmt.Errorf("telegram: file is over %d bytes", max)
	}
	return data, nil
}

func (c *Client) AnswerCallbackQuery(ctx context.Context, id, text string) error {
	return c.call(ctx, "answerCallbackQuery", map[string]any{"callback_query_id": id, "text": text}, nil)
}

// SetMyCommands sets the command list; languageCode "" is the default list,
// "ru" the one shown to users whose Telegram is in Russian.
func (c *Client) SetMyCommands(ctx context.Context, commands []BotCommand, languageCode string) error {
	payload := map[string]any{"commands": commands}
	if languageCode != "" {
		payload["language_code"] = languageCode
	}
	return c.call(ctx, "setMyCommands", payload, nil)
}

// SetMenuButton sets the default menu button of every private chat to open
// the Mini App.
func (c *Client) SetMenuButton(ctx context.Context, text, url string) error {
	return c.call(ctx, "setChatMenuButton", map[string]any{
		"menu_button": map[string]any{"type": "web_app", "text": text, "web_app": WebAppInfo{URL: url}},
	}, nil)
}

// DeleteWebhook makes sure long polling receives updates.
func (c *Client) DeleteWebhook(ctx context.Context) error {
	return c.call(ctx, "deleteWebhook", map[string]any{"drop_pending_updates": false}, nil)
}
