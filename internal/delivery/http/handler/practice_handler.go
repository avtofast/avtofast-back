package handler

import (
	"errors"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/internal/usecase"
	"github.com/avtofast/avtofast-back/pkg/response"
	"github.com/gofiber/fiber/v2"
)

type PracticeHandler struct {
	practiceUsecase *usecase.PracticeUsecase
}

func NewPracticeHandler(practiceUsecase *usecase.PracticeUsecase) *PracticeHandler {
	return &PracticeHandler{practiceUsecase: practiceUsecase}
}

func (h *PracticeHandler) CreateSession(c *fiber.Ctx) error {
	userID := c.Locals("userId").(int64)
	var req usecase.CreatePracticeSessionRequest
	if err := c.BodyParser(&req); err != nil {
		return response.BadRequest(c, "INVALID_BODY", "Invalid JSON payload", nil)
	}

	if req.PackID == "" {
		return response.BadRequest(c, "MISSING_PACK_ID", "packId is required", nil)
	}

	res, err := h.practiceUsecase.CreateSession(c.Context(), userID, req)
	if errors.Is(err, usecase.ErrNoTrapQuestions) || errors.Is(err, usecase.ErrNoQuestionsInState) {
		return response.NotFound(c, err.Error())
	}
	if err != nil {
		return response.BadRequest(c, "SESSION_CREATION_FAILED", err.Error(), nil)
	}

	return c.Status(fiber.StatusCreated).JSON(res)
}

// Unfinished says what the learner left halfway: the last test and the lesson.
func (h *PracticeHandler) Unfinished(c *fiber.Ctx) error {
	packID := c.Query("packId")
	if packID == "" {
		return response.BadRequest(c, "MISSING_PACK_ID", "packId is required", nil)
	}
	res, err := h.practiceUsecase.Unfinished(c.Context(), c.Locals("userId").(int64), packID)
	if err != nil {
		return response.Internal(c, "Failed to load unfinished sessions")
	}
	return c.JSON(res)
}

func (h *PracticeHandler) ResumeSession(c *fiber.Ctx) error {
	var req struct {
		Locale string `json:"locale"`
	}
	if len(c.Body()) > 0 {
		if err := c.BodyParser(&req); err != nil {
			return response.BadRequest(c, "INVALID_BODY", "Invalid JSON payload", nil)
		}
	}
	res, err := h.practiceUsecase.ResumeSession(c.Context(), c.Locals("userId").(int64), c.Params("sessionId"), req.Locale)
	if errors.Is(err, usecase.ErrSessionNotFound) {
		return response.NotFound(c, err.Error())
	}
	if err != nil {
		return response.Internal(c, "Failed to resume the session")
	}
	return c.JSON(res)
}

func (h *PracticeHandler) SubmitAnswer(c *fiber.Ctx) error {
	userID := c.Locals("userId").(int64)
	sessionID := c.Params("sessionId")

	var sub domain.PracticeAnswerSubmission
	if err := c.BodyParser(&sub); err != nil {
		return response.BadRequest(c, "INVALID_BODY", "Invalid answer payload", nil)
	}

	if sub.QuestionID == "" || sub.SelectedChoiceID == "" {
		return response.BadRequest(c, "MISSING_FIELDS", "questionId and selectedChoiceId are required", nil)
	}

	res, err := h.practiceUsecase.SubmitAnswer(c.Context(), userID, sessionID, sub)
	if err != nil {
		return response.BadRequest(c, "SUBMISSION_FAILED", err.Error(), nil)
	}

	return c.JSON(res)
}

// OpenExplainer gives the addresses of a question's audio and video
// explanations, counting it against the free allowance.
func (h *PracticeHandler) OpenExplainer(c *fiber.Ctx) error {
	userID := c.Locals("userId").(int64)
	var req struct {
		Locale string `json:"locale"`
	}
	if len(c.Body()) > 0 {
		if err := c.BodyParser(&req); err != nil {
			return response.BadRequest(c, "INVALID_BODY", "Invalid JSON payload", nil)
		}
	}
	res, err := h.practiceUsecase.OpenExplainer(c.Context(), userID, c.Params("questionId"), req.Locale)
	switch {
	case errors.Is(err, usecase.ErrNoExplainer):
		return response.NotFound(c, err.Error())
	case errors.Is(err, usecase.ErrExplainerLocked):
		return response.Forbidden(c, "EXPLAINER_LOCKED", err.Error())
	case err != nil:
		return response.Internal(c, "Failed to open the explanation")
	}
	return c.JSON(res)
}

func (h *PracticeHandler) CompleteSession(c *fiber.Ctx) error {
	userID := c.Locals("userId").(int64)
	sessionID := c.Params("sessionId")

	res, err := h.practiceUsecase.CompleteSession(c.Context(), userID, sessionID)
	if err != nil {
		return response.BadRequest(c, "COMPLETION_FAILED", err.Error(), nil)
	}

	return c.JSON(res)
}
