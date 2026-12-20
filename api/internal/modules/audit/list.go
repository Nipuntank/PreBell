package audit

import (
	"net/http"

	auditlog "prebell/api/internal/audit"
	"prebell/api/internal/httpx"
)

// list answers one page of the caller's Activity log, newest first. A bad filter answers 400 {"error"}.
func (s *handlers) list(w http.ResponseWriter, r *http.Request) {
	p, err := auditlog.ParseQuery(r.URL.Query(), httpx.UserID(r), s.Cfg.Location)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	page, err := auditlog.List(r.Context(), s.Q, p)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, page)
}
