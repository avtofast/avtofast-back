package telegram

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSendMessageAndErrors(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/botTOKEN/sendMessage") {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		if got["chat_id"].(float64) == 403 {
			_, _ = w.Write([]byte(`{"ok":false,"error_code":403,"description":"Forbidden: bot was blocked by the user"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":1}}`))
	}))
	defer srv.Close()

	c := NewClient("TOKEN")
	c.base = srv.URL

	if err := c.SendMessage(context.Background(), 42, "salom", InlineKeyboard{}); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if got["parse_mode"] != "HTML" || got["text"] != "salom" || got["reply_markup"] == nil {
		t.Fatalf("payload = %v", got)
	}

	err := c.SendMessage(context.Background(), 403, "salom", nil)
	if !IsForbidden(err) {
		t.Fatalf("a blocked chat should be Forbidden, got %v", err)
	}
	if strings.Contains(err.Error(), "TOKEN") {
		t.Fatal("the error leaks the bot token")
	}
}
