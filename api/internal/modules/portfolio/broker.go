package portfolio

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"prebell/api/internal/broker"
	"prebell/api/internal/db"
	"prebell/api/internal/httpx"
)

type brokerView struct {
	Broker          string     `json:"broker"`
	Name            string     `json:"name"`
	Configured      bool       `json:"configured"`
	EncryptionReady bool       `json:"encryptionReady"`
	Status          string     `json:"status"` // not_configured | disconnected | connected | expired | error
	Message         string     `json:"message,omitempty"`
	TokenExpiresAt  *time.Time `json:"tokenExpiresAt"`
	LastSyncAt      *time.Time `json:"lastSyncAt"`
	LastError       *string    `json:"lastError"`
}

func brokerReady() (bool, string) {
	switch {
	case !env.angel.Configured():
		return false, "Angel One is not configured on this server. Add ANGEL_API_KEY (SmartAPI publisher app) and ANGEL_REDIRECT_URL to api/.env."
	case env.sealerErr != nil:
		return false, "Broker token encryption is not configured: " + env.sealerErr.Error()
	}
	return true, ""
}

func tsPtr(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time
	return &v
}

func (s *handlers) listBrokers(w http.ResponseWriter, r *http.Request) {
	rows, err := s.Q.ListBrokerConnections(r.Context(), httpx.UserID(r))
	if err != nil {
		fail(w, err)
		return
	}
	ready, msg := brokerReady()
	v := brokerView{Broker: "angel", Name: "Angel One", Configured: env.angel.Configured(), EncryptionReady: env.sealerErr == nil,
		Status: "disconnected", Message: msg}
	if !ready {
		v.Status = "not_configured"
	}
	for _, c := range rows {
		if c.Broker != "angel" {
			continue
		}
		if ready {
			v.Status = c.Status
			if c.Status == "connected" && c.TokenExpiresAt.Valid && c.TokenExpiresAt.Time.Before(time.Now()) {
				v.Status = "expired"
			}
		}
		v.TokenExpiresAt, v.LastSyncAt, v.LastError = tsPtr(c.TokenExpiresAt), tsPtr(c.LastSyncAt), c.LastError
	}
	httpx.WriteJSON(w, http.StatusOK, []brokerView{v})
}

func brokerParam(r *http.Request) (string, error) {
	b := chi.URLParam(r, "broker")
	if b != "angel" {
		return "", notFound("broker")
	}
	return b, nil
}

func notConfigured(msg string) error {
	return &apiError{status: http.StatusServiceUnavailable, code: "not_configured", msg: msg}
}

// state = base64(user|unix|hmac) so the callback can only bind tokens to the user who started the login.
func brokerState(user string, ts int64) string {
	mac := hmac.New(sha256.New, []byte(os.Getenv("TOKEN_ENC_KEY")+"|broker-state"))
	mac.Write([]byte(user + "|" + strconv.FormatInt(ts, 10)))
	raw := user + "|" + strconv.FormatInt(ts, 10) + "|" + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func checkState(state, user string) bool {
	raw, err := base64.RawURLEncoding.DecodeString(state)
	if err != nil {
		return false
	}
	parts := strings.Split(string(raw), "|")
	if len(parts) != 3 || parts[0] != user {
		return false
	}
	ts, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || time.Since(time.Unix(ts, 0)) > 15*time.Minute {
		return false
	}
	return hmac.Equal([]byte(brokerState(user, ts)), []byte(state))
}

func (s *handlers) brokerConnect(w http.ResponseWriter, r *http.Request) {
	if _, err := brokerParam(r); err != nil {
		fail(w, err)
		return
	}
	if ok, msg := brokerReady(); !ok {
		fail(w, notConfigured(msg))
		return
	}
	state := brokerState(httpx.UserID(r).String(), time.Now().Unix())
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"authUrl": env.angel.AuthURL(state), "state": state})
}

type callbackReq struct {
	State        string `json:"state"`
	AuthToken    string `json:"authToken"`
	RefreshToken string `json:"refreshToken"`
	FeedToken    string `json:"feedToken"`
}

// brokerCallback receives the tokens Angel One appended to the redirect (the web app forwards them).
func (s *handlers) brokerCallback(w http.ResponseWriter, r *http.Request) {
	b, err := brokerParam(r)
	if err != nil {
		fail(w, err)
		return
	}
	if ok, msg := brokerReady(); !ok {
		fail(w, notConfigured(msg))
		return
	}
	var req callbackReq
	if err := decodeBody(r, &req); err != nil {
		fail(w, err)
		return
	}
	user := httpx.UserID(r)
	if !checkState(req.State, user.String()) {
		fail(w, badRequest("login session expired or does not belong to you — start Connect again"))
		return
	}
	if strings.TrimSpace(req.AuthToken) == "" {
		fail(w, badRequest("authToken missing"))
		return
	}
	tok, _ := json.Marshal(broker.Tokens{AccessToken: req.AuthToken, RefreshToken: req.RefreshToken, FeedToken: req.FeedToken, ObtainedAt: time.Now()})
	ct, err := env.sealer.Seal(tok, user.String())
	if err != nil {
		fail(w, err)
		return
	}
	// SmartAPI sessions end at the next 5 AM IST.
	now := time.Now().In(s.Cfg.Location)
	exp := time.Date(now.Year(), now.Month(), now.Day(), 5, 0, 0, 0, s.Cfg.Location)
	if !exp.After(now) {
		exp = exp.AddDate(0, 0, 1)
	}
	row, err := s.Q.UpsertBrokerConnection(r.Context(), db.UpsertBrokerConnectionParams{UserID: user, Broker: b, Status: "connected",
		TokenEncrypted: ct, TokenExpiresAt: pgtype.Timestamptz{Time: exp, Valid: true}})
	if err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"broker": row.Broker, "status": row.Status, "tokenExpiresAt": exp})
}

// brokerSync pulls holdings and turns them into an import preview (the user confirms like a file import).
func (s *handlers) brokerSync(w http.ResponseWriter, r *http.Request) {
	b, err := brokerParam(r)
	if err != nil {
		fail(w, err)
		return
	}
	if ok, msg := brokerReady(); !ok {
		fail(w, notConfigured(msg))
		return
	}
	user := httpx.UserID(r)
	ctx := r.Context()
	c, err := s.Q.GetBrokerConnection(ctx, db.GetBrokerConnectionParams{UserID: user, Broker: b})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && len(c.TokenEncrypted) == 0) {
		fail(w, conflict("not_connected", "connect Angel One first"))
		return
	} else if err != nil {
		fail(w, err)
		return
	}
	pt, err := env.sealer.Open(c.TokenEncrypted, user.String())
	if err != nil {
		fail(w, conflict("reconnect", "stored broker session can't be read — reconnect"))
		return
	}
	var tok broker.Tokens
	_ = json.Unmarshal(pt, &tok)
	hs, err := env.angelAPI.Holdings(ctx, tok)
	if err != nil {
		status, msg := "error", "holdings sync failed"
		if errors.Is(err, broker.ErrTokenExpired) {
			status, msg = "expired", broker.ErrTokenExpired.Error()
		}
		_ = s.Q.SetBrokerSynced(ctx, db.SetBrokerSyncedParams{UserID: user, Broker: b, Status: status, LastError: &msg})
		fail(w, conflict(status, msg))
		return
	}
	p := broker.HoldingsToPreview("broker_angel", "angel", "Angel One", hs, func(isin, sym string) broker.Match {
		var m broker.Match
		if isin != "" {
			if row, err := s.Q.InstrumentByISIN(ctx, &isin); err == nil {
				id := row.ID
				return broker.Match{InstrumentID: &id, Name: row.Name}
			}
			if row, err := s.Q.SchemeByISIN(ctx, &isin); err == nil {
				sc := row.SchemeCode
				return broker.Match{SchemeCode: &sc, Name: row.Name}
			}
		}
		if sym != "" {
			if row, err := s.Q.InstrumentBySymbol(ctx, sym); err == nil {
				id := row.ID
				return broker.Match{InstrumentID: &id, Name: row.Name}
			}
		}
		return m
	}, s.today())
	body, _ := json.Marshal(p)
	label := "Angel One"
	job, err := s.Q.CreateImportJob(ctx, db.CreateImportJobParams{UserID: user, Source: "broker_angel", AccountLabel: &label})
	if err != nil {
		fail(w, err)
		return
	}
	if err := s.Q.SetImportPreview(ctx, db.SetImportPreviewParams{ID: job.ID, UserID: user, Preview: body}); err != nil {
		fail(w, err)
		return
	}
	_ = s.Q.SetBrokerSynced(ctx, db.SetBrokerSyncedParams{UserID: user, Broker: b, Status: "connected"})
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"importId": job.ID, "rows": len(p.Rows)})
}

func (s *handlers) brokerDisconnect(w http.ResponseWriter, r *http.Request) {
	b, err := brokerParam(r)
	if err != nil {
		fail(w, err)
		return
	}
	if _, err := s.Q.DeleteBrokerConnection(r.Context(), db.DeleteBrokerConnectionParams{UserID: httpx.UserID(r), Broker: b}); err != nil {
		fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"broker": b, "status": "disconnected"})
}
