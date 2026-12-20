import { DatePipe } from '@angular/common';
import { Component, computed, effect, inject, input, signal } from '@angular/core';
import { Router, RouterLink } from '@angular/router';
import { ApiService } from '../../core/api.service';
import { PctPipe } from '../../shared/format.pipes';
import { EmptyState } from '../../shared/empty-state';
import { Skeleton } from '../../shared/skeleton';
import { PageHeader } from '../../shared/page-header';
import { AppTabPanel, AppTabs, TabItem } from '../../shared/tabs';
import { RowLink } from '../../shared/row-link';
import { n, Num, PricePoint } from '../../shared/api-types';
import { StarRef } from '../review-list/review-list.types';
import { StarButton } from '../review-list/star-editor';
import { TsChart, TsSeries } from '../../shared/ts-chart';
import { FundHoldings } from '../market/market.types';
import { ErrorBanner } from '../../shared/error-banner';
import { CardHeader } from '../../shared/card-header';
import { changeArrow, fmtChange, fmtCrore, fmtNum, fmtRupees } from '../../shared/format';

interface FundDetail {
  scheme: { schemeCode: number; name: string; amc: string | null; category: string | null; plan: string | null;
    optionType: string | null; latestNav: Num; latestNavDate: string | null; isinGrowth: string | null;
    expenseRatio?: Num; aumCr?: Num };
  historyTracked: boolean;
  navStats?: { high52w: number | null; low52w: number | null; return1m: number | null; return1y: number | null; prevClose: number | null; lastClose: number | null };
  star?: StarRef;
}

type FundTab = 'overview' | 'performance' | 'holdings' | 'costs';
const TABS: TabItem[] = [
  { key: 'overview', label: 'Overview', icon: 'pi pi-home' },
  { key: 'performance', label: 'Performance', icon: 'pi pi-chart-line' },
  { key: 'holdings', label: 'Holdings', icon: 'pi pi-briefcase' },
  { key: 'costs', label: 'Costs', icon: 'pi pi-indian-rupee' },
];
const RANGES = ['1M', '3M', '6M', '1Y', '3Y', '5Y', 'MAX'] as const;

/** Mutual fund page: NAV header + tabs Overview · Performance · Holdings · Costs (?tab=). */
@Component({
  selector: 'app-fund',
  imports: [DatePipe, RouterLink, PctPipe, PageHeader, TsChart, StarButton, Skeleton, EmptyState, AppTabs, AppTabPanel, RowLink, ErrorBanner, CardHeader],
  template: `
    <app-page-header [title]="d()?.scheme?.name ?? 'Fund'" [subtitle]="subtitle()" />
    <app-error-banner class="mb-4" [message]="error()" />
    @if (d(); as d) {
      <section class="card glow-saffron p-4 md:p-5 flex flex-wrap justify-between gap-4 fade-up">
        <div>
          <div class="flex flex-wrap items-center gap-1.5 text-xs capitalize">
            @if (d.scheme.plan) { <span class="tag">{{ d.scheme.plan }}</span> }
            @if (d.scheme.optionType) { <span class="tag">{{ d.scheme.optionType.replace('_', ' ') }}</span> }
            @if (d.scheme.category) { <span class="tag">{{ d.scheme.category }}</span> }
          </div>
          <div class="flex flex-wrap items-baseline gap-3 mt-2">
            <span class="text-3xl font-bold tracking-tight price">₹{{ nav() }}</span>
            @if (dayChg() !== null) {
              <span class="pill" [class.gain]="dayChg()! > 0" [class.loss]="dayChg()! < 0">{{ arrow(dayChg()) }} {{ dayChg() | pct }}</span>
            }
          </div>
          <div class="text-xs text-text-faint">NAV · {{ d.scheme.latestNavDate | date: 'd MMM y' }} · AMFI code {{ d.scheme.schemeCode }}</div>
        </div>
        <app-star-button [schemeCode]="d.scheme.schemeCode" [initial]="d.star ?? null" />
      </section>

      <div class="mt-4"><app-tabs #t [items]="tabs" [active]="tab()" (activeChange)="setTab($event)" ariaLabel="Fund sections" /></div>
      <app-tab-panel [for]="t" [card]="false">
        @switch (tab()) {
          @case ('performance') {
            <section class="card p-4 md:p-5">
              <div class="flex flex-wrap items-center gap-2 mb-3">
                <div class="seg" role="group" aria-label="Chart range">
                  @for (r of ranges; track r) {
                    <button type="button" [attr.aria-pressed]="range() === r" (click)="range.set(r)">{{ r === 'MAX' ? 'Max' : r }}</button>
                  }
                </div>
                @if (rangeReturn() !== null) {
                  <span class="ml-auto text-sm font-semibold price" [class.text-gain]="rangeReturn()! > 0" [class.text-loss]="rangeReturn()! < 0">
                    {{ arrow(rangeReturn()) }} {{ rangeReturn() | pct }} <span class="text-xs font-normal text-text-muted">{{ range() === 'MAX' ? 'all history' : range() }}</span></span>
                }
              </div>
              @if (points().length > 1) {
                <app-ts-chart [series]="chart()" [height]="360" />
              } @else if (loadingNav()) {
                <span class="skeleton h-[360px] w-full"></span>
              } @else {
                <app-empty-state icon="pi pi-star" title="No NAV history yet"
                                 text="NAV history is kept only for funds you star or hold. Star this fund (button above) and the nightly AMFI job backfills its full history." />
              }
              @if (d.navStats; as s) {
                <dl class="grid grid-cols-2 sm:grid-cols-4 gap-3 text-sm mt-4">
                  <div><dt class="text-xs text-text-muted">1-month return</dt><dd class="price font-semibold" [class.text-gain]="(s.return1m ?? 0) > 0" [class.text-loss]="(s.return1m ?? 0) < 0">{{ arrow(s.return1m) }} {{ s.return1m | pct }}</dd></div>
                  <div><dt class="text-xs text-text-muted">1-year return</dt><dd class="price font-semibold" [class.text-gain]="(s.return1y ?? 0) > 0" [class.text-loss]="(s.return1y ?? 0) < 0">{{ arrow(s.return1y) }} {{ s.return1y | pct }}</dd></div>
                  <div><dt class="text-xs text-text-muted">52-week high</dt><dd class="price font-semibold">{{ money(s.high52w) }}</dd></div>
                  <div><dt class="text-xs text-text-muted">52-week low</dt><dd class="price font-semibold">{{ money(s.low52w) }}</dd></div>
                </dl>
              }
            </section>
          }
          @case ('holdings') {
            @if (holdings(); as h) {
              @if (h.positions.length) {
                <div class="grid gap-4 lg:grid-cols-3">
                  <section class="card p-4 md:p-5 lg:col-span-2 overflow-x-auto">
                    <app-card-header class="mb-3" icon="pi pi-briefcase">Portfolio <span class="text-xs font-normal text-text-muted">{{ h.positions.length }} positions · {{ h.asOfMonth | date: 'MMM y' }}</span></app-card-header>
                    <table class="w-full text-sm">
                      <thead class="text-xs text-text-muted"><tr class="border-b border-divider"><th class="text-left p-2">Holding</th><th class="text-left p-2">Sector</th><th class="text-right p-2 w-40">Weight</th></tr></thead>
                      <tbody>
                        @for (p of h.positions.slice(0, showAll() ? undefined : 25); track p.name) {
                          <tr class="border-b border-divider last:border-0" [appRowLink]="p.symbol ? ['/company', p.symbol] : null">
                            <td class="p-2 min-w-0">
                              @if (p.symbol) { <a [routerLink]="['/company', p.symbol]" class="font-semibold text-text hover:text-accent-text">{{ p.name }}</a> }
                              @else { <span>{{ p.name }}</span> }
                              @if (p.assetType !== 'equity') { <span class="tag ml-1 capitalize">{{ p.assetType }}</span> }
                            </td>
                            <td class="p-2 text-xs text-text-muted">{{ p.sector ?? '—' }}</td>
                            <td class="p-2">
                              <div class="flex items-center gap-2 justify-end">
                                <div class="h-1.5 rounded-full bg-surface-muted w-20 hidden sm:block"><div class="h-1.5 rounded-full bg-secondary/70" [style.width.%]="barW(p.weightPct, h.positions[0].weightPct)"></div></div>
                                <span class="price w-14 text-right">{{ p.weightPct.toFixed(2) }}%</span>
                              </div>
                            </td>
                          </tr>
                        }
                      </tbody>
                    </table>
                    @if (h.positions.length > 25) {
                      <button type="button" class="btn btn-quiet btn-sm mt-2" (click)="showAll.set(!showAll())">{{ showAll() ? 'Show top 25' : 'Show all ' + h.positions.length }}</button>
                    }
                  </section>
                  <section class="card p-4 md:p-5">
                    <app-card-header class="mb-3" icon="pi pi-th-large">Sectors</app-card-header>
                    <ul class="space-y-2 text-sm">
                      @for (s of h.sectors.slice(0, 12); track s.key) {
                        <li>
                          <div class="flex justify-between gap-2"><span class="truncate">{{ s.key }}</span><span class="price">{{ s.weightPct.toFixed(1) }}%</span></div>
                          <div class="h-1.5 rounded-full bg-surface-muted mt-1"><div class="h-1.5 rounded-full bg-secondary/70" [style.width.%]="barW(s.weightPct, h.sectors[0].weightPct)"></div></div>
                        </li>
                      }
                    </ul>
                    @if (h.assets.length > 1) {
                      <p class="text-xs text-text-muted mt-4">Asset mix: @for (a of h.assets; track a.key; let last = $last) { <span class="capitalize">{{ a.key }}</span> <span class="price">{{ a.weightPct.toFixed(1) }}%</span>{{ last ? '' : ' · ' }} }</p>
                    }
                  </section>
                </div>
              } @else {
                <section class="card p-4"><app-empty-state icon="pi pi-briefcase" title="No portfolio disclosure loaded"
                  text="Monthly holdings are loaded for funds you hold (the AMC factsheet job). This fund has none yet." /></section>
              }
            } @else { <app-skeleton variant="table" [count]="8" /> }
          }
          @case ('costs') {
            <section class="card p-4 md:p-5 max-w-3xl">
              <app-card-header class="mb-3" icon="pi pi-indian-rupee">Costs</app-card-header>
              @if (ter() !== null) {
                <dl class="grid grid-cols-2 sm:grid-cols-3 gap-4 text-sm">
                  <div><dt class="text-xs text-text-muted">Expense ratio (TER)</dt><dd class="text-xl font-bold price">{{ ter()!.toFixed(2) }}%</dd></div>
                  <div><dt class="text-xs text-text-muted">Per ₹1 lakh invested, per year</dt><dd class="text-xl font-bold price">₹{{ (ter()! * 1000).toLocaleString('en-IN', { maximumFractionDigits: 0 }) }}</dd></div>
                  <div><dt class="text-xs text-text-muted">Plan</dt><dd class="text-xl font-bold capitalize">{{ d.scheme.plan ?? '—' }}</dd></div>
                </dl>
                <p class="text-sm text-text-muted mt-4">The expense ratio is taken out of the fund's assets every day, so the NAV and returns shown are already
                  after this cost. @if (d.scheme.plan === 'regular') { Regular plans include a distributor commission; the direct plan of the same scheme
                  usually has a lower TER. } @else if (d.scheme.plan === 'direct') { This is a direct plan (no distributor commission). }</p>
              } @else {
                <p class="text-sm text-text-muted">No expense ratio on record for this scheme yet.</p>
              }
              <p class="text-[11px] text-text-faint mt-3">Exit loads and stamp duty are not tracked here; see the scheme's factsheet.</p>
            </section>
          }
          @default {
            <div class="grid gap-4 lg:grid-cols-5">
              <section class="card p-4 md:p-5 lg:col-span-3">
                <app-card-header class="mb-3" icon="pi pi-sparkles">PreBell brief</app-card-header>
                <ul class="space-y-2 text-sm leading-relaxed list-disc pl-5">
                  @for (b of brief(); track $index) { <li>{{ b }}</li> }
                </ul>
                <p class="text-[11px] text-text-faint mt-3">From AMFI NAVs and the latest portfolio disclosure on record. Not investment advice.</p>
              </section>
              <section class="card p-4 md:p-5 lg:col-span-2">
                <app-card-header class="mb-3" icon="pi pi-table">Key facts</app-card-header>
                <dl class="grid grid-cols-2 gap-x-5 gap-y-3 text-sm">
                  @for (f of facts(); track f.label) {
                    <div class="min-w-0"><dt class="text-xs text-text-muted">{{ f.label }}</dt><dd class="font-semibold price truncate capitalize" [title]="f.value">{{ f.value }}</dd></div>
                  }
                </dl>
              </section>
            </div>
          }
        }
      </app-tab-panel>
    } @else if (!error()) {
      <app-skeleton variant="lines" [count]="3" />
      <div class="card p-4 mt-4"><span class="skeleton h-[280px] w-full"></span></div>
    }
  `,
})
export class Fund {
  private api = inject(ApiService);
  private router = inject(Router);
  code = input.required<string>();
  tabParam = input<string | undefined>(undefined, { alias: 'tab' });
  d = signal<FundDetail | null>(null);
  error = signal<string | null>(null);
  tabs = TABS;
  ranges = RANGES;
  range = signal<(typeof RANGES)[number]>('1Y');
  points = signal<PricePoint[]>([]);
  loadingNav = signal(false);
  holdings = signal<FundHoldings | null>(null);
  showAll = signal(false);

  tab = computed<FundTab>(() => (TABS.some((t) => t.key === this.tabParam()) ? this.tabParam() : 'overview') as FundTab);

  constructor() {
    effect(() => {
      const c = this.code();
      this.d.set(null);
      this.holdings.set(null);
      this.api.get<FundDetail>(`/api/funds/${c}`).subscribe({
        next: (r) => this.d.set(r),
        error: (e) => this.error.set(e?.status === 404 ? 'Fund not found.' : 'Could not load this fund.'),
      });
      this.api.get<FundHoldings>(`/api/funds/${c}/holdings`).subscribe({
        next: (h) => this.holdings.set(h),
        error: () => this.holdings.set({ asOfMonth: null, positions: [], sectors: [], assets: [], source: null }),
      });
    });
    effect(() => {
      const c = this.code();
      const r = this.range();
      if (this.tab() !== 'performance') return; // lazy: the NAV series loads with its tab
      this.loadingNav.set(true);
      this.api.get<{ points: PricePoint[] }>(`/api/funds/${c}/navs`, { range: r }).subscribe({
        next: (x) => { this.points.set(x.points ?? []); this.loadingNav.set(false); },
        error: () => { this.points.set([]); this.loadingNav.set(false); },
      });
    });
  }

  setTab(key: string): void {
    if (!key || key === this.tab()) return;
    this.router.navigate([], { queryParams: { tab: key }, queryParamsHandling: 'merge', replaceUrl: true });
  }

  subtitle = computed(() => {
    const s = this.d()?.scheme;
    return s ? [s.amc, s.category].filter(Boolean).join(' · ') : '';
  });
  nav = computed(() => {
    const x = n(this.d()?.scheme.latestNav);
    return fmtNum(x, 4);
  });
  dayChg = computed(() => {
    const s = this.d()?.navStats;
    return s?.lastClose && s?.prevClose ? (s.lastClose / s.prevClose - 1) * 100 : null;
  });
  ter = computed(() => n(this.d()?.scheme.expenseRatio ?? null));
  chart = computed<TsSeries[]>(() => [
    { name: 'NAV', type: 'area', color: '--secondary', data: this.points().map((p) => ({ time: p.time, value: p.close })) },
  ]);
  rangeReturn = computed(() => {
    const p = this.points();
    return p.length > 1 && p[0].close ? (p[p.length - 1].close / p[0].close - 1) * 100 : null;
  });

  facts = computed(() => {
    const d = this.d();
    if (!d) return [];
    const s = d.scheme;
    const aum = n(s.aumCr ?? null);
    return [
      { label: 'AMC', value: s.amc ?? '—' },
      { label: 'Category', value: s.category?.replace(/^.*?-\s*/, '') ?? '—' },
      { label: 'Plan / option', value: [s.plan, s.optionType?.replace('_', ' ')].filter(Boolean).join(' · ') || '—' },
      { label: 'Expense ratio', value: this.ter() !== null ? this.ter()!.toFixed(2) + '%' : '—' },
      { label: 'AUM', value: fmtCrore(aum) },
      { label: '1-year return', value: fmtChange(d.navStats?.return1y) },
      { label: 'ISIN (growth)', value: s.isinGrowth ?? '—' },
      { label: 'AMFI code', value: String(s.schemeCode) },
    ];
  });

  /** Plain-words summary from stored facts only. */
  brief = computed(() => {
    const d = this.d();
    if (!d) return [];
    const s = d.scheme;
    const out: string[] = [];
    const kind = [s.plan, s.optionType?.replace('_', ' ')].filter(Boolean).join(', ');
    out.push(`${s.name} is ${kind ? 'a ' + kind + ' plan' : 'a scheme'}${s.amc ? ' from ' + s.amc : ''}${s.category ? ` in the "${s.category.replace(/^.*?-\s*/, '')}" category` : ''}.`);
    if (this.ter() !== null) out.push(`It charges ${this.ter()!.toFixed(2)}% a year (about ₹${Math.round(this.ter()! * 1000).toLocaleString('en-IN')} per ₹1 lakh invested).`);
    const ns = d.navStats;
    if (ns?.return1y != null) {
      out.push(`Over the last year the NAV ${ns.return1y >= 0 ? 'rose' : 'fell'} ${Math.abs(ns.return1y).toFixed(1)}%` +
        (ns.high52w && ns.lastClose ? `; it is ${((1 - ns.lastClose / ns.high52w) * 100).toFixed(1)}% below its 52-week high.` : '.'));
    } else {
      out.push('NAV history is not tracked yet: star or hold the fund to backfill it.');
    }
    const h = this.holdings();
    if (h?.positions.length) {
      const top = h.positions[0], sec = h.sectors[0];
      const top10 = h.positions.slice(0, 10).reduce((a, p) => a + p.weightPct, 0);
      out.push(`Its latest disclosed portfolio (${new Date(h.asOfMonth!).toLocaleDateString('en-IN', { month: 'short', year: 'numeric' })}) has ${h.positions.length} positions; ` +
        `the top 10 make up ${top10.toFixed(1)}%. Largest holding: ${top.name} (${top.weightPct.toFixed(1)}%)` + (sec ? `; largest sector: ${sec.key} (${sec.weightPct.toFixed(1)}%).` : '.'));
    }
    return out;
  });

  arrow = changeArrow;
  money = (v: number | null) => fmtRupees(v, 4);
  barW = (v: number, max: number) => (max > 0 ? Math.max(2, (v / max) * 100) : 0);
}
