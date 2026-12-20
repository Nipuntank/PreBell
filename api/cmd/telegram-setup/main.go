// Command telegram-setup registers the bot's command menu (setMyCommands) and, when PUBLIC_API_URL and
// TELEGRAM_WEBHOOK_SECRET are set, the webhook (setWebhook → <PUBLIC_API_URL>/telegram/webhook).
// Without TELEGRAM_BOT_TOKEN it prints "skipped" and exits 0.  Run: make telegram-setup
package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"prebell/api/internal/telegram"
)

func main() {
	loadDotEnv(".env")
	cfg := telegram.ConfigFromEnv()
	if !cfg.Enabled() {
		fmt.Println("telegram-setup: skipped — TELEGRAM_BOT_TOKEN is not set (see docs/telegram.md)")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c := telegram.NewClient(cfg)
	me, err := c.GetMe(ctx)
	if err != nil {
		fail("getMe", err)
	}
	fmt.Printf("bot: @%s (id %d)\n", me.Username, me.ID)
	if cfg.Username != "" && !strings.EqualFold(cfg.Username, me.Username) {
		fmt.Printf("warning: TELEGRAM_BOT_USERNAME=%s but the token belongs to @%s — deep links will be wrong\n", cfg.Username, me.Username)
	}
	if err := c.SetMyCommands(ctx, telegram.Commands); err != nil {
		fail("setMyCommands", err)
	}
	fmt.Printf("commands: %d registered\n", len(telegram.Commands))
	switch {
	case cfg.PublicAPIURL == "":
		fmt.Println("webhook: skipped — set PUBLIC_API_URL (https URL of the Go API) to register it")
	case cfg.WebhookSecret == "":
		fmt.Println("webhook: skipped — set TELEGRAM_WEBHOOK_SECRET (openssl rand -hex 32) first")
	default:
		url := cfg.PublicAPIURL + "/telegram/webhook"
		if err := c.SetWebhook(ctx, url, cfg.WebhookSecret); err != nil {
			fail("setWebhook", err)
		}
		fmt.Println("webhook: " + url)
	}
}

func fail(step string, err error) {
	fmt.Fprintf(os.Stderr, "telegram-setup: %s failed: %v\n", step, err)
	os.Exit(1)
}

func loadDotEnv(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.Trim(strings.TrimSpace(v), `"'`)
		if _, exists := os.LookupEnv(k); !exists {
			os.Setenv(k, v)
		}
	}
}
