package handler

import (
	"errors"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/internal/usecase"
	"github.com/avtofast/avtofast-back/pkg/response"
	"github.com/gofiber/fiber/v2"
)

type LearningHandler struct {
	learning *usecase.LearningUsecase
}

func NewLearningHandler(learning *usecase.LearningUsecase) *LearningHandler {
	return &LearningHandler{learning: learning}
}

// GetProfile: GET /v1/me/learning?packId=… — mastery per group and topic,
// the topics the next lesson focuses on, the pass chance and the latest
// placement test.
func (h *LearningHandler) GetProfile(c *fiber.Ctx) error {
	userID := c.Locals("userId").(int64)
	packID := c.Query("packId")
	if packID == "" {
		return response.BadRequest(c, "MISSING_PACK_ID", "packId is required", nil)
	}
	profile, err := h.learning.Profile(c.Context(), userID, packID)
	if err != nil {
		return response.Internal(c, "Failed to load the learning profile")
	}
	return c.JSON(profile)
}

// GetCoverage: GET /v1/me/coverage?packId=… — how many of the bank's questions
// the learner knows, got right once, got wrong and has not met, whole and by
// topic.
func (h *LearningHandler) GetCoverage(c *fiber.Ctx) error {
	userID := c.Locals("userId").(int64)
	packID := c.Query("packId")
	if packID == "" {
		return response.BadRequest(c, "MISSING_PACK_ID", "packId is required", nil)
	}
	coverage, err := h.learning.Coverage(c.Context(), userID, packID)
	if errors.Is(err, usecase.ErrLearningUnavailable) {
		return response.SendError(c, fiber.StatusServiceUnavailable, "LEARNING_UNAVAILABLE", err.Error(), nil)
	}
	if err != nil {
		return response.Internal(c, "Failed to load the coverage")
	}
	return c.JSON(coverage)
}

// GetNumbers: GET /v1/numbers?packId=…&locale=… — the numbers of the Rules
// that exam questions ask for, in groups, each with the cases it belongs to.
func (h *LearningHandler) GetNumbers(c *fiber.Ctx) error {
	packID := c.Query("packId")
	if packID == "" {
		return response.BadRequest(c, "MISSING_PACK_ID", "packId is required", nil)
	}
	groups, err := h.learning.Numbers(c.Context(), packID, c.Query("locale", domain.LocaleUzLatn))
	if err != nil {
		return response.Internal(c, "Failed to load the numbers")
	}
	return c.JSON(fiber.Map{"items": groups})
}

// GetSaved: GET /v1/me/saved-questions?packId=…&locale=… — the questions the
// learner saved, latest first, with where they stand on each.
func (h *LearningHandler) GetSaved(c *fiber.Ctx) error {
	userID := c.Locals("userId").(int64)
	packID := c.Query("packId")
	if packID == "" {
		return response.BadRequest(c, "MISSING_PACK_ID", "packId is required", nil)
	}
	items, err := h.learning.SavedList(c.Context(), userID, packID, c.Query("locale", domain.LocaleUzLatn))
	if errors.Is(err, usecase.ErrLearningUnavailable) {
		return response.SendError(c, fiber.StatusServiceUnavailable, "LEARNING_UNAVAILABLE", err.Error(), nil)
	}
	if err != nil {
		return response.Internal(c, "Failed to load the saved questions")
	}
	return c.JSON(fiber.Map{"items": items})
}

// PutSaved: PUT /v1/me/saved-questions/:questionId
func (h *LearningHandler) PutSaved(c *fiber.Ctx) error { return h.setSaved(c, true) }

// DeleteSaved: DELETE /v1/me/saved-questions/:questionId
func (h *LearningHandler) DeleteSaved(c *fiber.Ctx) error { return h.setSaved(c, false) }

func (h *LearningHandler) setSaved(c *fiber.Ctx, saved bool) error {
	userID := c.Locals("userId").(int64)
	err := h.learning.SaveQuestion(c.Context(), userID, c.Params("questionId"), saved)
	switch {
	case errors.Is(err, usecase.ErrQuestionNotFound):
		return response.NotFound(c, err.Error())
	case errors.Is(err, usecase.ErrLearningUnavailable):
		return response.SendError(c, fiber.StatusServiceUnavailable, "LEARNING_UNAVAILABLE", err.Error(), nil)
	case err != nil:
		return response.Internal(c, "Failed to change the saved questions")
	}
	return c.SendStatus(fiber.StatusNoContent)
}

// CompleteDiagnostic: POST /v1/diagnostics/:sessionId/complete — scores a
// placement test taken as a practice session in mode "diagnostic".
func (h *LearningHandler) CompleteDiagnostic(c *fiber.Ctx) error {
	userID := c.Locals("userId").(int64)
	summary, err := h.learning.CompleteDiagnostic(c.Context(), userID, c.Params("sessionId"))
	switch {
	case errors.Is(err, usecase.ErrLearningUnavailable):
		return response.SendError(c, fiber.StatusServiceUnavailable, "LEARNING_UNAVAILABLE", err.Error(), nil)
	case errors.Is(err, usecase.ErrNotDiagnostic):
		return response.BadRequest(c, "NOT_DIAGNOSTIC", err.Error(), nil)
	case err != nil:
		return response.NotFound(c, err.Error())
	}
	return c.JSON(summary)
}
