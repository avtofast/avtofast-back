package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/pkg/logger"
	"github.com/avtofast/avtofast-back/pkg/telegram"
)

// The fakes answer only what these paths ask; anything else panics.
type fakeUsers struct{ domain.UserRepository }

func (fakeUsers) GetOrCreateByProvider(_ context.Context, _, id, _, _, name string) (*domain.User, error) {
	var n int64
	_, err := fmt.Sscanf(id, "tg_%d", &n)
	return &domain.User{ID: n * 10, DisplayName: name, Phone: "+998"}, err
}

type fakeBotRepo struct {
	domain.BotRepository
	blocked []int64
}

func (*fakeBotRepo) UpsertBotUser(context.Context, *domain.BotUser) error   { return nil }
func (*fakeBotRepo) PreferredLocale(context.Context, int64) (string, error) { return "", nil }
func (r *fakeBotRepo) MarkBlocked(_ context.Context, id int64) error {
	r.blocked = append(r.blocked, id)
	return nil
}

type fakeCards struct {
	domain.CardPaymentRepository
	admins   []int64
	latest   *domain.CardPayment
	receipts int
}

func (c *fakeCards) AdminChats(context.Context) ([]int64, error)                { return c.admins, nil }
func (c *fakeCards) Latest(context.Context, int64) (*domain.CardPayment, error) { return c.latest, nil }
func (c *fakeCards) Card(context.Context) (*domain.PaymentCard, error)          { return nil, nil }
func (c *fakeCards) AttachReceipt(context.Context, int64, domain.Receipt) (*domain.CardPayment, error) {
	c.receipts++
	return c.latest, nil
}

type fakeSupport struct {
	open     map[int64]time.Time
	copies   map[[2]int64]*domain.SupportQuestion
	byID     map[int64]*domain.SupportQuestion
	answered map[int64]int64
}

func (s *fakeSupport) Open(_ context.Context, u int64, t time.Time) error { s.open[u] = t; return nil }
func (s *fakeSupport) Close(_ context.Context, u int64) error             { delete(s.open, u); return nil }
func (s *fakeSupport) IsOpen(_ context.Context, u int64) (bool, error) {
	return s.open[u].After(time.Now()), nil
}
func (s *fakeSupport) Ask(_ context.Context, q *domain.SupportQuestion) (bool, error) {
	more := len(s.byID) > 0
	q.ID = int64(len(s.byID) + 1)
	s.byID[q.ID] = q
	return more, nil
}
func (s *fakeSupport) AddCopy(_ context.Context, id, chat, msg int64) error {
	s.copies[[2]int64{chat, msg}] = s.byID[id]
	return nil
}
func (s *fakeSupport) ByCopy(_ context.Context, chat, msg int64) (*domain.SupportQuestion, error) {
	return s.copies[[2]int64{chat, msg}], nil
}
func (s *fakeSupport) Answered(_ context.Context, id, admin int64) error {
	s.answered[id] = admin
	return nil
}

type sentMessage struct {
	method, text        string
	chat, id, replyTo   int64
	fromChat, messageID int64
}

type world struct {
	*testing.T
	bot     *Bot
	repo    *fakeBotRepo
	cards   *fakeCards
	support *fakeSupport
	sent    []sentMessage
	gone    map[int64]bool // chats that blocked the bot
}

const learner, admin = int64(7), int64(900)

func newWorld(t *testing.T) *world {
	w := &world{T: t, repo: &fakeBotRepo{}, cards: &fakeCards{admins: []int64{admin}}, gone: map[int64]bool{},
		support: &fakeSupport{open: map[int64]time.Time{}, copies: map[[2]int64]*domain.SupportQuestion{},
			byID: map[int64]*domain.SupportQuestion{}, answered: map[int64]int64{}}}
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		var p struct {
			ChatID     int64  `json:"chat_id"`
			Text       string `json:"text"`
			FromChatID int64  `json:"from_chat_id"`
			MessageID  int64  `json:"message_id"`
			Reply      struct {
				MessageID int64 `json:"message_id"`
			} `json:"reply_parameters"`
		}
		_ = json.NewDecoder(r.Body).Decode(&p)
		if w.gone[p.ChatID] {
			_, _ = rw.Write([]byte(`{"ok":false,"error_code":403,"description":"Forbidden"}`))
			return
		}
		m := sentMessage{method: r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:], text: p.Text, chat: p.ChatID,
			id: int64(5000 + len(w.sent)), replyTo: p.Reply.MessageID, fromChat: p.FromChatID, messageID: p.MessageID}
		w.sent = append(w.sent, m)
		_, _ = fmt.Fprintf(rw, `{"ok":true,"result":{"message_id":%d}}`, m.id)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("TELEGRAM_API_BASE", srv.URL)
	w.bot = New(telegram.NewClient("T"), fakeUsers{}, w.repo, nil, nil, "https://app.example", logger.New(io.Discard, logger.LevelError))
	w.bot.SellByCard(w.cards, nil, "")
	w.bot.AnswerQuestions(w.support, w.cards)
	return w
}

// say sends one message to the bot and returns what the bot sent for it.
func (w *world) say(from int64, m telegram.Message) []sentMessage {
	w.Helper()
	before := len(w.sent)
	m.From = &telegram.User{ID: from, FirstName: "Ali <b>", Username: "ali"}
	m.Chat = telegram.Chat{ID: from, Type: "private"}
	if err := w.bot.onMessage(context.Background(), &m); err != nil {
		w.Fatal(err)
	}
	return w.sent[before:]
}

func (w *world) ask() sentMessage {
	w.Helper()
	w.say(learner, telegram.Message{MessageID: 1, Text: "/start help"})
	got := w.say(learner, telegram.Message{MessageID: 2, Text: "Premium <ochilmadi>"})
	if len(got) != 2 || got[0].chat != admin || got[1].chat != learner {
		w.Fatalf("a question: %+v", got)
	}
	return got[0]
}

func TestQuestionReachesTheAdminAndTheAnswerTheLearner(t *testing.T) {
	w := newWorld(t)
	q := w.ask()
	if !strings.Contains(q.text, "Premium &lt;ochilmadi&gt;") || !strings.Contains(q.text, "Ali &lt;b&gt;</a> (@ali)") {
		t.Fatalf("the admin sees %q", q.text)
	}
	got := w.say(admin, telegram.Message{MessageID: 50, Text: "Hozir <tekshiramiz>", ReplyToMessage: &telegram.Message{MessageID: q.id}})
	if len(got) != 2 || got[0].chat != learner || got[0].replyTo != 2 || !strings.Contains(got[0].text, "Hozir &lt;tekshiramiz&gt;") || got[1].chat != admin {
		t.Fatalf("an answer: %+v", got)
	}
	if w.support.answered[1] != admin*10 {
		t.Fatal("the question is not marked answered")
	}
	if left := time.Until(w.support.open[learner*10]); left < 23*time.Hour {
		t.Fatalf("after an answer the learner can write back for %v", left)
	}
}

func TestOnlyAnAdminAnswers(t *testing.T) {
	w := newWorld(t)
	q := w.ask()
	w.cards.admins = nil // no longer an admin, the old message is still there
	for _, m := range w.say(admin, telegram.Message{MessageID: 50, Text: "salom", ReplyToMessage: &telegram.Message{MessageID: q.id}}) {
		if m.chat == learner {
			t.Fatalf("a former admin wrote to the learner: %+v", m)
		}
	}
}

func TestPictureGoesAsItIsAndIsAcknowledgedOnce(t *testing.T) {
	w := newWorld(t)
	w.ask()
	got := w.say(learner, telegram.Message{MessageID: 3, Photo: []telegram.PhotoSize{{FileID: "f"}}})
	if len(got) != 2 || got[1].method != "copyMessage" || got[1].messageID != 3 || got[1].fromChat != learner || got[1].replyTo != got[0].id {
		t.Fatalf("a picture right after a question: %+v", got)
	}
	// The admin may reply to either of the two.
	back := w.say(admin, telegram.Message{MessageID: 51, Photo: []telegram.PhotoSize{{FileID: "g"}}, ReplyToMessage: &telegram.Message{MessageID: got[1].id}})
	if back[0].method != "copyMessage" || back[0].chat != learner || back[0].replyTo != 3 {
		t.Fatalf("a picture as the answer: %+v", back)
	}
}

func TestLongQuestionIsNotCut(t *testing.T) {
	w := newWorld(t)
	w.say(learner, telegram.Message{MessageID: 1, Text: "/start help"})
	got := w.say(learner, telegram.Message{MessageID: 2, Text: strings.Repeat("😀", 2000)})
	if len(got) != 3 || got[1].method != "copyMessage" || textLength(got[0].text) > 1000 {
		t.Fatalf("a long question: %d messages", len(got))
	}
}

func TestReceiptStaysAReceipt(t *testing.T) {
	w := newWorld(t)
	w.say(learner, telegram.Message{MessageID: 1, Text: "/start help"})
	w.cards.latest = &domain.CardPayment{Status: domain.CardWaiting, CreatedAt: time.Now()}
	w.say(learner, telegram.Message{MessageID: 2, Photo: []telegram.PhotoSize{{FileID: "f"}}})
	if w.cards.receipts != 1 || len(w.support.byID) != 0 {
		t.Fatalf("receipts %d, questions %d", w.cards.receipts, len(w.support.byID))
	}
	// Words are still a question.
	w.say(learner, telegram.Message{MessageID: 3, Text: "Qachon ochiladi?"})
	if len(w.support.byID) != 1 {
		t.Fatal("the question did not go through")
	}
}

func TestWithoutOpeningNothingGoesToAdmins(t *testing.T) {
	w := newWorld(t)
	w.say(learner, telegram.Message{MessageID: 1, Text: "salom"})
	w.ask()
	w.say(learner, telegram.Message{MessageID: 3, Text: "/premium"})
	for _, m := range w.say(learner, telegram.Message{MessageID: 4, Text: "to'ladim"}) {
		if m.chat == admin {
			t.Fatalf("sent to the admin after moving on to Premium: %+v", m)
		}
	}
	if len(w.support.byID) != 1 {
		t.Fatalf("%d questions, want 1", len(w.support.byID))
	}
}

func TestSaysSoWhenItDidNotArrive(t *testing.T) {
	w := newWorld(t)
	w.gone[admin] = true
	w.say(learner, telegram.Message{MessageID: 1, Text: "/start help"})
	got := w.say(learner, telegram.Message{MessageID: 2, Text: "savol"})
	if len(got) != 1 || got[0].text != tr(langUz, "support_failed") {
		t.Fatalf("no admin reached: %+v", got)
	}

	w = newWorld(t)
	q := w.ask()
	w.gone[learner] = true
	got = w.say(admin, telegram.Message{MessageID: 50, Text: "javob", ReplyToMessage: &telegram.Message{MessageID: q.id}})
	if len(got) != 1 || !strings.Contains(got[0].text, "bloklagan") || len(w.repo.blocked) != 1 {
		t.Fatalf("the learner blocked the bot: %+v", got)
	}
}
