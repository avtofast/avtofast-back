// Command wlcm sets the payment gateway up after its keys are in .env:
//
//	wlcm check    — do the keys work, whose account is it, which webhooks are set
//	wlcm webhook  — register our webhook address, once
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/avtofast/avtofast-back/internal/config"
	"github.com/avtofast/avtofast-back/pkg/wlcm"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "wlcm:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) != 1 || (args[0] != "check" && args[0] != "webhook") {
		return fmt.Errorf("usage: wlcm check | wlcm webhook")
	}
	cfg, err := config.Load("config/config.yaml")
	if err != nil {
		return err
	}
	if !cfg.PaymentsEnabled() {
		return fmt.Errorf("WLCM_API_KEY, WLCM_API_SECRET and WLCM_WEBHOOK_SECRET must all be set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	client := wlcm.NewClient(cfg.WLCM.BaseURL, cfg.WLCM.APIKey, cfg.WLCM.APISecret)
	hooks, err := client.Webhooks(ctx)
	if err != nil {
		return err
	}
	address := cfg.App.APIBaseURL + "/webhooks/wlcm"

	if args[0] == "check" {
		me, err := client.Me(ctx)
		if err != nil {
			return err
		}
		fmt.Printf("account: %s\n", me)
		for _, h := range hooks {
			fmt.Printf("webhook %d: %s active=%t\n", h.ID, h.URL, h.IsActive)
		}
		fmt.Println("our address:", address)
		return nil
	}
	for _, h := range hooks {
		if h.URL == address {
			fmt.Printf("already registered: webhook %d, active=%t\n", h.ID, h.IsActive)
			return nil
		}
	}
	h, err := client.CreateWebhook(ctx, address, cfg.WLCM.WebhookSecret)
	if err != nil {
		return err
	}
	fmt.Printf("registered: webhook %d, %s\n", h.ID, address)
	return nil
}
