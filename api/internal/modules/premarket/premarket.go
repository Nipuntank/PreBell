package premarket

import (
	"log/slog"
	"net/http"
	"time"

	"prebell/api/internal/auth"
	"prebell/api/internal/httpx"
	"prebell/api/internal/premarket"
)

// aiConfigured is swappable in tests.
var aiConfigured = premarket.AIConfigured

func fail(w http.ResponseWriter, err error) {
	slog.Error("phase7 api", "err", err)
	httpx.WriteError(w, http.StatusInternalServerError, "db error")
}

func (s *handlers) premarketToday(w http.ResponseWriter, r *http.Request) {
	u := auth.FromContext(r.Context())
	v, err := premarket.Load(r.Context(), s.Q, u.ID, time.Now().In(s.Cfg.Location), aiConfigured())
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, v)
}
