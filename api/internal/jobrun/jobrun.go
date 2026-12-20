// Package jobrun records every Go job execution in the job_run table.
package jobrun

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"

	"prebell/api/internal/db"
)

// ErrSkipped: return it (optionally wrapped with a reason via Skip) from a job to record status
// 'skipped' instead of 'failed' — e.g. API keys not configured.
var ErrSkipped = errors.New("skipped")

// Skip returns an ErrSkipped carrying a human-readable reason.
func Skip(reason string) error { return &skipErr{reason} }

type skipErr struct{ reason string }

func (e *skipErr) Error() string        { return "skipped: " + e.reason }
func (e *skipErr) Is(target error) bool { return target == ErrSkipped }

// Run executes fn and logs start/finish to job_run. fn returns rows written + optional detail.
func Run(ctx context.Context, q *db.Queries, name string, fn func(ctx context.Context) (int, any, error)) error {
	id, err := q.JobRunStart(ctx, name)
	if err != nil {
		return err
	}
	rows, detail, runErr := fn(ctx)

	status, errText := "ok", (*string)(nil)
	if errors.Is(runErr, ErrSkipped) {
		status = "skipped"
		s := runErr.Error()
		errText = &s
		runErr = nil
	} else if runErr != nil {
		status = "failed"
		s := runErr.Error()
		errText = &s
		slog.Error("job failed", "job", name, "err", runErr)
	}
	var detailJSON []byte
	if detail != nil {
		detailJSON, _ = json.Marshal(detail)
	}
	r32 := int32(rows)
	if ferr := q.JobRunFinish(ctx, db.JobRunFinishParams{
		ID: id, Status: status, RowsWritten: &r32, Error: errText, Detail: detailJSON,
	}); ferr != nil {
		return ferr
	}
	return runErr
}
