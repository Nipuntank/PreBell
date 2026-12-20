/** Review list (starred + held) shapes. */
import { Num } from '../../shared/api-types';
import { SignalView, TrackSummary } from '../signals/signals.types';

export interface StarRef { id: number; instrumentId: number | null; schemeCode: number | null; targetPrice: Num; note: string | null }

export interface StarView {
  id: number; type: string; instrumentId: number | null; schemeCode: number | null; symbol: string | null; name: string;
  price: Num; priceDate: string | null; priceSource: string; changePct: Num; targetPrice: Num; toTargetPct: Num;
  note: string | null; createdAt: string;
}

export interface ReviewNews { title: string; url: string | null; publishedAt: string; direction: string | null; size: string | null }

export interface ReviewItem {
  key: string;
  instrumentId: number | null;
  schemeCode: number | null;
  symbol: string | null;
  name: string;
  type: string;
  sector: string | null;
  starId: number | null;
  starred: boolean;
  held: boolean;
  holdingQty: Num;
  holdingValue: Num;
  price: Num;
  priceDate: string | null;
  priceSource: string;
  changePct: Num;
  targetPrice: Num;
  toTargetPct: Num;
  note: string | null;
  signal: SignalView | null;
  news: ReviewNews | null;
  track: { n: number; avg3m: Num; hit3m: Num } | null;
}

export interface ReviewResponse { asOf: string | null; items: ReviewItem[]; trackRecord: TrackSummary | null }

/** Review list scopes (tabs): everything, only what you hold, only what you bookmarked. */
export type ReviewScope = 'all' | 'held' | 'starred';

export interface ReviewTag { key: 'held' | 'starred'; label: string; icon: string; cls: string; title: string }

const qty = (v: Num) => (v === null || v === undefined || v === '' ? 0 : Number(v));

/** Held = the API says held AND the quantity is above 0 (a fully sold position is not "in portfolio"). */
export function isHeld(i: Pick<ReviewItem, 'held' | 'holdingQty'>): boolean {
  return i.held && qty(i.holdingQty) > 0;
}

/**
 * Tags for one row. "In portfolio" only for a quantity above 0; "Bookmarked" only for a real star (bookmark).
 * A held stock that was never bookmarked gets no bookmark tag; one that is both gets both, once.
 */
export function reviewTags(i: Pick<ReviewItem, 'held' | 'holdingQty' | 'starred' | 'starId'>): ReviewTag[] {
  const t: ReviewTag[] = [];
  if (isHeld(i)) t.push({ key: 'held', label: 'In portfolio', icon: 'pi pi-wallet', cls: 'chip chip-held', title: 'You hold this' });
  if (i.starred && i.starId !== null) t.push({ key: 'starred', label: 'Bookmarked', icon: 'pi pi-bookmark-fill', cls: 'chip chip-star', title: 'You bookmarked this' });
  return t;
}

/** One row per security (merges duplicates defensively: flags OR-ed, star fields from the starred copy). */
export function dedupeReview(items: readonly ReviewItem[]): ReviewItem[] {
  const by = new Map<string, ReviewItem>();
  for (const it of items) {
    const k = it.instrumentId !== null ? `i${it.instrumentId}` : `m${it.schemeCode}`;
    const prev = by.get(k);
    if (!prev) { by.set(k, it); continue; }
    const star = prev.starred ? prev : it;
    const hold = isHeld(prev) ? prev : it;
    by.set(k, {
      ...prev, held: prev.held || it.held, holdingQty: hold.holdingQty, holdingValue: hold.holdingValue,
      starred: prev.starred || it.starred, starId: star.starId, targetPrice: star.targetPrice, toTargetPct: star.toTargetPct, note: star.note,
    });
  }
  return [...by.values()];
}

/** Rows for a tab. */
export function inScope(items: readonly ReviewItem[], scope: ReviewScope): ReviewItem[] {
  if (scope === 'held') return items.filter(isHeld);
  if (scope === 'starred') return items.filter((i) => i.starred && i.starId !== null);
  return [...items];
}
