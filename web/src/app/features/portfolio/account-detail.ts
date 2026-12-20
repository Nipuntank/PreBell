import { NgTemplateOutlet } from '@angular/common';
import { Component, computed, effect, inject, input, output, signal, untracked } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, Router, RouterLink } from '@angular/router';
import { ThemeService } from '../../core/theme.service';
import { EmptyState } from '../../shared/empty-state';
import { ChangePipe, InrPipe, NumPipe, PctPipe } from '../../shared/format.pipes';
import { changeClass, fmtInr, plusSign } from '../../shared/format';
import { AppPaginator } from '../../shared/paginator';
import { injectClientPager } from '../../shared/pagination';
import { MaskPipe } from '../../shared/privacy';
import { RowLink } from '../../shared/row-link';
import { AppSelect } from '../../shared/select';
import { Skeleton } from '../../shared/skeleton';
import { readChartTheme } from '../../../styles/theme/chart-theme';
import {
  AccountHolding, fmtDay, HoldingSort, HoldingSortKey, isFund, kindLabel, matchesHolding, providerLabel,
  sectorSlices, sortHoldings, summarizeHoldings, withAccountWeights,
} from './account-summary';
import { Account, BrokerState, Holding } from './portfolio.types';
import { HoldingActions, HoldingChange, holdingLink } from './holding-actions';

interface Col { key: HoldingSortKey; label: string; fundLabel?: string; right: boolean }

/**
 * Right-hand side of Accounts & brokers: one account with its KPIs, sector mix and every holding in it
 * (stocks/ETFs table + mutual funds table, sortable, searchable, 20 per page). Below a 48rem container the
 * tables turn into cards. The user's own amounts and quantities go through `| mask` (hide-values mode).
 */
@Component({
  selector: 'p2-account-detail',
  imports: [NgTemplateOutlet, FormsModule, RouterLink, EmptyState, InrPipe, NumPipe, PctPipe, ChangePipe, MaskPipe, AppPaginator, RowLink, AppSelect, Skeleton, HoldingActions],
  host: { class: 'block @container min-w-0' },
  template: `
    <div class="flex flex-col gap-4">
      <!-- Header -->
      <section class="card p-4 md:p-5 fade-up" aria-labelledby="acct-title">
        <a routerLink="/accounts" class="xl:hidden inline-flex items-center gap-1.5 text-sm font-semibold text-accent-text mb-3">
          <i class="pi pi-arrow-left text-xs" aria-hidden="true"></i>All accounts
        </a>
        <div class="flex flex-wrap items-center justify-between gap-3">
          <div class="flex items-center gap-3 min-w-0">
            <span class="acct-chip w-12 h-12 text-lg" aria-hidden="true">
              @if (account().kind === 'manual') { <i class="pi pi-pencil"></i> } @else { {{ initial() }} }
            </span>
            <div class="min-w-0">
              <h2 id="acct-title" class="text-xl font-bold tracking-tight truncate" [title]="account().label">{{ account().label }}</h2>
              <div class="text-sm text-text-muted truncate">{{ provider() }} · {{ kind() }}@if (account().externalRefMasked) { · <span class="price">{{ account().externalRefMasked }}</span> }</div>
            </div>
          </div>
          <div class="flex flex-wrap items-center gap-2">
            <a routerLink="/add-portfolio" [queryParams]="{ tab: 'quick' }" class="btn btn-sm"><i class="pi pi-plus text-xs" aria-hidden="true"></i>Add holding</a>
            <a routerLink="/add-portfolio" class="btn btn-quiet btn-sm"><i class="pi pi-upload text-xs" aria-hidden="true"></i>Import statement</a>
            <button type="button" class="btn btn-quiet btn-sm" (click)="rename.emit()"><i class="pi pi-pencil text-xs" aria-hidden="true"></i>Rename</button>
            <button type="button" class="icon-btn danger" (click)="remove.emit()" [attr.aria-label]="'Delete account ' + account().label" title="Delete account"><i class="pi pi-trash"></i></button>
          </div>
        </div>
      </section>

      @if (loading()) {
        <app-skeleton variant="tiles" [count]="6" />
        <app-skeleton variant="table" [count]="8" />
      } @else if (!holdings().length) {
        <section class="card fade-up">
          <app-empty-state icon="pi pi-wallet" title="No holdings in this account"
            text="Add a stock or fund by hand, or import a broker / CAS statement into it.">
            <a routerLink="/add-portfolio" [queryParams]="{ tab: 'quick' }" class="btn"><i class="pi pi-plus text-xs" aria-hidden="true"></i>Add holding</a>
            <a routerLink="/add-portfolio" class="btn btn-quiet"><i class="pi pi-upload text-xs" aria-hidden="true"></i>Import a statement</a>
          </app-empty-state>
        </section>
      } @else {
        @let s = sum();
        <!-- KPIs -->
        <div class="grid grid-cols-2 @2xl:grid-cols-3 @6xl:grid-cols-6 gap-3 stagger" role="list" aria-label="Account totals">
          <div class="card p-4 min-w-0" role="listitem">
            <div class="kpi-label">Current value</div>
            <div class="kpi-value price">{{ s.value | inr:0 | mask }}</div>
            <div class="kpi-sub">at latest prices</div>
          </div>
          <div class="card p-4 min-w-0" role="listitem">
            <div class="kpi-label">Invested</div>
            <div class="kpi-value price">{{ s.invested | inr:0 | mask }}</div>
            <div class="kpi-sub">cost of open holdings</div>
          </div>
          <div class="card p-4 min-w-0" role="listitem">
            <div class="kpi-label">Total P&amp;L</div>
            <div class="kpi-value price" [class]="tone(s.pnl)">{{ signed(s.pnl) | mask }}</div>
            <div class="kpi-sub price font-semibold" [class]="tone(s.pnl)">{{ s.pnlPct | change }}</div>
          </div>
          <div class="card p-4 min-w-0" role="listitem">
            <div class="kpi-label">Day P&amp;L</div>
            <div class="kpi-value price" [class]="tone(s.dayChange)">{{ signed(s.dayChange) | mask }}</div>
            <div class="kpi-sub price font-semibold" [class]="tone(s.dayChange)">{{ s.dayChangePct | change }}</div>
          </div>
          <div class="card p-4 min-w-0" role="listitem">
            <div class="kpi-label">Holdings</div>
            <div class="kpi-value price">{{ s.count }}</div>
            <div class="kpi-sub">{{ s.stocks }} stock{{ s.stocks === 1 ? '' : 's' }}@if (s.funds) { · {{ s.funds }} fund{{ s.funds === 1 ? '' : 's' }} }</div>
          </div>
          <div class="card p-4 min-w-0" role="listitem">
            <div class="kpi-label">{{ broker()?.lastSyncAt ? 'Last synced' : 'Prices as of' }}</div>
            <div class="kpi-value text-base! md:text-lg!">{{ broker()?.lastSyncAt ? day(broker()!.lastSyncAt) : day(s.priceAsOf) }}</div>
            <div class="kpi-sub">holdings updated {{ day(s.asOf) }}</div>
          </div>
        </div>

        <!-- Sector mix -->
        @if (slices().length > 1) {
          <section class="card p-4 fade-up" aria-labelledby="acct-mix">
            <div class="flex items-baseline justify-between gap-2 mb-2.5">
              <h3 id="acct-mix" class="text-sm font-semibold">Sector mix</h3>
              <span class="text-xs text-text-muted">share of this account's value</span>
            </div>
            <div class="flex h-2.5 rounded-full overflow-hidden bg-surface-muted gap-px" role="img" [attr.aria-label]="mixLabel()">
              @for (x of slices(); track x.label; let i = $index) {
                <span class="h-full" [style.width.%]="x.pct" [style.background]="color(i)" [title]="x.label + ' ' + x.pct + '%'"></span>
              }
            </div>
            <ul class="flex flex-wrap gap-x-4 gap-y-1.5 mt-3 text-xs">
              @for (x of slices(); track x.label; let i = $index) {
                <li class="inline-flex items-center gap-1.5 min-w-0">
                  <span class="w-2 h-2 rounded-full shrink-0" [style.background]="color(i)" aria-hidden="true"></span>
                  <span class="text-text-muted truncate max-w-48">{{ x.label }}</span>
                  <span class="price font-semibold">{{ x.pct.toFixed(1) }}%</span>
                </li>
              }
            </ul>
          </section>
        }

        <!-- Toolbar -->
        <div class="flex flex-wrap items-center justify-between gap-2 mt-1">
          <h3 class="text-base font-semibold flex items-center gap-2">Holdings <span class="tab-badge price">{{ s.count }}</span></h3>
          <div class="flex items-center gap-2 w-full @lg:w-auto">
            <div class="relative flex-1 @lg:w-64 @lg:flex-none">
              <i class="pi pi-search absolute left-3 top-1/2 -translate-y-1/2 text-text-faint text-sm" aria-hidden="true"></i>
              <input type="search" class="input w-full pl-9!" placeholder="Search symbol, name, sector" aria-label="Search holdings in this account"
                     [value]="q()" (input)="search($any($event.target).value)" />
            </div>
            <app-select class="@3xl:hidden w-40 shrink-0" [options]="sortOpts" [ngModel]="sortValue()" (ngModelChange)="setSortValue($event)" ariaLabel="Sort holdings" />
          </div>
        </div>

        @if (stocksAll().length) {
          <section #stockSec class="card overflow-hidden fade-up" aria-labelledby="acct-stocks">
            <div class="px-4 pt-3.5 pb-2 flex items-center justify-between gap-2">
              <h4 id="acct-stocks" class="text-sm font-semibold">Stocks &amp; ETFs <span class="text-text-muted font-normal">· {{ stocksAll().length }}</span></h4>
              @if (q()) { <span class="text-xs text-text-muted">{{ stocks().length }} match{{ stocks().length === 1 ? '' : 'es' }}</span> }
            </div>
            <ng-container [ngTemplateOutlet]="list" [ngTemplateOutletContext]="{ $implicit: cpS.rows(), fund: false, max: maxWeight() }" />
            <app-paginator class="px-4 py-3 border-t border-divider" [page]="cpS.page()" [total]="cpS.total()" [scrollTarget]="stockSec" (pageChange)="cpS.go($event)" ariaLabel="Stocks pages" />
          </section>
        }

        @if (fundsAll().length) {
          <section #fundSec class="card overflow-hidden fade-up" aria-labelledby="acct-funds">
            <div class="px-4 pt-3.5 pb-2 flex items-center justify-between gap-2">
              <h4 id="acct-funds" class="text-sm font-semibold">Mutual funds <span class="text-text-muted font-normal">· {{ fundsAll().length }}</span></h4>
              @if (q()) { <span class="text-xs text-text-muted">{{ funds().length }} match{{ funds().length === 1 ? '' : 'es' }}</span> }
            </div>
            <ng-container [ngTemplateOutlet]="list" [ngTemplateOutletContext]="{ $implicit: cpF.rows(), fund: true, max: maxWeight() }" />
            <app-paginator class="px-4 py-3 border-t border-divider" [page]="cpF.page()" [total]="cpF.total()" [scrollTarget]="fundSec" (pageChange)="cpF.go($event)" ariaLabel="Fund pages" />
          </section>
        }
        <p class="text-xs text-text-muted"><i class="pi pi-info-circle mr-1" aria-hidden="true"></i>Weight = share of this account's value. Open a holding for its lots, transactions and XIRR.</p>
      }
    </div>

    <!-- One list template for both sections: a table from 48rem of container width, cards below. -->
    <ng-template #list let-rows let-fund="fund" let-max="max">
      @if (!rows.length) {
        <p class="px-4 pb-4 pt-1 text-sm text-text-muted">No {{ fund ? 'funds' : 'holdings' }} match “{{ q() }}”.</p>
      } @else {
        <div class="hidden @3xl:block overflow-x-auto">
          <table class="w-full text-sm acct-table">
            <thead>
              <tr class="border-y border-divider bg-surface-muted/50">
                @for (c of cols; track c.key) {
                  <th scope="col" [class.text-right]="c.right" [attr.aria-sort]="ariaSort(c.key)">
                    <button type="button" class="th-sort" [class.flex-row-reverse]="c.right" (click)="sortBy(c.key)">
                      <span>{{ fund && c.fundLabel ? c.fundLabel : c.label }}</span>
                      <i class="pi text-[0.65rem]" [class]="sortIcon(c.key)" aria-hidden="true"></i>
                    </button>
                  </th>
                }
                <th scope="col" class="w-10"><span class="sr-only">Actions</span></th>
              </tr>
            </thead>
            <tbody class="divide-y divide-divider">
              @for (h of rowsOf(rows); track h.id) {
                <tr [appRowLink]="link(h)">
                  <td class="min-w-0">
                    <a [routerLink]="link(h)" class="font-semibold text-accent-text hover:underline block truncate max-w-[11rem] @4xl:max-w-[15rem] @6xl:max-w-[26rem]" [title]="h.name">{{ fund ? h.name : (h.symbol || h.name) }}</a>
                    <div class="text-xs text-text-muted truncate max-w-[11rem] @4xl:max-w-[15rem] @6xl:max-w-[26rem]">{{ sub(h) }}</div>
                  </td>
                  <td class="text-right price">{{ h.qty | num | mask:'qty' }}</td>
                  <td class="text-right price">{{ h.avgCost | inr | mask }}</td>
                  <td class="text-right price">{{ h.ltp | inr }}@if (h.priceMissing) {<i class="pi pi-exclamation-circle text-warn-text ml-1" title="No price yet — valued at cost"></i>}</td>
                  <td class="text-right price font-semibold">{{ h.value | inr:0 | mask }}</td>
                  <td class="text-right price" [class]="tone(h.pnl)">{{ signed(h.pnl) | mask }}<div class="text-xs">{{ h.pnlPct | pct }}</div></td>
                  <td class="text-right price" [class]="tone(h.dayChangePct)">{{ h.dayChangePct | change }}<div class="text-xs">{{ signed(h.dayChange) | mask }}</div></td>
                  <td class="text-right">
                    <div class="flex items-center justify-end gap-2">
                      <span class="weight-bar w-8 @6xl:w-20" aria-hidden="true"><span [style.width.%]="barPct(h, max)"></span></span>
                      <span class="price w-11 text-right">{{ h.acctWeight | pct:false }}</span>
                    </div>
                  </td>
                  <td class="text-right"><p2-holding-actions [holding]="h" (changed)="holdingsChanged.emit($event)" /></td>
                </tr>
              }
            </tbody>
          </table>
        </div>
        <ul class="@3xl:hidden divide-y divide-divider border-t border-divider">
          @for (h of rowsOf(rows); track h.id) {
            <li class="px-4 py-3" [appRowLink]="link(h)">
              <div class="flex items-start justify-between gap-3">
                <div class="min-w-0">
                  <a [routerLink]="link(h)" class="font-semibold text-accent-text block truncate">{{ fund ? h.name : (h.symbol || h.name) }}</a>
                  <div class="text-xs text-text-muted truncate">{{ sub(h) }}</div>
                </div>
                <div class="flex items-start gap-1 shrink-0">
                  <div class="text-right">
                    <div class="price font-semibold">{{ h.value | inr:0 | mask }}</div>
                    <div class="price text-xs" [class]="tone(h.pnl)">{{ signed(h.pnl) | mask }} ({{ h.pnlPct | pct }})</div>
                  </div>
                  <p2-holding-actions class="-mr-2" [holding]="h" (changed)="holdingsChanged.emit($event)" />
                </div>
              </div>
              <div class="mt-1.5 flex items-center justify-between gap-3 text-xs text-text-muted">
                <span class="price truncate">{{ h.qty | num | mask:'qty' }} × {{ h.avgCost | inr | mask }}</span>
                <span class="price shrink-0">{{ fund ? 'NAV' : 'LTP' }} {{ h.ltp | inr }} <span class="font-semibold" [class]="tone(h.dayChangePct)">{{ h.dayChangePct | change }}</span></span>
              </div>
              <div class="mt-2 flex items-center gap-2 text-xs">
                <span class="weight-bar flex-1" aria-hidden="true"><span [style.width.%]="barPct(h, max)"></span></span>
                <span class="price text-text-muted w-20 text-right">{{ h.acctWeight | pct:false }} of acct</span>
              </div>
            </li>
          }
        </ul>
      }
    </ng-template>
  `,
  styles: `
    .acct-chip { display: grid; place-items: center; flex-shrink: 0; border-radius: var(--radius-control); background: var(--accent-soft); color: var(--accent-text); font-weight: 700; }
    .kpi-label { font-size: 0.75rem; font-weight: 600; color: var(--text-muted); }
    .kpi-value { font-size: 1.125rem; font-weight: 700; margin-top: 0.125rem; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
    .kpi-sub { font-size: 0.75rem; color: var(--text-muted); margin-top: 0.125rem; }
    .acct-table th { padding: 0.5rem 0.5rem; font-size: 0.75rem; font-weight: 600; color: var(--text-muted); white-space: nowrap; }
    .acct-table td { padding: 0.625rem 0.5rem; vertical-align: middle; white-space: nowrap; }
    .acct-table th:first-child, .acct-table td:first-child { padding-left: 1rem; white-space: normal; }
    .acct-table th:last-child, .acct-table td:last-child { padding-right: 1rem; }
    .th-sort { display: inline-flex; align-items: center; gap: 0.3rem; font: inherit; color: inherit; cursor: pointer; }
    .th-sort:hover, th[aria-sort='ascending'] .th-sort, th[aria-sort='descending'] .th-sort { color: var(--text); }
    .weight-bar { display: block; height: 6px; min-width: 2rem; border-radius: 999px; background: var(--surface-muted); overflow: hidden; }
    .weight-bar > span { display: block; height: 100%; border-radius: inherit; background: var(--secondary); }
  `,
})
export class AccountDetail {
  account = input.required<Account>();
  /** Holdings of this account only (any asset type). */
  holdings = input<Holding[]>([]);
  loading = input(false);
  /** The broker link whose `broker` matches the account's provider, if any (for "Last synced"). */
  broker = input<BrokerState | null>(null);
  rename = output<void>();
  remove = output<void>();
  /** A holding was edited or deleted from its "⋮" menu: reload the holdings. */
  holdingsChanged = output<HoldingChange>();

  private router = inject(Router);
  private route = inject(ActivatedRoute);
  private theme = inject(ThemeService);

  readonly cols: Col[] = [
    { key: 'name', label: 'Holding', fundLabel: 'Fund', right: false },
    { key: 'qty', label: 'Qty', fundLabel: 'Units', right: true },
    { key: 'avg', label: 'Avg cost', fundLabel: 'Avg NAV', right: true },
    { key: 'ltp', label: 'LTP', fundLabel: 'NAV', right: true },
    { key: 'value', label: 'Value', right: true },
    { key: 'pnl', label: 'P&L', right: true },
    { key: 'dayPct', label: 'Day', right: true },
    { key: 'weight', label: 'Weight', right: true },
  ];
  readonly sortOpts = [
    { label: 'Value ↓', value: 'value:-1' },
    { label: 'P&L ↓', value: 'pnl:-1' },
    { label: 'P&L % ↓', value: 'pnlPct:-1' },
    { label: 'Day % ↓', value: 'dayPct:-1' },
    { label: 'Day % ↑', value: 'dayPct:1' },
    { label: 'Name A–Z', value: 'name:1' },
  ];

  q = signal('');
  sort = signal<HoldingSort>({ key: 'value', dir: -1 });

  sum = computed(() => summarizeHoldings(this.holdings()));
  private weighted = computed(() => withAccountWeights(this.holdings()));
  maxWeight = computed(() => Math.max(0, ...this.weighted().map((h) => h.acctWeight)));
  stocksAll = computed(() => this.weighted().filter((h) => !isFund(h)));
  fundsAll = computed(() => this.weighted().filter((h) => isFund(h)));
  stocks = computed(() => sortHoldings(this.stocksAll().filter((h) => matchesHolding(h, this.q())), this.sort()));
  funds = computed(() => sortHoldings(this.fundsAll().filter((h) => matchesHolding(h, this.q())), this.sort()));
  cpS = injectClientPager(() => this.stocks(), 'page');
  cpF = injectClientPager(() => this.funds(), 'mfpage');

  slices = computed(() => sectorSlices(this.holdings()));
  private palette = computed(() => { this.theme.resolved(); return readChartTheme().palette; });
  mixLabel = computed(() => 'Sector mix: ' + this.slices().map((x) => `${x.label} ${x.pct}%`).join(', '));

  initial = computed(() => (providerLabel(this.account().provider) || this.account().label || '?').charAt(0).toUpperCase());
  provider = computed(() => providerLabel(this.account().provider));
  kind = computed(() => kindLabel(this.account().kind));

  tone = changeClass;
  /** Row click target: stock / fund page, else the holding detail. */
  link = holdingLink;
  day = fmtDay;

  constructor() {
    // A different account: clear the search (the selection link already dropped ?page / ?mfpage).
    effect(() => { this.account().id; untracked(() => this.q.set('')); });
  }

  /** +₹1,234 / -₹56 (masked as a whole by `| mask`, so the sign is hidden too). */
  signed(v: string | number | null | undefined): string {
    const x = v === null || v === undefined || v === '' ? null : +v;
    return x === null || !Number.isFinite(x) ? '—' : plusSign(x) + fmtInr(x, 0);
  }

  sub(h: AccountHolding): string {
    if (isFund(h)) return [h.mf?.amc, h.mf?.category].filter(Boolean).join(' · ') || (h.symbol ?? '');
    return h.symbol ? h.name + (h.sector ? ' · ' + h.sector : '') : (h.sector ?? '');
  }

  rowsOf(rows: unknown): AccountHolding[] { return rows as AccountHolding[]; }

  barPct(h: AccountHolding, max: number): number { return max > 0 ? Math.max(2, (h.acctWeight / max) * 100) : 0; }

  color(i: number): string { const p = this.palette(); return p[i % p.length]; }

  search(v: string) {
    this.q.set(v);
    this.resetPages();
  }

  sortBy(key: HoldingSortKey) {
    const cur = this.sort();
    this.sort.set(cur.key === key ? { key, dir: cur.dir === 1 ? -1 : 1 } : { key, dir: key === 'name' ? 1 : -1 });
    this.resetPages();
  }

  sortValue(): string { const s = this.sort(); return `${s.key}:${s.dir}`; }
  setSortValue(v: string) {
    const [key, dir] = v.split(':');
    this.sort.set({ key: key as HoldingSortKey, dir: dir === '1' ? 1 : -1 });
    this.resetPages();
  }

  ariaSort(key: HoldingSortKey): 'ascending' | 'descending' | null {
    const s = this.sort();
    return s.key !== key ? null : s.dir === 1 ? 'ascending' : 'descending';
  }

  sortIcon(key: HoldingSortKey): string {
    const s = this.sort();
    return s.key !== key ? 'pi-sort-alt opacity-40' : s.dir === 1 ? 'pi-sort-amount-up-alt' : 'pi-sort-amount-down';
  }

  private resetPages() {
    const qp = this.route.snapshot.queryParamMap;
    if (!qp.has('page') && !qp.has('mfpage')) return;
    void this.router.navigate([], { relativeTo: this.route, queryParams: { page: null, mfpage: null }, queryParamsHandling: 'merge', replaceUrl: true });
  }
}
