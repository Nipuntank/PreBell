import { toNum } from '../../shared/format';
import { matchesHolding, summarizeHoldings } from '../portfolio/account-summary';
import { SummaryTotals } from '../portfolio/holdings-summary';
import { sortRows } from '../portfolio/holdings-rows';
import { Holding } from '../portfolio/portfolio.types';

/** Category bucket of a fund for the "MUTUAL FUNDS ▾" scope menu. */
export type FundBucket = 'equity' | 'debt' | 'hybrid' | 'gold' | 'other';

/** Menu order and labels; a bucket only shows when it has funds. */
export const FUND_BUCKETS: readonly { value: FundBucket; label: string }[] = [
  { value: 'equity', label: 'Equity' },
  { value: 'debt', label: 'Debt' },
  { value: 'hybrid', label: 'Hybrid' },
  { value: 'gold', label: 'Gold & silver' },
  { value: 'other', label: 'Other' },
];
const KNOWN = new Set<string>(['equity', 'debt', 'hybrid', 'gold']);

/**
 * The fund's bucket. The API already classifies each fund from its AMFI category + name (`assetClass`, see
 * MFAssetClass in api/internal/portfolio/valuation.go — index funds / FoFs by what they track); when that is missing
 * the category text decides: "Equity Scheme …" / ELSS, "Debt Scheme …", "Hybrid Scheme …" / solution oriented, gold / silver
 * (one "Gold & silver" bucket).
 */
export function fundBucket(h: Pick<Holding, 'assetClass' | 'mf'>): FundBucket {
  if (KNOWN.has(h.assetClass)) return h.assetClass as FundBucket;
  if (h.assetClass === 'silver') return 'gold';
  const c = (h.mf?.category ?? '').toLowerCase();
  if (c.includes('gold') || c.includes('silver')) return 'gold';
  if (c.startsWith('equity scheme') || c.includes('elss')) return 'equity';
  if (c.startsWith('debt scheme')) return 'debt';
  if (c.startsWith('hybrid scheme') || c.includes('solution oriented')) return 'hybrid';
  return 'other';
}

export interface BucketOpt { value: FundBucket | ''; label: string; count: number }

/** "All funds" + each bucket that has funds, with counts. */
export function bucketOpts(funds: readonly Holding[]): BucketOpt[] {
  const counts = new Map<FundBucket, number>();
  for (const f of funds) { const b = fundBucket(f); counts.set(b, (counts.get(b) ?? 0) + 1); }
  return [
    { value: '', label: 'All funds', count: funds.length },
    ...FUND_BUCKETS.filter((b) => counts.has(b.value)).map((b) => ({ ...b, count: counts.get(b.value)! })),
  ];
}

/** Case-insensitive match on fund name, AMC, category (and ISIN / symbol). */
export function matchesFund(h: Holding, q: string): boolean {
  const t = q.trim().toLowerCase();
  if (!t) return true;
  return matchesHolding(h, t) || !!h.mf?.category?.toLowerCase().includes(t);
}

export interface FundFilter { account: number | ''; bucket: FundBucket | ''; q: string }

/** Funds in the account (all when ''), bucket (all when '') and matching the search text. */
export function filterFunds(funds: readonly Holding[], f: FundFilter): Holding[] {
  return funds.filter((h) => (f.account === '' || h.accountId === f.account) && (!f.bucket || fundBucket(h) === f.bucket) && matchesFund(h, f.q));
}

export type FundSortKey = 'value' | 'pnlPct' | 'pnl' | 'invested' | 'xirr' | 'name';
export const FUND_SORTS: readonly { label: string; value: FundSortKey }[] = [
  { label: 'Current value', value: 'value' },
  { label: 'Returns %', value: 'pnlPct' },
  { label: 'Returns ₹', value: 'pnl' },
  { label: 'Invested', value: 'invested' },
  { label: 'XIRR', value: 'xirr' },
  { label: 'Name', value: 'name' },
];

/** Sorted copy: numbers high → low (no XIRR / % last), name A → Z; ties by name. Same rules as Holdings. */
export function sortFunds(rows: readonly Holding[], key: FundSortKey): Holding[] {
  if (key !== 'xirr') return sortRows(rows, key);
  const x = (h: Holding) => (h.xirr === null || !Number.isFinite(h.xirr) ? -Infinity : h.xirr);
  const name = (h: Holding) => h.name.toLowerCase();
  return [...rows].sort((a, b) => {
    const d = x(b) - x(a);
    return d && !Number.isNaN(d) ? d : name(a).localeCompare(name(b));
  });
}

/**
 * Summary card numbers for the shown funds (same maths as Holdings). 1D returns is null — the card shows "—" — when
 * no fund has a NAV day change (rather than a made-up ₹0).
 */
export function fundTotals(rows: readonly Holding[]): SummaryTotals {
  const s = summarizeHoldings(rows);
  const hasDay = rows.some((h) => toNum(h.dayChange) !== null);
  return { ...s, dayChange: hasDay ? s.dayChange : null, dayChangePct: hasDay ? s.dayChangePct : null };
}

/** localStorage key of the sort choice. */
export const MF_SORT_KEY = 'prebell.mfSort';
function browserStorage(): Storage | null {
  try { return typeof localStorage === 'undefined' ? null : localStorage; } catch { return null; }
}
export function loadFundSort(store: Pick<Storage, 'getItem'> | null = browserStorage()): FundSortKey {
  try {
    const v = store?.getItem(MF_SORT_KEY);
    return FUND_SORTS.some((o) => o.value === v) ? (v as FundSortKey) : 'value';
  } catch { return 'value'; }
}
export function saveFundSort(k: FundSortKey, store: Pick<Storage, 'setItem'> | null = browserStorage()): void {
  try { store?.setItem(MF_SORT_KEY, k); } catch { /* not kept */ }
}
