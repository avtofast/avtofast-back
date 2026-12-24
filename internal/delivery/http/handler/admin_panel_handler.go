package handler

import (
	"errors"
	"io"
	"strconv"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/internal/repository/postgres"
	"github.com/avtofast/avtofast-back/internal/usecase"
	"github.com/avtofast/avtofast-back/pkg/response"
	"github.com/gofiber/fiber/v2"
)

// AdminPanelHandler serves docs/ADMIN_API.md.
type AdminPanelHandler struct {
	uc *usecase.AdminPanelUsecase
	// Buying Premium in the bot; nil: not offered.
	cards  domain.CardPaymentRepository
	payURL string
}

// SetCardPayments lets the learner app send buyers to the bot.
func (h *AdminPanelHandler) SetCardPayments(cards domain.CardPaymentRepository, botUsername string) {
	h.cards, h.payURL = cards, "https://t.me/"+botUsername+"?start=premium"
}

func NewAdminPanelHandler(uc *usecase.AdminPanelUsecase) *AdminPanelHandler {
	return &AdminPanelHandler{uc: uc}
}

// fail maps use case errors onto the API's error envelope.
func (h *AdminPanelHandler) fail(c *fiber.Ctx, err error) error {
	var ve *usecase.ValidationError
	switch {
	case errors.As(err, &ve):
		return response.Unprocessable(c, "VALIDATION_FAILED", "Maydonlarni tekshiring", ve.Fields)
	case errors.Is(err, postgres.ErrNotFound):
		return response.NotFound(c, "Topilmadi")
	case errors.Is(err, postgres.ErrDuplicateCode):
		return response.Conflict(c, "DUPLICATE_CODE", "Bu kod band", map[string]string{"code": "Bu kod band"})
	case errors.Is(err, usecase.ErrInvalidCode):
		return response.SendError(c, fiber.StatusUnauthorized, "INVALID_CODE", "Kod noto'g'ri yoki muddati o'tgan", nil)
	}
	return response.Internal(c, "Server xatosi")
}

func pageParams(c *fiber.Ctx) (int, int) {
	return c.QueryInt("page", 1), c.QueryInt("limit", 0)
}

// --- Auth ---

func (h *AdminPanelHandler) RequestCode(c *fiber.Ctx) error {
	var body struct {
		Login string `json:"login"`
	}
	if err := c.BodyParser(&body); err != nil || body.Login == "" {
		return response.BadRequest(c, "MISSING_LOGIN", "login is required", nil)
	}
	_ = h.uc.RequestLoginCode(c.Context(), body.Login)
	return c.JSON(fiber.Map{"sent": true})
}

func (h *AdminPanelHandler) VerifyCode(c *fiber.Ctx) error {
	var body struct {
		Login string `json:"login"`
		Code  string `json:"code"`
	}
	if err := c.BodyParser(&body); err != nil {
		return response.BadRequest(c, "INVALID_BODY", "Invalid JSON payload", nil)
	}
	s, err := h.uc.VerifyLoginCode(c.Context(), body.Login, body.Code)
	if err != nil {
		return h.fail(c, err)
	}
	return c.JSON(s)
}

func (h *AdminPanelHandler) Me(c *fiber.Ctx) error {
	u, _ := c.Locals("user").(*domain.User)
	if u == nil {
		return response.Unauthorized(c, "Not signed in")
	}
	return c.JSON(usecase.AdminInfo{ID: u.PublicID, DisplayName: u.DisplayName, Role: u.Role})
}

// --- Dashboard, students, results ---

func (h *AdminPanelHandler) Stats(c *fiber.Ctx) error {
	s, err := h.uc.Stats(c.Context())
	if err != nil {
		return h.fail(c, err)
	}
	return c.JSON(s)
}

func (h *AdminPanelHandler) Users(c *fiber.Ctx) error {
	page, limit := pageParams(c)
	p, err := h.uc.Users(c.Context(), c.Query("q"), page, limit)
	if err != nil {
		return h.fail(c, err)
	}
	return c.JSON(p)
}

func (h *AdminPanelHandler) User(c *fiber.Ctx) error {
	d, err := h.uc.User(c.Context(), c.Params("id"))
	if err != nil {
		return h.fail(c, err)
	}
	return c.JSON(d)
}

func (h *AdminPanelHandler) GrantSubscription(c *fiber.Ctx) error {
	var body struct {
		PlanID *int64 `json:"planId"`
		Days   int    `json:"days"`
		Note   string `json:"note"`
	}
	if err := c.BodyParser(&body); err != nil {
		return response.BadRequest(c, "INVALID_BODY", "Invalid JSON payload", nil)
	}
	s, err := h.uc.GrantSubscription(c.Context(), c.Params("id"), body.PlanID, body.Days, body.Note)
	if err != nil {
		return h.fail(c, err)
	}
	return c.JSON(s)
}

func (h *AdminPanelHandler) Results(c *fiber.Ctx) error {
	page, limit := pageParams(c)
	p, err := h.uc.Results(c.Context(), c.Query("type"), page, limit)
	if err != nil {
		return h.fail(c, err)
	}
	return c.JSON(p)
}

// --- Questions ---

func (h *AdminPanelHandler) Topics(c *fiber.Ctx) error {
	g, err := h.uc.Topics(c.Context())
	if err != nil {
		return h.fail(c, err)
	}
	return c.JSON(fiber.Map{"groups": g})
}

func (h *AdminPanelHandler) Questions(c *fiber.Ctx) error {
	page, limit := pageParams(c)
	p, err := h.uc.Questions(c.Context(), c.Query("q"), c.Query("category"), c.Query("sort"), page, limit)
	if err != nil {
		return h.fail(c, err)
	}
	return c.JSON(p)
}

func (h *AdminPanelHandler) Question(c *fiber.Ctx) error {
	q, err := h.uc.Question(c.Context(), c.Params("id"))
	if err != nil {
		return h.fail(c, err)
	}
	return c.JSON(q)
}

func (h *AdminPanelHandler) CreateQuestion(c *fiber.Ctx) error {
	var in usecase.QuestionInput
	if err := c.BodyParser(&in); err != nil {
		return response.BadRequest(c, "INVALID_BODY", "Invalid JSON payload", nil)
	}
	q, err := h.uc.CreateQuestion(c.Context(), in)
	if err != nil {
		return h.fail(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(q)
}

func (h *AdminPanelHandler) UpdateQuestion(c *fiber.Ctx) error {
	var in usecase.QuestionInput
	if err := c.BodyParser(&in); err != nil {
		return response.BadRequest(c, "INVALID_BODY", "Invalid JSON payload", nil)
	}
	q, err := h.uc.UpdateQuestion(c.Context(), c.Params("id"), in)
	if err != nil {
		return h.fail(c, err)
	}
	return c.JSON(q)
}

func (h *AdminPanelHandler) ArchiveQuestion(c *fiber.Ctx) error {
	status, err := h.uc.SetQuestionArchived(c.Context(), c.Params("id"), true)
	if err != nil {
		return h.fail(c, err)
	}
	return c.JSON(fiber.Map{"status": status})
}

func (h *AdminPanelHandler) RestoreQuestion(c *fiber.Ctx) error {
	status, err := h.uc.SetQuestionArchived(c.Context(), c.Params("id"), false)
	if err != nil {
		return h.fail(c, err)
	}
	return c.JSON(fiber.Map{"status": status})
}

func (h *AdminPanelHandler) UploadMedia(c *fiber.Ctx) error {
	fh, err := c.FormFile("file")
	if err != nil {
		return response.BadRequest(c, "MISSING_FILE", "file is required", nil)
	}
	f, err := fh.Open()
	if err != nil {
		return response.BadRequest(c, "BAD_FILE", "file cannot be read", nil)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 5<<20+1))
	if err != nil {
		return response.BadRequest(c, "BAD_FILE", "file cannot be read", nil)
	}
	url, err := h.uc.SaveMedia(data)
	if err != nil {
		return h.fail(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"url": url})
}

// --- Plans ---

func (h *AdminPanelHandler) Plans(c *fiber.Ctx) error {
	p, err := h.uc.Plans(c.Context(), false)
	if err != nil {
		return h.fail(c, err)
	}
	return c.JSON(fiber.Map{"items": p})
}

// PublicPlans: GET /v1/plans, for the learner app's paywall.
func (h *AdminPanelHandler) PublicPlans(c *fiber.Ctx) error {
	p, err := h.uc.Plans(c.Context(), true)
	if err != nil {
		return h.fail(c, err)
	}
	out := fiber.Map{"items": p}
	// Where to pay, once an admin has set the card.
	if h.cards != nil {
		if card, err := h.cards.Card(c.Context()); err == nil && card != nil {
			out["payUrl"] = h.payURL
		}
	}
	c.Set("Cache-Control", "public, max-age=60")
	return c.JSON(out)
}

func (h *AdminPanelHandler) CreatePlan(c *fiber.Ctx) error {
	var p domain.Plan
	if err := c.BodyParser(&p); err != nil {
		return response.BadRequest(c, "INVALID_BODY", "Invalid JSON payload", nil)
	}
	out, err := h.uc.CreatePlan(c.Context(), p)
	if err != nil {
		return h.fail(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(out)
}

func (h *AdminPanelHandler) UpdatePlan(c *fiber.Ctx) error {
	planID, err := strconv.ParseInt(c.Params("id"), 10, 64)
	if err != nil {
		return response.NotFound(c, "Topilmadi")
	}
	var patch domain.PlanPatch
	if err := c.BodyParser(&patch); err != nil {
		return response.BadRequest(c, "INVALID_BODY", "Invalid JSON payload", nil)
	}
	out, err := h.uc.UpdatePlan(c.Context(), planID, patch)
	if err != nil {
		return h.fail(c, err)
	}
	return c.JSON(out)
}

func (h *AdminPanelHandler) DeactivatePlan(c *fiber.Ctx) error {
	planID, err := strconv.ParseInt(c.Params("id"), 10, 64)
	if err != nil {
		return response.NotFound(c, "Topilmadi")
	}
	off := false
	out, err := h.uc.UpdatePlan(c.Context(), planID, domain.PlanPatch{Active: &off})
	if err != nil {
		return h.fail(c, err)
	}
	return c.JSON(out)
}
