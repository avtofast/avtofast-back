package handler

import (
	"errors"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/internal/usecase"
	"github.com/avtofast/avtofast-back/pkg/logger"
	"github.com/avtofast/avtofast-back/pkg/response"
	"github.com/gofiber/fiber/v2"
)

// BattleHandler serves "Bellashuv", the live battle of two learners.
type BattleHandler struct {
	battles *usecase.BattleUsecase
	log     *logger.Logger
}

func NewBattleHandler(battles *usecase.BattleUsecase, log *logger.Logger) *BattleHandler {
	return &BattleHandler{battles: battles, log: log}
}

func (h *BattleHandler) fail(c *fiber.Ctx, err error) error {
	switch {
	case errors.Is(err, usecase.ErrBattleNotFound), errors.Is(err, usecase.ErrNoReplay), errors.Is(err, usecase.ErrNoQuestions):
		return response.NotFound(c, err.Error())
	case errors.Is(err, usecase.ErrBattleClosed):
		return response.Conflict(c, "BATTLE_CLOSED", err.Error(), nil)
	case errors.Is(err, usecase.ErrBattleAnswer):
		return response.Conflict(c, "QUESTION_NOT_OPEN", err.Error(), nil)
	}
	h.log.Error("battle request failed", err)
	return response.Internal(c, "The battle is not available now")
}

func (h *BattleHandler) send(c *fiber.Ctx, v any, err error) error {
	if err != nil {
		return h.fail(c, err)
	}
	return c.JSON(v)
}

func battleLocale(locale string) string {
	if locale == "" {
		return domain.LocaleUzLatn
	}
	return locale
}

func (h *BattleHandler) Home(c *fiber.Ctx) error {
	v, err := h.battles.Home(c.Context(), c.Locals("userId").(int64))
	return h.send(c, v, err)
}

func (h *BattleHandler) Create(c *fiber.Ctx) error {
	var req usecase.CreateBattleRequest
	if err := c.BodyParser(&req); err != nil {
		return response.BadRequest(c, "INVALID_BODY", "Invalid JSON payload", nil)
	}
	switch req.Kind {
	case domain.BattleRandom, domain.BattleFriend, domain.BattleReplay, domain.BattleSolo:
	default:
		return response.BadRequest(c, "INVALID_KIND", "kind must be random, friend, replay or solo", nil)
	}
	if req.PackID == "" {
		return response.BadRequest(c, "MISSING_PACK_ID", "packId is required", nil)
	}
	req.Locale = battleLocale(req.Locale)
	v, err := h.battles.Create(c.Context(), c.Locals("userId").(int64), req)
	return h.send(c, v, err)
}

func (h *BattleHandler) Get(c *fiber.Ctx) error {
	v, err := h.battles.Get(c.Context(), c.Locals("userId").(int64), c.Params("battleId"), battleLocale(c.Query("locale")), c.QueryBool("questions"))
	return h.send(c, v, err)
}

func (h *BattleHandler) Join(c *fiber.Ctx) error {
	v, err := h.battles.Join(c.Context(), c.Locals("userId").(int64), c.Params("battleId"), battleLocale(c.Query("locale")))
	return h.send(c, v, err)
}

func (h *BattleHandler) Rematch(c *fiber.Ctx) error {
	v, err := h.battles.Rematch(c.Context(), c.Locals("userId").(int64), c.Params("battleId"), battleLocale(c.Query("locale")))
	return h.send(c, v, err)
}

func (h *BattleHandler) Call(c *fiber.Ctx) error {
	sent, err := h.battles.CallRival(c.Context(), c.Locals("userId").(int64), c.Params("battleId"))
	return h.send(c, fiber.Map{"sent": sent}, err)
}

func (h *BattleHandler) Answer(c *fiber.Ctx) error {
	var req usecase.BattleAnswerRequest
	if err := c.BodyParser(&req); err != nil {
		return response.BadRequest(c, "INVALID_BODY", "Invalid JSON payload", nil)
	}
	req.Locale = battleLocale(req.Locale)
	v, err := h.battles.Answer(c.Context(), c.Locals("userId").(int64), c.Params("battleId"), req)
	return h.send(c, v, err)
}

func (h *BattleHandler) Leave(c *fiber.Ctx) error {
	v, err := h.battles.Leave(c.Context(), c.Locals("userId").(int64), c.Params("battleId"), battleLocale(c.Query("locale")), c.QueryBool("giveUp"))
	return h.send(c, v, err)
}

func (h *BattleHandler) Review(c *fiber.Ctx) error {
	items, err := h.battles.Review(c.Context(), c.Locals("userId").(int64), c.Params("battleId"), battleLocale(c.Query("locale")))
	return h.send(c, fiber.Map{"items": items}, err)
}

func (h *BattleHandler) Offer(c *fiber.Ctx) error {
	offer, err := h.battles.Offer(c.Context(), c.Locals("userId").(int64), c.Query("packId"))
	return h.send(c, fiber.Map{"offer": offer}, err)
}

func (h *BattleHandler) Ranking(c *fiber.Ctx) error {
	v, err := h.battles.Ranking(c.Context(), c.Locals("userId").(int64), c.Query("period") == "month")
	return h.send(c, v, err)
}

func (h *BattleHandler) History(c *fiber.Ctx) error {
	items, err := h.battles.History(c.Context(), c.Locals("userId").(int64))
	return h.send(c, fiber.Map{"items": items}, err)
}
