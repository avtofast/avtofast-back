package handler

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/internal/usecase"
	"github.com/avtofast/avtofast-back/pkg/logger"
	"github.com/avtofast/avtofast-back/pkg/response"
	"github.com/gofiber/fiber/v2"
)

const maxReceiptBytes = 10 << 20

// ReceiptFiles fetches a receipt from Telegram, where it is kept.
type ReceiptFiles interface {
	Download(ctx context.Context, fileID string, max int64) ([]byte, error)
}

// PaymentNotifier tells the learner what was decided.
type PaymentNotifier interface {
	CardPaymentDecided(ctx context.Context, p *domain.CardPayment) error
}

// CardPaymentHandler is the admin side of Premium bought by card transfer
// (docs/ADMIN_API.md, Payments).
type CardPaymentHandler struct {
	repo   domain.CardPaymentRepository
	files  ReceiptFiles    // nil without a bot token
	notify PaymentNotifier // nil without a bot token
	log    *logger.Logger
}

func NewCardPaymentHandler(repo domain.CardPaymentRepository, files ReceiptFiles, notify PaymentNotifier, log *logger.Logger) *CardPaymentHandler {
	return &CardPaymentHandler{repo: repo, files: files, notify: notify, log: log}
}

func (h *CardPaymentHandler) fail(c *fiber.Ctx, err error) error {
	switch {
	case errors.Is(err, domain.ErrCardPaymentNotFound):
		return response.NotFound(c, "Topilmadi")
	case errors.Is(err, domain.ErrCardPaymentDecided):
		return response.Conflict(c, "ALREADY_DECIDED", "Bu to'lov allaqachon hal qilingan", nil)
	}
	h.log.Error("card payments", err)
	return response.Internal(c, "Server xatosi")
}

func (h *CardPaymentHandler) List(c *fiber.Ctx) error {
	status := c.Query("status", domain.CardReview)
	page, limit := c.QueryInt("page", 1), c.QueryInt("limit", 50)
	if page < 1 {
		page = 1
	}
	if limit < 1 || limit > 100 {
		limit = 50
	}
	items, total, err := h.repo.List(c.Context(), status, limit, (page-1)*limit)
	if err != nil {
		return h.fail(c, err)
	}
	counts, err := h.repo.Counts(c.Context())
	if err != nil {
		return h.fail(c, err)
	}
	return c.JSON(struct {
		usecase.Page[domain.CardPayment]
		Counts map[string]int `json:"counts"`
	}{usecase.Page[domain.CardPayment]{Items: items, AdminPage: domain.AdminPage{Page: page, Limit: limit, Total: total}}, counts})
}

func (h *CardPaymentHandler) Receipt(c *fiber.Ctx) error {
	p, err := h.repo.Get(c.Context(), c.Params("id"))
	if err != nil {
		return h.fail(c, err)
	}
	if p.ReceiptFile == "" || h.files == nil {
		return response.NotFound(c, "Chek yo'q")
	}
	data, err := h.files.Download(c.Context(), p.ReceiptFile, maxReceiptBytes)
	if err != nil {
		h.log.Error("card payments: receipt", err)
		return response.SendError(c, fiber.StatusBadGateway, "RECEIPT_UNAVAILABLE", "Chekni Telegram'dan olib bo'lmadi", nil)
	}
	// The type was checked against a short list when the bot took the file.
	c.Set(fiber.HeaderContentType, p.ReceiptMime)
	c.Set(fiber.HeaderXContentTypeOptions, "nosniff")
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	return c.Send(data)
}

func (h *CardPaymentHandler) Approve(c *fiber.Ctx) error {
	p, err := h.repo.Approve(c.Context(), c.Params("id"), adminID(c))
	if err != nil {
		return h.fail(c, err)
	}
	return h.decided(c, p)
}

func (h *CardPaymentHandler) Reject(c *fiber.Ctx) error {
	var body struct {
		Reason string `json:"reason"`
	}
	if err := c.BodyParser(&body); err != nil {
		return response.BadRequest(c, "INVALID_BODY", "Invalid JSON payload", nil)
	}
	reason := strings.TrimSpace(body.Reason)
	if utf8.RuneCountInString(reason) > 300 {
		return response.Unprocessable(c, "VALIDATION_FAILED", "Maydonlarni tekshiring", map[string]string{"reason": "Sabab 300 belgidan oshmasin"})
	}
	p, err := h.repo.Reject(c.Context(), c.Params("id"), adminID(c), reason)
	if err != nil {
		return h.fail(c, err)
	}
	return h.decided(c, p)
}

// decided answers with the payment and whether the learner could be told: the
// decision stands even if they have blocked the bot.
func (h *CardPaymentHandler) decided(c *fiber.Ctx, p *domain.CardPayment) error {
	notified := false
	if h.notify != nil {
		if err := h.notify.CardPaymentDecided(c.Context(), p); err != nil {
			h.log.Error("card payments: telling the learner failed", err, map[string]any{"payment": p.ID})
		} else {
			notified = true
		}
	}
	return c.JSON(fiber.Map{"payment": p, "notified": notified})
}

func (h *CardPaymentHandler) Card(c *fiber.Ctx) error {
	card, err := h.repo.Card(c.Context())
	if err != nil {
		return h.fail(c, err)
	}
	return c.JSON(fiber.Map{"card": card})
}

var (
	cardSeparators = regexp.MustCompile(`[\s-]`)
	cardNumber     = regexp.MustCompile(`^\d{16}$`)
)

func (h *CardPaymentHandler) SetCard(c *fiber.Ctx) error {
	var card domain.PaymentCard
	if err := c.BodyParser(&card); err != nil {
		return response.BadRequest(c, "INVALID_BODY", "Invalid JSON payload", nil)
	}
	card.Number = cardSeparators.ReplaceAllString(card.Number, "")
	card.Holder = strings.TrimSpace(card.Holder)
	f := map[string]string{}
	if !cardNumber.MatchString(card.Number) {
		f["number"] = "Karta raqami 16 ta raqamdan iborat"
	}
	if n := utf8.RuneCountInString(card.Holder); n < 3 || n > 64 {
		f["holder"] = "Karta egasining ismini yozing"
	}
	if len(f) > 0 {
		return response.Unprocessable(c, "VALIDATION_FAILED", "Maydonlarni tekshiring", f)
	}
	if err := h.repo.SetCard(c.Context(), card); err != nil {
		return h.fail(c, err)
	}
	return c.JSON(fiber.Map{"card": card})
}

func adminID(c *fiber.Ctx) int64 {
	if u, _ := c.Locals("user").(*domain.User); u != nil {
		return u.ID
	}
	return 0
}
