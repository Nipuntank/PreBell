package premarket

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"prebell/api/internal/db"
	"prebell/api/internal/llm"
	"prebell/api/internal/telegram"
)

// ScheduleText is shown in empty states.
const ScheduleText = "Runs at 8:40 am IST on trading days."

// View is GET /api/premarket/today and the /premarket command's source.
type View struct {
	Status       string         `json:"status"` // ready | not_generated | failed | ai_not_configured
	AIConfigured bool           `json:"aiConfigured"`
	Message      string         `json:"message,omitempty"`
	Schedule     string         `json:"schedule"`
	Today        string         `json:"today"`
	IsToday      bool           `json:"isToday"`             // Outlook is today's
	TradeDate    string         `json:"tradeDate,omitempty"` // of Outlook
	GeneratedAt  *time.Time     `json:"generatedAt,omitempty"`
	Model        string         `json:"model,omitempty"`
	Outlook      *Outlook       `json:"outlook"`   // today's, or the last one (IsToday false) for reference
	Portfolio    *PortfolioNote `json:"portfolio"` // the caller's own paragraph only
}

// AIConfigured reports whether the shared AI client can be built (any provider).
func AIConfigured() bool {
	_, err := llm.New(nil)
	return !errors.Is(err, llm.ErrNotConfigured)
}

// Load builds the caller's view. userID scopes the portfolio paragraph: it is read (or computed in
// code) for this user only.
func Load(ctx context.Context, q *db.Queries, userID uuid.UUID, now time.Time, aiConfigured bool) (View, error) {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	v := View{AIConfigured: aiConfigured, Schedule: ScheduleText, Today: today.Format("2006-01-02")}
	var outlookID int64
	var content []byte
	row, err := q.OutlookForDate(ctx, pgDate(today))
	switch {
	case err == nil && row.Status == "ok":
		v.Status, v.IsToday = "ready", true
		outlookID, content = row.ID, row.Content
		v.TradeDate, v.Model = row.TradeDate.Time.Format("2006-01-02"), deref(row.Model)
		t := row.UpdatedAt.Time
		v.GeneratedAt = &t
	case err != nil && !errors.Is(err, pgx.ErrNoRows):
		return v, err
	default:
		switch {
		case !aiConfigured:
			v.Status, v.Message = "ai_not_configured", "AI not configured — the pre-market outlook needs a model API key on the server."
		case err == nil && row.Status == "failed":
			v.Status, v.Message = "failed", "Today's outlook could not be generated (it retries until 9:15 am)."
		default:
			v.Status, v.Message = "not_generated", "Not generated yet — "+lowerFirst(ScheduleText)
		}
		prev, perr := q.LatestOutlook(ctx, pgDate(today.AddDate(0, 0, -1)))
		if perr == nil {
			outlookID, content = prev.ID, prev.Content
			v.TradeDate, v.Model = prev.TradeDate.Time.Format("2006-01-02"), deref(prev.Model)
			t := prev.UpdatedAt.Time
			v.GeneratedAt = &t
		} else if !errors.Is(perr, pgx.ErrNoRows) {
			return v, perr
		}
	}
	if outlookID == 0 {
		return v, nil
	}
	var o Outlook
	if err := json.Unmarshal(content, &o); err != nil {
		return v, err
	}
	v.Outlook = &o
	if !v.IsToday {
		return v, nil // the portfolio paragraph is about today's drivers only
	}
	b, err := q.OutlookUser(ctx, db.OutlookUserParams{OutlookID: outlookID, UserID: userID})
	switch {
	case err == nil:
		var n PortfolioNote
		if json.Unmarshal(b, &n) == nil && n.Text != "" {
			v.Portfolio = &n
		}
	case errors.Is(err, pgx.ErrNoRows):
		// user added holdings (or signed up) after 08:40: compute it now, in code
		ex, err := q.UserStockExposure(ctx, userID)
		if err != nil {
			return v, err
		}
		v.Portfolio = BuildPortfolioNote(&o, ExposureFromRows(ex))
	default:
		return v, err
	}
	return v, nil
}

// TelegramText renders the /premarket answer for one user.
func TelegramText(v View) string {
	if v.IsToday && v.Outlook != nil {
		return RenderTelegram(v.Outlook, v.Portfolio)
	}
	body := []string{telegram.Escape(v.Message)}
	if v.Outlook != nil && v.TradeDate != "" {
		last := telegram.Escape(v.TradeDate)
		if d, err := time.Parse("2006-01-02", v.TradeDate); err == nil {
			last = telegram.Day(d)
		}
		body = append(body, "Last outlook: "+last+" · Mood <b>"+telegram.Mood(v.Outlook.Mood)+"</b> — on the website dashboard.")
	}
	return telegram.Blocks(
		telegram.Lines(telegram.Title("🌅", "Pre-market outlook"), telegram.Subtitle(ScheduleText)),
		strings.Join(body, "\n"),
	)
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	if r[0] >= 'A' && r[0] <= 'Z' {
		r[0] += 'a' - 'A'
	}
	return string(r)
}
