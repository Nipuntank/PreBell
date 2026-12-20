import { Component, computed, effect, inject, input, signal } from '@angular/core';
import { Router } from '@angular/router';
import { ApiService } from '../../core/api.service';
import { Skeleton } from '../../shared/skeleton';
import { AppTabPanel, AppTabs, TabItem } from '../../shared/tabs';
import { n } from '../../shared/api-types';
import { StarButton } from '../review-list/star-editor';
import { InstrumentNews } from '../news/instrument-news';
import { SignalCard } from '../signals/signal-card';
import { SignalDetail } from '../signals/signals.types';
import { Fundamentals, InstrumentDetail } from './market.types';
import { ChartQuote, PriceChart } from './price-chart';
import { CompanyOverview } from './company-overview';
import { CompanyFinancials } from './company-financials';
import { CompanyEvents } from './company-events';
import { ErrorBanner } from '../../shared/error-banner';
import { PortfolioService } from '../portfolio/portfolio.service';
import { HoldingsResp } from '../portfolio/portfolio.types';
import { CompanyPosition } from './company-position';
import { buildPosition, Position } from './position';

type Tab = 'overview' | 'financials' | 'signals' | 'news' | 'events';
const STOCK_TABS: TabItem[] = [
  { key: 'overview', label: 'Overview', icon: 'pi pi-home' },
  { key: 'financials', label: 'Financials', icon: 'pi pi-wallet' },
  { key: 'signals', label: 'Signals', icon: 'pi pi-bolt' },
  { key: 'news', label: 'News', icon: 'pi pi-megaphone' },
  { key: 'events', label: 'Events', icon: 'pi pi-calendar' },
];
const INDEX_TABS: TabItem[] = STOCK_TABS.filter((t) => t.key === 'overview');

/**
 * Company / index page: a plain top row (name + tags, Bookmark on the right; the price sits in the chart's corner,
 * the 52-week range and valuation in the Overview's Key stats) and tabs
 * Overview · Chart · Financials · Signals · News · Events. The tab lives in ?tab= (deep-linkable); heavy tabs are @defer-loaded.
 */
@Component({
  selector: 'app-company',
  imports: [
    StarButton, Skeleton, AppTabs, AppTabPanel,
    CompanyOverview, PriceChart, CompanyFinancials, CompanyEvents, SignalCard, InstrumentNews, ErrorBanner,
    CompanyPosition,
  ],
  template: `
    <!-- Top row (no card, like Groww): name + tags on the left, Bookmark on the right, one line. -->
    <div class="flex items-center justify-between gap-3 mb-4 fade-up" data-co="head">
      <div class="min-w-0">
        <h1 class="text-xl md:text-2xl font-bold tracking-tight text-text break-words">{{ d()?.instrument?.name || symbol() }}</h1>
        @if (d(); as d) {
          <div class="flex flex-wrap items-center gap-1.5 text-xs mt-1.5" data-co="tags">
            <span class="tag">{{ d.instrument.symbol }}</span>
            @if (kindLabel()) { <span class="tag">{{ kindLabel() }}</span> }
            @if (d.instrument.sector) { <span class="tag">{{ d.instrument.sector }}</span> }
            @if (d.instrument.industry && d.instrument.industry !== d.instrument.sector) { <span class="tag">{{ d.instrument.industry }}</span> }
            @if (d.instrument.isNifty500) { <span class="tag">Nifty 500</span> }
          </div>
        }
      </div>
      @if (d(); as d) {
        @if (!isIndex()) {
          <!-- Phones: icon-only Bookmark (the button keeps its aria-label; the target shows in its dialog). -->
          <div class="shrink-0 max-sm:[&>app-star-button>div>button]:text-[0px] max-sm:[&>app-star-button>div>button]:gap-0 max-sm:[&>app-star-button>div>button>i]:text-base max-sm:[&>app-star-button>div>span]:hidden" data-co="star"><app-star-button [symbol]="d.instrument.symbol" [initial]="d.star ?? null" /></div>
        }
      }
    </div>

    <app-error-banner class="mb-4" [message]="error()" />

    @if (d(); as d) {
      <div [class.hidden]="isIndex()"><app-tabs #t [items]="tabs()" [active]="tab()" (activeChange)="setTab($event)" ariaLabel="Company sections" /></div>
      <app-tab-panel [for]="t" [card]="false">
        @switch (tab()) {
          @case ('financials') {
            @if (fund(); as f) {
              @defer { <app-company-financials [fund]="f" /> } @placeholder { <app-skeleton variant="table" [count]="6" /> }
            } @else if (fundLoading()) { <app-skeleton variant="table" [count]="6" /> }
            @else { <p class="card p-4 text-sm text-text-muted">Could not load financials.</p> }
          }
          @case ('signals') {
            @defer { <app-signal-card [symbol]="symbol()" /> } @placeholder { <app-skeleton variant="cards" [count]="1" /> }
          }
          @case ('news') {
            @defer { <app-instrument-news [symbol]="symbol()" [limit]="20" /> } @placeholder { <app-skeleton [count]="6" /> }
          }
          @case ('events') {
            @defer { <app-company-events [symbol]="symbol()" [fund]="fund()" /> } @placeholder { <app-skeleton variant="cards" [count]="2" /> }
          }
          @default {
            <section class="card p-4 md:p-5 mb-4" aria-labelledby="ov-chart-title">
              <h2 id="ov-chart-title" class="sr-only">Price chart</h2>
              @defer (on viewport) {
                <app-price-chart [symbol]="symbol()" [isIndex]="isIndex()" [height]="420" [quote]="quote()" />
              }
              @placeholder { <span class="skeleton h-[560px] w-full block"></span> }
            </section>
            @if (!isIndex()) {
              <app-company-position [position]="position()" [kind]="d.instrument.kind" />
            }
            <app-company-overview [symbol]="symbol()" [detail]="d" [fund]="fund()" [signal]="sig()" [price]="price()" (openTab)="setTab($event)" />
            @if (!isIndex()) {
              <div class="mt-4">
                @defer (on viewport) { <app-signal-card [symbol]="symbol()" /> }
                @placeholder { <app-skeleton variant="cards" [count]="1" /> }
              </div>
            }
          }
        }
      </app-tab-panel>
    } @else if (!error()) {
      <app-skeleton variant="lines" [count]="3" />
      <div class="card p-4 mt-4"><span class="skeleton h-[300px] w-full"></span></div>
    }
  `,
})
export class Company {
  private api = inject(ApiService);
  private router = inject(Router);
  symbol = input.required<string>();
  /** ?tab= (component input binding). */
  tabParam = input<string | undefined>(undefined, { alias: 'tab' });

  d = signal<InstrumentDetail | null>(null);
  error = signal<string | null>(null);
  fund = signal<Fundamentals | null>(null);
  fundLoading = signal(false);
  sig = signal<SignalDetail | null>(null);
  private portfolio = inject(PortfolioService);
  /** All the user's holdings (the "Your holding" card); undefined while loading or on error. */
  private holdings = signal<HoldingsResp | undefined>(undefined);


  constructor() {
    effect(() => {
      const sym = this.symbol();
      this.d.set(null);
      this.error.set(null);
      this.fund.set(null);
      this.sig.set(null);
      this.holdings.set(undefined);
      this.api.get<InstrumentDetail>(`/api/instruments/${encodeURIComponent(sym)}`).subscribe({
        next: (r) => {
          this.d.set(r);
          if (r.instrument.kind !== 'index') this.loadExtras(sym);
        },
        error: (e) => this.error.set(e?.status === 404 ? `No instrument "${sym}".` : 'Could not load this instrument.'),
      });
    });
  }

  private loadExtras(sym: string): void {
    this.portfolio.holdings().subscribe({ next: (r) => this.holdings.set(r), error: () => this.holdings.set(undefined) });
    this.fundLoading.set(true);
    this.api.get<Fundamentals>(`/api/instruments/${encodeURIComponent(sym)}/fundamentals`).subscribe({
      next: (f) => { this.fund.set(f); this.fundLoading.set(false); },
      error: () => this.fundLoading.set(false),
    });
    this.api.get<SignalDetail>(`/api/signals/${encodeURIComponent(sym)}`).subscribe({
      next: (s) => this.sig.set(s),
      error: () => this.sig.set(null),
    });
  }

  /** The user's position in this security (null = not held, undefined = loading / index). */
  position = computed<Position | null | undefined>(() => {
    const h = this.holdings();
    const d = this.d();
    if (!h || !d || this.isIndex()) return undefined;
    return buildPosition(h, d.instrument.id, d.instrument.symbol, { price: this.price(), chgAbs: this.chgAbs(), chgPct: this.chgPct() });
  });
  tabs = computed<TabItem[]>(() => {
    if (this.isIndex()) return INDEX_TABS;
    const up = (this.fund()?.corporateActions ?? []).filter((a) => a.upcoming).length;
    return STOCK_TABS.map((t) => (t.key === 'events' && up ? { ...t, badge: up } : t));
  });
  tab = computed<Tab>(() => {
    const t = this.tabParam();
    return (this.tabs().some((x) => x.key === t) ? t : 'overview') as Tab;
  });
  setTab(key: string): void {
    if (!key || key === this.tab()) return;
    this.router.navigate([], { queryParams: { tab: key, page: null }, queryParamsHandling: 'merge', replaceUrl: true });
  }

  /** Price facts shown in the chart's top-left corner. */
  quote = computed<ChartQuote>(() => ({ price: this.price(), chgAbs: this.chgAbs(), chgPct: this.chgPct(), note: this.priceNote() }));

  isIndex = computed(() => this.d()?.instrument.kind === 'index');
  kindLabel = computed(() => ({ stock: 'Stock', etf: 'ETF', index: 'Index', sgb: 'SGB', reit: 'REIT', invit: 'InvIT' } as Record<string, string>)[this.d()?.instrument.kind ?? ''] ?? '');

  private liveToday = computed(() => {
    const q = this.d()?.quote;
    return q && new Date(q.quotedAt).toDateString() === new Date().toDateString() ? q : null;
  });
  price = computed(() => {
    const d = this.d();
    if (!d) return null;
    return n(this.liveToday()?.ltp) ?? n(d.stats?.close) ?? d.indexStats?.lastClose ?? d.lastBar?.close ?? null;
  });
  chgPct = computed(() => {
    const d = this.d();
    if (!d) return null;
    const live = this.liveToday();
    if (live) return n(live.changePct);
    if (d.stats) return n(d.stats.changePct);
    const i = d.indexStats;
    return i?.lastClose && i?.prevClose ? (i.lastClose / i.prevClose - 1) * 100 : null;
  });
  chgAbs = computed(() => {
    const d = this.d();
    if (!d) return null;
    const live = this.liveToday();
    if (live && n(live.changeAbs) !== null) return n(live.changeAbs);
    const p = this.price();
    const prev = live ? n(d.stats?.close ?? null) : n(d.stats?.prevClose ?? null) ?? d.indexStats?.prevClose ?? null;
    return p !== null && prev !== null ? p - prev : null;
  });
  priceNote = computed(() => {
    const d = this.d();
    const live = this.liveToday();
    if (live) return `Live · ${new Date(live.quotedAt).toLocaleTimeString('en-IN', { hour: '2-digit', minute: '2-digit' })}`;
    const date = d?.stats?.tradeDate ?? d?.lastBar?.time;
    return date ? `Close · ${new Date(date).toLocaleDateString('en-IN', { day: 'numeric', month: 'short', year: 'numeric' })}` : '';
  });
}
