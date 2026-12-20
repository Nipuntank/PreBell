/**
 * "Your holding" maths for the company page (pure, unit-tested in position.spec.ts).
 * Input: the user's holdings from GET /api/portfolio/holdings (every account, stocks + funds) and the price the
 * company page shows. Several holdings of one security (one per account) fold into one position:
 * quantities add up, the average cost is quantity-weighted, value / P&L use the page's latest price.
 */
import { toNum } from '../../shared/format';
import type { Holding, HoldingsResp } from '../portfolio/portfolio.types';

/** One account's holding of the security. */
export interface PositionLine {
  holdingId: number;
  accountLabel: string;
  accountProvider: string;
  qty: number;
  avgCost: number;
  /** Dated buys exist, so the holding has tax lots (GET /api/portfolio/holdings/:id → lots). */
  hasLots: boolean;
}

export interface Position {
  qty: number;
  /** Quantity-weighted average buy price across accounts. */
  avgCost: number;
  invested: number;
  /** Price used for value and P&L (the page's latest price, else the holdings' own). */
  price: number | null;
  value: number;
  pnl: number;
  pnlPct: number | null;
  dayPnl: number | null;
  dayPnlPct: number | null;
  /** This position's value as a % of all holdings' value (0–100), null when the total is 0. */
  sharePct: number | null;
  /** Equity tax rules (long-term after 1 year) apply to every holding of it. */
  equityTaxed: boolean;
  lines: PositionLine[];
}

/** Page price facts the position is valued at (all optional: falls back to the holdings' own prices). */
export interface PagePrice {
  price: number | null;
  /** ₹ change per share today (vs previous close). */
  chgAbs: number | null;
  chgPct: number | null;
}

const num = (v: unknown): number => toNum(v as string | number | null | undefined) ?? 0;

/** Same security: instrument id first, NSE symbol as a fallback (funds never match). */
export function matchesInstrument(h: Pick<Holding, 'assetType' | 'instrumentId' | 'symbol'>, instrumentId: number | null, symbol: string): boolean {
  if (h.assetType === 'mf') return false;
  if (instrumentId !== null && h.instrumentId !== null) return h.instrumentId === instrumentId;
  return !!h.symbol && h.symbol.toUpperCase() === symbol.toUpperCase();
}

/**
 * Fold the holdings of one security into a position, or null when the user holds none of it (qty ≤ 0 everywhere).
 * `resp.totals.value` is the whole portfolio (all holdings); this position's slice of it is swapped for the
 * re-priced value so the share uses one consistent price.
 */
export function buildPosition(resp: Pick<HoldingsResp, 'holdings' | 'totals'>, instrumentId: number | null, symbol: string, page: PagePrice): Position | null {
  const mine = resp.holdings.filter((h) => matchesInstrument(h, instrumentId, symbol) && num(h.qty) > 0);
  if (!mine.length) return null;

  let qty = 0, cost = 0, invested = 0, apiValue = 0, apiDay = 0, haveDay = false, ltpValue = 0, ltpQty = 0;
  for (const h of mine) {
    const q = num(h.qty), avg = num(h.avgCost);
    qty += q;
    cost += q * avg;
    invested += toNum(h.invested) ?? q * avg;
    apiValue += num(h.value);
    const ltp = toNum(h.ltp);
    if (ltp !== null && !h.priceMissing) { ltpValue += q * ltp; ltpQty += q; }
    const d = toNum(h.dayChange);
    if (d !== null) { apiDay += d; haveDay = true; }
  }
  const avgCost = cost / qty;
  const price = page.price ?? (ltpQty > 0 ? ltpValue / ltpQty : null);
  const value = page.price !== null ? qty * page.price : apiValue;
  const pnl = value - invested;
  const pnlPct = invested > 0 ? (pnl / invested) * 100 : null;

  let dayPnl: number | null = null;
  let dayPnlPct: number | null = null;
  if (page.price !== null && page.chgAbs !== null) {
    dayPnl = qty * page.chgAbs;
    dayPnlPct = page.chgPct ?? (page.price - page.chgAbs > 0 ? (page.chgAbs / (page.price - page.chgAbs)) * 100 : null);
  } else if (haveDay) {
    dayPnl = apiDay;
    dayPnlPct = value - apiDay > 0 ? (apiDay / (value - apiDay)) * 100 : null;
  }

  const total = num(resp.totals.value) - apiValue + value;
  const sharePct = total > 0 ? Math.min(100, Math.max(0, (value / total) * 100)) : null;

  const lines: PositionLine[] = mine
    .map((h) => ({ holdingId: h.id, accountLabel: h.accountLabel, accountProvider: h.accountProvider, qty: num(h.qty), avgCost: num(h.avgCost), hasLots: h.txnCount > 0 }))
    .sort((a, b) => b.qty - a.qty || a.accountLabel.localeCompare(b.accountLabel));

  const equityTaxed = mine.every((h) => h.equityTaxed);
  return { qty, avgCost, invested, price, value, pnl, pnlPct, dayPnl, dayPnlPct, sharePct, equityTaxed, lines };
}
