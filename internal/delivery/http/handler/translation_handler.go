package handler

import (
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/internal/repository/postgres"
	"github.com/avtofast/avtofast-back/pkg/response"
	"github.com/gofiber/fiber/v2"
)

// TranslationHandler serves the admin panel's translation review
// (docs/ADMIN_API.md → Translations).
type TranslationHandler struct {
	repo   *postgres.TranslationRepository
	packID string
}

func NewTranslationHandler(repo *postgres.TranslationRepository, packID string) *TranslationHandler {
	return &TranslationHandler{repo: repo, packID: packID}
}

// Locales the admin panel can review; Uzbek (Latin) is the official source.
var reviewLocales = map[string]bool{domain.LocaleUzCyrl: true, domain.LocaleRu: true, domain.LocaleKaa: true}

func (h *TranslationHandler) locale(c *fiber.Ctx) (string, bool) {
	l := c.Query("locale", domain.LocaleRu)
	return l, reviewLocales[l]
}

// List: GET /v1/admin/translations?locale=ru&status=&q=&page=&limit=
func (h *TranslationHandler) List(c *fiber.Ctx) error {
	locale, ok := h.locale(c)
	if !ok {
		return response.BadRequest(c, "UNSUPPORTED_LOCALE", "locale must be uz-Cyrl-UZ, ru or kaa", nil)
	}
	status := c.Query("status")
	switch status {
	case "", domain.TranslationMissing, domain.TranslationOfficial, domain.TranslationMachine, domain.TranslationApproved:
	default:
		return response.BadRequest(c, "BAD_STATUS", "status must be missing, official, machine or approved", nil)
	}
	page, limit := c.QueryInt("page", 1), c.QueryInt("limit", 20)
	if page < 1 {
		page = 1
	}
	if limit < 1 || limit > 50 {
		limit = 20
	}
	items, total, err := h.repo.ListForReview(c.Context(), h.packID, locale, status, c.Query("q"), limit, (page-1)*limit)
	if err != nil {
		return response.Internal(c, "Failed to list translations")
	}
	progress, err := h.repo.Progress(c.Context(), h.packID, locale)
	if err != nil {
		return response.Internal(c, "Failed to count translations")
	}
	return c.JSON(fiber.Map{"items": items, "total": total, "page": page, "limit": limit, "progress": progress})
}

// Get: GET /v1/admin/translations/:id?locale=ru
func (h *TranslationHandler) Get(c *fiber.Ctx) error {
	locale, ok := h.locale(c)
	if !ok {
		return response.BadRequest(c, "UNSUPPORTED_LOCALE", "locale must be uz-Cyrl-UZ, ru or kaa", nil)
	}
	it, err := h.repo.ReviewItem(c.Context(), c.Params("id"), locale)
	if errors.Is(err, postgres.ErrNotFound) {
		return response.NotFound(c, "Topilmadi")
	}
	if err != nil {
		return response.Internal(c, "Failed to read the translation")
	}
	return c.JSON(it)
}

// Put: PUT /v1/admin/translations/:id — save an edited or checked translation.
func (h *TranslationHandler) Put(c *fiber.Ctx) error {
	var body struct {
		Locale      string   `json:"locale"`
		Prompt      string   `json:"prompt"`
		Choices     []string `json:"choices"`
		Explanation string   `json:"explanation"`
		Status      string   `json:"status"`
	}
	if err := c.BodyParser(&body); err != nil {
		return response.BadRequest(c, "INVALID_BODY", "Invalid JSON payload", nil)
	}
	if !reviewLocales[body.Locale] {
		return response.BadRequest(c, "UNSUPPORTED_LOCALE", "locale must be uz-Cyrl-UZ, ru or kaa", nil)
	}
	qid, choiceIDs, err := h.repo.QuestionIDByPublicID(c.Context(), c.Params("id"))
	if errors.Is(err, postgres.ErrNotFound) {
		return response.NotFound(c, "Topilmadi")
	}
	if err != nil {
		return response.Internal(c, "Failed to read the question")
	}

	fields := map[string]string{}
	if n := utf8.RuneCountInString(strings.TrimSpace(body.Prompt)); n < 3 || n > 2000 {
		fields["prompt"] = "Savol matni 3–2000 belgi"
	}
	if len(body.Choices) != len(choiceIDs) {
		fields["choices"] = "Variantlar soni asl savoldagidek bo'lishi kerak"
	} else {
		for _, ch := range body.Choices {
			if n := utf8.RuneCountInString(strings.TrimSpace(ch)); n == 0 || n > 500 {
				fields["choices"] = "Har bir variant 1–500 belgi"
				break
			}
		}
	}
	if utf8.RuneCountInString(body.Explanation) > 4000 {
		fields["explanation"] = "Izoh 4000 belgidan oshmasin"
	}
	if body.Status != domain.TranslationApproved && body.Status != domain.TranslationMachine {
		fields["status"] = "approved yoki machine"
	}
	if len(fields) > 0 {
		return response.Unprocessable(c, "VALIDATION_FAILED", "Maydonlarni tekshiring", fields)
	}

	var reviewer *int64
	if u, ok := c.Locals("user").(*domain.User); ok && u != nil {
		reviewer = &u.ID
	}
	text := domain.TranslationText{Prompt: body.Prompt, Choices: body.Choices, Explanation: body.Explanation}
	if err := h.repo.SaveTranslation(c.Context(), qid, body.Locale, text, choiceIDs, body.Status, reviewer); err != nil {
		return response.Internal(c, "Failed to save the translation")
	}
	it, err := h.repo.ReviewItem(c.Context(), c.Params("id"), body.Locale)
	if err != nil {
		return response.Internal(c, "Failed to read the translation")
	}
	return c.JSON(it)
}
