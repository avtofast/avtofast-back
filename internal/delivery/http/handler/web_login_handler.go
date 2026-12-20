package handler

import (
	"crypto/rand"
	"encoding/base64"
	"time"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/pkg/jwt"
	"github.com/avtofast/avtofast-back/pkg/response"
	"github.com/gofiber/fiber/v2"
)

// WebLoginHandler signs browser users in through Telegram: the browser gets
// a one-time t.me link, the learner confirms it in the bot, and the browser's
// polling receives a session for that Telegram account. No passwords, no SMS.
type WebLoginHandler struct {
	links       domain.WebLoginRepository
	users       domain.UserRepository
	jwtSecret   string
	botUsername string
}

func NewWebLoginHandler(links domain.WebLoginRepository, users domain.UserRepository, jwtSecret, botUsername string) *WebLoginHandler {
	return &WebLoginHandler{links: links, users: users, jwtSecret: jwtSecret, botUsername: botUsername}
}

// Create: POST /v1/web-login → { code, url, expiresAt }.
func (h *WebLoginHandler) Create(c *fiber.Ctx) error {
	secret := make([]byte, 24)
	if _, err := rand.Read(secret); err != nil {
		return response.Internal(c, "Failed to create a login link")
	}
	// 32 characters of [A-Za-z0-9_-]: what a Telegram /start payload allows.
	code := base64.RawURLEncoding.EncodeToString(secret)
	ua := c.Get("User-Agent")
	if len(ua) > 300 {
		ua = ua[:300]
	}
	expires := time.Now().Add(domain.WebLoginTTL).UTC()
	if err := h.links.CreateLink(c.Context(), domain.WebLoginHash(code), ua, expires); err != nil {
		return response.Internal(c, "Failed to create a login link")
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"code":      code,
		"url":       "https://t.me/" + h.botUsername + "?start=" + domain.WebLoginPrefix + code,
		"expiresAt": expires,
	})
}

// Poll: POST /v1/web-login/poll { code } →
// 202 pending · 200 { token, user } once approved · 410 expired / rejected.
func (h *WebLoginHandler) Poll(c *fiber.Ctx) error {
	var body struct {
		Code string `json:"code"`
	}
	if err := c.BodyParser(&body); err != nil || body.Code == "" {
		return response.BadRequest(c, "MISSING_CODE", "code is required", nil)
	}
	hash := domain.WebLoginHash(body.Code)
	link, err := h.links.LinkByHash(c.Context(), hash)
	if err != nil {
		return response.Internal(c, "Failed to read the login link")
	}
	if link == nil {
		return response.NotFound(c, "Unknown login link")
	}
	switch {
	case link.Status == domain.WebLoginRejected:
		return c.Status(fiber.StatusGone).JSON(fiber.Map{"status": "rejected"})
	case link.Status == domain.WebLoginConsumed || time.Now().After(link.ExpiresAt):
		return c.Status(fiber.StatusGone).JSON(fiber.Map{"status": "expired"})
	case link.Status == domain.WebLoginPending:
		return c.Status(fiber.StatusAccepted).JSON(fiber.Map{"status": "pending"})
	}

	userID, ok, err := h.links.Consume(c.Context(), hash)
	if err != nil {
		return response.Internal(c, "Failed to complete sign-in")
	}
	if !ok {
		return c.Status(fiber.StatusGone).JSON(fiber.Map{"status": "expired"})
	}
	user, err := h.users.GetByID(c.Context(), userID)
	if err != nil || user == nil {
		return response.Internal(c, "Failed to complete sign-in")
	}
	token, err := jwt.GenerateTestToken(user.PublicID, user.Role, h.jwtSecret, 30*24*time.Hour, user.Email)
	if err != nil {
		return response.Internal(c, "Failed to generate authentication token")
	}
	return c.JSON(fiber.Map{
		"status": "approved",
		"token":  token,
		"user": AuthUserDTO{
			ID:          user.PublicID,
			DisplayName: user.DisplayName,
			AvatarURL:   user.AvatarURL,
			Role:        user.Role,
		},
	})
}
