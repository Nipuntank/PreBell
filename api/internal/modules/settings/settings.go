package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"prebell/api/internal/alerts"
	"prebell/api/internal/auth"
	"prebell/api/internal/db"
	"prebell/api/internal/httpx"
	telegramapi "prebell/api/internal/modules/telegram"
	"prebell/api/internal/telegram"
)

type channelView struct {
	Enabled         bool              `json:"enabled"`
	QuietFrom       string            `json:"quietFrom"` // "22:30"
	QuietTo         string            `json:"quietTo"`
	DailyCap        int               `json:"dailyCap"`
	MutedUntil      *time.Time        `json:"mutedUntil"`
	CriticalInQuiet bool              `json:"criticalInQuiet"`
	MorningBrief    bool              `json:"morningBrief"`
	EveningBrief    bool              `json:"eveningBrief"`
	Routing         map[string]string `json:"routing"`
}

type thresholdsView struct {
	HoldingNormalPct   float64 `json:"holdingNormalPct"`
	HoldingCriticalPct float64 `json:"holdingCriticalPct"`
	StarredPct         float64 `json:"starredPct"`
	PortfolioPct       float64 `json:"portfolioPct"`
	NavDropPct         float64 `json:"navDropPct"`
	MetalPct           float64 `json:"metalPct"`
}

type kindInfo struct {
	Kind     string `json:"kind"`
	Label    string `json:"label"`
	Severity string `json:"severity"` // default
}

var alertKinds = []kindInfo{
	{alerts.KindPriceMove, "Holding price move", "normal / critical"},
	{alerts.KindStarredMove, "Starred stock move", "normal"},
	{alerts.KindTargetPrice, "Target price hit", "critical"},
	{alerts.KindPortfolioMove, "Portfolio day move", "normal"},
	{alerts.KindNavDrop, "Mutual fund NAV drop", "normal"},
	{alerts.KindMetalMove, "Gold / silver move", "normal"},
	{alerts.KindWeek52, "52-week high / low", "digest"},
	{"news_impact", "News impact (Phase 4)", "by impact"},
	{"signal_change", "Signal change (Phase 5)", "normal"},
}

func hhmm(m int) string { return fmt.Sprintf("%02d:%02d", m/60, m%60) }

var timeRe = regexp.MustCompile(`^([01]\d|2[0-3]):([0-5]\d)$`)

func parseHHMM(s string) (int, bool) {
	m := timeRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, false
	}
	h, _ := strconv.Atoi(m[1])
	mm, _ := strconv.Atoi(m[2])
	return h*60 + mm, true
}

func (s *handlers) loadSettings(r *http.Request) (map[string]any, error) {
	ctx := r.Context()
	uid := auth.FromContext(ctx).ID
	if err := alerts.EnsureDefaults(ctx, s.Q, uid); err != nil {
		return nil, err
	}
	c, err := s.Q.GetChannel(ctx, uid)
	if err != nil {
		return nil, err
	}
	st := alerts.SettingsFrom(c)
	ch := channelView{Enabled: st.Enabled, QuietFrom: hhmm(st.QuietFrom), QuietTo: hhmm(st.QuietTo), DailyCap: st.DailyCap,
		MutedUntil: st.MutedUntil, CriticalInQuiet: st.CriticalInQuiet, MorningBrief: st.MorningBrief, EveningBrief: st.EveningBrief, Routing: st.Routing}
	rows, err := s.Q.ListRules(ctx, uid)
	if err != nil {
		return nil, err
	}
	th := thresholdsView{}
	enabled := map[string]bool{}
	for _, rr := range rows {
		if rr.InstrumentID != nil || rr.SchemeCode != nil {
			continue
		}
		rule := alerts.Rule{Kind: rr.Kind}
		_ = json.Unmarshal(rr.Params, &rule.Params)
		enabled[rr.Kind] = rr.Active
		switch rr.Kind {
		case alerts.KindPriceMove:
			th.HoldingNormalPct, th.HoldingCriticalPct = rule.Num("normal", 3), rule.Num("critical", 5)
		case alerts.KindStarredMove:
			th.StarredPct = rule.Num("pct", 5)
		case alerts.KindPortfolioMove:
			th.PortfolioPct = rule.Num("pct", 2)
		case alerts.KindNavDrop:
			th.NavDropPct = rule.Num("pct", 2)
		case alerts.KindMetalMove:
			th.MetalPct = rule.Num("pct", 1.5)
		}
	}
	tv, err := telegramapi.LinkStatus(r, s.Deps)
	if err != nil {
		return nil, err
	}
	return map[string]any{"telegram": tv, "channel": ch, "thresholds": th, "enabled": enabled, "kinds": alertKinds}, nil
}

func (s *handlers) getSettings(w http.ResponseWriter, r *http.Request) {
	out, err := s.loadSettings(r)
	if err != nil {
		httpx.NotFoundOrFail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

type settingsReq struct {
	Channel *struct {
		Enabled         *bool             `json:"enabled"`
		QuietFrom       *string           `json:"quietFrom"`
		QuietTo         *string           `json:"quietTo"`
		DailyCap        *int              `json:"dailyCap"`
		CriticalInQuiet *bool             `json:"criticalInQuiet"`
		MorningBrief    *bool             `json:"morningBrief"`
		EveningBrief    *bool             `json:"eveningBrief"`
		Routing         map[string]string `json:"routing"`
	} `json:"channel"`
	Thresholds *struct {
		HoldingNormalPct   *float64 `json:"holdingNormalPct"`
		HoldingCriticalPct *float64 `json:"holdingCriticalPct"`
		StarredPct         *float64 `json:"starredPct"`
		PortfolioPct       *float64 `json:"portfolioPct"`
		NavDropPct         *float64 `json:"navDropPct"`
		MetalPct           *float64 `json:"metalPct"`
	} `json:"thresholds"`
	Enabled map[string]bool `json:"enabled"`
}

func validPct(p *float64) bool { return p == nil || (*p >= 0.1 && *p <= 50) }

func (s *handlers) putSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.FromContext(ctx).ID
	var req settingsReq
	if err := httpx.ReadJSON(r, &req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid body")
		return
	}
	if err := alerts.EnsureDefaults(ctx, s.Q, uid); err != nil {
		httpx.NotFoundOrFail(w, err)
		return
	}
	if c := req.Channel; c != nil {
		cur, err := s.Q.GetChannel(ctx, uid)
		if err != nil {
			httpx.NotFoundOrFail(w, err)
			return
		}
		st := alerts.SettingsFrom(cur)
		if c.Enabled != nil {
			st.Enabled = *c.Enabled
		}
		if c.QuietFrom != nil {
			m, ok := parseHHMM(*c.QuietFrom)
			if !ok {
				httpx.WriteError(w, http.StatusBadRequest, "quietFrom must be HH:MM")
				return
			}
			st.QuietFrom = m
		}
		if c.QuietTo != nil {
			m, ok := parseHHMM(*c.QuietTo)
			if !ok {
				httpx.WriteError(w, http.StatusBadRequest, "quietTo must be HH:MM")
				return
			}
			st.QuietTo = m
		}
		if c.DailyCap != nil {
			if *c.DailyCap < 0 || *c.DailyCap > 200 {
				httpx.WriteError(w, http.StatusBadRequest, "dailyCap must be 0–200")
				return
			}
			st.DailyCap = *c.DailyCap
		}
		if c.CriticalInQuiet != nil {
			st.CriticalInQuiet = *c.CriticalInQuiet
		}
		if c.MorningBrief != nil {
			st.MorningBrief = *c.MorningBrief
		}
		if c.EveningBrief != nil {
			st.EveningBrief = *c.EveningBrief
		}
		if c.Routing != nil {
			routing := map[string]string{}
			for k, v := range c.Routing {
				if len(k) > 40 || (v != "instant" && v != "brief" && v != "off") {
					httpx.WriteError(w, http.StatusBadRequest, "routing values must be instant, brief or off")
					return
				}
				if v != "instant" {
					routing[k] = v
				}
			}
			st.Routing = routing
		}
		rb, _ := json.Marshal(st.Routing)
		if _, err := s.Q.UpdateChannel(ctx, db.UpdateChannelParams{UserID: uid, Enabled: st.Enabled, QuietFrom: alerts.MinToTime(st.QuietFrom),
			QuietTo: alerts.MinToTime(st.QuietTo), DailyCap: int32(st.DailyCap), CriticalInQuiet: st.CriticalInQuiet,
			MorningBrief: st.MorningBrief, EveningBrief: st.EveningBrief, Routing: rb}); err != nil {
			httpx.NotFoundOrFail(w, err)
			return
		}
	}
	// thresholds + on/off per default rule
	rows, err := s.Q.ListRules(ctx, uid)
	if err != nil {
		httpx.NotFoundOrFail(w, err)
		return
	}
	defaults := map[string]db.ListRulesRow{}
	for _, rr := range rows {
		if rr.InstrumentID == nil && rr.SchemeCode == nil {
			defaults[rr.Kind] = rr
		}
	}
	type upd struct {
		params map[string]any
		active bool
	}
	changes := map[string]*upd{}
	get := func(kind string) *upd {
		if u, ok := changes[kind]; ok {
			return u
		}
		rr := defaults[kind]
		u := &upd{params: map[string]any{}, active: rr.Active}
		_ = json.Unmarshal(rr.Params, &u.params)
		if u.params == nil {
			u.params = map[string]any{}
		}
		changes[kind] = u
		return u
	}
	if t := req.Thresholds; t != nil {
		for _, p := range []*float64{t.HoldingNormalPct, t.HoldingCriticalPct, t.StarredPct, t.PortfolioPct, t.NavDropPct, t.MetalPct} {
			if !validPct(p) {
				httpx.WriteError(w, http.StatusBadRequest, "thresholds must be between 0.1 and 50 (%)")
				return
			}
		}
		if t.HoldingNormalPct != nil || t.HoldingCriticalPct != nil {
			u := get(alerts.KindPriceMove)
			r := alerts.Rule{Params: u.params}
			n, c := r.Num("normal", 3), r.Num("critical", 5)
			if t.HoldingNormalPct != nil {
				n = *t.HoldingNormalPct
			}
			if t.HoldingCriticalPct != nil {
				c = *t.HoldingCriticalPct
			}
			if c <= n {
				httpx.WriteError(w, http.StatusBadRequest, "the critical move must be larger than the normal move")
				return
			}
			u.params["normal"], u.params["critical"] = n, c
		}
		set := func(kind string, v *float64) {
			if v != nil {
				get(kind).params["pct"] = *v
			}
		}
		set(alerts.KindStarredMove, t.StarredPct)
		set(alerts.KindPortfolioMove, t.PortfolioPct)
		set(alerts.KindNavDrop, t.NavDropPct)
		set(alerts.KindMetalMove, t.MetalPct)
	}
	for kind, on := range req.Enabled {
		if _, ok := defaults[kind]; !ok {
			httpx.WriteError(w, http.StatusBadRequest, "unknown alert kind "+kind)
			return
		}
		get(kind).active = on
	}
	for kind, u := range changes {
		pb, _ := json.Marshal(u.params)
		if err := s.Q.UpdateDefaultRule(ctx, db.UpdateDefaultRuleParams{UserID: uid, Kind: kind, Params: pb, Active: u.active}); err != nil {
			httpx.NotFoundOrFail(w, err)
			return
		}
	}
	s.getSettings(w, r)
}

func (s *handlers) mute(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.FromContext(ctx).ID
	var req struct {
		Minutes int `json:"minutes"` // 0 = unmute
	}
	if err := httpx.ReadJSON(r, &req); err != nil || req.Minutes < 0 || req.Minutes > 7*24*60 {
		httpx.WriteError(w, http.StatusBadRequest, "minutes must be 0–10080")
		return
	}
	if err := alerts.EnsureDefaults(ctx, s.Q, uid); err != nil {
		httpx.NotFoundOrFail(w, err)
		return
	}
	var until pgtype.Timestamptz
	if req.Minutes > 0 {
		until = pgtype.Timestamptz{Time: time.Now().Add(time.Duration(req.Minutes) * time.Minute), Valid: true}
	}
	if err := s.Q.SetMutedUntil(ctx, db.SetMutedUntilParams{UserID: uid, MutedUntil: until}); err != nil {
		httpx.NotFoundOrFail(w, err)
		return
	}
	var mu *time.Time
	if until.Valid {
		mu = &until.Time
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"mutedUntil": mu})
}

func (s *handlers) test(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.FromContext(ctx).ID
	b := telegramapi.Bot(s.Deps)
	if b.TG == nil {
		httpx.WriteError(w, http.StatusConflict, "The Telegram bot is not configured yet (TELEGRAM_BOT_TOKEN).")
		return
	}
	st, err := s.Q.LinkState(ctx, uid)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFoundOrFail(w, err)
		return
	}
	if st.TelegramChatID == nil {
		httpx.WriteError(w, http.StatusConflict, "Connect Telegram first.")
		return
	}
	chat := *st.TelegramChatID
	text := "✅ <b>Test message from PreBell</b>\nAlerts and briefs will arrive in this chat."
	msgs, sendErr := b.TG.SendLong(ctx, telegram.OutMessage{ChatID: chat, Text: text})
	status, errText := "sent", (*string)(nil)
	if sendErr != nil {
		status = "failed"
		e := sendErr.Error()
		errText = &e
	}
	var pid *string
	if len(msgs) > 0 {
		v := strconv.FormatInt(msgs[0].MessageID, 10)
		pid = &v
	}
	_, _ = s.Q.LogMessage(ctx, db.LogMessageParams{UserID: pgtype.UUID{Bytes: uid, Valid: true}, Kind: "system", Status: status, ChatID: &chat, ProviderMessageID: pid, Error: errText})
	if sendErr != nil {
		httpx.WriteError(w, http.StatusBadGateway, "Telegram did not accept the message: "+sendErr.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}
