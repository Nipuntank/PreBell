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
	shared    *Agent
	sharedMu  sync.Mutex
	sharedDB  Querier
	sharedLoc *time.Location
)

// Setup returns the process-wide agent, building it on first use (cmd/server and the modules all call
// it; the first caller's db and loc are kept). Without an AI key (GEMINI_API_KEY / ANTHROPIC_API_KEY)
// the agent still works and answers llm.NotConfiguredMessage.
//
// When the active AI provider changes at runtime (Configuration page, llm.SetProviderOverride) the next
// call builds a fresh agent on the new provider; requests already running keep the old one. Callers
// should therefore call Setup per request / per job run rather than keep the pointer.
func Setup(db interface {
	Querier
}, loc *time.Location) *Agent {
	sharedMu.Lock()
	defer sharedMu.Unlock()
	if shared == nil {
		sharedDB, sharedLoc = db, loc
	}
	return currentLocked()
}

// currentLocked returns shared, rebuilding it when the provider no longer matches (sharedMu held).
func currentLocked() *Agent {
	if shared != nil && shared.LLM.Provider() == llm.ActiveProvider() {
		return shared
	}
	if sharedDB == nil {
		return shared
	}
	c, err := llm.New(sharedDB)
	if err != nil {
		if !errors.Is(err, llm.ErrNotConfigured) {
			slog.Error("agent: llm client", "err", err)
		}
		c = nil
	}
	shared = New(sharedDB, c, sharedLoc)
	slog.Info("agent ready", "ai_configured", c != nil, "provider", c.Provider(), "chat_model", c.ChatModel(), "fast_model", c.FastModel())
	return shared
}

// Shared returns the agent built by Setup (nil before), rebuilt if the provider changed.
func Shared() *Agent {
	sharedMu.Lock()
	defer sharedMu.Unlock()
	return currentLocked()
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
