import { Component, computed, ElementRef, inject, signal, viewChild } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { Router, RouterLink } from '@angular/router';
import { MenuItem } from 'primeng/api';
import { Menu } from 'primeng/menu';
import { InrPipe, NumPipe, PctPipe } from '../../shared/format.pipes';
import { Skeleton } from '../../shared/skeleton';
import { EmptyState } from '../../shared/empty-state';
import { PageHeader } from '../../shared/page-header';
import { AppSelect } from '../../shared/select';
import { PortfolioService } from '../portfolio/portfolio.service';
import { apiError } from '../../core/api.service';
import { NotifyService } from '../../core/notify.service';
import { Holding, xirrPct } from '../portfolio/portfolio.types';
import { HoldingsSummary } from '../portfolio/holdings-summary';
import { holdingsCsv } from '../portfolio/holdings-rows';
import { MenuRow } from '../portfolio/menu-row';
import { ErrorBanner } from '../../shared/error-banner';
import { changeClass, plusSign, toNum } from '../../shared/format';
import { MaskPipe } from '../../shared/privacy';
import { bucketOpts, FUND_SORTS, FundBucket, FundSortKey, filterFunds, fundBucket, fundTotals, loadFundSort, saveFundSort, sortFunds } from './fund-filters';

/**
 * Mutual funds: the Holdings summary card (`p2-holdings-summary`: "MUTUAL FUNDS (n) ▾", value, eye / analysis / ⋮,
 * 1D · Total returns · Invested) over the fund cards. Filters — the ▾ scope menu (category bucket: Equity / Debt /
 * Hybrid / Gold / Other, only those present), account (2+ accounts), search (name / AMC / category) — narrow both the
 * cards and the summary, so the summary always adds up the cards shown. Sort ⇅ is kept in localStorage `prebell.mfSort`.
 */
@Component({
  selector: 'p2-mutual-funds',
  imports: [FormsModule, RouterLink, Menu, InrPipe, PctPipe, NumPipe, Skeleton, EmptyState, PageHeader, ErrorBanner, MaskPipe, AppSelect,
    HoldingsSummary, MenuRow],
  styles: [`
    /* Sort / search row — same look as Holdings */
    .tool-btn { display: inline-flex; align-items: center; gap: 0.375rem; height: var(--control-h-sm); padding: 0 0.375rem;
      border-radius: var(--radius-control); font-size: 0.875rem; font-weight: 600; color: var(--text); cursor: pointer; white-space: nowrap; }
    .tool-btn:hover, .tool-btn[aria-expanded='true'] { background: var(--surface-muted); }
    .tool-btn .pi { font-size: 0.8125rem; color: var(--text-muted); }
    .dotted { text-decoration: underline dotted; text-decoration-color: var(--text-faint); text-underline-offset: 4px; }
  `],
  template: `
    <app-page-header title="Mutual funds" subtitle="Folios, plans, NAV and XIRR per fund">
      <a routerLink="/add-portfolio" [queryParams]="{ tab: 'mf' }" class="btn btn-sm"><i class="pi pi-plus text-xs"></i>Add fund / SIP</a>
    </app-page-header>
    <app-error-banner class="mb-4" [message]="error()" />
    @if (all(); as list) {
      @if (list.length) {
        <!-- Summary (same card as Holdings): MUTUAL FUNDS (n) ▾ scope = category bucket; follows every filter below -->
        <p2-holdings-summary [title]="scopeTitle()" [totals]="sum()" [scopeItems]="scopeItems()" [moreItems]="moreItems"
                             [valueTitle]="'Current value' + accountSuffix()" label="Mutual funds" noun="funds"
                             dayMissingHint="No NAV day change for these funds yet" />

        <!-- Controls (as on Holdings): Sort ⇅ + search; search box; account filter (2+ accounts) -->
        <div class="flex flex-col gap-2 mb-3">
          <div class="flex items-center gap-1 -ml-1.5">
            <button type="button" class="tool-btn" aria-haspopup="menu" [attr.aria-expanded]="sortOpen()" [attr.aria-label]="'Sort: ' + sortLabel()"
                    [title]="'Sorted by ' + sortLabel()" (click)="sortMenu.toggle($event)">
              <span class="dotted">Sort</span><i class="pi pi-sort-alt" aria-hidden="true"></i>
            </button>
            <p-menu #sortMenu [model]="sortItems()" [popup]="true" appendTo="body" styleClass="holding-menu" ariaLabel="Sort funds"
                    (onShow)="sortOpen.set(true)" (onHide)="sortOpen.set(false)">
              <ng-template #item let-item><a [p2MenuRow]="item"></a></ng-template>
            </p-menu>
            <button type="button" class="icon-btn" [class.text-accent-text]="!!q()" aria-label="Search funds" title="Search"
                    [attr.aria-expanded]="searchShown()" aria-controls="mf-search" (click)="toggleSearch()"><i class="pi pi-search" aria-hidden="true"></i></button>
          </div>
          @if (searchShown()) {
            <div class="relative" id="mf-search">
              <i class="pi pi-search absolute left-3 top-1/2 -translate-y-1/2 text-text-faint text-sm" aria-hidden="true"></i>
              <input #searchIn type="search" class="input w-full pl-9! pr-10!" placeholder="Search fund, AMC, category" aria-label="Search funds"
                     [value]="q()" (input)="q.set($any($event.target).value)" (keydown.escape)="closeSearch()" />
              <button type="button" class="icon-btn absolute right-1 top-1/2 -translate-y-1/2" aria-label="Close search" (click)="closeSearch()"><i class="pi pi-times text-xs" aria-hidden="true"></i></button>
            </div>
          }
          @if (accountOpts().length > 2) {
            <app-select class="w-full sm:w-52" [options]="accountOpts()" [ngModel]="account()" (ngModelChange)="setAccount($event)" ariaLabel="Account" />
          }
        </div>
      }
      <div class="grid grid-cols-1 gap-3 md:grid-cols-2 2xl:grid-cols-3 stagger">
        @for (f of rows(); track f.id) {
          <a [routerLink]="['/holdings', f.id]" class="card lift p-4 block">
            <div class="flex justify-between gap-2">
              <div class="min-w-0">
                <div class="font-semibold truncate">{{ f.name }}</div>
                <div class="text-xs text-text-muted truncate">{{ f.mf?.amc }} · {{ f.mf?.category }}</div>
                <div class="text-xs mt-1 flex flex-wrap gap-1">
                  @if (f.mf?.plan) { <span class="px-1.5 py-0.5 rounded capitalize" [class]="f.mf?.plan === 'direct' ? 'bg-secondary-soft text-secondary font-semibold' : 'bg-warn-bg text-warn-text font-semibold'">{{ f.mf?.plan }}</span> }
                  @if (f.mf?.optionType) { <span class="px-1.5 py-0.5 rounded bg-surface-muted text-text-muted uppercase">{{ f.mf?.optionType }}</span> }
                  <span class="px-1.5 py-0.5 rounded bg-surface-muted text-text-muted">{{ f.accountLabel }}</span>
                  <span class="px-1.5 py-0.5 rounded bg-surface-muted text-text-muted">TER {{ f.mf?.expenseRatio ? (f.mf?.expenseRatio + '%') : '—' }}</span>
                </div>
              </div>
              <div class="text-right shrink-0">
                <div class="font-semibold price">{{ f.value | inr:0 | mask }}</div>
                <div class="text-xs price" [class]="cls(f.pnl)">{{ plus(f.pnl) }}{{ f.pnl | inr:0 | mask }} ({{ f.pnlPct | pct | mask:'pct' }})</div>
              </div>
            </div>
            <div class="grid grid-cols-3 gap-2 text-xs mt-3 pt-3 border-t border-divider price">
              <div><div class="text-text-muted">Units</div>{{ f.qty | num | mask:'qty' }}</div>
              <div><div class="text-text-muted">Avg NAV</div>{{ f.avgCost | inr | mask }}</div>
              <div><div class="text-text-muted">NAV ({{ f.mf?.navDate ?? '—' }})</div>{{ f.ltp | inr }}</div>
              <div><div class="text-text-muted">Invested</div>{{ f.invested | inr:0 | mask }}</div>
              <div><div class="text-text-muted">XIRR</div>@if (f.xirr !== null) { <span class="price" [class]="cls(f.xirr)">{{ x(f.xirr) | pct | mask:'pct' }}</span> } @else { <span class="text-text-faint" [title]="f.xirrHint || ''">needs dates</span> }</div>
              <div><div class="text-text-muted">Weight</div><span class="price">{{ f.weight | pct:false | mask:'pct' }}</span></div>
            </div>
          </a>
        } @empty {
          @if (!list.length) {
            <div class="card md:col-span-2 2xl:col-span-3">
              <app-empty-state icon="pi pi-wallet" title="No mutual funds yet" text="Import a CAS statement, or add a fund or SIP by hand to see NAV, gain and XIRR here.">
                <a routerLink="/add-portfolio" [queryParams]="{ tab: 'mf' }" class="btn btn-sm"><i class="pi pi-plus text-xs"></i>Add fund / SIP</a>
                <a routerLink="/add-portfolio" [queryParams]="{ tab: 'import' }" class="btn btn-quiet btn-sm"><i class="pi pi-upload text-xs"></i>Import statement</a>
              </app-empty-state>
            </div>
          } @else {
            <p class="card md:col-span-2 2xl:col-span-3 px-4 py-6 text-sm text-text-muted text-center">No funds match{{ q() ? ' “' + q() + '”' : ' this filter' }}.</p>
          }
        }
      </div>
    } @else if (!error()) {
      <app-skeleton variant="tiles" [count]="1" />
      <div class="mt-4"><app-skeleton variant="cards" [count]="4" /></div>
    }
  `,
})
export class MutualFunds {
  private svc = inject(PortfolioService);
  private router = inject(Router);
  private notify = inject(NotifyService);

  all = signal<Holding[] | null>(null);
  error = signal('');
  q = signal('');
  bucket = signal<FundBucket | ''>('');
  account = signal<number | ''>('');
  sort = signal<FundSortKey>(loadFundSort());

  cls = changeClass;
  plus = plusSign;
  x = xirrPct;

  sortOpen = signal(false);
  searchOpen = signal(false);
  searchShown = computed(() => this.searchOpen() || !!this.q());
  private searchIn = viewChild<ElementRef<HTMLInputElement>>('searchIn');

  /** Funds in the chosen account (what the scope menu counts). */
  private inAccount = computed(() => filterFunds(this.all() ?? [], { account: this.account(), bucket: '', q: '' }));
  /** Every filter applied, sorted: the cards, and what the summary adds up. */
  rows = computed(() => sortFunds(filterFunds(this.all() ?? [], { account: this.account(), bucket: this.bucket(), q: this.q() }), this.sort()));
  sum = computed(() => fundTotals(this.rows()));

  accountOpts = computed(() => {
    const seen = new Map<number, string>();
    for (const h of this.all() ?? []) if (!seen.has(h.accountId)) seen.set(h.accountId, h.accountLabel);
    return [{ label: 'All accounts', value: '' as number | '' }, ...[...seen].map(([value, label]) => ({ label, value }))];
  });
  accountSuffix = computed(() => {
    const a = this.account();
    return a === '' ? '' : ' · ' + (this.accountOpts().find((o) => o.value === a)?.label ?? '');
  });
  bucketOpts = computed(() => bucketOpts(this.inAccount()));
  /** "Mutual funds", or the chosen bucket ("Equity funds"). */
  scopeTitle = computed(() => {
    const b = this.bucket() && this.bucketOpts().find((o) => o.value === this.bucket());
    return b ? `${b.label} funds` : 'Mutual funds';
  });
  scopeItems = computed<MenuItem[]>(() => this.bucketOpts().map((o) => ({
    label: o.label, state: { active: this.bucket() === o.value, count: o.count }, command: () => this.bucket.set(o.value),
  })));
  sortLabel = computed(() => FUND_SORTS.find((o) => o.value === this.sort())?.label ?? '');
  sortItems = computed<MenuItem[]>(() => FUND_SORTS.map((o) => ({
    label: o.label, state: { active: this.sort() === o.value }, command: () => this.setSort(o.value),
  })));
  readonly moreItems: MenuItem[] = [
    { label: 'Add fund / SIP', icon: 'pi pi-plus', command: () => void this.router.navigate(['/add-portfolio'], { queryParams: { tab: 'mf' } }) },
    { label: 'Import statement', icon: 'pi pi-upload', command: () => void this.router.navigate(['/add-portfolio'], { queryParams: { tab: 'import' } }) },
    { separator: true },
    { label: 'Download CSV', icon: 'pi pi-download', command: () => this.downloadCsv() },
  ];

  constructor() {
    this.svc.mutualFunds().subscribe({
      next: (d) => this.all.set(d.holdings),
      error: (e) => this.error.set(apiError(e, 'Could not load mutual funds')),
    });
  }

  setSort(k: FundSortKey) { this.sort.set(k); saveFundSort(k); }
  setAccount(v: number | '' | null) {
    this.account.set(v ?? '');
    // keep the bucket only if the new account has funds in it
    if (this.bucket() && !this.inAccount().some((h) => fundBucket(h) === this.bucket())) this.bucket.set('');
  }
  toggleSearch() {
    if (this.searchShown()) { this.closeSearch(); return; }
    this.searchOpen.set(true);
    setTimeout(() => this.searchIn()?.nativeElement.focus());
  }
  closeSearch() { this.q.set(''); this.searchOpen.set(false); }

  /** The shown funds (filters + search + sort) as a CSV file, real values; weight = the card's "Weight". */
  downloadCsv() {
    const rows = this.rows();
    const weights = new Map(rows.map((h) => [h.id, toNum(h.weight) ?? 0]));
    const blob = new Blob(['\uFEFF' + holdingsCsv(rows, weights)], { type: 'text/csv;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    const d = new Date();
    const day = `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
    a.href = url;
    a.download = `prebell-mutual-funds-${day}.csv`;
    document.body.appendChild(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
    this.notify.success(`Downloaded ${rows.length} fund${rows.length === 1 ? '' : 's'} as CSV`);
  }
}
