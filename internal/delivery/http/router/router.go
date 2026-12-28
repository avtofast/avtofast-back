package router

import (
	"time"

	"github.com/avtofast/avtofast-back/api"
	"github.com/avtofast/avtofast-back/internal/delivery/http/handler"
	"github.com/avtofast/avtofast-back/internal/delivery/http/middleware"
	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/internal/usecase"
	"github.com/avtofast/avtofast-back/pkg/logger"
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/gofiber/fiber/v2/middleware/recover"
)

type Handlers struct {
	Session   *handler.SessionHandler
	Bootstrap *handler.BootstrapHandler
	Profile   *handler.ProfileHandler
	Content   *handler.ContentHandler
	Practice  *handler.PracticeHandler
	Topic     *handler.TopicHandler
	Ticket    *handler.TicketHandler
	RoadSign  *handler.RoadSignHandler
	MockExam  *handler.MockExamHandler
	Review    *handler.ReviewHandler
	Dashboard *handler.DashboardHandler
	Sync      *handler.SyncHandler
	Billing   *handler.BillingHandler
	Social    *handler.SocialHandler
	Admin     *handler.AdminHandler
	Auth      *handler.AuthHandler
	Tutor     *handler.TutorHandler
	Learning  *handler.LearningHandler
	// WebLogin signs browser users in through the Telegram bot.
	WebLogin *handler.WebLoginHandler
	// Translations serves the admin panel's translation review.
	Translations *handler.TranslationHandler
	CardPayments *handler.CardPaymentHandler
	// Battle is "Bellashuv", the live battle of two learners.
	Battle *handler.BattleHandler
	// AdminPanel serves docs/ADMIN_API.md for the admin SPA.
	AdminPanel *handler.AdminPanelHandler
}

type RouterConfig struct {
	App         *fiber.App
	Handlers    *Handlers
	AuthUsecase *usecase.AuthUsecase
	IdempStore  domain.IdempotencyStore
	RateStore   domain.RateLimiterStore
	Logger      *logger.Logger
}

func SetupRoutes(cfg RouterConfig) {
	app := cfg.App
	h := cfg.Handlers

	// Global Middlewares
	app.Use(recover.New())
	app.Use(cors.New(cors.Config{
		AllowOrigins: "*",
		AllowHeaders: "Origin, Content-Type, Accept, Authorization, X-App-Version, X-Platform, X-Device-Id, Accept-Language, Idempotency-Key, X-Request-Id",
		AllowMethods: "GET, POST, PUT, PATCH, DELETE, OPTIONS",
	}))
	app.Use(middleware.TraceAndLog(cfg.Logger))
	app.Use(middleware.ValidateClientHeaders())

	// Health Check
	app.Get("/healthz", func(c *fiber.Ctx) error {
		return c.JSON(fiber.Map{"status": "ok", "timestamp": time.Now().UTC()})
	})

	// OpenAPI Spec & Interactive Documentation
	app.Get("/openapi.yaml", func(c *fiber.Ctx) error {
		c.Set("Content-Type", "text/yaml; charset=utf-8")
		return c.Send(api.OpenAPISpec)
	})

	app.Get("/docs", func(c *fiber.Ctx) error {
		c.Set("Content-Type", "text/html; charset=utf-8")
		return c.SendString(api.SwaggerUIHTML)
	})

	app.Get("/swagger", func(c *fiber.Ctx) error {
		return c.Redirect("/docs", fiber.StatusMovedPermanently)
	})

	// Static Uploads & Medias (questions, videos, audios)
	app.Static("/medias", "./uploads")
	app.Static("/uploads", "./uploads")

	// V1 API Group
	v1 := app.Group("/v1")

	// P0 Bootstrap (optional auth)
	v1.Get("/bootstrap", middleware.OptionalAuthenticate(cfg.AuthUsecase), h.Bootstrap.GetBootstrap)

	// User Authenticated routes
	userAuth := middleware.Authenticate(cfg.AuthUsecase)
	idemp := middleware.Idempotency(cfg.IdempStore)
	rateLimiter := middleware.RateLimit(cfg.RateStore, 120, time.Minute)

	// Session issuance — the only unauthenticated mutating endpoints, and the
	// door to every other one, so they get a tighter limit of their own.
	auth := v1.Group("/auth", middleware.RateLimit(cfg.RateStore, 30, time.Minute))
	auth.Post("/session", h.Session.PostSession)
	auth.Post("/refresh", h.Session.PostRefresh)
	// Telegram Mini App and browser guests. /auth/guest was registered twice;
	// the Mini App's handler (a 30-day token) is the one that always served
	// it, and it now sits behind the same limit as the rest.
	if h.Auth != nil {
		auth.Post("/telegram", h.Auth.PostTelegramAuth)
		auth.Post("/guest", h.Auth.PostGuestAuth)
	} else {
		auth.Post("/guest", h.Session.PostGuestSession)
	}

	// Browser sign-in through Telegram. Outside /auth: polling every two
	// seconds needs its own, looser limit.
	if h.WebLogin != nil {
		v1.Post("/web-login", middleware.RateLimit(cfg.RateStore, 10, time.Minute), h.WebLogin.Create)
		v1.Post("/web-login/poll", middleware.RateLimit(cfg.RateStore, 60, time.Minute), h.WebLogin.Poll)
	}

	// User profile & onboarding
	me := v1.Group("/me", userAuth)
	me.Get("", h.Profile.GetMe)
	me.Patch("", idemp, h.Profile.PatchMe)
	me.Delete("", h.Profile.DeleteMe)
	me.Put("/onboarding", idemp, h.Profile.PutOnboarding)
	me.Put("/daily-goal", idemp, h.Profile.PutDailyGoal)
	me.Patch("/preferences", idemp, h.Profile.PatchPreferences)
	me.Get("/notification-preferences", h.Profile.GetNotificationPreferences)
	me.Patch("/notification-preferences", idemp, h.Profile.PatchNotificationPreferences)

	// Content packs & questions
	content := v1.Group("/content", userAuth)
	content.Get("/packs", h.Content.GetPacks)
	content.Get("/packs/:packId/manifest", h.Content.GetPackManifest)
	content.Get("/packs/:packId/questions", h.Content.GetQuestions)
	content.Post("/packs/:packId/offline-download", rateLimiter, h.Content.PostOfflineDownload)

	// Topics: the syllabus cut into numbered tests, and progress through them
	topics := v1.Group("/topics", userAuth)
	topics.Get("", h.Topic.GetTopics)
	topics.Get("/:category/tests", h.Topic.GetTopicTests)

	// Tickets: the numbered exam sets, with the learner's best score on each
	v1.Get("/tickets", userAuth, h.Ticket.GetTickets)

	// Road signs: the appendix 1 reference with official wording
	v1.Get("/road-signs", userAuth, h.RoadSign.GetRoadSigns)
	v1.Get("/numbers", userAuth, h.Learning.GetNumbers)

	// Practice Sessions
	// Learning engine: what the learner knows, and the placement test.
	if h.Learning != nil {
		me.Get("/learning", h.Learning.GetProfile)
		me.Get("/coverage", h.Learning.GetCoverage)
		// Saving twice changes nothing, so no idempotency key.
		me.Get("/saved-questions", h.Learning.GetSaved)
		me.Put("/saved-questions/:questionId", h.Learning.PutSaved)
		me.Delete("/saved-questions/:questionId", h.Learning.DeleteSaved)
		v1.Post("/diagnostics/:sessionId/complete", userAuth, idemp, h.Learning.CompleteDiagnostic)
	}

	practice := v1.Group("/practice-sessions", userAuth)
	practice.Post("", idemp, h.Practice.CreateSession)
	practice.Get("/unfinished", h.Practice.Unfinished)
	// Changes nothing but the session's language, so no idempotency key.
	practice.Post("/:sessionId/resume", h.Practice.ResumeSession)
	practice.Post("/:sessionId/answers", idemp, h.Practice.SubmitAnswer)
	practice.Post("/:sessionId/complete", idemp, h.Practice.CompleteSession)
	// Opening the same question again costs nothing, so no idempotency key.
	v1.Post("/explainers/:questionId/open", userAuth, h.Practice.OpenExplainer)

	// Battles ("Bellashuv"). The app asks for the battle on the screen about
	// once a second, so only what begins one is limited. Sending an answer
	// twice changes nothing: no idempotency keys.
	if h.Battle != nil {
		battles := v1.Group("/battles", userAuth)
		battles.Get("", h.Battle.Home)
		battles.Post("", middleware.RateLimit(cfg.RateStore, 30, time.Minute), h.Battle.Create)
		battles.Get("/offer", h.Battle.Offer)
		battles.Get("/ranking", h.Battle.Ranking)
		battles.Get("/history", h.Battle.History)
		battles.Get("/:battleId", h.Battle.Get)
		battles.Get("/:battleId/review", h.Battle.Review)
		battles.Post("/:battleId/join", h.Battle.Join)
		battles.Post("/:battleId/answers", h.Battle.Answer)
		battles.Post("/:battleId/leave", h.Battle.Leave)
		battles.Post("/:battleId/rematch", rateLimiter, h.Battle.Rematch)
		battles.Post("/:battleId/call", rateLimiter, h.Battle.Call)
	}

	// Mistake Review Queue
	v1.Get("/review/mistakes", userAuth, h.Review.GetMistakes)

	// Timed Mock Exams
	mockExams := v1.Group("/mock-exams", userAuth)
	mockExams.Post("", idemp, h.MockExam.CreateExam)
	mockExams.Put("/:examId/answers/:questionId", idemp, h.MockExam.SubmitAnswer)
	mockExams.Post("/:examId/submit", idemp, h.MockExam.SubmitExam)
	mockExams.Get("", h.MockExam.GetExamHistory)

	// Dashboard & Analytics
	v1.Get("/dashboard", userAuth, h.Dashboard.GetDashboard)
	v1.Get("/analytics/progress", userAuth, h.Dashboard.GetAnalyticsProgress)

	// Offline Sync
	syncGroup := v1.Group("/sync", userAuth, rateLimiter)
	syncGroup.Post("/events", idemp, h.Sync.PostEvents)
	syncGroup.Get("/changes", h.Sync.GetChanges)

	// Billing & Entitlements
	v1.Get("/entitlements", userAuth, h.Billing.GetEntitlements)
	billing := v1.Group("/billing", userAuth, rateLimiter)
	billing.Post("/verify", idemp, h.Billing.PostVerify)
	billing.Post("/restore", idemp, h.Billing.PostRestore)

	// Devices
	v1.Put("/devices/:deviceId/push-token", userAuth, idemp, h.Billing.PutDevicePushToken)

	// P1 / P2 Feature-Flagged Social & AI
	friends := v1.Group("/friends", userAuth)
	friends.Post("/invitations", h.Social.PostFriendInvitation)
	friends.Get("", h.Social.GetFriends)
	friends.Post("/invitations/:id/accept", h.Social.AcceptFriendInvitation)
	friends.Delete("/:friendshipId", h.Social.RemoveFriend)

	v1.Get("/leaderboards/weekly", userAuth, h.Social.GetWeeklyLeaderboard)

	challenges := v1.Group("/challenges", userAuth)
	challenges.Get("/current", h.Social.GetCurrentChallenge)
	challenges.Post("/:challengeId/join", h.Social.JoinChallenge)

	v1.Post("/speech/explanations", userAuth, h.Social.PostSpeechExplanation)

	ai := v1.Group("/ai", userAuth, rateLimiter)
	ai.Post("/mistake-analyses", h.Social.PostAIMistakeAnalysis)
	ai.Get("/mistake-analyses/:analysisId", h.Social.GetAIMistakeAnalysis)
	// Each answer is a paid model call, so the tutor gets its own, tighter
	// per-learner limit on top of the group's.
	if h.Tutor != nil {
		ai.Post("/tutor", middleware.RateLimit(cfg.RateStore, 20, time.Minute), h.Tutor.PostTutor)
	}

	// Admin panel sign-in. Registered before the /admin group below: that
	// group's auth middleware covers its whole prefix, and these two must be
	// reachable without a token.
	if h.AdminPanel != nil {
		v1.Get("/plans", h.AdminPanel.PublicPlans)
		v1.Post("/admin/auth/request", middleware.RateLimit(cfg.RateStore, 5, 10*time.Minute), h.AdminPanel.RequestCode)
		v1.Post("/admin/auth/verify", middleware.RateLimit(cfg.RateStore, 10, 10*time.Minute), h.AdminPanel.VerifyCode)
	}

	// Admin API (Separate audience / roles)
	adminGroup := v1.Group("/admin", userAuth)

	// Content Admin endpoints
	// Roles are checked per route: a group with middleware applies it to
	// the whole /admin prefix, which locked the admin panel's routes behind
	// the content roles.
	contentRole := middleware.RequireRole(domain.RoleContentAdmin, domain.RoleContentPublisher)
	adminGroup.Post("/content/packs", contentRole, h.Admin.PostPackDraft)
	adminGroup.Post("/content/packs/:packId/questions", contentRole, h.Admin.PostDraftQuestion)
	// PATCH /questions/:id is the admin panel's (below); the old stub here
	// answered 200 without saving anything.
	adminGroup.Post("/questions/:questionId/validate", contentRole, h.Admin.ValidateQuestion)

	// Content Publisher endpoints
	publisherRole := middleware.RequireRole(domain.RoleContentPublisher)
	adminGroup.Post("/content/packs/:packId/publish", publisherRole, h.Admin.PublishPack)
	adminGroup.Post("/content/packs/:packId/rollback", publisherRole, h.Admin.RollbackPack)
	adminGroup.Get("/audit-log", publisherRole, h.Admin.GetAuditLog)

	// Admin panel (docs/ADMIN_API.md). The /admin group above already
	// authenticates; each route also requires the admin role.
	if p := h.AdminPanel; p != nil {
		admin := middleware.RequireRole(domain.RoleAdmin)
		v1.Get("/admin/me", admin, p.Me)
		v1.Get("/admin/stats", admin, p.Stats)
		v1.Get("/admin/users", admin, p.Users)
		v1.Get("/admin/users/:id", admin, p.User)
		v1.Post("/admin/users/:id/subscription", admin, p.GrantSubscription)
		v1.Get("/admin/results", admin, p.Results)
		v1.Get("/admin/topics", admin, p.Topics)
		v1.Get("/admin/questions", admin, p.Questions)
		v1.Post("/admin/questions", admin, p.CreateQuestion)
		v1.Get("/admin/questions/:id", admin, p.Question)
		v1.Patch("/admin/questions/:id", admin, p.UpdateQuestion)
		v1.Delete("/admin/questions/:id", admin, p.ArchiveQuestion)
		v1.Post("/admin/questions/:id/restore", admin, p.RestoreQuestion)
		v1.Post("/admin/media", admin, p.UploadMedia)
		v1.Get("/admin/plans", admin, p.Plans)
		v1.Post("/admin/plans", admin, p.CreatePlan)
		v1.Patch("/admin/plans/:id", admin, p.UpdatePlan)
		v1.Delete("/admin/plans/:id", admin, p.DeactivatePlan)
	}
	if p := h.CardPayments; p != nil {
		admin := middleware.RequireRole(domain.RoleAdmin)
		v1.Get("/admin/payments", admin, p.List)
		v1.Get("/admin/payments/:id/receipt", admin, p.Receipt)
		v1.Post("/admin/payments/:id/approve", admin, p.Approve)
		v1.Post("/admin/payments/:id/reject", admin, p.Reject)
		v1.Get("/admin/payment-card", admin, p.Card)
		v1.Put("/admin/payment-card", admin, p.SetCard)
	}
	if t := h.Translations; t != nil {
		admin := middleware.RequireRole(domain.RoleAdmin)
		v1.Get("/admin/translations", admin, t.List)
		v1.Get("/admin/translations/:id", admin, t.Get)
		v1.Put("/admin/translations/:id", admin, t.Put)
	}
}
