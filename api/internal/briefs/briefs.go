// Package briefs assembles and sends the morning (8:30 IST) and evening (16:00 IST) Telegram briefs
// from market data, the user's portfolio, brief_item sections (Phases 4–6) and digest alert_events.
package briefs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/shopspring/decimal"

	"prebell/api/internal/alerts"
	"prebell/api/internal/db"
	"prebell/api/internal/jobrun"
	"prebell/api/internal/portfoliodb"
	"prebell/api/internal/telegram"
)

const (
	Morning = "morning"
	Evening = "evening"
)

type Builder struct {
	Q   *db.Queries
	Loc *time.Location
	Cfg telegram.Config
}

// Brief is one built message; DigestIDs are alert_events it includes (marked briefed after sending).
type Brief struct {
	Kind      string
	Text      string
	DigestIDs []int64
	Markup    *telegram.InlineKeyboardMarkup
}

func pgDate(t time.Time) pgtype.Date { return pgtype.Date{Time: t, Valid: true} }

func dateOnly(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// KindFor: /brief before noon sends the morning brief, after noon the evening wrap.
func KindFor(now time.Time) string {
	if now.Hour() < 12 {
		return Morning
	}
	return Evening
}

var globalLabels = []struct{ Sym, Label string }{
	{"GIFTNIFTY", "GIFT Nifty"}, {"^DJI", "Dow"}, {"^IXIC", "Nasdaq"}, {"CL=F", "Crude"}, {"INR=X", "USD/INR"}, {"^TNX", "US 10Y"},
}

// Footer ends every brief.
const Footer = "For information only, not investment advice."

// Build assembles a brief for one user at now (IST). Layout (docs/telegram.md §8): emoji + bold title,
// italic date line, then blank-line separated sections with bold headers and "• " bullets.
func (b *Builder) Build(ctx context.Context, userID uuid.UUID, kind string, now time.Time) (*Brief, error) {
	now = now.In(b.Loc)
	today := dateOnly(now)
	out := &Brief{Kind: kind}
	var blocks []string
	if kind == Morning {
		blocks = append(blocks, telegram.Lines(telegram.Title("☀️", "Morning brief"), telegram.Subtitle(telegram.Day(now)+" · Before the 9:15 am open")))
		g, err := b.globalCues(ctx)
		if err != nil {
			return nil, err
		}
		blocks = append(blocks, telegram.Section(telegram.Header("🌍", "Global cues"), g...))
		ix, err := b.indexLines(ctx, []string{"NIFTY50", "SENSEX"})
		if err != nil {
			return nil, err
		}
		blocks = append(blocks, telegram.Section(telegram.Header("📈", "Last close"), ix...))
		ev, err := b.events(ctx, userID, now)
		if err != nil {
			return nil, err
		}
		blocks = append(blocks, ev)
	} else {
		blocks = append(blocks, telegram.Lines(telegram.Title("🌆", "Evening wrap"), telegram.Subtitle(telegram.Day(now)+" · After the close")))
		ix, err := b.indexLines(ctx, []string{"NIFTY50", "SENSEX", "BANKNIFTY"})
		if err != nil {
			return nil, err
		}
		blocks = append(blocks, telegram.Section(telegram.Header("📈", "Indices"), ix...))
		pf, err := b.portfolio(ctx, userID)
		if err != nil {
			return nil, err
		}
		blocks = append(blocks, pf)
	}
	items, err := b.Q.BriefItems(ctx, db.BriefItemsParams{BriefKind: kind, BriefDate: pgDate(today), UserID: pgtype.UUID{Bytes: userID, Valid: true}})
	if err != nil {
		return nil, err
	}
	blocks = append(blocks, sections(items))
	digest, err := b.Q.PendingDigest(ctx, db.PendingDigestParams{UserID: userID, Since: pgtype.Timestamptz{Time: now.Add(-36 * time.Hour), Valid: true}})
	if err != nil {
		return nil, err
	}
	if len(digest) > 0 {
		var ls []string
		for i, d := range digest {
			out.DigestIDs = append(out.DigestIDs, d.ID)
			if i < 12 {
				ls = append(ls, telegram.DigestLine(d.Kind, d.Message, d.Payload))
			}
		}
		if len(digest) > 12 {
			ls = append(ls, fmt.Sprintf("<i>… and %d more on the website</i>", len(digest)-12))
		}
		blocks = append(blocks, telegram.Section(telegram.Header("🔔", "Alerts for your brief"), ls...))
	}
	m, err := b.metals(ctx, now)
	if err != nil {
		return nil, err
	}
	blocks = append(blocks, telegram.Section(telegram.Header("🪙", "Gold & silver"), m...), telegram.Footer(Footer))
	out.Text = telegram.Blocks(blocks...)
	open := "/dashboard"
	if kind == Evening {
		open = "/portfolio"
	}
	out.Markup = telegram.Keyboard(b.Cfg, nil, open)
	return out, nil
}

func (b *Builder) globalCues(ctx context.Context) ([]string, error) {
	rows, err := b.Q.GlobalLatest(ctx)
	if err != nil {
		return nil, err
	}
	return GlobalBullets(rows), nil
}

// GlobalBullets: "🟢 <b>GIFT Nifty</b> ▲ +0.42%", "• USD/INR <b>84.12</b>", "• US 10Y <b>4.21%</b>" (fixed order).
func GlobalBullets(rows []db.GlobalQuote) []string {
	by := map[string]db.GlobalQuote{}
	for _, r := range rows {
		by[r.Symbol] = r
	}
	var out []string
	for _, g := range globalLabels {
		r, ok := by[g.Sym]
		if !ok {
			continue
		}
		switch {
		case g.Sym == "INR=X":
			out = append(out, telegram.Bullet(g.Label+" <b>"+r.Close.StringFixed(2)+"</b>"))
		case g.Sym == "^TNX":
			out = append(out, telegram.Bullet(g.Label+" <b>"+r.Close.StringFixed(2)+"%</b>"))
		case r.ChangePct.Valid:
			out = append(out, telegram.ChangeRow(g.Label, r.ChangePct.Decimal))
		}
	}
	return out
}

var indexLabel = map[string]string{"NIFTY50": "Nifty 50", "SENSEX": "Sensex", "BANKNIFTY": "Bank Nifty"}

// IndexLabel: "NIFTY50" → "Nifty 50".
func IndexLabel(code string) string {
	if l, ok := indexLabel[code]; ok {
		return l
	}
	return code
}

// IndexBullet: "🟢 <b>Nifty 50</b> ▲ +2.12% · 26,150.55" (+ " · note", e.g. "Live 11:42 am");
// "• <b>Nifty 50</b> 26,150.55" when the change is unknown.
func IndexBullet(label string, level decimal.Decimal, chg *decimal.Decimal, note string) string {
	if chg != nil {
		return telegram.ChangeRow(label, *chg, telegram.Num(level, 2), telegram.Escape(note))
	}
	s := "<b>" + telegram.Escape(label) + "</b> " + telegram.Num(level, 2)
	if note != "" {
		s += " · " + telegram.Escape(note)
	}
	return telegram.Bullet(s)
}

func (b *Builder) indexLines(ctx context.Context, codes []string) ([]string, error) {
	rows, err := b.Q.IndexLatest(ctx, codes)
	if err != nil {
		return nil, err
	}
	return FormatIndexLines(rows, codes), nil
}

// FormatIndexLines: one IndexBullet per code from the last two closes (or the stored change).
func FormatIndexLines(rows []db.IndexLatestRow, codes []string) []string {
	by := map[string][]db.IndexLatestRow{}
	for _, r := range rows {
		by[r.IndexCode] = append(by[r.IndexCode], r)
	}
	var out []string
	for _, c := range codes {
		rs := by[c]
		if len(rs) == 0 {
			continue
		}
		var chg *decimal.Decimal
		switch {
		case len(rs) > 1 && rs[1].Close.IsPositive():
			chg = telegram.PctChange(rs[0].Close, rs[1].Close)
		case rs[0].ChangePct.Valid:
			v := rs[0].ChangePct.Decimal
			chg = &v
		}
		out = append(out, IndexBullet(IndexLabel(c), rs[0].Close, chg, ""))
	}
	return out
}

// events: today's ex-dates for the user's stocks + filings since yesterday's close.
func (b *Builder) events(ctx context.Context, userID uuid.UUID, now time.Time) (string, error) {
	today := dateOnly(now)
	cas, err := b.Q.UserCorpActions(ctx, db.UserCorpActionsParams{UserID: userID, FromDate: pgDate(today), ToDate: pgDate(today.AddDate(0, 0, 3))})
	if err != nil {
		return "", err
	}
	since := time.Date(now.Year(), now.Month(), now.Day(), 15, 30, 0, 0, b.Loc).AddDate(0, 0, -1)
	fs, err := b.Q.UserFilings(ctx, db.UserFilingsParams{UserID: userID, Since: pgtype.Timestamptz{Time: since, Valid: true}})
	if err != nil {
		return "", err
	}
	var parts []string
	for _, c := range cas {
		sym := "?"
		if c.NseSymbol != nil {
			sym = *c.NseSymbol
		}
		s := telegram.Cap(strings.ReplaceAll(c.Kind, "_", " "))
		if c.Kind == "dividend" && c.AmountPerShare.Valid {
			s += " " + telegram.INR(c.AmountPerShare.Decimal, 2)
		}
		if c.Kind == "split" || c.Kind == "bonus" {
			if c.RatioFrom.Valid && c.RatioTo.Valid {
				s += " " + c.RatioFrom.Decimal.String() + ":" + c.RatioTo.Decimal.String()
			}
		}
		exd := dateOnly(c.ExDate.Time)
		if exd.Equal(today) {
			s += " · Ex-date today"
		} else {
			s += " · Ex-date " + telegram.Day(exd)
		}
		parts = append(parts, telegram.Bullet("<b>"+telegram.Escape(sym)+"</b> "+telegram.Escape(s)))
	}
	for _, f := range fs {
		sym := "?"
		if f.NseSymbol != nil {
			sym = *f.NseSymbol
		}
		parts = append(parts, telegram.Bullet("<b>"+telegram.Escape(sym)+"</b>: "+telegram.Escape(telegram.Clip(f.Subject, 90))))
	}
	return telegram.Section(telegram.Header("📌", "Your stocks"), parts...), nil
}

func (b *Builder) portfolio(ctx context.Context, userID uuid.UUID) (string, error) {
	ov, err := portfoliodb.BuildOverview(ctx, b.Q, userID, b.Loc)
	if err != nil {
		return "", err
	}
	if len(ov.Movers) == 0 && ov.Totals.Value.IsZero() {
		return "", nil
	}
	return PortfolioText(ov, "Your portfolio", ""), nil
}

// PortfolioText is shared by the evening wrap (a section, sub "") and /portfolio (a message with an
// italic subtitle):
//
//	💼 <b>Your portfolio</b>
//	• Value: <b>₹12,34,567</b> · Invested ₹10,00,000
//	🟢 <b>Day P&L</b> ▲ +₹2,345 (+0.19%)
//	🟢 <b>Total P&L</b> ▲ +₹2,34,567 (+23.46%)
//	• XIRR: 14.2%
//
//	📊 <b>Top movers</b>
//	🟢 <b>INFY</b> ▲ +3.10% · +₹1,234
func PortfolioText(ov *portfoliodb.Overview, heading, sub string) string {
	t := ov.Totals
	lines := []string{
		telegram.Bullet("Value: <b>" + telegram.INR(t.Value, 0) + "</b> · Invested " + telegram.INR(t.Invested, 0)),
		pnlRow("Day P&L", t.DayChange, t.DayChangePct),
		pnlRow("Total P&L", t.PnL, t.PnLPct),
	}
	if ov.XIRR != nil {
		lines = append(lines, telegram.Bullet("XIRR: "+strconv.FormatFloat(*ov.XIRR*100, 'f', 1, 64)+"%"))
	}
	var movers []string
	for _, m := range ov.Movers {
		name := m.Name
		if m.Symbol != nil {
			name = *m.Symbol
		}
		amt := ""
		if m.DayChange != nil {
			amt = telegram.SignedINR(*m.DayChange, 0)
		}
		if m.DayChangePct != nil {
			movers = append(movers, telegram.ChangeRow(telegram.Clip(name, 40), *m.DayChangePct, amt))
		} else {
			movers = append(movers, telegram.Bullet("<b>"+telegram.Escape(telegram.Clip(name, 40))+"</b> "+amt))
		}
	}
	head := telegram.Header("💼", heading)
	if sub != "" {
		return telegram.Blocks(telegram.Lines(head, telegram.Subtitle(sub)), strings.Join(lines, "\n"), telegram.Section(telegram.Header("📊", "Top movers"), movers...))
	}
	return telegram.Blocks(head+"\n"+strings.Join(lines, "\n"), telegram.Section(telegram.Header("📊", "Top movers"), movers...))
}

// pnlRow: "🟢 <b>Day P&L</b> ▲ +₹2,345 (+0.19%)" — the tone follows the rupee amount.
func pnlRow(label string, amt decimal.Decimal, pct *decimal.Decimal) string {
	a := amt.Round(0)
	chg := telegram.SignedINR(a, 0)
	if a.IsZero() {
		chg = telegram.INR(a, 0)
	}
	if pct != nil {
		chg += " (" + telegram.SignedPct(*pct) + ")"
	}
	return telegram.Row(telegram.ToneOf(a), label, chg)
}

var sectionIcon = map[string]string{"news": "📰", "market": "📈", "portfolio": "💼", "signals": "📡", "events": "📅"}

// sections renders brief_item rows: grouped by section, content.text (plain) per line. A line with a
// known direction leads with its tone (sectionLine); the rest are "• " bullets.
func sections(items []db.BriefItemsRow) string {
	if len(items) == 0 {
		return ""
	}
	order := []string{}
	by := map[string][]string{}
	for _, it := range items {
		var c map[string]any
		_ = json.Unmarshal(it.Content, &c)
		line := sectionLine(it.Section, c)
		if line == "" {
			continue
		}
		if _, ok := by[it.Section]; !ok {
			order = append(order, it.Section)
		}
		by[it.Section] = append(by[it.Section], line)
	}
	var blocks []string
	for _, s := range order {
		var ls []string
		for i, t := range by[s] {
			if i == 8 {
				ls = append(ls, fmt.Sprintf("<i>… and %d more</i>", len(by[s])-8))
				break
			}
			ls = append(ls, t)
		}
		blocks = append(blocks, telegram.Section(telegram.Header(sectionIcon[s], sectionTitle(s)), ls...))
	}
	return telegram.Blocks(blocks...)
}

// " — positive, medium (1–3%)[ · confidence 72/100]" at the end of an overnight-news item (impact.addBrief).
var newsToneRe = regexp.MustCompile(`^(.*) — (positive|negative|neutral|mixed), (.+?)(?: · confidence (\d{1,3})/100)?$`)

// sectionLine renders one brief_item (content: text, symbol, and for signals the new signal):
//
//	news     🔴 <b>PINELABS</b> ▼ Pine Labs faces ₹73.31 cr tax demand · <i>negative, medium (1–3%)</i> · 🎯 58/100 · 👉 HOLD
//	signals  🟢 <b>INFY</b> ▲ Hold → Buy (buy zone ₹1,500–₹1,560)
//	other    • <b>SYM</b>: text
func sectionLine(section string, c map[string]any) string {
	text, _ := c["text"].(string)
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	sym, _ := c["symbol"].(string)
	if section == "news" && sym != "" {
		if m := newsToneRe.FindStringSubmatch(text); m != nil {
			score, _ := strconv.Atoi(m[4])
			act, _ := c["action"].(string) // the recipient's What to do (impact.Advise)
			return telegram.Row(telegram.ToneOfWord(m[2]), sym, telegram.Escape(telegram.Rupees(m[1])),
				"<i>"+telegram.Escape(m[2]+", "+m[3])+"</i>", telegram.ConfidenceTag(score), telegram.ActionTag(act))
		}
	}
	if sig, _ := c["signal"].(string); section == "signals" && sym != "" && sig != "" {
		rest := strings.TrimSpace(strings.TrimPrefix(text, sym+":"))
		return telegram.Row(telegram.ToneOfWord(sig), sym, telegram.Escape(rest))
	}
	if sym != "" {
		rest := strings.TrimSpace(strings.TrimPrefix(text, sym+":"))
		if rest == text && strings.Contains(text, sym) { // the text already names the stock
			return telegram.Bullet(telegram.Escape(telegram.Cap(text)))
		}
		return telegram.Bullet("<b>" + telegram.Escape(sym) + "</b>: " + telegram.Escape(telegram.Cap(rest)))
	}
	return telegram.Bullet(telegram.Escape(telegram.Cap(text)))
}

func sectionTitle(s string) string {
	switch s {
	case "news":
		return "Overnight news"
	case "market":
		return "Market"
	case "portfolio":
		return "Portfolio"
	case "signals":
		return "Signals"
	case "events":
		return "Events"
	}
	if s == "" {
		return "Notes"
	}
	return strings.ToUpper(s[:1]) + strings.ReplaceAll(s[1:], "_", " ")
}

// MetalBullet: "🟢 <b>Gold 24K</b> ▲ +0.50% · ₹78,000 per 10 g".
func MetalBullet(label string, c alerts.MetalChange) string {
	return telegram.ChangeRow(label, c.ChangePct, telegram.INR(c.Rate, 0)+" per "+alerts.UnitLabel(c.Unit))
}

func (b *Builder) metals(ctx context.Context, now time.Time) ([]string, error) {
	rows, err := b.Q.MetalRecent(ctx, pgDate(now.AddDate(0, 0, -10)))
	if err != nil {
		return nil, err
	}
	ch := alerts.MetalChanges(rows)
	var out []string
	for _, m := range []struct{ k, l string }{{"gold_999", "Gold 24K"}, {"silver_999", "Silver"}} {
		if c, ok := ch[m.k]; ok {
			out = append(out, MetalBullet(m.l, c))
		}
	}
	return out, nil
}

// ---------- sending ----------

type Sender interface {
	SendLong(ctx context.Context, m telegram.OutMessage) ([]telegram.Message, error)
}

type Recipient struct {
	UserID uuid.UUID
	ChatID int64
}

// SendNow builds and sends a brief to one chat, logs it and marks its digest items briefed.
// dedupeKey "" = no dedupe (the /brief command).
func SendNow(ctx context.Context, b *Builder, s Sender, r Recipient, kind string, now time.Time, dedupeKey string) error {
	uid := pgtype.UUID{Bytes: r.UserID, Valid: true}
	chat := r.ChatID
	var logID int64
	if dedupeKey != "" {
		id, err := b.Q.ClaimDedupe(ctx, db.ClaimDedupeParams{UserID: uid, Kind: "brief", ChatID: &chat, DedupeKey: &dedupeKey})
		if errors.Is(err, pgx.ErrNoRows) {
			return errAlreadySent // no row = already claimed
		}
		if err != nil {
			return err
		}
		logID = id
	}
	br, err := b.Build(ctx, r.UserID, kind, now)
	if err != nil {
		if logID != 0 {
			_ = b.Q.ReleaseDedupe(ctx, logID)
		}
		return err
	}
	if err := alerts.Shared.Wait(ctx, chat); err != nil {
		return err
	}
	msgs, sendErr := s.SendLong(ctx, telegram.OutMessage{ChatID: chat, Text: br.Text, Markup: br.Markup})
	status, errText := "sent", (*string)(nil)
	if sendErr != nil {
		status = "failed"
		e := sendErr.Error()
		errText = &e
	}
	var pid *string
	if len(msgs) > 0 {
		v := strconv.FormatInt(msgs[len(msgs)-1].MessageID, 10)
		pid = &v
	}
	if logID != 0 {
		if sendErr != nil && !telegram.IsPermanent(sendErr) {
			_ = b.Q.ReleaseDedupe(ctx, logID) // let the next tick inside the window retry
		} else {
			_ = b.Q.FinishMessage(ctx, db.FinishMessageParams{ID: logID, Status: status, ProviderMessageID: pid, Error: errText})
		}
	} else {
		_, _ = b.Q.LogMessage(ctx, db.LogMessageParams{UserID: uid, Kind: "brief", Status: status, ChatID: &chat, ProviderMessageID: pid, Error: errText})
	}
	if sendErr != nil {
		return sendErr
	}
	if len(br.DigestIDs) > 0 {
		if err := b.Q.MarkBriefed(ctx, db.MarkBriefedParams{UserID: r.UserID, Ids: br.DigestIDs}); err != nil {
			return err
		}
	}
	return nil
}

var errAlreadySent = errors.New("brief already sent")

// SendDue sends the kind brief to every linked user who wants it (cron: 8:30 / 16:00 IST, trading days).
// Each user's brief is claimed with dedupe key brief:<kind>:<date>, so a repeated tick sends nothing.
func SendDue(ctx context.Context, b *Builder, s Sender, kind string, now time.Time) (int, map[string]any, error) {
	now = now.In(b.Loc)
	if s == nil {
		return 0, nil, jobrun.Skip("TELEGRAM_BOT_TOKEN not set")
	}
	users, err := b.Q.LinkedUsers(ctx)
	if err != nil {
		return 0, nil, err
	}
	ids := make([]uuid.UUID, len(users))
	for i, u := range users {
		ids[i] = u.ID
	}
	chans, err := b.Q.ChannelsForUsers(ctx, ids)
	if err != nil {
		return 0, nil, err
	}
	set := map[uuid.UUID]alerts.Settings{}
	for _, c := range chans {
		set[c.UserID] = alerts.SettingsFrom(c)
	}
	sent, skipped := 0, 0
	var errs []string
	for _, u := range users {
		st, ok := set[u.ID]
		if !ok {
			st = alerts.DefaultSettings()
		}
		if !st.Enabled || (kind == Morning && !st.MorningBrief) || (kind == Evening && !st.EveningBrief) {
			skipped++
			continue
		}
		key := "brief:" + kind + ":" + now.Format("2006-01-02")
		err := SendNow(ctx, b, s, Recipient{UserID: u.ID, ChatID: u.ChatID}, kind, now, key)
		switch {
		case errors.Is(err, errAlreadySent):
			skipped++
		case err != nil:
			errs = append(errs, err.Error())
		default:
			sent++
		}
	}
	sort.Strings(errs)
	detail := map[string]any{"kind": kind, "sent": sent, "skipped": skipped, "users": len(users)}
	if len(errs) > 0 {
		detail["errors"] = errs
		if sent == 0 {
			return 0, detail, fmt.Errorf("brief %s: %d failed: %s", kind, len(errs), errs[0])
		}
	}
	return sent, detail, nil
}
