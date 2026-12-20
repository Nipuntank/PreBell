package agent

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"prebell/api/internal/chat"
	"prebell/api/internal/llm"
)

var (
	shared   *Agent
	sharedMu sync.Mutex
)

// Setup builds the process-wide agent once (cmd/server and httpapi both call it; the first wins).
// Without an AI key (GEMINI_API_KEY / ANTHROPIC_API_KEY) the agent still works and answers
// llm.NotConfiguredMessage.
func Setup(db interface {
	Querier
}, loc *time.Location) *Agent {
	sharedMu.Lock()
	defer sharedMu.Unlock()
	if shared != nil {
		return shared
	}
	c, err := llm.New(db)
	if err != nil {
		if !errors.Is(err, llm.ErrNotConfigured) {
			slog.Error("agent: llm client", "err", err)
		}
		c = nil
	}
	shared = New(db, c, loc)
	slog.Info("agent ready", "ai_configured", c != nil, "provider", c.Provider(), "chat_model", c.ChatModel(), "fast_model", c.FastModel())
	return shared
}

// Shared returns the agent built by Setup (nil before).
func Shared() *Agent {
	sharedMu.Lock()
	defer sharedMu.Unlock()
	return shared
}

// responder forwards to the shared agent once Setup has run (contract: chat.Default set in init()).
type responder struct{}

func (responder) Reply(ctx context.Context, req chat.Request) (chat.Reply, error) {
	a := Shared()
	if a == nil {
		return chat.Reply{Text: llm.NotConfiguredMessage}, nil
	}
	return a.Reply(ctx, req)
}

func init() { chat.Default = responder{} }
