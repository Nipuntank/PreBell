/** Daily signal shapes and helpers. Decimals may arrive as strings. */
import { Num } from '../../shared/api-types';

export type SignalCode = 'buy' | 'accumulate' | 'hold' | 'wait' | 'avoid';

export interface RedFlag { code: string; text: string; severe: boolean }

export interface SignalFactors { fundamentals: Num; valuation: Num; technicals: Num; news: Num; performance: Num }
export interface SignalScores { quality: Num; value: Num; growth: Num; momentum: Num; total: Num }

export interface SignalView {
  signal: SignalCode;
  label: string;
  holdingLabel: 'Hold' | 'Review' | 'Consider exit';
  date: string;
  prevSignal: SignalCode | null;
  changed: boolean;
  buyZoneLow: Num;
  buyZoneHigh: Num;
  inBuyZone: boolean | null;
  score: Num;
  price: Num;
  lines: string[];
  mainRisk: string | null;
  explanation: string | null;
  redFlags: RedFlag[];
  forcedAvoid: boolean;
  factors: Partial<SignalFactors>;
  scores: Partial<SignalScores>;
  dataGaps: string[];
}

export interface TrackRow {
  signal: SignalCode; n: number; avg1m: Num; avg3m: Num; avg6m: Num; avg12m: Num; excess3m: Num; hit3m: Num;
}
export interface TrackSummary { bySignal: TrackRow[]; from: string | null; to: string | null; note: string }

export interface SignalPoint {
  date: string; signal: SignalCode; score: Num; price: Num; buyZoneLow: Num; buyZoneHigh: Num; backfill: boolean;
}

export interface SignalDetail {
  symbol: string;
  name: string;
  sector: string | null;
  latest: SignalView | null;
  technicals: Record<string, Num | string | boolean | null> | null;
  valuation: Record<string, Num | string | null> | null;
  history: SignalPoint[];
  track: {
    bySignal: TrackRow[];
    recent: { date: string; signal: SignalCode; entry: Num; ret1m: Num; ret3m: Num; ret6m: Num; ret12m: Num }[];
  } | null;
}

export const SIGNAL_ORDER: Record<string, number> = { buy: 0, accumulate: 1, hold: 2, wait: 3, avoid: 4 };
