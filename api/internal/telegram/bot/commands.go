package bot

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/shopspring/decimal"

	"prebell/api/internal/alerts"
	"prebell/api/internal/briefs"
	"prebell/api/internal/db"
	"prebell/api/internal/portfoliodb"
	"prebell/api/internal/premarket"
	"prebell/api/internal/telegram"
)

func (b *Bot) handleCommand(ctx context.Context, s session, cmd, arg string) error {
	if cmd == "start" {
		return b.cmdStart(ctx, s, arg)
	}
	if cmd == "help" && s.user == nil {
		return b.notAuthorised(ctx, s)
	}
	if s.user == nil {
		return b.notAuthorised(ctx, s)
	}
	switch cmd {
	case "help":
		return b.reply(ctx, s, helpText(), nil)
	case "portfolio":
		return b.cmdPortfolio(ctx, s)
	case "mf":
		return b.cmdMF(ctx, s)
	case "quote":
		return b.cmdQuote(ctx, s, arg)
	case "more":
		if arg == "" {
			return b.reply(ctx, s, "Usage: /more INFY", nil)
		}
		return b.askAgent(ctx, s, "Give me a full analysis of "+strings.ToUpper(arg)+".")
	case "star":
		return b.cmdStar(ctx, s, arg)
	case "unstar":
		return b.cmdUnstar(ctx, s, arg)
	case "starred":
		return b.cmdStarred(ctx, s)
	case "gold":
		return b.cmdGold(ctx, s)
	case "nifty":
		return b.cmdNifty(ctx, s)
	case "market":
		return b.cmdMarket(ctx, s)
	case "holidays":
		return b.cmdHolidays(ctx, s)
	case "brief":
		return b.cmdBrief(ctx, s)
	case "premarket":
		return b.cmdPremarket(ctx, s)
	case "mute":
		return b.cmdMute(ctx, s, arg)
	case "unmute":
		return b.cmdUnmute(ctx, s)
	case "settings":
		return b.cmdSettings(ctx, s)
	case "stop":
		return b.cmdStop(ctx, s)
	}
	return b.reply(ctx, s, "Unknown command. Send /help for the list.", nil)
}

func helpText() string {
	var sb strings.Builder
	for _, c := range telegram.Commands {
		sb.WriteString("/" + c.Command + " — " + telegram.Escape(c.Description) + "\n")
	}
	return telegram.Blocks(
		telegram.Lines(telegram.Title("🤖", "PreBell commands"), telegram.Subtitle("Tap a command or type it")),
		sb.String(),
		"💬 Any other message goes to the AI agent.",
	)
}

func (b *Bot) cmdStart(ctx context.Context, s session, code string) error {
	if code == "" {
		if s.user != nil {
			return b.reply(ctx, s, "👋 You're connected. Send /help for commands.", nil)
		}
		return b.notAuthorised(ctx, s)
	}
	uid, err := Link(ctx, b.Q, code, s.chatID, b.now())
	if errors.Is(err, ErrBadCode) {
		return b.reply(ctx, s, "That link has expired or was already used. Create a new one in <b>Settings → Connect Telegram</b>.", nil)
	}
	if err != nil {
		return err
	}
	u, err := b.Q.UserByChatID(ctx, &s.chatID)
	if err == nil {
		s.user = &u
	}
	name := ""
	if s.user != nil && s.user.DisplayName != "" {
		name = ", " + telegram.Escape(s.user.DisplayName)
	}
	_ = uid // linked; defaults ensured in Link
	return b.reply(ctx, s, "✅ Connected"+name+". You'll get alerts and briefs here.\nSend /help for commands, or just ask a question.", nil)
}

func (b *Bot) cmdStop(ctx context.Context, s session) error {
	if _, err := b.Q.UnlinkUser(ctx, s.user.ID); err != nil {
		return err
	}
	err := b.reply(ctx, s, "👋 Disconnected. You won't get alerts here any more. Reconnect from Settings on the website.", nil)
	return err
}

func (b *Bot) webButton(text, path string) *telegram.InlineKeyboardMarkup {
	return telegram.Keyboard(b.Cfg, []telegram.Button{{Text: text, Action: "url:" + path}}, "")
}

func (b *Bot) cmdPortfolio(ctx context.Context, s session) error {
	ov, err := portfoliodb.BuildOverview(ctx, b.Q, s.user.ID, b.Loc)
	if err != nil {
		return err
	}
	if ov.Counts["stocks"]+ov.Counts["mf"]+ov.Counts["assets"] == 0 {
		return b.reply(ctx, s, "💼 Your portfolio is empty. Add holdings on the website (Portfolio → Add).", b.webButton("Add holdings", "/portfolio"))
	}
	now := b.now()
	text := briefs.PortfolioText(ov, "Portfolio", telegram.Day(now)+" · "+telegram.Clock(now))
	text += "\n\n" + telegram.Subtitle(plural(ov.Counts["stocks"], "stock")+" · "+plural(ov.Counts["mf"], "fund")+" · "+
		plural(ov.Counts["assets"], "other holding"))
	return b.reply(ctx, s, text, b.webButton("Open portfolio", "/portfolio"))
}

func (b *Bot) cmdMF(ctx context.Context, s session) error {
	hs, err := portfoliodb.LoadHoldings(ctx, b.Q, s.user.ID, b.Loc)
	if err != nil {
		return err
	}
	var funds []string
	total, inv, day := decimal.Zero, decimal.Zero, decimal.Zero
	hasDay := false
	for _, h := range hs {
		if h.AssetType != "mf" {
			continue
		}
		total, inv = total.Add(h.Value), inv.Add(h.Invested)
		line := "• <b>" + telegram.Escape(shorten(h.Name, 44)) + "</b>\n   " + telegram.INR(h.Value, 0)
		if h.PnLPct != nil {
			line += " · " + telegram.MoveINR(h.PnL, 0) + " (" + telegram.Pct(h.PnLPct.Round(2)) + ")"
		}
		if h.DayChange != nil {
			day, hasDay = day.Add(*h.DayChange), true
		}
		if h.MF != nil && h.MF.NAVDate != nil {
			if t, err := time.Parse("2006-01-02", *h.MF.NAVDate); err == nil {
				line += " · NAV " + t.Format("2 Jan")
			}
		}
		funds = append(funds, line)
	}
	if len(funds) == 0 {
		return b.reply(ctx, s, "🏦 You have no mutual funds yet. Import a CAS or add one on the website.", b.webButton("Mutual funds", "/mutual-funds"))
	}
	now := b.now()
	summary := []string{
		"💰 Value: <b>" + telegram.INR(total, 0) + "</b> · Invested " + telegram.INR(inv, 0),
		"📊 Total P&amp;L: " + telegram.MoveINRPct(total.Sub(inv), telegram.PctChange(total, inv), 0),
	}
	if hasDay {
		summary = append(summary, "📅 Day: "+telegram.MoveINRPct(day, nil, 0))
	}
	text := telegram.Blocks(
		telegram.Lines(telegram.Title("🏦", "Mutual funds"), telegram.Subtitle(plural(len(funds), "fund")+" · "+telegram.Day(now)+" · "+telegram.Clock(now))),
		strings.Join(summary, "\n"),
		strings.Join(funds, "\n"),
	)
	return b.reply(ctx, s, text, b.webButton("Open funds", "/mutual-funds"))
}

// plural: "1 fund", "3 funds".
func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func shorten(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

var symRe = regexp.MustCompile(`^[A-Z0-9&\-_.]{1,20}$`)

// instrument resolves "INFY" (NSE symbol or index code).
func (b *Bot) instrument(ctx context.Context, arg string) (*db.Instrument, string, error) {
	sym := strings.ToUpper(strings.TrimSpace(arg))
	if !symRe.MatchString(sym) {
		return nil, sym, nil
	}
	in, err := b.Q.GetInstrumentBySymbol(ctx, sym)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, sym, nil
	}
	if err != nil {
		return nil, sym, err
	}
	return &in, sym, nil
}

func (b *Bot) cmdQuote(ctx context.Context, s session, arg string) error {
	if arg == "" {
		return b.reply(ctx, s, "Usage: /quote INFY", nil)
	}
	in, sym, err := b.instrument(ctx, arg)
	if err != nil {
		return err
	}
	if in == nil {
		return b.reply(ctx, s, "I couldn't find <b>"+telegram.Escape(sym)+"</b>. Use the NSE symbol, e.g. /quote INFY.", nil)
	}
	text, err := b.quoteText(ctx, in)
	if err != nil {
		return err
	}
	starred := false
	if _, err := b.Q.GetStarForInstrument(ctx, db.GetStarForInstrumentParams{UserID: s.user.ID, InstrumentID: &in.ID}); err == nil {
		starred = true
	}
	code := sym
	if in.NseSymbol != nil {
		code = *in.NseSymbol
	}
	btns := []telegram.Button{{Text: "Full analysis", Action: "more:" + code}, {Text: "Open on website", Action: "url:/company/" + code}}
	if starred {
		btns = append(btns, telegram.Button{Text: "Unstar", Action: "unstar:" + code})
	} else if in.Kind != "index" {
		btns = append(btns, telegram.Button{Text: "⭐ Star", Action: "star:" + code})
	}
	return b.reply(ctx, s, text, telegram.Keyboard(b.Cfg, btns, ""))
}

func (b *Bot) quoteText(ctx context.Context, in *db.Instrument) (string, error) {
	code := ""
	if in.NseSymbol != nil {
		code = *in.NseSymbol
	}
	today := b.now().Format("2006-01-02")
	q, qerr := b.Q.GetQuoteLatest(ctx, in.ID)
	st, serr := b.Q.GetInstrumentStat(ctx, in.ID)
	if qerr != nil && !errors.Is(qerr, pgx.ErrNoRows) {
		return "", qerr
	}
	if serr != nil && !errors.Is(serr, pgx.ErrNoRows) {
		return "", serr
	}
	title := code
	if title == "" {
		title = in.Name
	}
	head, sub, price := "📊 <b>"+telegram.Escape(title)+"</b>", "", "No price yet."
	var lines []string
	// quoteHead: "🟢 <b>INFY</b> ▲ +1.20% · ₹1,234.00" (or "📊 <b>INFY</b> · ₹1,234.00" without a change).
	quoteHead := func(p decimal.Decimal, chg decimal.NullDecimal) {
		price = ""
		if chg.Valid {
			head = telegram.ChangeRow(title, chg.Decimal, "<b>"+telegram.INR(p, 2)+"</b>")
		} else {
			head += " · <b>" + telegram.INR(p, 2) + "</b>"
		}
	}
	switch {
	case qerr == nil && q.QuotedAt.Valid && q.QuotedAt.Time.In(b.Loc).Format("2006-01-02") == today:
		quoteHead(q.Ltp, q.ChangePct)
		sub = "Live · " + telegram.Clock(q.QuotedAt.Time.In(b.Loc))
		if q.DayLow.Valid && q.DayHigh.Valid {
			lines = append(lines, telegram.Bullet("Day range "+telegram.INR(q.DayLow.Decimal, 2)+" – "+telegram.INR(q.DayHigh.Decimal, 2)))
		}
	case serr == nil:
		quoteHead(st.Close, st.ChangePct)
		sub = "Close · " + telegram.Day(st.TradeDate.Time)
	}
	if serr == nil && st.Low52w.Valid && st.High52w.Valid {
		lines = append(lines, telegram.Bullet("52-week "+telegram.INR(st.Low52w.Decimal, 2)+" – "+telegram.INR(st.High52w.Decimal, 2)))
	}
	if code != "" && in.Name != "" {
		sub = strings.TrimSuffix(in.Name+" · "+sub, " · ")
	}
	return telegram.Blocks(
		telegram.Lines(head, telegram.Subtitle(sub)),
		telegram.Lines(append([]string{price}, lines...)...),
	), nil
}

func (b *Bot) star(ctx context.Context, s session, arg string) (string, error) {
	in, sym, err := b.instrument(ctx, arg)
	if err != nil {
		return "", err
	}
	if in == nil || in.Kind == "index" {
		return "I couldn't find <b>" + telegram.Escape(sym) + "</b>.", nil
	}
	if _, err := b.Q.GetStarForInstrument(ctx, db.GetStarForInstrumentParams{UserID: s.user.ID, InstrumentID: &in.ID}); err == nil {
		return "⭐ " + telegram.Escape(sym) + " is already on your review list.", nil
	}
	if _, err := b.Q.UpsertStarInstrument(ctx, db.UpsertStarInstrumentParams{UserID: s.user.ID, InstrumentID: &in.ID}); err != nil {
		return "", err
	}
	if err := alerts.EnsureDefaults(ctx, b.Q, s.user.ID); err != nil {
		return "", err
	}
	return "⭐ Added " + telegram.Escape(sym) + " to your review list.", nil
}

func (b *Bot) unstar(ctx context.Context, s session, arg string) (string, error) {
	in, sym, err := b.instrument(ctx, arg)
	if err != nil {
		return "", err
	}
	if in == nil {
		return "I couldn't find <b>" + telegram.Escape(sym) + "</b>.", nil
	}
	st, err := b.Q.GetStarForInstrument(ctx, db.GetStarForInstrumentParams{UserID: s.user.ID, InstrumentID: &in.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return telegram.Escape(sym) + " is not on your review list.", nil
	}
	if err != nil {
		return "", err
	}
	if _, err := b.Q.DeleteStar(ctx, db.DeleteStarParams{ID: st.ID, UserID: s.user.ID}); err != nil {
		return "", err
	}
	return "Removed " + telegram.Escape(sym) + " from your review list.", nil
}

func (b *Bot) cmdStar(ctx context.Context, s session, arg string) error {
	if arg == "" {
		return b.reply(ctx, s, "Usage: /star INFY", nil)
	}
	t, err := b.star(ctx, s, arg)
	if err != nil {
		return err
	}
	return b.reply(ctx, s, t, nil)
}

func (b *Bot) cmdUnstar(ctx context.Context, s session, arg string) error {
	if arg == "" {
		return b.reply(ctx, s, "Usage: /unstar INFY", nil)
	}
	t, err := b.unstar(ctx, s, arg)
	if err != nil {
		return err
	}
	return b.reply(ctx, s, t, nil)
}

func (b *Bot) cmdStarred(ctx context.Context, s session) error {
	rows, err := b.Q.ListStars(ctx, s.user.ID)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return b.reply(ctx, s, "⭐ Your review list is empty. Add a stock with /star INFY.", nil)
	}
	today := b.now().Format("2006-01-02")
	var lines []string
	for i, r := range rows {
		if i == 30 {
			lines = append(lines, fmt.Sprintf("<i>… and %d more on the website</i>", len(rows)-30))
			break
		}
		name := ""
		switch {
		case r.NseSymbol != nil:
			name = *r.NseSymbol
		case r.SchemeName != nil:
			name = shorten(*r.SchemeName, 36)
		}
		line := "<b>" + telegram.Escape(name) + "</b>"
		var price *decimal.Decimal
		var chg decimal.NullDecimal
		switch {
		case r.Ltp.Valid && r.QuotedAt.Valid && r.QuotedAt.Time.In(b.Loc).Format("2006-01-02") == today:
			p := r.Ltp.Decimal
			price, chg = &p, r.QChangePct
			line += " " + telegram.INR(p, 2)
		case r.Close.Valid:
			p := r.Close.Decimal
			price, chg = &p, r.ChangePct
			line += " " + telegram.INR(p, 2)
		case r.LatestNav.Valid:
			line += " · NAV " + r.LatestNav.Decimal.StringFixed(2)
		}
		tone := chg.Valid && price != nil
		if tone { // "🟢 <b>INFY</b> ▲ +1.20% · ₹1,234.00"
			line = telegram.ChangeRow(name, chg.Decimal, telegram.INR(*price, 2))
		}
		if r.TargetPrice.Valid {
			line += " · 🎯 Target " + telegram.INR(r.TargetPrice.Decimal, 2)
			if price != nil {
				if gap := telegram.PctChange(r.TargetPrice.Decimal, *price); gap != nil {
					line += " (" + telegram.Pct(*gap) + ")"
				}
			}
		}
		if !tone {
			line = telegram.Bullet(line)
		}
		lines = append(lines, line)
	}
	now := b.now()
	text := telegram.Blocks(
		telegram.Lines(telegram.Title("⭐", fmt.Sprintf("Review list · %d", len(rows))), telegram.Subtitle("Live or last close · "+telegram.Day(now)+" · "+telegram.Clock(now))),
		strings.Join(lines, "\n"),
	)
	return b.reply(ctx, s, text, b.webButton("Open review list", "/starred"))
}

func (b *Bot) cmdGold(ctx context.Context, s session) error {
	rows, err := b.Q.MetalRecent(ctx, pgtype.Date{Time: b.now().AddDate(0, 0, -10), Valid: true})
	if err != nil {
		return err
	}
	ch := alerts.MetalChanges(rows)
	labels := []struct{ k, l string }{{"gold_999", "Gold 24K (999)"}, {"gold_916", "Gold 22K (916)"}, {"silver_999", "Silver 999"}}
	var lines []string
	sub := "IBJA rates"
	for _, m := range labels {
		c, ok := ch[m.k]
		if !ok {
			continue
		}
		if len(lines) == 0 {
			sub += " · " + telegram.Day(c.Date) + " · " + strings.ToUpper(c.Session)
		}
		lines = append(lines, briefs.MetalBullet(m.l, c))
	}
	if len(lines) == 0 {
		return b.reply(ctx, s, "🪙 No gold or silver rates yet.", nil)
	}
	text := telegram.Blocks(telegram.Lines(telegram.Title("🪙", "Gold & silver"), telegram.Subtitle(sub)), strings.Join(lines, "\n"))
	return b.reply(ctx, s, text, b.webButton("Gold & silver", "/metals"))
}

var niftyCodes = []string{"NIFTY50", "SENSEX", "BANKNIFTY"}

// indexText prefers today's live index quotes (Angel One), else the last two closes.
func (b *Bot) indexText(ctx context.Context) (string, error) {
	rows, err := b.Q.IndexLatest(ctx, niftyCodes)
	if err != nil {
		return "", err
	}
	insts, err := b.Q.IndexInstruments(ctx)
	if err != nil {
		return "", err
	}
	ids := []int64{}
	codeByID := map[int64]string{}
	for _, in := range insts {
		ids = append(ids, in.ID)
		codeByID[in.ID] = in.IndexCode
	}
	qs, err := b.Q.QuotesForInstruments(ctx, ids)
	if err != nil {
		return "", err
	}
	today := b.now().Format("2006-01-02")
	live := map[string]db.QuoteLatest{}
	for _, q := range qs {
		if q.QuotedAt.Valid && q.QuotedAt.Time.In(b.Loc).Format("2006-01-02") == today {
			live[codeByID[q.InstrumentID]] = q
		}
	}
	by := map[string][]db.IndexLatestRow{}
	for _, r := range rows {
		by[r.IndexCode] = append(by[r.IndexCode], r)
	}
	var lines []string
	for _, c := range niftyCodes {
		if q, ok := live[c]; ok {
			var chg *decimal.Decimal
			if q.ChangePct.Valid {
				chg = &q.ChangePct.Decimal
			}
			lines = append(lines, briefs.IndexBullet(briefs.IndexLabel(c), q.Ltp, chg, "Live "+telegram.Clock(q.QuotedAt.Time.In(b.Loc))))
			continue
		}
		rs := by[c]
		if len(rs) == 0 {
			continue
		}
		var chg *decimal.Decimal
		if len(rs) > 1 {
			chg = telegram.PctChange(rs[0].Close, rs[1].Close)
		}
		lines = append(lines, briefs.IndexBullet(briefs.IndexLabel(c), rs[0].Close, chg, "Close "+rs[0].TradeDate.Time.Format("2 Jan")))
	}
	return strings.Join(lines, "\n"), nil
}

func (b *Bot) cmdNifty(ctx context.Context, s session) error {
	t, err := b.indexText(ctx)
	if err != nil {
		return err
	}
	if t == "" {
		t = "No index data yet."
	}
	now := b.now()
	return b.reply(ctx, s, telegram.Blocks(telegram.Lines(telegram.Title("📈", "Indices"), telegram.Subtitle(telegram.Day(now)+" · "+telegram.Clock(now))), t), nil)
}

func (b *Bot) cmdMarket(ctx context.Context, s session) error {
	t, err := b.MarketText(ctx)
	if err != nil {
		return err
	}
	return b.reply(ctx, s, t, nil)
}

// MarketText is the /market reply:
//
//	🏛 <b>Market closed</b>
//	<i>Fri, 4 Dec · 1:55 am</i>
//
//	📈 <b>Indices</b>
//	• Nifty 50 <b>26,150.55</b> · 🟢 ▲ +0.42% · Close 3 Dec
//
//	🌍 <b>Global cues</b>
//	• GIFT Nifty 🟢 ▲ +0.20%
//
//	📅 Next holiday: <b>Christmas</b> · Fri, 25 Dec
func (b *Bot) MarketText(ctx context.Context) (string, error) {
	now := b.now()
	st, err := b.Cal.Status(ctx, now)
	if err != nil {
		return "", err
	}
	icon, title, sub := "🏛", "Market closed", telegram.Day(now)+" · "+telegram.Clock(now)
	switch st.State {
	case "open":
		icon, title = "🟢", "Market open"
		if st.ClosesAt != nil {
			sub += " · Closes " + telegram.Clock(*st.ClosesAt)
		}
	case "pre_open":
		icon, title = "🟡", "Pre-open session"
	case "holiday":
		title = telegram.Cap(st.Label)
	}
	if st.State != "open" && st.State != "pre_open" && !st.NextOpen.IsZero() {
		if st.NextOpen.Format("2006-01-02") == now.Format("2006-01-02") {
			sub += " · Opens " + telegram.Clock(st.NextOpen)
		} else {
			sub += " · Opens " + telegram.Day(st.NextOpen) + ", " + telegram.Clock(st.NextOpen)
		}
	}
	blocks := []string{telegram.Lines(telegram.Title(icon, title), telegram.Subtitle(sub))}
	ix, err := b.indexText(ctx)
	if err != nil {
		return "", err
	}
	if ix != "" {
		blocks = append(blocks, telegram.Header("📈", "Indices")+"\n"+ix)
	}
	if rows, err := b.Q.GlobalLatest(ctx); err == nil {
		blocks = append(blocks, telegram.Section(telegram.Header("🌍", "Global cues"), briefs.GlobalBullets(rows)...))
	}
	if h := st.NextHoliday; h != nil {
		when := telegram.Escape(h.Date)
		if d, err := time.Parse("2006-01-02", h.Date); err == nil {
			when = telegram.Day(d)
		}
		blocks = append(blocks, "📅 Next holiday: <b>"+telegram.Escape(h.Description)+"</b> · "+when)
	}
	return telegram.Blocks(blocks...), nil
}

func (b *Bot) cmdHolidays(ctx context.Context, s session) error {
	now := b.now()
	rows, err := b.Q.HolidaysBetween(ctx, db.HolidaysBetweenParams{FromDate: pgtype.Date{Time: now, Valid: true}, ToDate: pgtype.Date{Time: now.AddDate(1, 0, 0), Valid: true}})
	if err != nil {
		return err
	}
	var lines []string
	for _, h := range rows {
		if h.IsSpecialSession {
			continue
		}
		if len(lines) == 10 {
			break
		}
		lines = append(lines, telegram.Bullet("<b>"+telegram.Day(h.HolidayDate.Time)+"</b> — "+telegram.Escape(h.Description)))
	}
	body := strings.Join(lines, "\n")
	if body == "" {
		body = "None published yet."
	}
	return b.reply(ctx, s, telegram.Blocks(telegram.Lines(telegram.Title("📅", "Upcoming NSE holidays"), telegram.Subtitle("Next 12 months")), body), nil)
}

func (b *Bot) cmdBrief(ctx context.Context, s session) error {
	now := b.now()
	err := briefs.SendNow(ctx, b.Briefs, b.TG, briefs.Recipient{UserID: s.user.ID, ChatID: s.chatID}, briefs.KindFor(now), now, "")
	return err
}

// cmdPremarket sends today's pre-market outlook with the user's own portfolio paragraph (Phase 7).
func (b *Bot) cmdPremarket(ctx context.Context, s session) error {
	v, err := premarket.Load(ctx, b.Q, s.user.ID, b.now(), premarket.AIConfigured())
	if err != nil {
		return err
	}
	return b.reply(ctx, s, premarket.TelegramText(v), b.webButton("Open dashboard", "/dashboard"))
}

var muteRe = regexp.MustCompile(`^(\d{1,3})\s*([mhd]?)$`)

// ParseMute: "2h" → 2h, "30m", "1d", "" → 2h. Max 7 days.
func ParseMute(arg string) (time.Duration, bool) {
	arg = strings.ToLower(strings.TrimSpace(arg))
	if arg == "" {
		return 2 * time.Hour, true
	}
	m := muteRe.FindStringSubmatch(arg)
	if m == nil {
		return 0, false
	}
	n, _ := strconv.Atoi(m[1])
	unit := time.Hour
	switch m[2] {
	case "m":
		unit = time.Minute
	case "d":
		unit = 24 * time.Hour
	}
	d := time.Duration(n) * unit
	if d <= 0 || d > 7*24*time.Hour {
		return 0, false
	}
	return d, true
}

func (b *Bot) cmdMute(ctx context.Context, s session, arg string) error {
	d, ok := ParseMute(arg)
	if !ok {
		return b.reply(ctx, s, "Usage: /mute 2h (or 30m, 1d; up to 7d)", nil)
	}
	if err := alerts.EnsureDefaults(ctx, b.Q, s.user.ID); err != nil {
		return err
	}
	until := b.now().Add(d)
	if err := b.Q.SetMutedUntil(ctx, db.SetMutedUntilParams{UserID: s.user.ID, MutedUntil: pgtype.Timestamptz{Time: until, Valid: true}}); err != nil {
		return err
	}
	return b.reply(ctx, s, "🔕 Alerts paused until <b>"+telegram.Day(until)+", "+telegram.Clock(until)+"</b>.\nThey'll appear in your next brief. Send /unmute to resume.", nil)
}

func (b *Bot) cmdUnmute(ctx context.Context, s session) error {
	if err := alerts.EnsureDefaults(ctx, b.Q, s.user.ID); err != nil {
		return err
	}
	if err := b.Q.SetMutedUntil(ctx, db.SetMutedUntilParams{UserID: s.user.ID}); err != nil {
		return err
	}
	return b.reply(ctx, s, "🔔 Alerts resumed.", nil)
}

func (b *Bot) cmdSettings(ctx context.Context, s session) error {
	if u := b.Cfg.WebURL("/settings"); u != "" {
		return b.reply(ctx, s, "⚙️ <b>Settings</b>\nAlert thresholds, quiet hours and the daily cap are on the website.", b.webButton("Open settings", "/settings"))
	}
	return b.reply(ctx, s, "⚙️ Alert settings are on the website: <b>Settings</b> ("+telegram.Escape(b.Cfg.AppBaseURL)+"/settings).", nil)
}

// ---------- callbacks ----------

func (b *Bot) handleCallback(ctx context.Context, s session, cq *telegram.CallbackQuery) error {
	if s.user == nil {
		return b.TG.AnswerCallbackQuery(ctx, cq.ID, "Not authorised")
	}
	kind, arg := telegram.ParseAction(cq.Data)
	switch kind {
	case "more", "report":
		_ = b.TG.AnswerCallbackQuery(ctx, cq.ID, "Working on it…")
		return b.askAgent(ctx, s, "Give me a full analysis of "+arg+".")
	case "mute":
		in, sym, err := b.instrument(ctx, arg)
		if err != nil {
			return err
		}
		if in == nil {
			return b.TG.AnswerCallbackQuery(ctx, cq.ID, "Unknown symbol")
		}
		if err := MuteSymbol(ctx, b.Q, s.user.ID, in.ID, b.now().Add(24*time.Hour)); err != nil {
			return err
		}
		return b.TG.AnswerCallbackQuery(ctx, cq.ID, "🔕 Muted "+sym+" alerts for 1 day")
	case "unstar", "star":
		var t string
		var err error
		if kind == "unstar" {
			t, err = b.unstar(ctx, s, arg)
		} else {
			t, err = b.star(ctx, s, arg)
		}
		if err != nil {
			return err
		}
		if cq.Message != nil && cq.Message.ReplyMarkup != nil {
			_ = b.TG.EditMessageReplyMarkup(ctx, cq.Message.Chat.ID, cq.Message.MessageID, DropButton(cq.Message.ReplyMarkup, cq.Data))
		}
		return b.TG.AnswerCallbackQuery(ctx, cq.ID, telegram.StripTags(t))
	case "quote":
		_ = b.TG.AnswerCallbackQuery(ctx, cq.ID, "")
		return b.cmdQuote(ctx, s, arg)
	}
	return b.TG.AnswerCallbackQuery(ctx, cq.ID, "Unknown action")
}

// MuteSymbol mutes one instrument's alerts until a time (alert_rule kind 'mute').
func MuteSymbol(ctx context.Context, q *db.Queries, user uuid.UUID, instrumentID int64, until time.Time) error {
	if err := q.DeleteSymbolMute(ctx, db.DeleteSymbolMuteParams{UserID: user, InstrumentID: &instrumentID}); err != nil {
		return err
	}
	params := fmt.Sprintf(`{"until":%q}`, until.UTC().Format(time.RFC3339))
	_, err := q.CreateRule(ctx, db.CreateRuleParams{UserID: user, Kind: alerts.KindMute, InstrumentID: &instrumentID, Params: []byte(params), Severity: "normal"})
	return err
}

// DropButton removes the button with this callback data from a keyboard (after Unstar is pressed).
func DropButton(m *telegram.InlineKeyboardMarkup, data string) *telegram.InlineKeyboardMarkup {
	out := &telegram.InlineKeyboardMarkup{InlineKeyboard: [][]telegram.InlineKeyboardButton{}}
	for _, row := range m.InlineKeyboard {
		var nr []telegram.InlineKeyboardButton
		for _, bt := range row {
			if bt.CallbackData != data {
				nr = append(nr, bt)
			}
		}
		if len(nr) > 0 {
			out.InlineKeyboard = append(out.InlineKeyboard, nr)
		}
	}
	return out
}
