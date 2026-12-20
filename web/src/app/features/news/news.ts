import { DatePipe } from '@angular/common';
import { Component, computed, DestroyRef, inject, OnInit, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { ActivatedRoute, Router } from '@angular/router';
import { Subscription } from 'rxjs';
import { apiError } from '../../core/api.service';
import { NewsList } from './news-list';
import { ErrorBanner } from '../../shared/error-banner';
import { PageHeader } from '../../shared/page-header';
import { AppPaginator } from '../../shared/paginator';
import { CursorPager, injectPageParam, loadCursorPage, PAGE_SIZE, parsePage } from '../../shared/pagination';
import { Skeleton } from '../../shared/skeleton';
import { AppTabPanel, AppTabs } from '../../shared/tabs';
import { NewsPicks } from './news-picks';
import { P4Item, P4Sources } from './news.types';
import { NewsService } from './news.service';
import { NewsTab, newsTabs } from './news-tabs';

type Filter = 'mine' | 'holdings' | 'starred' | 'all' | 'filings';

/**
 * News page (§13.7), tabs All · My stocks · Filings · News picks · Impact scorecard (shared with /news/scorecard).
 * Each card shows a 2–3 line gist, impact badge and an expandable "Why it matters". Newest first, 20 per page.
 * URLs: ?filter=all|mine|holdings|starred|filings (holdings/starred = My stocks narrowed), ?tab=picks, ?symbol=X narrows the
 * feed to one company (Telegram "Open on website" links land here), ?page=N. The API is cursor based, so pages are built
 * with `CursorPager`: visited pages keep their cursors; a deep link walks forward page by page (`loadCursorPage`).
 */
@Component({
  selector: 'app-news',
  imports: [DatePipe, NewsList, NewsPicks, Skeleton, AppTabs, AppTabPanel, AppPaginator, ErrorBanner, PageHeader],
  template: `
    <div class="w-full">
      <app-page-header title="News & filings" subtitle="Market news and exchange filings matched to your companies, with a short summary and AI impact" />

      <app-tabs #t [items]="tabItems()" [active]="tab()" ariaLabel="News sections" />

      <app-tab-panel [for]="t" [card]="false">
        @if (tab() === 'picks') {
          <app-news-picks />
        } @else {
          @if (sources(); as s) {
            @if (!s.aiConfigured) {
              <p class="banner-warn text-xs mb-3"><i class="pi pi-exclamation-triangle mr-1"></i>
                AI impact analysis is off until the server has a model API key. News is still collected and matched to your
                companies, and filings still reach Telegram.</p>
            }
          }

          <div class="flex flex-wrap items-center gap-2 mb-3">
            @if (tab() === 'mine') {
              <div class="seg" role="group" aria-label="Which of my stocks">
                @for (o of mineScopes; track o.key) {
                  <button type="button" [attr.aria-pressed]="filter() === o.key" (click)="setFilter(o.key)">{{ o.label }}</button>
                }
              </div>
            }
            @if (filter() === 'filings') {
              <label class="text-xs text-text-muted flex items-center gap-1.5">
                <input type="checkbox" [checked]="mineOnly()" (change)="toggleMine()" /> only my holdings &amp; starred
              </label>
            }
            @if (symbol()) {
              <span class="text-xs font-semibold px-2 py-1 rounded-full bg-accent-soft text-accent-text border border-accent/40">{{ symbol() }}
                <button type="button" class="ml-1 text-accent-text" (click)="clearSymbol()" aria-label="Clear company filter">×</button></span>
            }
            @if (items().length) {
              <span class="ml-auto text-xs text-text-faint">{{ withGist() }} of {{ items().length }} with a summary</span>
            }
          </div>

          <section #list class="card px-4 fade-up" aria-label="News items" [attr.aria-busy]="loading()">
            <app-error-banner class="pt-4" [message]="error()" />
            @if (loading()) { <div class="py-4"><app-skeleton [count]="6" /></div> }
            @else { <app-news-list [items]="items()" [empty]="emptyText()" /> }
            <app-paginator class="py-3 border-t border-divider" [page]="page()" [pageSize]="pageSize" [pages]="pager.known()"
                           [hasNext]="pager.hasNext(page())" [shown]="loading() ? 0 : items().length" [busy]="loading()"
                           [scrollTarget]="list" (pageChange)="pg.go($event)" ariaLabel="News pages" />
          </section>

          @if (sources(); as s) {
            <details class="mt-4 text-xs text-text-muted">
              <summary class="cursor-pointer">Sources</summary>
              <table class="mt-2">
                @for (x of s.sources; track x.key) {
                  <tr><td class="pr-4 py-0.5">{{ x.key }}</td><td class="pr-4">{{ x.lastFetchedAt ? (x.lastFetchedAt | date: 'd MMM HH:mm') : '—' }}</td>
                    <td class="pr-4" [class.text-loss]="x.status && !x.status.startsWith('ok') && x.status !== 'not_modified'">{{ x.status }}</td>
                    <td class="price">{{ x.itemsLast }}</td></tr>
                }
                <tr><td class="pr-4 py-0.5">Google News (per company)</td><td colspan="3">{{ s.googleNewsCompanies24h }} companies in 24 h</td></tr>
              </table>
            </details>
          }
        }
      </app-tab-panel>
    </div>
  `,
})
export class News implements OnInit {
  private svc = inject(NewsService);
  private route = inject(ActivatedRoute);
  private router = inject(Router);
  private destroyRef = inject(DestroyRef);

  protected readonly pg = injectPageParam();
  protected readonly page = this.pg.page;
  protected readonly pageSize = PAGE_SIZE;
  readonly pager = new CursorPager();

  mineScopes: { key: Filter; label: string }[] = [
    { key: 'mine', label: 'Holdings & starred' }, { key: 'holdings', label: 'Holdings' }, { key: 'starred', label: 'Starred' },
  ];
  filter = signal<Filter>('mine');
  picks = signal(false);
  mineOnly = signal(false);
  symbol = signal<string | null>(null);
  items = signal<P4Item[]>([]);
  loading = signal(false);
  error = signal<string | null>(null);
  sources = signal<P4Sources | null>(null);

  /** What the cursors belong to; a change resets the pager. */
  private feedKey = '';
  /** In-flight page load (cancelled by the next one). */
  private sub?: Subscription;

  tabItems = computed(() => newsTabs(this.symbol()));
  tab = computed<NewsTab>(() => {
    if (this.picks()) return 'picks';
    const f = this.filter();
    return f === 'all' ? 'all' : f === 'filings' ? 'filings' : 'mine';
  });
  withGist = computed(() => this.items().filter((i) => i.gist).length);

  emptyText = computed(() => {
    switch (this.filter()) {
      case 'holdings': return 'No news on your holdings yet. Add holdings on the Portfolio page, or check "All".';
      case 'starred': return 'No news on starred companies yet.';
      case 'mine': return 'No news on your holdings or starred companies yet. Check "All" for the whole market.';
      case 'filings': return 'No exchange filings yet.';
      default: return 'No news yet — the fetcher runs every 15 minutes.';
    }
  });

  ngOnInit(): void {
    this.route.queryParamMap.pipe(takeUntilDestroyed(this.destroyRef)).subscribe((q) => {
      this.picks.set(q.get('tab') === 'picks');
      const f = q.get('filter') as Filter | null;
      const valid: Filter[] = ['mine', 'holdings', 'starred', 'all', 'filings'];
      this.filter.set(f && valid.includes(f) ? f : q.get('symbol') ? 'all' : 'mine');
      this.symbol.set(q.get('symbol'));
      if (this.picks()) return;
      this.syncKey();
      this.load(parsePage(q.get('page')));
    });
    this.svc.sources().subscribe({ next: (s) => this.sources.set(s), error: () => undefined });
    this.destroyRef.onDestroy(() => this.sub?.unsubscribe());
  }

  setFilter(f: Filter): void {
    this.router.navigate([], { queryParams: { filter: f, tab: null, page: null }, queryParamsHandling: 'merge' });
  }
  toggleMine(): void {
    this.mineOnly.update((v) => !v);
    this.syncKey();
    if (this.page() > 1) this.pg.go(1);
    else this.load(1);
  }
  clearSymbol(): void {
    this.router.navigate([], { queryParams: { symbol: null, page: null }, queryParamsHandling: 'merge' });
  }

  /** Resets the cursors when the filter, scope or company changes. */
  private syncKey(): void {
    const key = [this.filter(), this.filter() === 'filings' && this.mineOnly() ? 'mine' : '', this.symbol() ?? ''].join('|');
    if (key !== this.feedKey) {
      this.feedKey = key;
      this.pager.reset();
    }
  }

  /** Shows page `page`: directly when its cursor is known, else walks forward from the last known page. */
  load(page: number): void {
    const params: Record<string, string> = { filter: this.filter(), limit: String(PAGE_SIZE) };
    if (this.filter() === 'filings' && this.mineOnly()) params['scope'] = 'mine';
    if (this.symbol()) params['symbol'] = this.symbol()!;
    this.sub?.unsubscribe();
    this.loading.set(true);
    this.error.set(null);
    this.sub = loadCursorPage(this.pager, page, (cursor) => this.svc.feed(cursor ? { ...params, before: cursor } : params)).subscribe({
      next: (r) => {
        if ('redirect' in r) { this.pg.go(r.redirect, true); return; }
        this.items.set(r.response.items);
        this.loading.set(false);
      },
      error: (e) => {
        this.error.set(apiError(e, 'Could not load news'));
        this.items.set([]);
        this.loading.set(false);
      },
    });
  }
}
