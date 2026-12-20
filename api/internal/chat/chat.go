// Package chat is the contract between channels (Telegram, Phase 3; web chat) and the AI agent (Phase 5).
// Phase 5 sets Default in an init(); channels call Default.Reply. When nil, channels answer
// "AI agent not configured yet".
package chat

import (
	"context"

	"github.com/google/uuid"
)

type Request struct {
	UserID    uuid.UUID
	Channel   string // "telegram" | "web"
	SessionID int64  // chat_session.id; 0 = start/continue the latest session for this user+channel
	Text      string
}

type Reply struct {
	SessionID int64
	Text      string   // Telegram: HTML subset (b, i, a, code); web: Markdown
	Sources   []string // URLs used (web search), may be empty
}

type Responder interface {
	Reply(ctx context.Context, req Request) (Reply, error)
}

// Default is set by the Phase 5 agent package. Nil until then.
var Default Responder
