import { toNum } from '../../shared/format';
import { Holding } from './portfolio.types';

/** Pure row helpers of the Holdings list (sort, weights, CSV), also used by Mutual funds. Re-exported by holdings.ts. */

export type SortKey = 'value' | 'pnlPct' | 'pnl' | 'dayPct' | 'name' | 'invested';

const n = (v: string | number | null | undefined, missing = 0) => {
  const x = v === null || v === undefined || v === '' ? NaN : +v;
  return Number.isFinite(x) ? x : missing;
};

/** Sorted copy: numbers high → low (missing % last), name A → Z. */
export function sortRows(rows: readonly Holding[], key: SortKey): Holding[] {
  const name = (h: Holding) => h.name.toLowerCase();
  const val = (h: Holding): number => {
    switch (key) {
      case 'value': return n(h.value);
      case 'invested': return n(h.invested);
      case 'pnl': return n(h.pnl);
      case 'pnlPct': return n(h.pnlPct, -Infinity);
      case 'dayPct': return n(h.dayChangePct, -Infinity);
      default: return 0;
    }
  };
  return [...rows].sort((a, b) => {
    if (key === 'name') return name(a).localeCompare(name(b));
    const d = val(b) - val(a); // NaN when both are missing (-Infinity)
    return d && !Number.isNaN(d) ? d : name(a).localeCompare(name(b));
  });
}

/** Each holding's share of the whole portfolio's current value, in % (0 when the portfolio is worth nothing). */
export function portfolioWeights(hs: readonly Holding[]): Map<number, number> {
  const total = hs.reduce((s, h) => s + n(h.value), 0);
  return new Map(hs.map((h) => [h.id, total > 0 ? (n(h.value) / total) * 100 : 0]));
}

/** One CSV cell: quoted when needed; text that a spreadsheet would run as a formula gets a leading '. */
function csvCell(v: string | number | null | undefined, text = false): string {
  let s = v === null || v === undefined ? '' : String(v);
  if (text && /^[=+\-@\t\r]/.test(s)) s = "'" + s;
  return /[",\r\n]/.test(s) ? '"' + s.replace(/"/g, '""') + '"' : s;
}
const csvNum = (v: string | number | null | undefined) => { const x = toNum(v); return x === null ? '' : String(x); };

/**
 * The holdings as CSV (header + one line per row, CRLF), real values (never masked: exporting is the user's own
 * action). Weight = share of the whole portfolio, 2 dp.
 */
export function holdingsCsv(rows: readonly Holding[], weights: ReadonlyMap<number, number>): string {
  const head = ['Name', 'Symbol', 'Quantity', 'Avg cost', 'LTP', 'Invested', 'Current value', 'Returns (INR)', 'Returns (%)', '1D (%)', 'Weight (%)'];
  const lines = rows.map((h) => [
    csvCell(h.name, true), csvCell(h.symbol || h.isin || (h.schemeCode ? String(h.schemeCode) : ''), true),
    csvNum(h.qty), csvNum(h.avgCost), csvNum(h.ltp), csvNum(h.invested), csvNum(h.value), csvNum(h.pnl),
    csvNum(h.pnlPct), csvNum(h.dayChangePct), (weights.get(h.id) ?? 0).toFixed(2),
  ].join(','));
  return [head.join(','), ...lines].join('\r\n') + '\r\n';
}
