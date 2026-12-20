/** News, impact, scorecard and news-picks shapes (api/internal/httpapi/phase4_news.go, phase7_premarket.go). */

export interface P4Company {
  instrumentId: number;
  symbol: string;
  name: string;
  held: boolean;
  starred: boolean;
}

/** PreBell's confidence score (api/internal/impact/confidence.go). */
export interface ConfidenceScore {
  value: number;
  why: string;
  parts?: { label: string; points: number }[];
}

export interface P4ImpactChip {
  id: number;
  instrumentId: number;
  symbol: string;
  direction: 'positive' | 'negative' | 'neutral' | 'mixed';
  size: 'small' | 'medium' | 'large';
  horizon: 'today' | 'next_session' | 'weeks' | 'long_term';
  confidence: 'low' | 'medium' | 'high';
  /** PreBell confidence score 0–100 (computed, not the AI's word); absent until scored. */
  score?: number | null;
  /** "Why it matters" text from the AI analysis (feed + instrument endpoints). */
  summary?: string | null;
  why?: string[] | null;
  alreadyPricedIn?: string | null;
  watchNext?: string | null;
  /** This user's rule-based "What to do" + "Good time to buy?" (same rule as the Telegram card); only for held / starred stocks. */
  advice?: NewsAdvice | null;
}

/** api internal/impact Advice. action: HOLD · ADD ON DIPS · BOOK PARTIAL PROFIT · REVIEW / REDUCE · CONSIDER BUYING · WAIT & WATCH · AVOID FOR NOW. */
export interface NewsAdvice {
  action: string;
  reason: string;
  /** "Yes, looks attractive" | "Wait" | "Not now" */
  buy: string;
  buyReason: string;
  held: boolean;
  stockCheck?: string;
}

/** Tone of an advice action or buy verdict: add / buy / yes → gain, reduce / avoid / not now → loss, else warn. */
export function adviceToneOf(a: string | null | undefined): 'gain' | 'loss' | 'warn' {
  const s = (a ?? '').toUpperCase();
  if (s === 'ADD ON DIPS' || s === 'BUY MORE' || s === 'CONSIDER BUYING' || s.startsWith('YES')) return 'gain';
  if (s === 'REVIEW / REDUCE' || s === 'EXIT' || s === 'AVOID FOR NOW' || s === 'NOT NOW') return 'loss';
  return 'warn';
}

export interface P4Item {
  kind: 'news' | 'filing';
  id: number;
  title: string;
  url: string | null;
  source: string;
  publisher: string | null;
  publishedAt: string;
  summary: string | null;
  eventType: string | null;
  eventLabel: string;
  importance: number | null;
  sentiment: string | null;
  category?: string | null;
  companies: P4Company[];
  impacts: P4ImpactChip[];
  /** 2–3 line summary for the card; gistSource: ai (impact analysis) | feed (RSS description) | filing (exchange text). */
  gist?: string | null;
  gistSource?: 'ai' | 'feed' | 'filing';
}

export interface P4Page {
  items: P4Item[];
  nextCursor: string | null;
  upcoming?: { date: string; subject: string; exchange: string; url: string | null }[];
}

export interface P4ImpactDetail extends Omit<P4ImpactChip, 'id' | 'score'> {
  id: number;
  name: string;
  why: string[];
  alreadyPricedIn: string | null;
  watchNext: string | null;
  actionHint: string | null;
  model: string;
  summary: string | null;
  importance: number | null;
  eventType: string | null;
  eventLabel: string;
  publishedAt: string | null;
  priceAtNews: number | null;
  context: Record<string, unknown>;
  /** PreBell confidence score of the analysis / of the news pick built on it (null until scored). */
  score?: ConfidenceScore | null;
  pickScore?: ConfidenceScore | null;
  createdAt: string;
  item?: P4Item;
  check?: { checkDate: string; stockReturnPct: number | null; indexReturnPct: number | null; excessReturnPct: number | null; directionCorrect: boolean | null };
}

export interface P4ScoreRow {
  key: string;
  label: string;
  predicted: number;
  checked: number;
  correct: number;
  accuracyPct: number | null;
  avgExcessReturnPct: number | null;
}

export interface P4Scorecard {
  days: number;
  overall: P4ScoreRow;
  byEventType: P4ScoreRow[];
  byConfidence: P4ScoreRow[];
  byDirection: P4ScoreRow[];
  byModel: P4ScoreRow[];
  byNewsPick?: P4ScoreRow[]; // Phase 7
  recent: {
    impactId: number; symbol: string; title: string; direction: string; size: string; confidence: string;
    eventType: string; checkDate: string; excessReturnPct: number | null; directionCorrect: boolean | null;
  }[];
}

export interface P4Sources {
  sources: { key: string; lastFetchedAt: string | null; status: string | null; itemsLast: number }[];
  googleNewsCompanies24h: number;
  aiConfigured: boolean;
}

/** GET /api/news/picks (api/internal/httpapi/phase7_premarket.go). */
export interface NewsPick {
  id: number;
  pickDate: string;
  symbol: string;
  name: string;
  title: string;
  eventType: string | null;
  eventLabel: string;
  direction: 'positive' | 'negative' | 'neutral' | 'mixed';
  size: 'small' | 'medium' | 'large';
  confidence: 'low' | 'medium' | 'high';
  suggestion: 'buy' | 'watch' | 'avoid';
  /** PreBell confidence score 0–100 and its top drivers (absent until scored). */
  score?: number | null;
  scoreWhy?: string | null;
  horizon: 'today' | 'tomorrow' | 'weeks';
  why: string;
  priceAtPick: number | null;
  priceSource: 'live' | 'close' | null;
  publishedAt: string | null;
  createdAt: string;
  impactId: number | null;
  url: string | null;
  currentPrice: number | null;
  changePct: number | null;
  favourable: boolean | null;
  checkExcessReturnPct: number | null;
  checkDirectionCorrect: boolean | null;
  summary?: string | null;
}
export interface PickTrack { key: string; picks: number; checked: number; correct: number; accuracyPct: number | null; avgExcessReturnPct: number | null }
export interface NewsPicksResponse {
  days: number;
  aiConfigured: boolean;
  dailyCap: number;
  perUserDaily: number;
  picks: NewsPick[];
  trackRecord: PickTrack[];
  disclaimer: string;
}

export const SOURCE_LABEL: Record<string, string> = {
  et_markets: 'ET Markets', moneycontrol: 'Moneycontrol', bs: 'Business Standard', mint: 'Mint',
  google_news: 'Google News', web_search: 'Web search', NSE: 'NSE', BSE: 'BSE',
};

export const HORIZON_LABEL: Record<string, string> = {
  today: 'today', next_session: 'next session', weeks: 'next few weeks', long_term: 'long term',
};

export const SIZE_LABEL: Record<string, string> = { small: 'small <1%', medium: 'medium 1–3%', large: 'large >3%' };
