import { DatePipe } from '@angular/common';
import { Component, DestroyRef, effect, inject, input, signal, untracked } from '@angular/core';
import { RouterLink } from '@angular/router';
import { Subscription } from 'rxjs';
import { apiError } from '../../core/api.service';
import { CardHeader } from '../../shared/card-header';
import { ErrorBanner } from '../../shared/error-banner';
import { CursorPager, injectPageParam, loadCursorPage, PAGE_SIZE } from '../../shared/pagination';
import { AppPaginator } from '../../shared/paginator';
import { Skeleton } from '../../shared/skeleton';
import { NewsList } from './news-list';
import { P4Item, P4Page } from './news.types';
import { NewsService } from './news.service';

/**
 * Standalone news + filings + impact widget for the company page:
 *   <app-instrument-news [symbol]="sym" />
 * GET /api/news/instrument/{symbol}: latest items, impact chips, upcoming board meetings / results dates.
 * 20 per page (cursor API → `CursorPager`), page in the URL as ?page=N.
 */
@Component({
  selector: 'app-instrument-news',
  imports: [DatePipe, RouterLink, NewsList, Skeleton, CardHeader, ErrorBanner, AppPaginator],
  template: `
    <section #box class="card p-4">
      <app-card-header icon="pi pi-megaphone">News &amp; filings
        <a actions [routerLink]="['/news']" [queryParams]="{ symbol: symbol() }" class="link text-xs">All news →</a>
      </app-card-header>
      @if (upcoming().length) {
        <ul class="mt-2 text-xs text-text">
          @for (u of upcoming(); track u.date + u.subject) {
            <li class="py-0.5">📅 {{ u.date | date: 'd MMM' }} — {{ u.subject }}</li>
          }
        </ul>
      }
      <app-error-banner class="mt-2" [message]="error()" />
      @if (loading()) { <div class="mt-2"><app-skeleton [count]="4" /></div> }
      @else { <app-news-list [items]="items()" [showCompanies]="false" empty="No news or filings for this company yet." /> }
      <app-paginator class="pt-3 border-t border-divider" [page]="pg.page()" [pageSize]="limit()" [pages]="pager.known()"
                     [hasNext]="pager.hasNext(pg.page())" [shown]="loading() ? 0 : items().length" [busy]="loading()"
                     [scrollTarget]="box" (pageChange)="pg.go($event)" ariaLabel="Company news pages" />
    </section>
  `,
})
export class InstrumentNews {
  private svc = inject(NewsService);
  symbol = input.required<string>();
  /** Items per page. */
  limit = input(PAGE_SIZE);
  items = signal<P4Item[]>([]);
  upcoming = signal<NonNullable<P4Page['upcoming']>>([]);
  loading = signal(true);
  error = signal<string | null>(null);

  protected readonly pg = injectPageParam();
  readonly pager = new CursorPager();
  private lastSymbol = '';
  private sub?: Subscription;

  constructor() {
    effect(() => {
      const s = this.symbol();
      const page = this.pg.page();
      if (s) untracked(() => this.fetch(s, page));
    });
    inject(DestroyRef).onDestroy(() => this.sub?.unsubscribe());
  }

  private fetch(sym: string, page: number): void {
    if (sym !== this.lastSymbol) {
      this.lastSymbol = sym;
      this.pager.reset();
      this.upcoming.set([]);
    }
    this.sub?.unsubscribe();
    this.loading.set(true);
    this.error.set(null);
    const base = { limit: this.limit() };
    this.sub = loadCursorPage(this.pager, page, (cursor) => this.svc.instrument(sym, cursor ? { ...base, before: cursor } : base)).subscribe({
      next: (r) => {
        if ('redirect' in r) { this.pg.go(r.redirect, true); return; }
        this.items.set(r.response.items);
        if (r.page === 1 || !this.upcoming().length) this.upcoming.set(r.response.upcoming ?? []);
        this.loading.set(false);
      },
      error: (e) => {
        this.error.set(e?.status === 404 ? 'Unknown symbol.' : apiError(e, 'Could not load news.'));
        this.loading.set(false);
      },
    });
  }
}
