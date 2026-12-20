/**
 * Display formatting used across modules (Indian grouping, ₹, %, ▲/▼, gain/loss class, "x ago").
 * Every helper accepts a number, a numeric string (Go decimals arrive as strings), null or undefined,
 * and returns '—' for anything that is not a finite number. The `inr` / `pct` / `num` / `change` pipes
 * (format.pipes.ts) wrap these for templates.
 */

export type NumLike = number | string | null | undefined;

/** Number or null (numeric strings are parsed; '', NaN and ±Infinity give null). */
export function toNum(v: NumLike): number | null {
  if (v === null || v === undefined || v === '') return null;
  const x = typeof v === 'string' ? Number(v) : v;
  return Number.isFinite(x) ? x : null;
}

const cache = new Map<string, Intl.NumberFormat>();
function nf(key: string, opts: Intl.NumberFormatOptions): Intl.NumberFormat {
  let f = cache.get(key);
  if (!f) cache.set(key, (f = new Intl.NumberFormat('en-IN', opts)));
  return f;
}
const grouped = (d: number) => nf(`n${d}`, { maximumFractionDigits: d });

/** ₹1,23,456.78 (currency style: always 2 decimals, or none with `decimals = 0`). */
export function fmtInr(v: NumLike, decimals: 0 | 2 = 2): string {
  const x = toNum(v);
  return x === null ? '—' : nf(`inr${decimals}`, { style: 'currency', currency: 'INR', maximumFractionDigits: decimals }).format(x);
}

/** ₹1,23,456.5 — ₹ + Indian grouping with up to `maxDigits` decimals (no trailing zeros). For NAVs and prices. */
export function fmtRupees(v: NumLike, maxDigits = 2): string {
  const x = toNum(v);
  return x === null ? '—' : '₹' + grouped(maxDigits).format(x);
}

/** 1,23,456.78 — Indian grouping with up to `maxDigits` decimals. */
export function fmtNum(v: NumLike, maxDigits = 2): string {
  const x = toNum(v);
  return x === null ? '—' : grouped(maxDigits).format(x);
}

/** +1,234.5 / -12 — like fmtNum with a '+' on positives. */
export function fmtSigned(v: NumLike, maxDigits = 2): string {
  const x = toNum(v);
  return x === null ? '—' : plusSign(x) + grouped(maxDigits).format(x);
}

/** +1.23% / -0.45% (fixed decimals). `signed = false` drops the '+'. */
export function fmtPct(v: NumLike, signed = true, digits = 2): string {
  const x = toNum(v);
  return x === null ? '—' : `${signed ? plusSign(x) : ''}${x.toFixed(digits)}%`;
}

/** ▲ +1.23% / ▼ -0.45% / 0.00% — a price or growth change with its arrow. */
export function fmtChange(v: NumLike, digits = 2): string {
  const x = toNum(v);
  if (x === null) return '—';
  const a = changeArrow(x);
  return `${a ? a + ' ' : ''}${plusSign(x)}${x.toFixed(digits)}%`;
}

/** 12.3 — fixed decimals, '—' when missing. */
export function fmtFixed(v: NumLike, digits = 1): string {
  const x = toNum(v);
  return x === null ? '—' : x.toFixed(digits);
}

/** ₹ crore → "₹4,79,315 cr" / "₹4.79 lakh cr". */
export function fmtCrore(v: NumLike, digits = 0): string {
  const x = toNum(v);
  if (x === null) return '—';
  if (Math.abs(x) >= 100000) return `₹${grouped(2).format(x / 100000)} lakh cr`;
  return `₹${grouped(digits).format(x)} cr`;
}

/** '+' for positive numbers, '' otherwise — pair with `| inr` so gain/loss colours always carry a sign. */
export function plusSign(v: NumLike): string {
  const x = toNum(v);
  return x !== null && x > 0 ? '+' : '';
}

/** ▲ for a rise, ▼ for a fall, '' for zero or missing. */
export function changeArrow(v: NumLike): '▲' | '▼' | '' {
  const x = toNum(v);
  return x === null || x === 0 ? '' : x > 0 ? '▲' : '▼';
}

/** 'text-gain' / 'text-loss' / '' — the P&L colour for a signed number (zero and missing stay neutral). */
export function changeClass(v: NumLike): '' | 'text-gain' | 'text-loss' {
  const x = toNum(v);
  return x === null || x === 0 ? '' : x > 0 ? 'text-gain' : 'text-loss';
}

/** "just now", "5 min ago", "3 h ago", "2 d ago", else "4 Dec". */
export function timeAgo(iso: string | null | undefined, now = Date.now()): string {
  if (!iso) return '';
  const t = new Date(iso).getTime();
  if (!Number.isFinite(t)) return '';
  const s = Math.max(0, Math.round((now - t) / 1000));
  if (s < 60) return 'just now';
  if (s < 3600) return `${Math.floor(s / 60)} min ago`;
  if (s < 86400) return `${Math.floor(s / 3600)} h ago`;
  if (s < 7 * 86400) return `${Math.floor(s / 86400)} d ago`;
  return new Date(iso).toLocaleDateString('en-IN', { day: 'numeric', month: 'short' });
}
