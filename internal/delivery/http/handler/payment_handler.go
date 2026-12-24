package handler

import (
	"errors"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/internal/usecase"
	"github.com/avtofast/avtofast-back/pkg/logger"
	"github.com/avtofast/avtofast-back/pkg/response"
	"github.com/avtofast/avtofast-back/pkg/wlcm"
	"github.com/gofiber/fiber/v2"
)

// PaymentHandler sells Premium through WLCM (Payme, Click, Uzum).
type PaymentHandler struct {
	uc            *usecase.PaymentUsecase
	webhookSecret string
	log           *logger.Logger
}

func NewPaymentHandler(uc *usecase.PaymentUsecase, webhookSecret string, log *logger.Logger) *PaymentHandler {
	return &PaymentHandler{uc: uc, webhookSecret: webhookSecret, log: log}
}

// Start: POST /v1/billing/payments { planId, provider, telegram } →
// 201 { id, status, checkoutUrl }.
func (h *PaymentHandler) Start(c *fiber.Ctx) error {
	var req usecase.StartPaymentRequest
	if err := c.BodyParser(&req); err != nil {
		return response.BadRequest(c, "INVALID_BODY", "Invalid JSON payload", nil)
	}
	res, err := h.uc.Start(c.Context(), c.Locals("userId").(int64), req)
	switch {
	case errors.Is(err, usecase.ErrSignInToPay):
		return response.Forbidden(c, "SIGN_IN_REQUIRED", err.Error())
	case errors.Is(err, usecase.ErrUnknownPlan):
		return response.BadRequest(c, "UNKNOWN_PLAN", err.Error(), nil)
	case errors.Is(err, usecase.ErrUnknownProvider):
		return response.BadRequest(c, "UNKNOWN_PROVIDER", err.Error(), nil)
	case errors.Is(err, usecase.ErrGateway):
		return response.SendError(c, fiber.StatusBadGateway, "PAYMENT_SERVICE_UNAVAILABLE", err.Error(), nil)
	case err != nil:
		h.log.Error("payment: start failed", err)
		return response.Internal(c, "Failed to start the payment")
	}
	return c.Status(fiber.StatusCreated).JSON(res)
}

// Get: GET /v1/billing/payments/:id → { id, status }.
func (h *PaymentHandler) Get(c *fiber.Ctx) error {
	res, err := h.uc.Get(c.Context(), c.Locals("userId").(int64), c.Params("id"))
	if errors.Is(err, domain.ErrPaymentNotFound) {
		return response.NotFound(c, err.Error())
	}
	if err != nil {
		return response.Internal(c, "Failed to load the payment")
	}
	return c.JSON(res)
}

// Webhook: POST /v1/webhooks/wlcm. WLCM repeats a call that got a 5xx and
// drops one that got a 4xx, so only our own failures answer 5xx.
func (h *PaymentHandler) Webhook(c *fiber.Ctx) error {
	ev, err := wlcm.ParseEvent(h.webhookSecret, c.Body(), c.Get("X-Webhook-Signature"))
	if errors.Is(err, wlcm.ErrSignature) {
		h.log.Error("payment webhook: refused", err)
		return response.Unauthorized(c, "Wrong signature")
	}
	if err != nil {
		h.log.Error("payment webhook: unreadable", err)
		return response.BadRequest(c, "INVALID_BODY", "Invalid webhook payload", nil)
	}
	status := wlcm.Status(ev.State.Int())
	if status == domain.PaymentPending {
		return c.JSON(fiber.Map{"success": true})
	}
	_, err = h.uc.Apply(c.Context(), ev.ExternalID, domain.PaymentEvent{
		OrderID:          ev.OrderID.Int(),
		GatewayPaymentID: ev.PaymentID.Int(),
		Status:           status,
		AmountUZS:        int64(ev.Amount),
	})
	if err != nil {
		h.log.Error("payment webhook: not applied", err, map[string]any{
			"payment": ev.ExternalID, "order": string(ev.OrderID), "gatewayPayment": string(ev.PaymentID),
			"state": string(ev.State), "amount": int64(ev.Amount),
		})
	}
	switch {
	case errors.Is(err, domain.ErrPaymentNotFound):
		return response.NotFound(c, err.Error())
	case errors.Is(err, domain.ErrPaymentOrderMismatch), errors.Is(err, domain.ErrPaymentAmountTooLow):
		return response.Unprocessable(c, "NOT_APPLIED", err.Error(), nil)
	case err != nil:
		return response.Internal(c, "Failed to record the payment")
	}
	return c.JSON(fiber.Map{"success": true})
}
