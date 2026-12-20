package modules

// TickOrder is the order /cron/tick runs the jobs in. They run one after another inside the request,
// so order matters: the alert evaluators run before alert_sender so an alert created on a tick goes
// out on the same tick (news_impact, the analysis notices and news_picks queue theirs for the next
// tick). Add a new job here, next to the jobs it depends on.
var TickOrder = []string{
	// cron
	"heartbeat",
	// market (evening_chain runs in the background: the evaluators below see its data on a later tick)
	"live_quotes",
	"evening_chain",
	// cron: Telegram the admin about failed job runs
	"job_failure_notifier",
	// portfolio
	"portfolio_corporate_actions",
	// alerts + briefs (evaluators before the sender)
	"alert_eval_live",
	"alert_eval_eod",
	"alert_eval_nav",
	"alert_eval_metals",
	"brief_morning",
	"brief_evening",
	"alert_sender",
	// news
	"news_fetch",
	"news_google",
	"news_impact",
	"news_brief_events",
	// signals, reports
	"signal_explain",
	"report_cleanup",
	// analysis, reports (weekly)
	"p6_snapshots",
	"p6_screens_notices",
	"p6_weekly_report",
	// premarket, news picks
	"premarket_outlook",
	"news_picks",
}
