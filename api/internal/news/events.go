package news

import (
	"regexp"
	"strings"
)

// Event types (§11.4). Stored in news_item.event_type / filing.event_type / news_impact.event_type.
const (
	EvResults        = "results"
	EvBoardMeeting   = "board_meeting"
	EvDividend       = "dividend"
	EvBonus          = "bonus"
	EvSplit          = "split"
	EvBuyback        = "buyback"
	EvOrderWin       = "order_win"
	EvRegulatory     = "regulatory"
	EvPledge         = "pledge"
	EvPromoterSell   = "promoter_selling"
	EvPromoterBuy    = "promoter_buying"
	EvRating         = "rating"
	EvMgmtChange     = "management_change"
	EvAuditorChange  = "auditor_change"
	EvMergerAcq      = "merger_acquisition"
	EvDemerger       = "demerger"
	EvBlockDeal      = "block_deal"
	EvPlantDisrupt   = "plant_disruption"
	EvFundraise      = "fundraise"
	EvPolicy         = "policy"
	EvBusinessUpdate = "business_update"
	EvAGM            = "agm"
	EvOther          = "other"
)

// EventInfo: base importance (1–5) and the default alert severity for a holder (§11.4 / §19).
type EventInfo struct {
	Importance int
	Severity   string // critical | normal | digest
	Label      string
}

var Events = map[string]EventInfo{
	EvResults:        {4, "critical", "Quarterly results"},
	EvBoardMeeting:   {2, "digest", "Board meeting"},
	EvDividend:       {2, "digest", "Dividend"},
	EvBonus:          {2, "digest", "Bonus issue"},
	EvSplit:          {2, "digest", "Stock split"},
	EvBuyback:        {3, "normal", "Buyback"},
	EvOrderWin:       {3, "normal", "Order win / contract"},
	EvRegulatory:     {4, "critical", "Regulatory action / penalty"},
	EvPledge:         {4, "critical", "Promoter pledge"},
	EvPromoterSell:   {4, "critical", "Promoter selling"},
	EvPromoterBuy:    {3, "normal", "Promoter buying"},
	EvRating:         {3, "normal", "Credit rating"},
	EvMgmtChange:     {4, "critical", "CEO/CFO/MD change"},
	EvAuditorChange:  {4, "critical", "Auditor change"},
	EvMergerAcq:      {4, "critical", "Merger / acquisition"},
	EvDemerger:       {4, "critical", "Demerger"},
	EvBlockDeal:      {3, "normal", "Block / bulk deal"},
	EvPlantDisrupt:   {3, "normal", "Plant shutdown / fire / strike"},
	EvFundraise:      {3, "normal", "Fund raise (QIP / rights / NCD)"},
	EvPolicy:         {3, "normal", "Sector / government policy"},
	EvBusinessUpdate: {2, "digest", "Business update"},
	EvAGM:            {1, "digest", "AGM / EGM / postal ballot"},
	EvOther:          {1, "digest", "Other"},
}

type rule struct {
	ev  string
	re  *regexp.Regexp
	imp int // override importance (0 = base)
}

func r(ev, pat string, imp int) rule { return rule{ev, regexp.MustCompile(`(?i)` + pat), imp} }

// Order matters: first match wins, specific before generic.
var rules = []rule{
	// filings: board meeting intimations mention "results" — they are meetings, not results
	r(EvBoardMeeting, `board meeting (intimation|to consider)|intimation of board meeting|board_meeting_scheduled|outcome of board meeting.*(to consider|fund ?rais)`, 0),
	r(EvAuditorChange, `auditor.{0,40}(resign|resignation|appoint|change|cessation)|(resign|resignation|cessation).{0,40}(statutory )?auditor`, 0),
	r(EvRegulatory, `\b(ban|bans|banned|bars|barred|debar|debars|debarred|suspend(ed|s)? trading|restrain(ed|s)?)\b`, 5),
	r(EvRegulatory, `\b(penalty|penalised|penalized|fine[ds]?|show[- ]cause|sebi order|ed raid|raids?|searches?|income tax (dept|department|notice|search)|gst (notice|demand)|tax demand|usfda.{0,20}(warning letter|observations|form 483|oai)|warning letter|import alert|cbi|probe|investigation|nclt|insolvency|default(ed|s)?)\b`, 0),
	r(EvPledge, `\bpledge(d|s)?\b|encumbrance|invocation of pledge`, 0),
	r(EvPromoterSell, `promoter.{0,30}(sell|sold|sells|offload|stake sale|trim|exit)|offer for sale|\bofs\b`, 0),
	r(EvPromoterBuy, `promoter.{0,30}(buy|bought|buys|acquir|creeping|hike[sd]? stake|raise[sd]? stake)`, 0),
	r(EvBuyback, `\bbuy[- ]?back\b`, 0),
	r(EvDemerger, `\bde-?merger\b|spin[- ]?off|scheme of arrangement`, 0),
	r(EvMergerAcq, `\b(merger|amalgamation|acqui(re|res|red|sition)|takeover|open offer|to buy .{0,40}stake|stake (purchase|acquisition))\b`, 0),
	r(EvBlockDeal, `\b(block|bulk) deals?\b|accelerated book[- ]?build|large trade|stake sale|offload(s|ed)? .{0,20}stake|sells? .{0,30}stake|exits? .{0,30}stake`, 0),
	r(EvMgmtChange, `\b(ceo|cfo|md|managing director|chief executive|chief financial|chairman|whole[- ]time director|company secretary)\b.{0,40}(resign|resignation|quits?|steps down|appoint|appointment|named|elevat|cessation|change|superannuat|retire)|(resign|resignation|quits|steps down|appoints?|names?|superannuation|retirement|retires).{0,60}\b(ceo|cfo|md|managing director|chairman|chief executive|chief financial)\b`, 0),
	r(EvRating, `\b(rating|ratings)\b.{0,40}(upgrade|downgrade|reaffirm|revis|assign|withdraw|outlook)|(crisil|icra|care ratings|india ratings|moody|fitch|s&p)\b`, 0),
	r(EvSplit, `\b(stock|share) split\b|sub-?division|face value split`, 0),
	r(EvBonus, `\bbonus (issue|shares?)\b|\bbonus\b.{0,10}\d+\s*:\s*\d+`, 0),
	r(EvDividend, `\bdividend\b|record date`, 0),
	r(EvResults, `\b(q[1-4]|quarterly|half[- ]yearly|annual|standalone|consolidated|financial)\b.{0,30}\b(results?|earnings|profit|loss|revenue|ebitda|pat)\b|\bresults?\b.{0,20}\b(q[1-4]|quarter|fy\d*)\b|\bnet (profit|loss)\b|financial results?|earnings (beat|miss)|profit (jumps|falls|rises|declines|surges|slumps|up|down)`, 0),
	r(EvOrderWin, `\b(order|orders|contract|contracts|loa|letter of award|letter of intent|bags?|wins?|secures?|bagged|won|secured)\b.{0,50}\b(order|contract|project|deal|worth|rs\.?|₹|crore|million|billion)\b|order inflow|order book`, 0),
	r(EvPlantDisrupt, `\b(fire|blaze|explosion|blast|accident|strike|lockout|shutdown|shut down|plant closure|halts? (production|operations)|flood(ed|ing)?)\b`, 0),
	r(EvFundraise, `\b(qip|qualified institutions? placement|rights issue|preferential (issue|allotment)|ncds?|non-convertible debentures|fund ?rais(e|ing)|raise[sd]? (rs|₹|\$)|bonds?)\b`, 0),
	r(EvBusinessUpdate, `business update|monthly (business|sales)|sales (data|numbers|volume)|(production|operational) update|investor presentation|analyst(s)?\/? ?institutional investor meet|earnings call|press release`, 0),
	r(EvAGM, `\b(agm|egm|annual general meeting|postal ballot|e-?voting|book closure|scrutini[sz]er)\b`, 0),
	r(EvPolicy, `\b(government|govt|cabinet|ministry|policy|pli scheme|import duty|export duty|excise|gst council|rbi policy|tariff)\b`, 0),
}

// Classify returns the event type and importance (1–5) using code rules only. text should hold the
// headline (and the exchange category for filings). Unknown → "other", importance 1–2.
func Classify(text string) (string, int) {
	t := strings.TrimSpace(text)
	for _, ru := range rules {
		if ru.re.MatchString(t) {
			imp := Events[ru.ev].Importance
			if ru.imp > 0 {
				imp = ru.imp
			}
			return ru.ev, imp
		}
	}
	return EvOther, 1
}

// ClassifyFiling uses the exchange category first (it is reliable), then the subject.
func ClassifyFiling(f Filing) (string, int) {
	cat := strings.ToLower(f.Category)
	switch {
	case cat == "board_meeting_scheduled":
		ev, _ := Classify(f.Subject)
		if ev == EvResults || ev == EvBoardMeeting || ev == EvOther {
			return EvBoardMeeting, 2
		}
		return EvBoardMeeting, 2
	case strings.Contains(cat, "financial result"):
		return EvResults, 4
	case strings.Contains(cat, "board meeting intimation"), strings.Contains(cat, "board meeting"):
		return EvBoardMeeting, 2
	case strings.Contains(cat, "outcome of board meeting"):
		ev, imp := Classify(f.Subject + " " + f.Body)
		if ev == EvOther || ev == EvBoardMeeting {
			return EvBoardMeeting, 2
		}
		return ev, imp
	case strings.Contains(cat, "credit rating"):
		return EvRating, 3
	case strings.Contains(cat, "change in director"), strings.Contains(cat, "change in management"), strings.Contains(cat, "cessation"), strings.Contains(cat, "resignation"):
		ev, imp := Classify(f.Subject + " " + f.Body)
		if ev == EvMgmtChange || ev == EvAuditorChange {
			return ev, imp
		}
		return EvMgmtChange, 3
	case strings.Contains(cat, "auditor"):
		return EvAuditorChange, 4
	case strings.Contains(cat, "acquisition"), strings.Contains(cat, "amalgamation"), strings.Contains(cat, "merger"):
		return EvMergerAcq, 4
	case strings.Contains(cat, "scheme of arrangement"), strings.Contains(cat, "demerger"):
		return EvDemerger, 4
	case strings.Contains(cat, "bagging/receiving"), strings.Contains(cat, "award of order"), strings.Contains(cat, "order"):
		return EvOrderWin, 3
	case strings.Contains(cat, "buyback"), strings.Contains(cat, "buy back"):
		return EvBuyback, 3
	case strings.Contains(cat, "dividend"):
		return EvDividend, 2
	case strings.Contains(cat, "bonus"):
		return EvBonus, 2
	case strings.Contains(cat, "split"), strings.Contains(cat, "sub-division"):
		return EvSplit, 2
	case strings.Contains(cat, "pledge"), strings.Contains(cat, "encumbrance"):
		return EvPledge, 4
	case strings.Contains(cat, "insider trading"), strings.Contains(cat, "sast"), strings.Contains(cat, "acquisition of shares"):
		ev, imp := Classify(f.Subject + " " + f.Body)
		if ev == EvPromoterSell || ev == EvPromoterBuy || ev == EvPledge {
			return ev, imp
		}
		return EvBlockDeal, 2
	case strings.Contains(cat, "litigation"), strings.Contains(cat, "dispute"), strings.Contains(cat, "penalt"), strings.Contains(cat, "action(s) initiated"), strings.Contains(cat, "regulatory"):
		ev, imp := Classify(f.Subject + " " + f.Body)
		if ev == EvRegulatory {
			return ev, imp
		}
		return EvRegulatory, 3
	case strings.Contains(cat, "analysts/institutional investor meet"), strings.Contains(cat, "investor presentation"), strings.Contains(cat, "press release"), strings.Contains(cat, "monthly business"), strings.Contains(cat, "updates"):
		ev, imp := Classify(f.Subject + " " + f.Body)
		if ev == EvOther {
			return EvBusinessUpdate, 2
		}
		return ev, imp
	case strings.Contains(cat, "agm"), strings.Contains(cat, "egm"), strings.Contains(cat, "postal ballot"), strings.Contains(cat, "general meeting"),
		strings.Contains(cat, "trading window"), strings.Contains(cat, "certificate"), strings.Contains(cat, "newspaper"),
		strings.Contains(cat, "loss of share"), strings.Contains(cat, "duplicate"), strings.Contains(cat, "esop"), strings.Contains(cat, "allotment"):
		return EvAGM, 1
	}
	return Classify(f.Category + " " + f.Subject)
}
