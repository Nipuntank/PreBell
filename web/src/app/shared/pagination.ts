import { computed, inject, Signal, signal, WritableSignal } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { ActivatedRoute, Router } from '@angular/router';
import { defer, map, Observable, of, switchMap } from 'rxjs';

/** Default page size for every paged list. */
export const PAGE_SIZE = 20;

/** A numbered page or a gap marker. */
export type PageSlot = number | '…';

/** "?page=3" → 3. Anything missing, non-numeric or < 1 gives 1. */
export function parsePage(v: string | null | undefined): number {
  const x = Number(v);
  return Number.isInteger(x) && x >= 1 ? x : 1;
}

/** Number of pages for `total` items (at least 1). */
export function pageCount(total: number, size = PAGE_SIZE): number {
  return Math.max(1, Math.ceil(Math.max(0, total) / Math.max(1, size)));
}

/** The items of page `page` (1-based) of an already loaded list. */
export function pageSlice<T>(items: readonly T[], page: number, size = PAGE_SIZE): T[] {
  const start = (Math.max(1, page) - 1) * size;
  return items.slice(start, start + size);
}

/**
 * Numbered buttons with gaps: first and last page, the current page and `siblings` either side.
 *   pageWindow(5, 20) → [1, '…', 4, 5, 6, '…', 20]
 *   pageWindow(2, 4)  → [1, 2, 3, 4]
 * Up to 7 pages are all shown; a gap that would hide a single page shows that page instead.
 */
export function pageWindow(page: number, last: number, siblings = 1): PageSlot[] {
  if (last <= 2 * siblings + 5) return Array.from({ length: Math.max(1, last) }, (_, i) => i + 1); // few pages: show all
  const p = Math.min(Math.max(1, page), last);
  const lo = Math.max(2, p - siblings);
  const hi = Math.min(last - 1, p + siblings);
  const out: PageSlot[] = [1];
  if (lo > 3) out.push('…');
  else for (let i = 2; i < lo; i++) out.push(i);
  for (let i = lo; i <= hi; i++) out.push(i);
  if (hi < last - 2) out.push('…');
  else for (let i = hi + 1; i < last; i++) out.push(i);
  out.push(last);
  return out;
}

/** "21–40" for page 2 with 20 items shown; '' when the page is empty. */
export function rangeLabel(page: number, size: number, shown: number): string {
  if (shown <= 0) return '';
  const from = (Math.max(1, page) - 1) * size + 1;
  return from === from + shown - 1 ? `${from}` : `${from}–${from + shown - 1}`;
}

/**
 * Page numbers on top of a cursor API (`?before=<cursor>` → `{ items, nextCursor }`).
 * Page 1 has no cursor; page N+1's cursor is page N's `nextCursor`. Remembers every cursor it has seen,
 * so Prev / Next and visited numbered pages work without refetching from the start, and never invents a total.
 *
 *   const pager = new CursorPager();
 *   if (!pager.canOpen(page)) … walk forward with pager.walkStart(page) …
 *   fetch(pager.cursorFor(page)) → pager.record(page, res.nextCursor)
 */
export class CursorPager {
  /** cursors[i] = cursor that loads page i + 1 (cursors[0] = null = first page). */
  private readonly cursors = signal<(string | null)[]>([null]);
  /** Highest page loaded so far (0 = none). */
  readonly loaded = signal(0);

  /** Pages known so far (loaded ones). Shown as numbered buttons. */
  readonly known = computed(() => this.loaded());

  /** Cursor that loads `page`, or undefined when that page is not reachable yet. */
  cursorFor(page: number): string | null | undefined {
    if (page < 1) return undefined;
    if (page === 1) return null;
    const c = this.cursors()[page - 1];
    return c ? c : undefined;
  }

  /** True when `page` can be fetched directly (page 1, or the page after one already loaded with a nextCursor). */
  canOpen(page: number): boolean {
    return this.cursorFor(page) !== undefined;
  }

  /** True when there is a page after `page` (a later page was loaded, or `page` came back with a nextCursor). */
  hasNext(page: number): boolean {
    return page < this.loaded() || !!this.cursors()[page];
  }

  /** Highest page ≤ `page` that can be fetched directly: where a deep-link walk starts. */
  walkStart(page: number): number {
    for (let p = Math.min(page, this.loaded() + 1); p > 1; p--) if (this.canOpen(p)) return p;
    return 1;
  }

  /** Store what page `page` returned. A null `nextCursor` marks it as the last page. */
  record(page: number, nextCursor: string | null): void {
    this.cursors.update((cs) => {
      const out = cs.slice(0, Math.max(cs.length, page + 1));
      out[page] = nextCursor || null;
      if (!nextCursor) out.length = page + 1; // nothing after this page any more
      return out;
    });
    this.loaded.update((l) => (nextCursor ? Math.max(l, page) : page));
  }

  /** `page` came back empty (the previous page's cursor pointed past the end): forget it. */
  dropAfter(page: number): void {
    this.cursors.update((cs) => {
      const out = cs.slice(0, page + 1);
      out[page] = null;
      return out;
    });
    this.loaded.set(Math.max(0, page));
  }

  /** Forget every cursor (the filter changed). */
  reset(): void {
    this.cursors.set([null]);
    this.loaded.set(0);
  }
}

/** One response of a cursor API. */
export interface CursorPage<T> { items: T[]; nextCursor: string | null }

/** What `loadCursorPage` ends with: the page's response, or the page to send the user to instead. */
export type CursorResult<R> = { page: number; response: R } | { redirect: number };

/** Deep links walk forward at most this many pages before giving up (→ page 1). */
export const WALK_CAP = 20;

/**
 * Loads page `page` of a cursor API through `pager`: directly when its cursor is known, else by walking forward
 * from the last reachable page (one request per page, at most `cap` pages). Records every cursor it sees.
 * Ends with `{ page, response }`, or `{ redirect }` when the page does not exist (past the end → page 1;
 * an empty page after a full one → the page before). Unsubscribe to cancel (e.g. the user clicked again).
 *
 *   loadCursorPage(pager, 3, (cursor) => api.get('/api/news', { …, ...(cursor ? { before: cursor } : {}) }))
 */
export function loadCursorPage<T, R extends CursorPage<T>>(
  pager: CursorPager, page: number, fetch: (cursor: string | null) => Observable<R>, cap = WALK_CAP,
): Observable<CursorResult<R>> {
  const start = pager.canOpen(page) ? page : pager.walkStart(page);
  if (page - start > cap) return of({ redirect: 1 });
  const step = (p: number): Observable<CursorResult<R>> =>
    fetch(pager.cursorFor(p) ?? null).pipe(
      switchMap((res): Observable<CursorResult<R>> => {
        if (p > 1 && !res.items.length) {
          // The page before was exactly full, so its cursor pointed past the end.
          pager.dropAfter(p - 1);
          return of({ redirect: p === page ? p - 1 : 1 });
        }
        pager.record(p, res.nextCursor);
        if (p === page) return of({ page: p, response: res });
        return res.nextCursor ? step(p + 1) : of({ redirect: 1 });
      }),
    );
  return defer(() => step(start));
}

/**
 * Current page from the URL (`?page=N`, 1 when absent) and a navigate helper that writes it back
 * (page 1 removes the param). Call in an injection context (field initialiser / constructor).
 *   protected pg = injectPageParam();
 *   pg.page()          // 3
 *   pg.go(4)           // → ?page=4 (other params kept)
 *   pg.go(1, true)     // → page param removed, history entry replaced
 */
export function injectPageParam(key = 'page'): { page: Signal<number>; go: (page: number, replaceUrl?: boolean) => void } {
  const route = inject(ActivatedRoute);
  const router = inject(Router);
  const page = toSignal(route.queryParamMap.pipe(map((q) => parsePage(q.get(key)))), { initialValue: parsePage(route.snapshot.queryParamMap.get(key)) });
  const go = (p: number, replaceUrl = false) => {
    void router.navigate([], { relativeTo: route, queryParams: { [key]: p > 1 ? p : null }, queryParamsHandling: 'merge', replaceUrl });
  };
  return { page, go };
}

/** Client-side paging state for a list that is already fully loaded (see `injectClientPager`). */
export interface ClientPager<T> {
  /** Current page, clamped to the last page. */
  page: Signal<number>;
  /** Items per page (two-way bind to the paginator's `pageSize` to offer a size select). */
  size: WritableSignal<number>;
  /** All items. */
  total: Signal<number>;
  /** Items of the current page. */
  rows: Signal<T[]>;
  /** Navigate to a page (URL `?page=N`). */
  go: (page: number, replaceUrl?: boolean) => void;
}

/**
 * Page a fully loaded list 20 at a time, with the page in the URL. Call in an injection context.
 *   protected cp = injectClientPager(() => this.txns());
 *   @for (t of cp.rows(); track t.id) { … }
 *   <app-paginator [page]="cp.page()" [(pageSize)]="cp.size" [total]="cp.total()" (pageChange)="cp.go($event)" />
 * Reset to page 1 when a filter changes: `cp.go(1)` (or drop `page` from the navigation that changes the filter).
 */
export function injectClientPager<T>(items: () => readonly T[], key = 'page', size = PAGE_SIZE): ClientPager<T> {
  const { page: raw, go } = injectPageParam(key);
  const sz = signal(size);
  const total = computed(() => items().length);
  const page = computed(() => Math.min(raw(), pageCount(total(), sz())));
  const rows = computed(() => pageSlice(items(), page(), sz()));
  return { page, size: sz, total, rows, go };
}
