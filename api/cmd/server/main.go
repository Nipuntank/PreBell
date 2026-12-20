package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"prebell/api/internal/auth"
	"prebell/api/internal/config"
	"prebell/api/internal/cron"
	"prebell/api/internal/db"
	"prebell/api/internal/httpapi"
	"prebell/api/internal/mailer"
	"prebell/api/internal/market"
	"prebell/api/internal/modules"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	if err := run(); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		return err
	}
	q := db.New(pool)

	authSvc, err := newAuthService(cfg, pool)
	if err != nil {
		return err
	}

	deps := &modules.Deps{Cfg: cfg, Pool: pool, Q: q, Auth: authSvc, Cal: market.NewCalendar(q, cfg.Location)}
	deps.Cron = newDispatcher(deps)

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           (&httpapi.Server{Deps: deps}).Routes(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
	slog.Info("api listening", "port", cfg.Port, "env", cfg.Env)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// newAuthService builds the session/auth service (docs/auth.md). Bad keys or a missing prod
// COOKIE_DOMAIN stop the server here, at startup.
func newAuthService(cfg *config.Config, pool *pgxpool.Pool) (*auth.Service, error) {
	jweKey, err := auth.ParseJWEKey(cfg.JWEKey)
	if err != nil {
		return nil, err
	}
	cookie, err := auth.CookieConfigFor(cfg.Env, cfg.CookieDomain)
	if err != nil {
		return nil, err
	}
	var sender mailer.Sender
	if cfg.SMTPHost != "" {
		sender = &mailer.SMTP{Host: cfg.SMTPHost, Port: cfg.SMTPPort, User: cfg.SMTPUser, Pass: cfg.SMTPPass, From: cfg.MailFrom}
	} else {
		// config.Load already refused a non-local env without SMTP_HOST.
		sender = &mailer.Mailpit{BaseURL: cfg.MailpitURL, From: cfg.MailFrom, LogFallback: cfg.IsLocal()}
	}
	return auth.New(auth.NewPGStore(pool), auth.Options{
		Secret: []byte(cfg.SecretKey), JWEKey: jweKey, Cookie: cookie, Mailer: sender, AllowedOrigins: cfg.CORSOrigins,
	})
}

// newDispatcher builds the /cron/tick dispatcher with every module's jobs, in modules.TickOrder.
func newDispatcher(d *modules.Deps) *cron.Dispatcher {
	disp := cron.NewDispatcher(d.Q, d.Cal, d.Cfg.Location)
	for _, j := range modules.Jobs(d) {
		disp.Register(j)
	}
	return disp
}
