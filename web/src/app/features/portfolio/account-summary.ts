import { Holding } from './portfolio.types';

/**
 * Per-account numbers for Accounts & brokers, computed from /api/portfolio/holdings rows (which carry
 * `accountId`). Mirrors the API's `summarize()` (modules/portfolio/portfolio.go): P&L = value − invested,
 * P&L % = P&L / invested, day % = day change / (value − day change); amounts rounded to paise, % to 2 dp.
 */
export interface AccountSummary {
  invested: number;
  value: number;
  pnl: number;
  pnlPct: number | null;
  dayChange: number;
  dayChangePct: number | null;
  /** Holdings in the account (stocks + funds). */
  count: number;
  /** Stocks, ETFs, SGBs, REITs… (everything but mutual funds). */
  stocks: number;
  funds: number;
  /** Latest price date among the holdings (YYYY-MM-DD), null if none has a price. */
  priceAsOf: string | null;
  /** Latest holding as-of date (last import / edit), YYYY-MM-DD. */
  asOf: string | null;
}

/** A holding plus its weight inside its account (0–100) and sortable numbers. */
export type AccountHolding = Holding & { acctWeight: number; n: HoldingNums };

export interface HoldingNums { qty: number; avg: number; ltp: number; value: number; pnl: number; pnlPct: number; dayPct: number; weight: number }

const num = (v: string | number | null | undefined): number => {
  const x = typeof v === 'number' ? v : v === null || v === undefined || v === '' ? NaN : Number(v);
  return Number.isFinite(x) ? x : 0;
};
const round2 = (x: number) => Math.round((x + Number.EPSILON) * 100) / 100;
const day = (s: string | null | undefined) => (s ? s.slice(0, 10) : null);
const maxDay = (a: string | null, b: string | null) => (!a ? b : !b ? a : a > b ? a : b);

export function isFund(h: Pick<Holding, 'assetType'>): boolean {
  return h.assetType === 'mf';
}

export function summarizeHoldings(hs: readonly Holding[]): AccountSummary {
  let invested = 0, value = 0, dayChange = 0, funds = 0;
  let priceAsOf: string | null = null, asOf: string | null = null;
  for (const h of hs) {
    invested += num(h.invested);
    value += num(h.value);
    dayChange += num(h.dayChange);
    if (isFund(h)) funds++;
    if (!h.priceMissing) priceAsOf = maxDay(priceAsOf, day(h.priceAsOf));
    asOf = maxDay(asOf, day(h.asOf));
  }
  invested = round2(invested);
  value = round2(value);
  dayChange = round2(dayChange);
  const pnl = round2(value - invested);
  const prev = value - dayChange;
  return {
    invested, value, pnl, dayChange,
    pnlPct: invested > 0 ? round2((pnl / invested) * 100) : null,
    dayChangePct: dayChange !== 0 && prev > 0 ? round2((dayChange / prev) * 100) : null,
    count: hs.length, stocks: hs.length - funds, funds, priceAsOf, asOf,
  };
}

/** Holdings grouped by account id (order kept). */
export function groupByAccount(hs: readonly Holding[]): Map<number, Holding[]> {
  const out = new Map<number, Holding[]>();
  for (const h of hs) {
    const list = out.get(h.accountId);
    if (list) list.push(h);
    else out.set(h.accountId, [h]);
  }
  return out;
}

/** The account's holdings with their weight in the account (value / account value × 100, 2 dp). */
export function withAccountWeights(hs: readonly Holding[]): AccountHolding[] {
  const total = hs.reduce((s, h) => s + num(h.value), 0);
  return hs.map((h) => {
    const acctWeight = total > 0 ? round2((num(h.value) / total) * 100) : 0;
    return {
      ...h, acctWeight,
      n: {
        qty: num(h.qty), avg: num(h.avgCost), ltp: num(h.ltp), value: num(h.value), pnl: num(h.pnl),
        pnlPct: h.pnlPct === null ? -Infinity : num(h.pnlPct), dayPct: h.dayChangePct === null ? -Infinity : num(h.dayChangePct),
        weight: acctWeight,
      },
    };
  });
}

export type HoldingSortKey = 'name' | keyof HoldingNums;
export interface HoldingSort { key: HoldingSortKey; dir: 1 | -1 }

/** Sorted copy. Name sorts by symbol (else name), A→Z for dir 1; numbers ascending for dir 1. */
export function sortHoldings(rows: readonly AccountHolding[], s: HoldingSort): AccountHolding[] {
  const label = (h: AccountHolding) => (h.symbol || h.name).toLowerCase();
  return [...rows].sort((a, b) => {
    const d = s.key === 'name' ? label(a).localeCompare(label(b)) : a.n[s.key] - b.n[s.key];
    return d ? d * s.dir : label(a).localeCompare(label(b)); // NaN (two missing values) falls through to the name
  });
}

/** Case-insensitive match on symbol, name, ISIN, sector or fund AMC. */
export function matchesHolding(h: Holding, q: string): boolean {
  const t = q.trim().toLowerCase();
  if (!t) return true;
  return [h.symbol, h.name, h.isin, h.sector, h.mf?.amc].some((x) => !!x && x.toLowerCase().includes(t));
}

export interface SectorSlice { label: string; value: number; pct: number }

/**
 * Account value by sector: stocks by `sector` ("Unknown" when missing), every fund under "Mutual funds",
 * largest first; slices after the first `top` are folded into "Other". pct is of the account value (1 dp).
 */
export function sectorSlices(hs: readonly Holding[], top = 6): SectorSlice[] {
  const by = new Map<string, number>();
  let total = 0;
  for (const h of hs) {
    const v = num(h.value);
    total += v;
    const k = isFund(h) ? 'Mutual funds' : h.sector || 'Unknown';
    by.set(k, (by.get(k) ?? 0) + v);
  }
  if (total <= 0) return [];
  const sorted = [...by.entries()].sort((a, b) => b[1] - a[1]);
  const head = sorted.slice(0, top);
  const rest = sorted.slice(top).reduce((s, [, v]) => s + v, 0);
  if (rest > 0) head.push(['Other', rest]);
  return head.map(([label, value]) => ({ label, value: round2(value), pct: Math.round((value / total) * 1000) / 10 }));
}

const UPPER = new Set(['cams', 'nsdl', 'cdsl', 'hdfc', 'icici']);
/** 'groww' → 'Groww', 'cams' → 'CAMS', 'angel' → 'Angel One'. */
export function providerLabel(p: string | null | undefined): string {
  if (!p) return '';
  if (p === 'angel') return 'Angel One';
  if (p === 'kfintech') return 'KFintech';
  return UPPER.has(p) ? p.toUpperCase() : p.charAt(0).toUpperCase() + p.slice(1);
}

/** 'demat' → 'Demat', 'mf_folio' → 'MF folio'. */
export function kindLabel(k: string | null | undefined): string {
  if (k === 'mf_folio') return 'MF folio';
  if (!k) return '';
  const s = k.replace(/_/g, ' ');
  return s.charAt(0).toUpperCase() + s.slice(1);
}

const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
/** '2026-11-30' or '2026-11-30T00:00:00Z' → '30 Nov 2026' (date part as written, no time-zone shift). */
export function fmtDay(iso: string | null | undefined): string {
  const m = /^(\d{4})-(\d{2})-(\d{2})/.exec(iso ?? '');
  return m ? `${+m[3]} ${MONTHS[+m[2] - 1]} ${m[1]}` : '—';
}
