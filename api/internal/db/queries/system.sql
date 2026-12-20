-- name: JobRunStart :one
insert into job_run (job_name, runner) values ($1, 'go') returning id;

-- name: JobRunFinish :exec
update job_run
set finished_at = now(), status = $2, rows_written = $3, error = $4, detail = $5
where id = $1;

-- name: LatestJobRuns :many
select distinct on (job_name, runner)
       id, job_name, runner, started_at, finished_at, status, rows_written, error
from job_run
order by job_name, runner, started_at desc;

-- name: GetProfile :one
select * from profile where user_id = $1;

-- name: CountHolidayOn :one
select count(*) from market_holiday
where exchange = 'NSE' and segment = 'equity' and holiday_date = $1 and not is_special_session;

-- name: IsSpecialSession :one
select exists(
  select 1 from market_holiday
  where exchange = 'NSE' and segment = 'equity' and holiday_date = $1 and is_special_session
);
