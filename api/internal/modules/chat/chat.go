package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"prebell/api/internal/agent"
	"prebell/api/internal/auth"
	"prebell/api/internal/httpx"
	"prebell/api/internal/llm"
)

func fail(w http.ResponseWriter, err error) {
	slog.Error("phase5 api", "err", err)
	httpx.WriteError(w, http.StatusInternalServerError, "server error")
}

func (s *handlers) aiStatus(w http.ResponseWriter, r *http.Request) {
	a := s.setupAgent()
	uid := auth.FromContext(r.Context()).ID
	used, err := a.SearchesToday(r.Context(), uid)
	if err != nil {
		fail(w, err)
		return
	}
	out := map[string]any{"configured": a.Configured(), "provider": a.LLM.Provider(), "chatModel": a.LLM.ChatModel(),
		"fastModel": a.LLM.FastModel(), "searchesToday": used, "searchCap": a.SearchCap}
	if !a.Configured() {
		out["message"] = llm.NotConfiguredMessage
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

type chatReq struct {
	SessionID int64  `json:"sessionId"`
	Message   string `json:"message"`
}

// POST /api/chat → text/event-stream (session, tool, delta, sources, done, error). With
// `Accept: application/json` (no text/event-stream) it answers once with the final JSON instead.
func (s *handlers) chat(w http.ResponseWriter, r *http.Request) {
	var req chatReq
	if err := httpx.ReadJSON(r, &req); err != nil || strings.TrimSpace(req.Message) == "" {
		httpx.WriteError(w, http.StatusBadRequest, "message is required")
		return
	}
	uid := auth.FromContext(r.Context()).ID
	a := s.setupAgent()
	run := agent.RunRequest{UserID: uid, Channel: "web", SessionID: req.SessionID, Text: req.Message}

	if !strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
		res, err := a.Run(r.Context(), run, nil)
		if errors.Is(err, agent.ErrSessionNotFound) {
			httpx.WriteError(w, http.StatusNotFound, "chat session not found")
			return
		}
		if err != nil && res == nil {
			httpx.WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		httpx.WriteJSON(w, http.StatusOK, res)
		return
	}

	fl, ok := w.(http.Flusher)
	if !ok {
		httpx.WriteError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	// Validate the session before switching to SSE, so a bad id is a plain 404.
	if req.SessionID != 0 {
		var one int
		err := s.Pool.QueryRow(r.Context(), `select 1 from chat_session where id = $1 and user_id = $2`, req.SessionID, uid).Scan(&one)
		if errors.Is(err, pgx.ErrNoRows) {
			httpx.WriteError(w, http.StatusNotFound, "chat session not found")
			return
		}
		if err != nil {
			fail(w, err)
			return
		}
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache, no-transform")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	fl.Flush()

	emit := func(e agent.Event) {
		b, err := json.Marshal(e.Data)
		if err != nil {
			return
		}
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e.Name, b)
		fl.Flush()
	}
	// keep-alive comments while tools run (proxies drop idle streams)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	ticks := time.NewTicker(15 * time.Second)
	defer ticks.Stop()
	events := make(chan agent.Event, 64)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, err := a.Run(ctx, run, func(e agent.Event) { events <- e })
		if err != nil && !errors.Is(err, context.Canceled) {
			slog.Warn("chat run ended with error", "err", err)
		}
	}()
	for {
		select {
		case e := <-events:
			emit(e)
		case <-ticks.C:
			fmt.Fprint(w, ": ping\n\n")
			fl.Flush()
		case <-done:
			for {
				select {
				case e := <-events:
					emit(e)
				default:
					return
				}
			}
		}
	}
}

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	return id, err == nil && id > 0
}

func (s *handlers) sessions(w http.ResponseWriter, r *http.Request) {
	uid := auth.FromContext(r.Context()).ID
	rows, err := s.Pool.Query(r.Context(), `select s.id, s.channel, s.title, s.started_at, s.updated_at,
		(select count(*) from chat_message m where m.session_id = s.id)::int
		from chat_session s where s.user_id = $1 order by s.updated_at desc limit 100`, uid)
	if err != nil {
		fail(w, err)
		return
	}
	defer rows.Close()
	type sess struct {
		ID           int64     `json:"id"`
		Channel      string    `json:"channel"`
		Title        *string   `json:"title"`
		StartedAt    time.Time `json:"startedAt"`
		UpdatedAt    time.Time `json:"updatedAt"`
		MessageCount int       `json:"messageCount"`
	}
	out := []sess{}
	for rows.Next() {
		var x sess
		if err := rows.Scan(&x.ID, &x.Channel, &x.Title, &x.StartedAt, &x.UpdatedAt, &x.MessageCount); err != nil {
			fail(w, err)
			return
		}
		out = append(out, x)
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"sessions": out})
}

func (s *handlers) session(w http.ResponseWriter, r *http.Request) {
	uid := auth.FromContext(r.Context()).ID
	id, ok := pathID(r)
	if !ok {
		httpx.WriteError(w, http.StatusBadRequest, "bad id")
		return
	}
	type sess struct {
		ID        int64     `json:"id"`
		Channel   string    `json:"channel"`
		Title     *string   `json:"title"`
		StartedAt time.Time `json:"startedAt"`
		UpdatedAt time.Time `json:"updatedAt"`
	}
	var se sess
	err := s.Pool.QueryRow(r.Context(), `select id, channel, title, started_at, updated_at from chat_session where id = $1 and user_id = $2`, id, uid).
		Scan(&se.ID, &se.Channel, &se.Title, &se.StartedAt, &se.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.WriteError(w, http.StatusNotFound, "chat session not found")
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	rows, err := s.Pool.Query(r.Context(), `select id, role, content, created_at from chat_message where session_id = $1 and user_id = $2
		order by created_at, id`, id, uid)
	if err != nil {
		fail(w, err)
		return
	}
	defer rows.Close()
	type msg struct {
		ID        int64            `json:"id"`
		Role      string           `json:"role"`
		Text      string           `json:"text"`
		Tools     []agent.ToolCall `json:"tools"`
		Sources   []agent.Source   `json:"sources"`
		CreatedAt time.Time        `json:"createdAt"`
	}
	out := []msg{}
	for rows.Next() {
		var m msg
		var raw []byte
		if err := rows.Scan(&m.ID, &m.Role, &raw, &m.CreatedAt); err != nil {
			fail(w, err)
			return
		}
		var c struct {
			Text    string           `json:"text"`
			Tools   []agent.ToolCall `json:"tools"`
			Sources []agent.Source   `json:"sources"`
		}
		_ = json.Unmarshal(raw, &c)
		m.Text, m.Tools, m.Sources = c.Text, c.Tools, c.Sources
		if m.Tools == nil {
			m.Tools = []agent.ToolCall{}
		}
		if m.Sources == nil {
			m.Sources = []agent.Source{}
		}
		out = append(out, m)
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"session": se, "messages": out})
}

func (s *handlers) deleteSession(w http.ResponseWriter, r *http.Request) {
	uid := auth.FromContext(r.Context()).ID
	id, ok := pathID(r)
	if !ok {
		httpx.WriteError(w, http.StatusBadRequest, "bad id")
		return
	}
	tag, err := s.Pool.Exec(r.Context(), `delete from chat_session where id = $1 and user_id = $2`, id, uid)
	if err != nil {
		fail(w, err)
		return
	}
	if tag.RowsAffected() == 0 {
		httpx.WriteError(w, http.StatusNotFound, "chat session not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
