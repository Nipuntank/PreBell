// Package chat is the AI chat module (web: /chat).
//
// Routes (under /api, signed in):
//
//	GET    /ai/status             whether AI is configured, model, today's usage
//	POST   /chat                  one turn; SSE (Accept: text/event-stream: session → delta… → done) or JSON
//	GET    /chat/sessions         the caller's sessions
//	GET    /chat/sessions/{id}    one session with its messages (another user's id → 404)
//	DELETE /chat/sessions/{id}
//
// No jobs. The agent (tools, models, limits) is internal/agent + internal/llm; docs/agent.md.
package chat

import (
	"github.com/go-chi/chi/v5"

	"prebell/api/internal/agent"
	"prebell/api/internal/modules"
)

func init() {
	modules.Register(modules.Module{Name: "chat", API: Routes})
}

type handlers struct{ *modules.Deps }

func (s *handlers) setupAgent() *agent.Agent { return agent.Setup(s.Pool, s.Cfg.Location) }

// Routes mounts the chat endpoints under /api.
func Routes(r chi.Router, d *modules.Deps) {
	s := &handlers{d}
	r.Get("/ai/status", s.aiStatus)
	r.Post("/chat", s.chat)
	r.Get("/chat/sessions", s.sessions)
	r.Get("/chat/sessions/{id}", s.session)
	r.Delete("/chat/sessions/{id}", s.deleteSession)
}
