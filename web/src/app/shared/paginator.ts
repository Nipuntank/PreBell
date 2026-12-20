import { Component, computed, input, model, output } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { PAGE_SIZE, pageCount, pageWindow, rangeLabel } from './pagination';
import { AppSelect } from './select';

/**
 * Pager for long lists: Prev · 1 … 4 5 6 … 12 · Next, "Showing 21–40 of 230", optional page-size select.
 * Phones get a compact Prev · "Page 3 of 12" · Next. Hidden when everything fits on one page.
 *
 * Known total (client-side lists — slice with `pageSlice`):
 *   <app-paginator [page]="pg.page()" [total]="rows().length" [shown]="pageRows().length" (pageChange)="pg.go($event)" [scrollTarget]="list" />
 * Cursor API (no total — see `CursorPager`): pages known so far + Next while there is more:
 *   <app-paginator [page]="pg.page()" [pages]="pager.known()" [hasNext]="pager.hasNext(pg.page())" [shown]="items().length" … />
 *
 * Emits `pageChange` (the page-size select writes `pageSize`, two-way); scrolls `scrollTarget` into view on a page change.
 * The host is hidden (with its own padding/border classes) when there is only one page.
 */
@Component({
  selector: 'app-paginator',
  imports: [FormsModule, AppSelect],
  host: { '[class.block]': 'visible()', '[class.hidden]': '!visible()' },
  styles: [`
    .pg { display: flex; flex-wrap: wrap; align-items: center; justify-content: center; gap: .5rem .75rem; }
    @media (min-width: 40rem) { .pg { justify-content: space-between; } }
    .pg-list { display: flex; align-items: center; gap: .25rem; list-style: none; margin: 0; padding: 0; }
    .pg-btn {
      display: inline-flex; align-items: center; justify-content: center; gap: .375rem;
      min-width: var(--control-h); height: var(--control-h); padding: 0 .625rem;
      border: 1px solid var(--border-control); border-radius: var(--radius-control); background: var(--surface);
      color: var(--text); font-size: .875rem; font-weight: 600; font-variant-numeric: tabular-nums; cursor: pointer;
      transition: background-color .15s, border-color .15s, color .15s;
    }
    .pg-btn:hover:not(:disabled):not([aria-current]) { background: var(--surface-hover); }
    .pg-btn:disabled { opacity: .45; cursor: not-allowed; }
    .pg-btn[aria-current='page'] { background: var(--accent-soft); color: var(--accent-text); border-color: color-mix(in srgb, var(--accent) 45%, transparent); cursor: default; }
    .pg-gap { min-width: 1.5rem; text-align: center; color: var(--text-faint); }
    .pg-size { width: 7.5rem; }
  `],
  template: `
    @if (visible()) {
      <nav class="pg" [attr.aria-label]="ariaLabel()">
        <div class="hidden sm:flex items-center gap-3 text-xs text-text-muted min-w-0">
          @if (range()) {
            <span aria-live="polite">Showing <span class="price font-semibold text-text">{{ range() }}</span>@if (total() !== null) { of <span class="price">{{ total() }}</span> }</span>
          }
          @if (pageSizes().length) {
            <app-select class="pg-size" [options]="sizeOpts()" [ngModel]="pageSize()" (ngModelChange)="setSize($event)" size="small" ariaLabel="Rows per page" />
          }
        </div>

        <ul class="pg-list">
          <li>
            <button type="button" class="pg-btn" [disabled]="busy() || page() <= 1" (click)="go(page() - 1)" aria-label="Previous page">
              <i class="pi pi-angle-left text-xs" aria-hidden="true"></i><span>Prev</span>
            </button>
          </li>
          <li class="sm:hidden px-2 text-sm text-text-muted" aria-live="polite">
            Page <span class="price font-semibold text-text">{{ page() }}</span>@if (total() !== null) { of <span class="price">{{ last() }}</span> }
          </li>
          @for (s of slots(); track $index) {
            <li class="hidden sm:block">
              @if (s === '…') { <span class="pg-gap" aria-hidden="true">…</span> }
              @else {
                <button type="button" class="pg-btn" [attr.aria-current]="s === page() ? 'page' : null" [disabled]="busy() && s !== page()"
                        [attr.aria-label]="'Page ' + s" (click)="go(s)">{{ s }}</button>
              }
            </li>
          }
          <li>
            <button type="button" class="pg-btn" [disabled]="busy() || !canNext()" (click)="go(page() + 1)" aria-label="Next page">
              <span>Next</span><i class="pi pi-angle-right text-xs" aria-hidden="true"></i>
            </button>
          </li>
        </ul>
      </nav>
    }
  `,
})
export class AppPaginator {
  /** Current page, 1-based. */
  page = model(1);
  /** Items per page. */
  pageSize = model(PAGE_SIZE);
  /** Total items when known (client-side lists). Leave null for cursor APIs. */
  total = input<number | null>(null);
  /** Cursor mode: pages known so far (numbered buttons 1…pages). Ignored when `total` is set. */
  pages = input<number | null>(null);
  /** Cursor mode: a page exists after the current one. Ignored when `total` is set. */
  hasNext = input(false);
  /** Items on the current page, for "Showing 21–40". */
  shown = input<number | null>(null);
  /** Offer a rows-per-page select with these sizes (e.g. [20, 50, 100]); empty = no select. */
  pageSizes = input<readonly number[]>([]);
  /** Element to scroll to the top of on a page change (the list or its card). */
  scrollTarget = input<HTMLElement | null>(null);
  /** Disables the buttons while a page loads. */
  busy = input(false);
  ariaLabel = input('Pagination');

  /** Fires after `page` changes from a click (bind it to the URL / loader). */
  readonly pageChange = output<number>();

  protected last = computed(() => {
    const t = this.total();
    if (t !== null) return pageCount(t, this.pageSize());
    return Math.max(this.pages() ?? 1, this.page());
  });
  protected canNext = computed(() => (this.total() !== null ? this.page() < this.last() : this.page() < this.last() || this.hasNext()));
  protected slots = computed(() => pageWindow(this.page(), this.last()));
  protected range = computed(() => {
    const t = this.total();
    const shown = this.shown() ?? (t !== null ? Math.max(0, Math.min(this.pageSize(), t - (this.page() - 1) * this.pageSize())) : 0);
    return rangeLabel(this.page(), this.pageSize(), shown);
  });
  protected visible = computed(() => this.page() > 1 || this.canNext());
  protected sizeOpts = computed(() => this.pageSizes().map((s) => ({ label: `${s} / page`, value: s })));

  protected go(p: number): void {
    if (p < 1 || p === this.page() || (p > this.page() && !this.canNext())) return;
    this.page.set(p);
    this.pageChange.emit(p);
    this.scroll();
  }

  protected setSize(s: number): void {
    if (!s || s === this.pageSize()) return;
    this.pageSize.set(s);
    if (this.page() !== 1) {
      this.page.set(1);
      this.pageChange.emit(1);
    }
    this.scroll();
  }

  private scroll(): void {
    const el = this.scrollTarget();
    if (!el) return;
    // Clear the sticky mobile header (0 on desktop, where it is hidden).
    const offset = (document.querySelector<HTMLElement>('header.sticky')?.offsetHeight ?? 0) + 12;
    const top = el.getBoundingClientRect().top;
    if (top >= offset - 12 && top < window.innerHeight / 2) return; // list top already on screen
    el.style.scrollMarginTop = `${offset}px`;
    const reduce = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches;
    el.scrollIntoView({ block: 'start', behavior: reduce ? 'auto' : 'smooth' });
  }
}
