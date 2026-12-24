package bot

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/avtofast/avtofast-back/internal/config"
	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/internal/repository/postgres"
	"github.com/avtofast/avtofast-back/pkg/logger"
	"github.com/avtofast/avtofast-back/pkg/telegram"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The whole sale, from an ad to an open Premium, against a migrated
// development database and a stand-in for Telegram:
//
//	TEST_POSTGRES=1 go test ./internal/bot
func TestCardSale(t *testing.T) {
	if os.Getenv("TEST_POSTGRES") == "" {
		t.Skip("TEST_POSTGRES is not set")
	}
	type sent struct {
		method string
		body   string
	}
	var log []sent
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		raw, _ := json.Marshal(body)
		log = append(log, sent{path.Base(r.URL.Path), string(raw)})
		_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
	}))
	defer srv.Close()
	t.Setenv("TELEGRAM_API_BASE", srv.URL)

	require.NoError(t, os.Chdir("../.."))
	cfg, err := config.Load("")
	require.NoError(t, err)
	require.True(t, cfg.IsDevelopment())
	ctx := context.Background()
	db, err := postgres.NewPool(ctx, cfg)
	require.NoError(t, err)
	defer db.Pool.Close()

	cards, admins := postgres.NewCardPaymentRepository(db), postgres.NewAdminRepository(db)
	oldCard, err := cards.Card(ctx)
	require.NoError(t, err)
	const learner, admin = int64(990000001), int64(990000002)
	clean := func() {
		_, _ = db.Pool.Exec(ctx, `DELETE FROM users WHERE provider_id IN ('tg_990000001', 'tg_990000002')`)
		_, _ = db.Pool.Exec(ctx, `DELETE FROM payment_card`)
		if oldCard != nil {
			_ = cards.SetCard(ctx, *oldCard)
		}
	}
	clean()
	defer clean()

	tg := telegram.NewClient("test")
	b := New(tg, postgres.NewUserRepository(db), postgres.NewBotRepository(db), postgres.NewLearningRepository(db), nil, "https://app.example", logger.DefaultLogger)
	b.SellByCard(cards, admins, "https://admin.example")

	from := func(id int64) *telegram.User { return &telegram.User{ID: id, FirstName: "Sinov", LanguageCode: "uz"} }
	chat := func(id int64) telegram.Chat { return telegram.Chat{ID: id, Type: "private"} }
	say := func(m telegram.Message) string {
		log = nil
		m.From, m.Chat, m.MessageID = from(learner), chat(learner), 7
		require.NoError(t, b.onMessage(ctx, &m))
		var all []string
		for _, s := range log {
			all = append(all, s.method+" "+s.body)
		}
		return strings.Join(all, "\n")
	}

	adminUser, err := b.register(ctx, from(admin), admin, "")
	require.NoError(t, err)
	require.NoError(t, admins.SetRole(ctx, adminUser.ID, domain.RoleAdmin))

	// No card yet: an ad link is an ordinary start, and /premium says so.
	_, err = db.Pool.Exec(ctx, `DELETE FROM payment_card`)
	require.NoError(t, err)
	assert.Contains(t, say(telegram.Message{Text: "/premium"}), "tez orada")
	assert.NotContains(t, say(telegram.Message{Text: "/start premium_instagram"}), "pay:")

	require.NoError(t, cards.SetCard(ctx, domain.PaymentCard{Number: "1111222233334444", Holder: "TEST KARTA"}))
	offer := say(telegram.Message{Text: "/start premium_instagram"})
	assert.Contains(t, offer, "119 000 so'm")
	assert.Equal(t, 3, strings.Count(offer, `"pay:`))
	// A photo before a tariff was picked offers the tariffs.
	photo := func(id string) telegram.Message {
		return telegram.Message{Photo: []telegram.PhotoSize{{FileID: "small", FileUniqueID: "s"}, {FileID: id, FileUniqueID: "u" + id}}}
	}
	assert.Contains(t, say(photo("early")), "Muddatni tanlang")

	ask := say(telegram.Message{Text: "/start premium_month"})
	assert.Contains(t, ask, "1111 2222 3333 4444")
	assert.Contains(t, ask, `"copy_text":{"text":"1111222233334444"}`)
	// Another tariff moves the same request.
	assert.Contains(t, say(telegram.Message{Text: "/start premium_week"}), "49 000")
	assert.Contains(t, say(telegram.Message{Text: "to'ladim"}), "chek rasmini")
	assert.Contains(t, say(telegram.Message{Document: &telegram.Document{FileID: "x", MimeType: "application/zip"}}), "rasm yoki PDF")

	got := say(photo("r1"))
	assert.Contains(t, got, "qabul qilindi")
	assert.Contains(t, got, `copyMessage`)
	assert.Contains(t, got, "https://admin.example/payments")
	assert.Contains(t, got, "49 000")
	assert.Contains(t, say(photo("r2")), "tekshirilmoqda")
	assert.Contains(t, say(telegram.Message{Text: "/start premium_month"}), "tekshirilmoqda")

	user, err := postgres.NewUserRepository(db).GetOrCreateByProvider(ctx, "telegram", "tg_990000001", "", "", "")
	require.NoError(t, err)
	p, err := cards.Latest(ctx, user.ID)
	require.NoError(t, err)
	assert.Equal(t, "r1", p.ReceiptFile)
	list, total, err := cards.List(ctx, domain.CardReview, 100, 0)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, total, 1)
	assert.NotEmpty(t, list)

	// Rejected, and the right receipt sent after it.
	p, err = cards.Reject(ctx, p.ID, adminUser.ID, "summa kam")
	require.NoError(t, err)
	assert.Equal(t, domain.CardRejected, p.Status)
	_, err = cards.Reject(ctx, p.ID, adminUser.ID, "")
	assert.ErrorIs(t, err, domain.ErrCardPaymentDecided)
	assert.Contains(t, say(photo("r3")), "qabul qilindi")

	// Two admins at once: the days are given once.
	var wg sync.WaitGroup
	var mu sync.Mutex
	approved := 0
	for range 8 {
		wg.Go(func() {
			done, err := cards.Approve(ctx, p.ID, adminUser.ID)
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				approved++
				p = done
			} else {
				assert.True(t, errors.Is(err, domain.ErrCardPaymentDecided), err)
			}
		})
	}
	wg.Wait()
	assert.Equal(t, 1, approved)
	require.NotNil(t, p.PremiumUntil)
	assert.InDelta(t, 7*24, time.Until(*p.PremiumUntil).Hours(), 1)
	var revenue int64
	require.NoError(t, db.Pool.QueryRow(ctx, `SELECT SUM(amount_uzs) FROM purchases WHERE user_id = $1`, user.ID).Scan(&revenue))
	assert.EqualValues(t, 49000, revenue)

	log = nil
	require.NoError(t, NewNotifier(tg, "https://app.example").CardPaymentDecided(ctx, p))
	require.Len(t, log, 1)
	assert.Contains(t, log[0].body, "tasdiqlandi")

	// The next purchase is a new request; the old receipt is recognised.
	say(telegram.Message{Text: "/start premium_month"})
	assert.Contains(t, say(photo("r3")), "boshqa to'lovda ham")
	counts, err := cards.Counts(ctx)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, counts[domain.CardApproved], 1)

	var source string
	require.NoError(t, db.Pool.QueryRow(ctx, `SELECT start_source FROM bot_users WHERE user_id = $1`, user.ID).Scan(&source))
	assert.Equal(t, "premium_instagram", source)
}
