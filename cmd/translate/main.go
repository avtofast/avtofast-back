// Command translate machine-translates the official (Uzbek) question bank
// into another language with Claude. Translations are saved as "machine" and
// reviewed in the admin panel (Tarjimalar). It resumes where it stopped: only
// questions with no translation in the locale are sent.
//
//	go run ./cmd/translate -locale ru -dry-run     # how many are left
//	go run ./cmd/translate -locale ru -limit 20    # a sample to review first
//	go run ./cmd/translate -locale ru              # the rest
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/avtofast/avtofast-back/internal/config"
	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/internal/repository/claude"
	"github.com/avtofast/avtofast-back/internal/repository/postgres"
)

func main() {
	locale := flag.String("locale", domain.LocaleRu, "target locale")
	pack := flag.String("pack", "uz-theory-2026-09", "question pack")
	limit := flag.Int("limit", 0, "translate at most this many questions (0: all)")
	workers := flag.Int("concurrency", 4, "parallel requests")
	model := flag.String("model", "claude-opus-5-5", "Claude model")
	dryRun := flag.Bool("dry-run", false, "only report what is left")
	flag.Parse()

	cfg, _ := config.Load("config/config.yaml")
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	db, err := postgres.NewPool(ctx, cfg)
	if err != nil {
		fail("database: %v", err)
	}
	defer db.Close()
	repo := postgres.NewTranslationRepository(db)

	progress, err := repo.Progress(ctx, *pack, *locale)
	if err != nil {
		fail("progress: %v", err)
	}
	fmt.Printf("%s: %d questions · %d untranslated · %d machine · %d approved\n",
		*locale, progress.Total, progress.Missing, progress.Machine, progress.Approved)
	if *dryRun || progress.Missing == 0 {
		return
	}

	want := progress.Missing
	if *limit > 0 && *limit < want {
		want = *limit
	}
	todo, err := repo.Untranslated(ctx, *pack, *locale, want)
	if err != nil {
		fail("load: %v", err)
	}

	translator := claude.NewTranslator(cfg.AI.AnthropicAPIKey, *model)
	jobs := make(chan domain.TranslationSource)
	var done, failed atomic.Int64
	var wg sync.WaitGroup
	start := time.Now()
	for range max(1, *workers) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for src := range jobs {
				tr, err := translator.Translate(ctx, *locale, src)
				if err == nil {
					err = repo.SaveTranslation(ctx, src.QuestionID, *locale, *tr, src.ChoiceIDs, domain.TranslationMachine, nil)
				}
				if err != nil {
					failed.Add(1)
					fmt.Fprintf(os.Stderr, "  %s: %v\n", src.PublicID, err)
					continue
				}
				if n := done.Add(1); n%10 == 0 {
					fmt.Printf("  %d / %d  (%s)\n", n, len(todo), time.Since(start).Round(time.Second))
				}
			}
		}()
	}
	for _, src := range todo {
		select {
		case jobs <- src:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
	}
	close(jobs)
	wg.Wait()
	fmt.Printf("done: %d translated, %d failed, %s. Review them in the admin panel → Tarjimalar.\n",
		done.Load(), failed.Load(), time.Since(start).Round(time.Second))
	if failed.Load() > 0 {
		os.Exit(1)
	}
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
