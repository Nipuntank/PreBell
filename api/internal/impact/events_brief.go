package impact

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// AddEventBriefs adds morning brief items (section 'events') for each user's held/starred companies
// with a board meeting (results) or an ex-date today. Idempotent per user × event × day.
func AddEventBriefs(ctx context.Context, pool *pgxpool.Pool, day time.Time) (int, error) {
	d := day.Format("2006-01-02")
	rows, err := pool.Query(ctx, `
		with w as (
		  select user_id, instrument_id from holding where instrument_id is not null and qty > 0
		  union select user_id, instrument_id from star where instrument_id is not null
		), ev as (
		  select instrument_id, 'Board meeting today: ' || subject as text, 'bm:' || exchange_ref as ref
		  from filing where category = 'board_meeting_scheduled' and event_date = $1::date and instrument_id is not null
		  union all
		  select instrument_id, 'Ex-date today: ' || coalesce(description, kind), 'ca:' || id
		  from corporate_action where ex_date = $1::date
		)
		select w.user_id, coalesce(i.nse_symbol, i.bse_code, ''), ev.text, ev.ref
		from ev join w on w.instrument_id = ev.instrument_id join instrument i on i.id = ev.instrument_id`, d)
	if err != nil {
		return 0, err
	}
	type row struct {
		uid            any
		sym, text, ref string
	}
	var rs []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.uid, &r.sym, &r.text, &r.ref); err != nil {
			rows.Close()
			return 0, err
		}
		rs = append(rs, r)
	}
	rows.Close()
	n := 0
	for _, r := range rs {
		content, _ := json.Marshal(map[string]any{"text": r.text, "symbol": r.sym, "ref": r.ref})
		tag, err := pool.Exec(ctx, `insert into brief_item (user_id, brief_kind, brief_date, section, priority, content)
			select $1, 'morning', $2::date, 'events', 3, $3
			where not exists (select 1 from brief_item where user_id = $1 and brief_kind = 'morning' and brief_date = $2::date
			                  and section = 'events' and content->>'ref' = $4)`, r.uid, d, content, r.ref)
		if err != nil {
			return n, fmt.Errorf("brief events: %w", err)
		}
		n += int(tag.RowsAffected())
	}
	return n, nil
}
