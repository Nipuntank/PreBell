package review

import (
	"net/http"

	"prebell/api/internal/agent"
	"prebell/api/internal/auth"
	"prebell/api/internal/httpx"
)

func (s *handlers) review(w http.ResponseWriter, r *http.Request) {
	uid := auth.FromContext(r.Context()).ID
	res, err := agent.Review(r.Context(), s.Pool, uid, s.Cfg.Location)
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}
