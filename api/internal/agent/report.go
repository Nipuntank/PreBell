package agent

// "Should I invest in X?" reports (§18 template) → report table. Created as 'queued', generated in the
// background (reports can take longer than an HTTP request), polled by the web page.

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"prebell/api/internal/llm"
)

type ReportSummary struct {
	ID         int64      `json:"id"`
	Symbol     string     `json:"symbol"`
	Name       string     `json:"name"`
	Status     string     `json:"status"`
	Title      *string    `json:"title"`
	Signal     *string    `json:"signal"`
	CreatedAt  time.Time  `json:"createdAt"`
	FinishedAt *time.Time `json:"finishedAt"`
	Error      *string    `json:"error"`
	CostUSD    *float64   `json:"costUsd"`
	ContentMD  *string    `json:"contentMd,omitempty"`
}

// ErrReportNotFound: no such report for this user.
var ErrReportNotFound = errors.New("report not found")

// CreateReport validates the symbol and inserts a queued report row. The caller then runs
// GenerateReport (usually in a goroutine with a background context).
func (a *Agent) CreateReport(ctx context.Context, userID uuid.UUID, symbol string) (*ReportSummary, error) {
	if !a.Configured() {
		return nil, llm.ErrNotConfigured
	}
	in, err := ResolveSymbol(ctx, a.DB, symbol)
	if err != nil {
		return nil, err
	}
	var sig *string
	if sv, err := LatestSignal(ctx, a.DB, in.ID); err == nil && sv != nil {
		sig = &sv.Signal
	}
	title := in.Symbol + " — should I invest?"
	var id int64
	err = a.DB.QueryRow(ctx, `insert into report (instrument_id, created_by, content_md, status, title, signal, model)
		values ($1, $2, '', 'queued', $3, $4, $5) returning id`, in.ID, userID, title, sig, a.LLM.ChatModel()).Scan(&id)
	if err != nil {
		return nil, err
	}
	return a.GetReport(ctx, userID, id, false)
}

// GenerateReport runs the agent for a queued report and stores the Markdown.
func (a *Agent) GenerateReport(ctx context.Context, userID uuid.UUID, reportID int64) error {
	var sym, name string
	err := a.DB.QueryRow(ctx, `update report r set status = 'running' from instrument i
		where r.id = $1 and r.created_by = $2 and i.id = r.instrument_id and r.status = 'queued'
		returning coalesce(i.nse_symbol, i.name), i.name`, reportID, userID).Scan(&sym, &name)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrReportNotFound
	}
	if err != nil {
		return err
	}
	res, runErr := a.Run(ctx, RunRequest{UserID: userID, Channel: "web", Text: ReportInstruction(sym, name), Purpose: "report",
		NoPersist: true, NoWeb: false, MaxTokens: 32000}, nil)
	if runErr != nil {
		msg := userError(runErr)
		slog.Error("report failed", "report", reportID, "err", runErr)
		_, err := a.DB.Exec(context.WithoutCancel(ctx), `update report set status = 'failed', error = $2, finished_at = now() where id = $1`, reportID, msg)
		return errors.Join(runErr, err)
	}
	md := res.Text
	if len(res.Sources) > 0 && !strings.Contains(md, res.Sources[0].URL) {
		var b strings.Builder
		b.WriteString(md + "\n\n## Sources\n")
		for _, s := range res.Sources {
			b.WriteString("- [" + strings.ReplaceAll(s.Title, "]", "") + "](" + s.URL + ")\n")
		}
		md = b.String()
	}
	status := "done"
	var errMsg *string
	if res.Refused {
		status = "failed"
		m := "The model declined to write this report."
		errMsg = &m
	}
	_, err = a.DB.Exec(context.WithoutCancel(ctx), `update report set status = $2, content_md = $3, finished_at = now(), cost_usd = $4, error = $5,
		score = $6 where id = $1`, reportID, status, md, res.Usage.CostUSD, errMsg, map[string]any{"tools": len(res.Tools), "webSearches": res.Usage.WebSearches})
	return err
}

const reportCols = `r.id, coalesce(i.nse_symbol, i.name), i.name, r.status, r.title, r.signal, r.created_at, r.finished_at, r.error, r.cost_usd::float8`

func scanReport(row pgx.Row, withContent bool) (*ReportSummary, error) {
	var r ReportSummary
	dest := []any{&r.ID, &r.Symbol, &r.Name, &r.Status, &r.Title, &r.Signal, &r.CreatedAt, &r.FinishedAt, &r.Error, &r.CostUSD}
	if withContent {
		dest = append(dest, &r.ContentMD)
	}
	if err := row.Scan(dest...); err != nil {
		return nil, err
	}
	return &r, nil
}

// GetReport returns one of the user's reports.
func (a *Agent) GetReport(ctx context.Context, userID uuid.UUID, id int64, withContent bool) (*ReportSummary, error) {
	cols := reportCols
	if withContent {
		cols += ", r.content_md"
	}
	r, err := scanReport(a.DB.QueryRow(ctx, `select `+cols+` from report r join instrument i on i.id = r.instrument_id
		where r.id = $1 and r.created_by = $2`, id, userID), withContent)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrReportNotFound
	}
	return r, err
}

// ListReports lists the user's reports, newest first.
func (a *Agent) ListReports(ctx context.Context, userID uuid.UUID) ([]ReportSummary, error) {
	rows, err := a.DB.Query(ctx, `select `+reportCols+` from report r join instrument i on i.id = r.instrument_id
		where r.created_by = $1 order by r.created_at desc limit 100`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ReportSummary{}
	for rows.Next() {
		r, err := scanReport(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// FailStaleReports marks reports stuck in queued/running (server restarted mid-run) as failed.
func (a *Agent) FailStaleReports(ctx context.Context) (int64, error) {
	tag, err := a.DB.Exec(ctx, `update report set status = 'failed', error = 'interrupted (server restarted)', finished_at = now()
		where status in ('queued','running') and created_at < now() - interval '20 minutes'`)
	return tag.RowsAffected(), err
}
