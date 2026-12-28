// Command bot runs the Avtofast Telegram bot: /start and registration, the
// way into the placement test and the daily lesson, and study reminders.
// It long-polls Telegram, so it needs no public address of its own, and
// shares the API's database.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/avtofast/avtofast-back/internal/bot"
	"github.com/avtofast/avtofast-back/internal/config"
	"github.com/avtofast/avtofast-back/internal/repository/postgres"
	"github.com/avtofast/avtofast-back/pkg/logger"
	"github.com/avtofast/avtofast-back/pkg/telegram"
)

func main() {
	log := logger.DefaultLogger

	cfg, err := config.Load("config/config.yaml")
	if err != nil {
		log.Error("Failed to load configuration, using defaults", err)
	}
	if err := cfg.Validate(); err != nil {
		log.Error("Refusing to start with an insecure configuration", err)
		os.Exit(1)
	}
	if cfg.Telegram.BotToken == "" {
		log.Error("TELEGRAM_BOT_TOKEN is not set", nil)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	dbCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	db, err := postgres.NewPool(dbCtx, cfg)
	if err == nil {
		err = db.Pool.Ping(dbCtx)
	}
	cancel()
	if err != nil {
		// Unlike the API, the bot has no in-memory fallback: reminders and
		// registrations must land in the real database.
		log.Error("The bot needs PostgreSQL", err)
		os.Exit(1)
	}
	defer db.Close()

	tg := telegram.NewClient(cfg.Telegram.BotToken)
	me, err := tg.GetMe(ctx)
	if err != nil {
		log.Error("Telegram rejected the bot token", err)
		os.Exit(1)
	}

	b := bot.New(tg,
		postgres.NewUserRepository(db),
		postgres.NewBotRepository(db),
		postgres.NewLearningRepository(db),
		postgres.NewWebLoginRepository(db),
		cfg.Telegram.WebAppURL,
		log,
	)
	cards := postgres.NewCardPaymentRepository(db)
	b.SellByCard(cards, postgres.NewAdminRepository(db), cfg.Telegram.AdminURL)
	b.AnswerQuestions(postgres.NewSupportRepository(db), cards)
	b.CallToBattles(postgres.NewBattleRepository(db))
	if err := b.Setup(ctx); err != nil {
		log.Error("Bot setup failed", err)
		os.Exit(1)
	}
	log.Info("Bot is running", map[string]any{"username": me.Username, "webApp": cfg.Telegram.WebAppURL})

	go b.RunReminders(ctx)
	b.Poll(ctx)
	log.Info("Bot stopped")
}
