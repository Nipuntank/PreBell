// Package httpx holds the small HTTP helpers every module shares: JSON in/out, the standard error
// responses, the signed-in user id, the cron secret check, and the pgtype/decimal converters the
// JSON views use. Module-specific error mapping stays in the module.
package httpx

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"prebell/api/internal/auth"
)

// WriteJSON writes v as JSON with the given status.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// WriteError writes {"error": msg}.
func WriteError(w http.ResponseWriter, status int, msg string) {
	WriteJSON(w, status, map[string]string{"error": msg})
}

// ReadJSON decodes a request body of at most 1 MiB; unknown fields are an error.
func ReadJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// Fail answers 500 {"error": "db error: …"}.
func Fail(w http.ResponseWriter, err error) {
	WriteError(w, http.StatusInternalServerError, "db error: "+err.Error())
}

// NotFoundOrFail answers 404 for pgx.ErrNoRows, else Fail.
func NotFoundOrFail(w http.ResponseWriter, err error) {
	if errors.Is(err, pgx.ErrNoRows) {
		WriteError(w, http.StatusNotFound, "not found")
		return
	}
	Fail(w, err)
}

// UserID is the signed-in user's id (routes under /api run behind auth.Middleware).
func UserID(r *http.Request) uuid.UUID { return auth.FromContext(r.Context()).ID }

// CronAuthorized checks the X-Cron-Secret header in constant time.
func CronAuthorized(r *http.Request, secret string) bool {
	return subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Cron-Secret")), []byte(secret)) == 1
}
