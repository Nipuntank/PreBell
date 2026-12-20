// Package config loads settings from environment variables (and a local .env in dev).
package config

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"time"
)

type Config struct {
	Env          string // local | prod
	Port         string
	DatabaseURL  string
	SupabaseURL  string   // optional now: auth no longer uses Supabase (kept for tooling that still reads it)
	CronSecret   string   // local: shared secret header; prod: Cloud Scheduler OIDC (TODO Phase 0 cloud)
	CORSOrigins  []string // explicit origins; credentials (the access_token cookie) are allowed from these only
	Location     *time.Location
	AngelEnabled bool // false until Angel One keys are in .env — quote jobs skip

	// Own auth (docs/auth.md).
	SecretKey    string // SECRET_KEY: HS256 key for the inner JWT, >= 32 bytes
	JWEKey       string // JWE_KEY: 64 hex chars = 32 bytes, dir + A256GCM
	CookieDomain string // COOKIE_DOMAIN: required when APP_ENV=prod; host-only cookie when empty locally

	// Email (sign-up / reset codes). SMTP_HOST set => SMTP; else local => Mailpit HTTP API.
	MailFrom   string // SMTP_FROM, e.g. "PreBell <noreply@example.com>"
	SMTPHost   string
	SMTPPort   string
	SMTPUser   string
	SMTPPass   string
	MailpitURL string // MAILPIT_URL, default http://127.0.0.1:54324

	// ConfigAdmins (CONFIG_ADMIN_EMAILS, comma-separated, lower-cased): who may change server-wide
	// integration choices on the Configuration page (today: the active AI provider). Empty = any
	// signed-in user (single-owner installs).
	ConfigAdmins []string
}

// CanConfigure reports whether email may change server-wide integration settings.
func (c *Config) CanConfigure(email string) bool {
	if len(c.ConfigAdmins) == 0 {
		return true
	}
	email = strings.ToLower(strings.TrimSpace(email))
	for _, a := range c.ConfigAdmins {
		if a == email {
			return true
		}
	}
	return false
}

// IsLocal reports a developer machine (http://localhost; Mailpit; non-Secure Lax cookie).
func (c *Config) IsLocal() bool {
	switch strings.ToLower(c.Env) {
	case "local", "dev", "test":
		return true
	}
	return false
}

// Load reads env vars. In local dev it first loads ./.env if present (real env wins).
func Load() (*Config, error) {
	loadDotEnv(".env")

	loc, err := time.LoadLocation(getenv("APP_TIMEZONE", "Asia/Kolkata"))
	if err != nil {
		return nil, fmt.Errorf("timezone: %w", err)
	}
	c := &Config{
		Env:          getenv("APP_ENV", "local"),
		Port:         getenv("PORT", "8080"),
		DatabaseURL:  os.Getenv("DATABASE_URL"),
		SupabaseURL:  strings.TrimRight(os.Getenv("SUPABASE_URL"), "/"),
		CronSecret:   os.Getenv("CRON_SECRET"),
		CORSOrigins:  splitCSV(getenv("CORS_ORIGINS", "http://localhost:4200")),
		Location:     loc,
		AngelEnabled: os.Getenv("ANGEL_API_KEY") != "",
		SecretKey:    os.Getenv("SECRET_KEY"),
		JWEKey:       os.Getenv("JWE_KEY"),
		CookieDomain: os.Getenv("COOKIE_DOMAIN"),
		MailFrom:     getenv("SMTP_FROM", "PreBell <noreply@prebell.local>"),
		SMTPHost:     os.Getenv("SMTP_HOST"),
		SMTPPort:     getenv("SMTP_PORT", "587"),
		SMTPUser:     os.Getenv("SMTP_USER"),
		SMTPPass:     os.Getenv("SMTP_PASS"),
		MailpitURL:   getenv("MAILPIT_URL", "http://127.0.0.1:54324"),
		ConfigAdmins: splitCSV(strings.ToLower(os.Getenv("CONFIG_ADMIN_EMAILS"))),
	}
	for k, v := range map[string]string{"DATABASE_URL": c.DatabaseURL, "CRON_SECRET": c.CronSecret,
		"SECRET_KEY": c.SecretKey, "JWE_KEY": c.JWEKey} {
		if v == "" {
			return nil, fmt.Errorf("missing required env var %s", k)
		}
	}
	// Fail fast at startup, never mid-request.
	if len(c.SecretKey) < 32 {
		return nil, fmt.Errorf("SECRET_KEY must be at least 32 bytes (openssl rand -hex 32)")
	}
	if k, err := hex.DecodeString(c.JWEKey); err != nil || len(k) != 32 {
		return nil, fmt.Errorf("JWE_KEY must be 64 hex characters = 32 bytes (openssl rand -hex 32)")
	}
	if !c.IsLocal() {
		if strings.EqualFold(c.Env, "prod") || strings.EqualFold(c.Env, "production") {
			if c.CookieDomain == "" {
				return nil, fmt.Errorf("COOKIE_DOMAIN must be set when APP_ENV=%s", c.Env)
			}
		}
		if c.SMTPHost == "" {
			return nil, fmt.Errorf("SMTP_HOST must be set when APP_ENV=%s (Mailpit is local only)", c.Env)
		}
	}
	for _, o := range c.CORSOrigins {
		if o == "*" {
			return nil, fmt.Errorf("CORS_ORIGINS must list explicit origins, not *: the session cookie is sent with credentials")
		}
	}
	return c, nil
}

func getenv(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func splitCSV(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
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
