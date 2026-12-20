package handler

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"testing"
	"time"
)

// signInitData builds initData the way Telegram does, so the tests exercise
// the real check rather than a copy of it.
func signInitData(t *testing.T, botToken string, vals url.Values) string {
	t.Helper()
	var keys []string
	for k := range vals {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var lines []string
	for _, k := range keys {
		lines = append(lines, fmt.Sprintf("%s=%s", k, vals.Get(k)))
	}
	secret := hmac.New(sha256.New, []byte("WebAppData"))
	secret.Write([]byte(botToken))
	mac := hmac.New(sha256.New, secret.Sum(nil))
	mac.Write([]byte(strings.Join(lines, "\n")))
	vals.Set("hash", hex.EncodeToString(mac.Sum(nil)))
	return vals.Encode()
}

func TestValidateTelegramInitData(t *testing.T) {
	const token = "123456:test-bot-token"
	base := func() url.Values {
		return url.Values{
			"auth_date": {fmt.Sprint(time.Now().Unix())},
			"user":      {`{"id":42,"first_name":"Ali"}`},
		}
	}

	signed, _ := url.ParseQuery(signInitData(t, token, base()))
	if !validateTelegramInitData(signed, token) {
		t.Fatal("correctly signed initData was rejected")
	}

	if validateTelegramInitData(signed, "999:other-bot") {
		t.Fatal("initData signed for another bot was accepted")
	}

	tampered, _ := url.ParseQuery(signInitData(t, token, base()))
	tampered.Set("user", `{"id":7,"first_name":"Someone else"}`)
	if validateTelegramInitData(tampered, token) {
		t.Fatal("initData with a swapped user was accepted")
	}

	unsigned := base()
	if validateTelegramInitData(unsigned, token) {
		t.Fatal("initData without a hash was accepted")
	}
}
