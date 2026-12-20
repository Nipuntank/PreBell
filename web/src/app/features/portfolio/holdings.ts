import { Component, computed, ElementRef, inject, signal, viewChild } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { Router, RouterLink } from '@angular/router';
import { MenuItem } from 'primeng/api';
import { Menu } from 'primeng/menu';
import { apiError } from '../../core/api.service';
import { NotifyService } from '../../core/notify.service';
import { EmptyState } from '../../shared/empty-state';
import { ErrorBanner } from '../../shared/error-banner';
import { changeArrow, changeClass, fmtPct, plusSign, toNum } from '../../shared/format';
import { ChangePipe, InrPipe, NumPipe, PctPipe } from '../../shared/format.pipes';
import { FlashDirective } from '../../shared/motion.directives';
import { PageHeader } from '../../shared/page-header';
import { AppPaginator } from '../../shared/paginator';
import { injectClientPager } from '../../shared/pagination';
import { MaskPipe } from '../../shared/privacy';
import { RowLink } from '../../shared/row-link';
import { RupeeCoin } from '../../shared/rupee-coin';
import { AppSelect } from '../../shared/select';
import { Skeleton } from '../../shared/skeleton';
import { isFund, matchesHolding, summarizeHoldings } from './account-summary';
import { HoldingActions, HoldingChange, holdingLink } from './holding-actions';
import { HoldingsSummary } from './holdings-summary';
import { MenuRow } from './menu-row';
import { PortfolioService } from './portfolio.service';
import { holdingsCsv, portfolioWeights, SortKey, sortRows } from './holdings-rows';
import { Holding } from './portfolio.types';

export { holdingsCsv, portfolioWeights, sortRows } from './holdings-rows';
export type { SortKey } from './holdings-rows';

type Kind = '' | 'stock' | 'mf' | 'etf';

/** Asset bucket for the filter chips: funds, ETFs, everything else (stocks, SGBs, REITs…) is "Stocks". */
export function holdingKind(h: Pick<Holding, 'assetType'>): Exclude<Kind, ''> {
  return isFund(h) ? 'mf' : h.assetType === 'etf' ? 'etf' : 'stock';
}

/** The Stocks page (/holdings) lists everything exchange-traded — stocks, ETFs, SGBs, REITs / InvITs — never mutual funds
 * (those live on /mutual-funds). */
export function stockHoldings(hs: readonly Holding[]): Holding[] {
  return hs.filter((h) => !isFund(h));
}

/** Scope of the Stocks page: all, shares (stocks, SGBs, REITs…) or ETFs. */
export type StockKind = '' | 'stock' | 'etf';
export interface StockScopeOpt { value: StockKind; label: string; title: string; count: number }

/**
 * "STOCKS ▾" menu rows: All stocks, then Shares / ETFs with counts — only when both kinds are held (with one kind the
 * menu would offer nothing, so it is just "All stocks" and the card shows no chevron). Funds are never counted.
 */
export function stockScopeOpts(hs: readonly Holding[]): StockScopeOpt[] {
  const stocks = stockHoldings(hs);
  const shares = stocks.filter((h) => holdingKind(h) === 'stock').length;
  const etfs = stocks.length - shares;
  const opts: StockScopeOpt[] = [{ value: '', label: 'All stocks', title: 'Stocks', count: stocks.length }];
  if (shares && etfs) opts.push({ value: 'stock', label: 'Shares', title: 'Shares', count: shares }, { value: 'etf', label: 'ETFs', title: 'ETFs', count: etfs });
  return opts;
}

/** What the right-hand value of each holding card shows (Groww's "<> Returns (%)" switch). */
export type HoldingsMetric = 'pnlPct' | 'pnl' | 'value' | 'invested' | 'dayPct' | 'ltp';
/** Cycle order of the metric switch. */
export const HOLDINGS_METRICS: readonly { key: HoldingsMetric; label: string }[] = [
  { key: 'pnlPct', label: 'Returns (%)' },
  { key: 'pnl', label: 'Returns (₹)' },
  { key: 'value', label: 'Current value' },
  { key: 'invested', label: 'Current (Invested)' },
  { key: 'dayPct', label: '1D change (%)' },
  { key: 'ltp', label: 'Market price' },
];
/** localStorage key of the metric choice. */
export const HOLDINGS_METRIC_KEY = 'prebell.holdingsMetric';
const DEFAULT_METRIC: HoldingsMetric = 'value';

/** The metric after `m` (wraps; an unknown value starts the cycle again). */
export function nextMetric(m: HoldingsMetric): HoldingsMetric {
  const i = HOLDINGS_METRICS.findIndex((x) => x.key === m);
  return HOLDINGS_METRICS[(i + 1) % HOLDINGS_METRICS.length].key;
}
export function metricLabel(m: HoldingsMetric): string {
  return HOLDINGS_METRICS.find((x) => x.key === m)?.label ?? '';
}
function browserStorage(): Storage | null {
  try { return typeof localStorage === 'undefined' ? null : localStorage; } catch { return null; }
}
/** The saved metric; Current value when nothing (valid) is saved or storage is blocked. */
export function loadHoldingsMetric(store: Pick<Storage, 'getItem'> | null = browserStorage()): HoldingsMetric {
  try {
    const v = store?.getItem(HOLDINGS_METRIC_KEY);
    return HOLDINGS_METRICS.some((x) => x.key === v) ? (v as HoldingsMetric) : DEFAULT_METRIC;
  } catch { return DEFAULT_METRIC; }
}
export function saveHoldingsMetric(m: HoldingsMetric, store: Pick<Storage, 'setItem'> | null = browserStorage()): void {
  try { store?.setItem(HOLDINGS_METRIC_KEY, m); } catch { /* not kept */ }
}

/**
 * Stocks (route /holdings, menu "Stocks"), Groww-style: every exchange-traded holding (stocks, ETFs, SGBs, REITs…);
 * mutual funds are left out here and live on /mutual-funds.
 * - Summary card (`p2-holdings-summary`, shared with Mutual funds): "STOCKS (25) ▾" (scope menu: All stocks / Shares /
 *   ETFs, only when both kinds are held — else no chevron) over the current value; on the right three round buttons: eye (hide values), portfolio analysis, "⋮" (import, add, activity
 *   log, download CSV). Dashed divider, then 1D returns / Total returns / Invested (stacked label | value rows on
 *   phones, three columns from 1024px).
 * - Controls: "Sort ⇅" (menu) + search (icon that opens the box) on the left, the metric switch "<> Returns (%)"
 *   on the right (cycles what each card's right value shows, kept in localStorage `prebell.holdingsMetric`);
 *   account filter (2+ accounts holding stocks only). The type scope (All stocks / Shares / ETFs) is the "STOCKS ▾" menu.
 * - Cards (the only view): name + "50 shares · Avg ₹1,977.64" | metric + second line; divider; ₹ coin + LTP + day
 *   change | "26.2% of portfolio".
 * A card / row opens the stock page (`/company/SYMBOL`) or the fund page (`/fund/<code>`); holdings without either
 * open their detail page, which is also in each "⋮" menu (`p2-holding-actions`: edit, details, delete; the page
 * reloads its totals). The summary follows the scope and account filter (not the search box); the weight
 * ("% of portfolio", CSV Weight) stays the share of the whole portfolio, funds included.
 */
@Component({
  selector: 'p2-holdings',
  imports: [FormsModule, RouterLink, Menu, InrPipe, PctPipe, NumPipe, ChangePipe, MaskPipe, FlashDirective,
    Skeleton, RowLink, RupeeCoin, EmptyState, ErrorBanner, PageHeader, AppPaginator, AppSelect, HoldingActions, HoldingsSummary, MenuRow],
  styles: [`
    /* Sort / search / metric row */
    .tool-btn { display: inline-flex; align-items: center; gap: 0.375rem; height: var(--control-h-sm); padding: 0 0.375rem;
      border-radius: var(--radius-control); font-size: 0.875rem; font-weight: 600; color: var(--text); cursor: pointer; white-space: nowrap; }
    .tool-btn:hover, .tool-btn[aria-expanded='true'] { background: var(--surface-muted); }
    .tool-btn .pi { font-size: 0.8125rem; color: var(--text-muted); }
    /* Metric switch: its text ends on the cards' value column (card border + right padding + ⋮ column + gap),
       minus the button's own inner padding. Keep in sync with .hcard below. */
    .metric-btn { margin-right: calc(1px + 0.5rem + 2rem + 0.75rem - 0.375rem); }
    .dotted { text-decoration: underline dotted; text-decoration-color: var(--text-faint); text-underline-offset: 4px; }


    /* Cards view: row 1 = name | value | ⋮, divider, row 2 = price line … weight (under the value). */
    .hcards { display: flex; flex-direction: column; gap: 0.75rem; }
    .hcard { display: grid; grid-template-columns: minmax(0, 1fr) auto 2rem; column-gap: 0.75rem; align-items: center;
      padding: 0.875rem 0.5rem 0.75rem 1rem; transition: border-color .15s, background-color .15s; }
    .hcard:hover, .hcard:focus-within { border-color: color-mix(in srgb, var(--accent) 45%, var(--border));
      background: color-mix(in srgb, var(--surface-muted) 55%, var(--surface)); }
    .hcard-rule { grid-column: 1 / 3; height: 1px; background: var(--border-divider); margin: 0.75rem 0 0.625rem; }
    .hcard-foot { grid-column: 1 / 3; display: flex; align-items: center; justify-content: space-between; gap: 0.75rem; min-width: 0; }

    .chips { display: flex; flex-wrap: wrap; gap: 0.375rem; }
    .chips > button { display: inline-flex; align-items: center; gap: 0.375rem; height: var(--control-h-sm); padding: 0 0.75rem;
      border-radius: 999px; border: 1px solid var(--border-control); background: var(--surface); color: var(--text-muted);
      font-size: 0.8125rem; font-weight: 600; cursor: pointer; transition: background-color .15s, color .15s, border-color .15s; }
    .chips > button:hover { color: var(--text); border-color: var(--text-faint); }
    .chips > button[aria-pressed='true'] { background: var(--accent-soft); color: var(--accent-text); border-color: var(--accent); }
    .chips .count { font-size: 0.7rem; font-weight: 600; opacity: 0.8; }
  `],
  template: `
    <app-page-header title="Stocks" [subtitle]="subtitle()">
      <div class="flex flex-wrap items-center gap-2">
        <a routerLink="/add-portfolio" [queryParams]="{ tab: 'import' }" class="btn btn-quiet"><i class="pi pi-upload text-xs" aria-hidden="true"></i>Import</a>
        <a routerLink="/add-portfolio" [queryParams]="{ tab: 'quick' }" class="btn"><i class="pi pi-plus text-xs" aria-hidden="true"></i>Add stock</a>
      </div>
    </app-page-header>
    <app-error-banner class="mb-4" [message]="error()" />

    @if (all(); as everything) {
      @let list = stocks();
      @if (!list.length && everything.length) {
        <!-- Only mutual funds held: they live on their own page -->
        <section class="card fade-up">
          <app-empty-state icon="pi pi-chart-line" title="No stocks yet"
            [text]="'Your ' + everything.length + ' mutual fund' + (everything.length === 1 ? ' is' : 's are') + ' on the Mutual funds page. Import a broker statement or add a stock, ETF or SGB by hand to see it here.'">
            <a routerLink="/mutual-funds" class="btn"><i class="pi pi-wallet text-xs" aria-hidden="true"></i>Open mutual funds</a>
            <a routerLink="/add-portfolio" [queryParams]="{ tab: 'quick' }" class="btn btn-quiet"><i class="pi pi-plus text-xs" aria-hidden="true"></i>Add stock</a>
          </app-empty-state>
        </section>
      } @else if (!list.length) {
        <section class="card fade-up">
          <app-empty-state icon="pi pi-wallet" title="No holdings yet"
            text="Import your broker or CAS statement, or add a stock, fund or SIP by hand.">
            <a routerLink="/add-portfolio" [queryParams]="{ tab: 'import' }" class="btn"><i class="pi pi-upload text-xs" aria-hidden="true"></i>Import statement</a>
            <a routerLink="/add-portfolio" class="btn btn-quiet"><i class="pi pi-plus text-xs" aria-hidden="true"></i>Add portfolio</a>
          </app-empty-state>
        </section>
      } @else {
        <!-- Summary (Groww): STOCKS (n) ▾ + current value | eye · analysis · ⋮; dashed divider; 1D / total returns / invested -->
        <p2-holdings-summary [title]="scopeTitle()" [totals]="sum()" [scopeItems]="scopeItems()" [moreItems]="moreItems"
                             [valueTitle]="'Current value' + accountSuffix()" label="Stocks" noun="stocks" />

        <!-- Controls: Sort ⇅ + search … <> metric; search box; account filter (2+ accounts) -->
        <div class="flex flex-col gap-2 mb-3">
          <div class="flex items-center justify-between gap-2">
            <div class="flex items-center gap-1 -ml-1.5">
              <button type="button" class="tool-btn" aria-haspopup="menu" [attr.aria-expanded]="sortOpen()" [attr.aria-label]="'Sort: ' + sortLabel()"
                      [title]="'Sorted by ' + sortLabel()" (click)="sortMenu.toggle($event)">
                <span class="dotted">Sort</span><i class="pi pi-sort-alt" aria-hidden="true"></i>
              </button>
              <p-menu #sortMenu [model]="sortItems()" [popup]="true" appendTo="body" styleClass="holding-menu" ariaLabel="Sort holdings"
                      (onShow)="sortOpen.set(true)" (onHide)="sortOpen.set(false)">
                <ng-template #item let-item><a [p2MenuRow]="item"></a></ng-template>
              </p-menu>
              <button type="button" class="icon-btn" [class.text-accent-text]="!!q()" aria-label="Search holdings" title="Search"
                      [attr.aria-expanded]="searchShown()" aria-controls="holdings-search" (click)="toggleSearch()"><i class="pi pi-search" aria-hidden="true"></i></button>
            </div>
            <button type="button" class="tool-btn metric-btn" [attr.aria-label]="'Card value: ' + metricName() + '. Show next'" title="Change what each card shows on the right"
                      (click)="cycleMetric()">
                <i class="pi pi-arrows-h" aria-hidden="true"></i><span class="dotted">{{ metricName() }}</span>
              </button>
          </div>
          @if (searchShown()) {
            <div class="relative" id="holdings-search">
              <i class="pi pi-search absolute left-3 top-1/2 -translate-y-1/2 text-text-faint text-sm" aria-hidden="true"></i>
              <input #searchIn type="search" class="input w-full pl-9! pr-10!" placeholder="Search name, symbol, sector" aria-label="Search holdings"
                     [value]="q()" (input)="search($any($event.target).value)" (keydown.escape)="closeSearch()" />
              <button type="button" class="icon-btn absolute right-1 top-1/2 -translate-y-1/2" aria-label="Close search" (click)="closeSearch()"><i class="pi pi-times text-xs" aria-hidden="true"></i></button>
            </div>
          }
          @if (accountOpts().length > 2) {
            <app-select class="w-full sm:w-52" [options]="accountOpts()" [ngModel]="account()" (ngModelChange)="setAccount($event)" ariaLabel="Account" />
          }
        </div>

        <!-- Cards -->
          <section #cardsEl class="fade-up scroll-mt-20" aria-label="Stocks list">
            @if (!rows().length) {
              <p class="card px-4 py-6 text-sm text-text-muted text-center">No stocks match{{ q() ? ' “' + q() + '”' : ' this filter' }}.</p>
            }
            <ul class="hcards">
              @for (h of cp.rows(); track h.id) {
                <li class="card hcard" [appRowLink]="link(h)">
                  <div class="min-w-0">
                    <a [routerLink]="link(h)" class="font-semibold text-text block truncate hover:text-accent-text" [title]="h.name + (h.symbol ? ' (' + h.symbol + ')' : '')">{{ h.name }}</a>
                    <div class="text-xs text-text-muted price truncate mt-0.5">
                      {{ h.qty | num | mask:'qty' }} {{ unit(h) }} · Avg {{ h.avgCost | inr | mask }}@if (showAccount()) { · {{ h.accountLabel }} }
                    </div>
                  </div>
                  <div class="hval text-right min-w-0" [attr.data-metric]="metric()">
                    @switch (metric()) {
                      @case ('pnlPct') {
                        <div class="price font-bold whitespace-nowrap" [class]="tone(h.pnl)">{{ signT(h.pnlPct) }}{{ abs(h.pnlPct) | pct:false | mask:'pct' }}</div>
                        <div class="text-xs price text-text-muted whitespace-nowrap mt-0.5">{{ h.value | inr:0 | mask }}</div>
                      }
                      @case ('pnl') {
                        <div class="price font-bold whitespace-nowrap" [class]="tone(h.pnl)" [appFlash]="h.pnl">{{ signT(h.pnl) }}{{ abs(h.pnl) | inr | mask }}</div>
                        <div class="text-xs price text-text-muted whitespace-nowrap mt-0.5">{{ h.value | inr:0 | mask }}</div>
                      }
                      @case ('invested') {
                        <div class="price font-bold whitespace-nowrap" [appFlash]="h.value">{{ h.value | inr:0 | mask }}@if (h.priceMissing) {<i class="pi pi-exclamation-circle text-warn-text ml-1 text-xs" title="No price yet — valued at cost" aria-label="No price yet"></i>}</div>
                        <div class="text-xs price text-text-muted whitespace-nowrap mt-0.5">Invested {{ h.invested | inr:0 | mask }}</div>
                        <div class="text-xs price whitespace-nowrap mt-0.5" [class]="tone(h.pnl)">{{ sign(h.pnl) }}{{ abs(h.pnl) | inr:0 | mask }} ({{ abs(h.pnlPct) | pct:false | mask:'pct' }})</div>
                      }
                      @case ('dayPct') {
                        <div class="price font-bold whitespace-nowrap" [class]="tone(h.dayChangePct)">{{ signT(h.dayChangePct) }}{{ abs(h.dayChangePct) | pct:false }}</div>
                        <div class="text-xs price whitespace-nowrap mt-0.5" [class]="tone(h.pnl)">{{ sign(h.pnl) }}{{ abs(h.pnl) | inr:0 | mask }} ({{ abs(h.pnlPct) | pct:false | mask:'pct' }})</div>
                      }
                      @case ('ltp') {
                        <div class="price font-bold whitespace-nowrap" [title]="isFund(h) ? 'NAV' : 'Market price'">{{ h.ltp | inr }}@if (h.priceMissing) {<i class="pi pi-exclamation-circle text-warn-text ml-1 text-xs" title="No price yet — valued at cost" aria-label="No price yet"></i>}</div>
                        <div class="text-xs price whitespace-nowrap mt-0.5" [class]="tone(h.pnl)">{{ sign(h.pnl) }}{{ abs(h.pnl) | inr:0 | mask }} ({{ abs(h.pnlPct) | pct:false | mask:'pct' }})</div>
                      }
                      @default {
                        <div class="price font-bold whitespace-nowrap" [appFlash]="h.value">{{ h.value | inr:0 | mask }}@if (h.priceMissing) {<i class="pi pi-exclamation-circle text-warn-text ml-1 text-xs" title="No price yet — valued at cost" aria-label="No price yet"></i>}</div>
                        <div class="text-xs price whitespace-nowrap mt-0.5" [class]="tone(h.pnl)">{{ sign(h.pnl) }}{{ abs(h.pnl) | inr:0 | mask }} ({{ abs(h.pnlPct) | pct:false | mask:'pct' }})</div>
                      }
                    }
                  </div>
                  <div class="flex justify-end"><p2-holding-actions [holding]="h" (changed)="onChanged($event)" /></div>
                  <div class="hcard-rule" aria-hidden="true"></div>
                  <div class="hcard-foot">
                    <div class="flex items-center gap-1.5 min-w-0 text-sm">
                      <app-rupee-coin size="sm" />
                      <span class="price truncate" [title]="isFund(h) ? 'NAV' : 'Market price'">{{ h.ltp | inr }}</span>
                      <span class="price text-xs whitespace-nowrap" [class]="tone(h.dayChangePct)">{{ h.dayChangePct | change }}</span>
                    </div>
                    <div class="text-xs text-text-muted price whitespace-nowrap">{{ weightPct(h) }} of portfolio</div>
                  </div>
                </li>
              }
            </ul>
            <app-paginator class="mt-3 px-1" [page]="cp.page()" [(pageSize)]="cp.size" [pageSizes]="[50, 100]"
                           [total]="cp.total()" [scrollTarget]="cardsEl" (pageChange)="cp.go($event)" ariaLabel="Stocks pages" />
          </section>
      }
    } @else if (!error()) {
      <app-skeleton variant="tiles" [count]="1" />
      <div class="mt-4"><app-skeleton variant="cards" [count]="8" /></div>
    }
  `,
})
export class Holdings {
  private svc = inject(PortfolioService);
  private router = inject(Router);
  private notify = inject(NotifyService);

  all = signal<Holding[] | null>(null);
  error = signal('');
  q = signal('');
  kind = signal<StockKind>('');
  account = signal<number | ''>('');
  sort = signal<SortKey>('value');

  tone = changeClass;
  plus = plusSign;
  arrow = changeArrow;
  isFund = isFund;
  /** Row / card target: stock or fund page, else the holding detail. */
  link = holdingLink;

  /** What each card's right value shows (Groww's "<> Returns (%)"), kept in localStorage. */
  metric = signal<HoldingsMetric>(loadHoldingsMetric());
  metricName = computed(() => metricLabel(this.metric()));
  /** Share of the whole portfolio's current value per holding id (not narrowed by the filters). */
  weights = computed(() => portfolioWeights(this.all() ?? []));

  // menus / search box state
  sortOpen = signal(false);
  searchOpen = signal(false);
  searchShown = computed(() => this.searchOpen() || !!this.q());
  private searchIn = viewChild<ElementRef<HTMLInputElement>>('searchIn');

  readonly sortOpts: { label: string; value: SortKey }[] = [
    { label: 'Current value', value: 'value' },
    { label: 'Returns %', value: 'pnlPct' },
    { label: 'Returns ₹', value: 'pnl' },
    { label: '1D %', value: 'dayPct' },
    { label: 'Name', value: 'name' },
    { label: 'Invested', value: 'invested' },
  ];

  /** Everything but mutual funds (this page is Stocks). */
  stocks = computed(() => stockHoldings(this.all() ?? []));
  /** Stocks in the chosen account (before the type scope / search). */
  private inAccount = computed(() => {
    const a = this.account();
    return this.stocks().filter((h) => a === '' || h.accountId === a);
  });
  /** Chosen account + type chip: what the summary card adds up. */
  scoped = computed(() => {
    const k = this.kind();
    return this.inAccount().filter((h) => !k || holdingKind(h) === k);
  });
  rows = computed(() => sortRows(this.scoped().filter((h) => matchesHolding(h, this.q())), this.sort()));
  cp = injectClientPager(() => this.rows(), 'page', 50);
  sum = computed(() => summarizeHoldings(this.scoped()));

  accountOpts = computed(() => {
    const seen = new Map<number, string>();
    for (const h of this.stocks()) if (!seen.has(h.accountId)) seen.set(h.accountId, h.accountLabel);
    return [{ label: 'All accounts', value: '' as number | '' }, ...[...seen].map(([value, label]) => ({ label, value }))];
  });
  showAccount = computed(() => this.accountOpts().length > 2 && this.account() === '');

  kindOpts = computed(() => stockScopeOpts(this.inAccount()));

  subtitle = computed(() => {
    const n = this.all() ? this.stocks().length : 0;
    return n ? `${n} stock${n === 1 ? '' : 's'} · live value, returns and today's move` : 'Your stocks, ETFs, SGBs and REITs';
  });
  /** Summary label: "Stocks", or the chosen type ("Shares", "ETFs"). */
  scopeTitle = computed(() => this.kindOpts().find((o) => o.value === this.kind())?.title ?? 'Stocks');
  accountSuffix = computed(() => {
    const a = this.account();
    return a === '' ? '' : ' · ' + (this.accountOpts().find((o) => o.value === a)?.label ?? '');
  });
  scopeItems = computed<MenuItem[]>(() => this.kindOpts().map((o) => ({
    label: o.label, state: { active: this.kind() === o.value, count: o.count }, command: () => this.setKind(o.value),
  })));
  sortLabel = computed(() => this.sortOpts.find((o) => o.value === this.sort())?.label ?? '');
  sortItems = computed<MenuItem[]>(() => this.sortOpts.map((o) => ({
    label: o.label, state: { active: this.sort() === o.value }, command: () => this.setSort(o.value),
  })));
  readonly moreItems: MenuItem[] = [
    { label: 'Import statement', icon: 'pi pi-upload', command: () => void this.router.navigate(['/add-portfolio'], { queryParams: { tab: 'import' } }) },
    { label: 'Add stock', icon: 'pi pi-plus', command: () => void this.router.navigate(['/add-portfolio'], { queryParams: { tab: 'quick' } }) },
    { label: 'Activity log', icon: 'pi pi-history', command: () => void this.router.navigate(['/activity']) },
    { separator: true },
    { label: 'Download CSV', icon: 'pi pi-download', command: () => this.downloadCsv() },
  ];

  constructor() { this.load(); }

  unit(h: Holding): string {
    const one = +h.qty === 1;
    return isFund(h) ? (one ? 'unit' : 'units') : one ? 'share' : 'shares';
  }

  /** "+ " / "− " in front of an unsigned amount (Groww: "+ ₹188 (0.19%)"); '' for zero or missing. */
  sign(v: string | number | null | undefined): string {
    const x = toNum(v);
    return x === null || x === 0 ? '' : x > 0 ? '+ ' : '− ';
  }
  /** "+" / "−" glued to the amount (summary, Groww: "+₹2,283.40 (0.58%)"); '' for zero or missing. */
  signT(v: string | number | null | undefined): string {
    return this.sign(v).trim();
  }
  abs(v: string | number | null | undefined): number | null {
    const x = toNum(v);
    return x === null ? null : Math.abs(x);
  }
  weightPct(h: Holding): string {
    return fmtPct(this.weights().get(h.id) ?? 0, false, 1);
  }

  cycleMetric() { const m = nextMetric(this.metric()); this.metric.set(m); saveHoldingsMetric(m); }
  search(v: string) { this.q.set(v); this.cp.go(1); }
  toggleSearch() {
    if (this.searchShown()) { this.closeSearch(); return; }
    this.searchOpen.set(true);
    setTimeout(() => this.searchIn()?.nativeElement.focus());
  }
  closeSearch() {
    if (this.q()) this.search('');
    this.searchOpen.set(false);
  }

  /** The listed holdings (filters + search + sort, every page) as a CSV file, real values. */
  downloadCsv() {
    const rows = this.rows();
    const blob = new Blob(['\uFEFF' + holdingsCsv(rows, this.weights())], { type: 'text/csv;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    const d = new Date();
    const day = `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
    a.href = url;
    a.download = `prebell-stocks-${day}.csv`;
    document.body.appendChild(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
    this.notify.success(`Downloaded ${rows.length} stock${rows.length === 1 ? '' : 's'} as CSV`);
  }
  setSort(v: SortKey) { this.sort.set(v || 'value'); this.cp.go(1); }
  setKind(v: StockKind) { this.kind.set(v); this.cp.go(1); }
  setAccount(v: number | '' | null) { this.account.set(v ?? ''); this.kind.set(''); this.cp.go(1); }

  onChanged(c: HoldingChange) {
    // Drop a deleted row at once (no flash of the old row), then reload for fresh totals and weights.
    if (c.kind === 'deleted') this.all.update((hs) => (hs ? hs.filter((h) => h.id !== c.id) : hs));
    this.load();
  }

  load() {
    this.svc.holdings().subscribe({
      next: (d) => {
        this.all.set(d.holdings);
        this.error.set('');
        // An account filter whose last stock went away falls back to all accounts.
        const a = this.account();
        if (a !== '' && !stockHoldings(d.holdings).some((h) => h.accountId === a)) this.account.set('');
        if (this.kind() && !stockScopeOpts(d.holdings).some((o) => o.value === this.kind())) this.kind.set('');
      },
      error: (e) => this.error.set(apiError(e, 'Could not load holdings')),
    });
  }
}
