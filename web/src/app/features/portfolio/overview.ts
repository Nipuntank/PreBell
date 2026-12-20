import { Component, computed, inject, signal } from '@angular/core';
import { RouterLink } from '@angular/router';
import { NgxEchartsDirective, provideEchartsCore } from 'ngx-echarts';
import { ThemeService } from '../../core/theme.service';
import { InrPipe, PctPipe } from '../../shared/format.pipes';
import { Skeleton } from '../../shared/skeleton';
import { echartsBase, readChartTheme } from '../../../styles/theme/chart-theme';
import { PortfolioService } from './portfolio.service';
import { apiError } from '../../core/api.service';
import { ConfirmService } from '../../core/confirm.service';
import { NotifyService } from '../../core/notify.service';
import { EmptyState } from '../../shared/empty-state';
import { Account, deleteAccountMessage, Overview, Slice, xirrPct } from './portfolio.types';
import { ErrorBanner } from '../../shared/error-banner';
import { CardHeader } from '../../shared/card-header';
import { PageHeader } from '../../shared/page-header';
import { changeClass, plusSign } from '../../shared/format';
import { MaskPipe, maskValue, PrivacyToggle } from '../../shared/privacy';
import { PrivacyService } from '../../core/privacy.service';

const inr0 = new Intl.NumberFormat('en-IN', { style: 'currency', currency: 'INR', maximumFractionDigits: 0 });

@Component({
  selector: 'p2-overview',
  imports: [NgxEchartsDirective, InrPipe, PctPipe, RouterLink, Skeleton, EmptyState, ErrorBanner, CardHeader, PageHeader, MaskPipe, PrivacyToggle],
  providers: [provideEchartsCore({ echarts: () => import('echarts') })],
  template: `
    <app-page-header title="Portfolio" subtitle="Value, P&L and allocation across all your accounts">
    <div class="flex flex-wrap gap-2">
      <a routerLink="/activity" class="btn btn-quiet"><i class="pi pi-history text-xs"></i>Activity log</a>
      <a routerLink="/accounts" class="btn btn-quiet"><i class="pi pi-building-columns text-xs"></i>Manage accounts</a>
      <a routerLink="/add-portfolio" class="btn"><i class="pi pi-plus text-xs"></i>Add portfolio</a>
    </div>
    </app-page-header>

    <app-error-banner class="mb-4" [message]="error()" />
    @if (ov(); as o) {
      @if (!o.counts['stocks'] && !o.counts['mf'] && !o.counts['assets']) {
        <div class="card fade-up"><app-empty-state icon="pi pi-chart-pie" title="No holdings yet"
          text="Import a CAS or broker statement, or add stocks, funds and other assets by hand.">
          <a routerLink="/add-portfolio" class="btn"><i class="pi pi-upload text-xs"></i>Import a statement</a>
          <a routerLink="/add-portfolio" [queryParams]="{ tab: 'quick' }" class="btn btn-quiet"><i class="pi pi-plus text-xs"></i>Add a stock</a>
        </app-empty-state></div>
      } @else {
        <div class="grid grid-cols-2 lg:grid-cols-4 gap-3 mb-4 stagger">
          <div class="card p-4">
            <div class="flex items-center justify-between gap-1 -mt-1.5 -mr-1.5 text-xs font-semibold text-text-muted">Current value <app-privacy-toggle /></div>
            <div class="text-lg md:text-2xl font-bold price mt-0.5">{{ o.totals.value | inr:0 | mask }}</div>
            <div class="text-xs text-text-muted price">Invested {{ o.totals.invested | inr:0 | mask }}</div>
          </div>
          <div class="card p-4">
            <div class="text-xs font-semibold text-text-muted">Total P&amp;L</div>
            <div class="text-lg md:text-2xl font-bold price mt-0.5" [class]="cls(o.totals.pnl)">{{ plus(o.totals.pnl) }}{{ o.totals.pnl | inr:0 | mask }}</div>
            <div class="text-xs font-semibold price" [class]="cls(o.totals.pnl)">{{ o.totals.pnlPct | pct | mask:'pct' }}</div>
          </div>
          <div class="card p-4">
            <div class="text-xs font-semibold text-text-muted">Day's change</div>
            <div class="text-lg md:text-2xl font-bold price mt-0.5" [class]="cls(o.totals.dayChange)">{{ plus(o.totals.dayChange) }}{{ o.totals.dayChange | inr:0 | mask }}</div>
            <div class="text-xs font-semibold price" [class]="cls(o.totals.dayChange)">{{ o.totals.dayChangePct | pct | mask:'pct' }}</div>
          </div>
          <div class="card p-4">
            <div class="text-xs font-semibold text-text-muted">XIRR</div>
            <div class="text-lg md:text-2xl font-bold price mt-0.5" [class]="cls(o.xirr)">{{ x(o.xirr) | pct | mask:'pct' }}</div>
            <div class="text-xs text-text-muted">covers <span class="price">{{ o.xirrCoveragePct | pct:false }}</span> of value</div>
          </div>
        </div>
        @if (o.xirrNote) { <p class="text-xs text-text-muted mb-4"><i class="pi pi-info-circle mr-1"></i>{{ o.xirrNote }}</p> }

        <div class="grid md:grid-cols-2 xl:grid-cols-4 gap-3 mb-4 stagger">
          @for (t of types(); track t.key) {
            <div class="card p-4">
              <app-card-header class="mb-2" [icon]="t.icon" level="div">{{ t.label }}</app-card-header>
              <div class="flex justify-between text-sm py-0.5"><span class="text-text-muted">Value</span><span class="price font-semibold">{{ t.v.value | inr:0 | mask }}</span></div>
              <div class="flex justify-between text-sm py-0.5"><span class="text-text-muted">Invested</span><span class="price">{{ t.v.invested | inr:0 | mask }}</span></div>
              <div class="flex justify-between text-sm py-0.5"><span class="text-text-muted">P&amp;L</span><span class="price" [class]="cls(t.v.pnl)">{{ plus(t.v.pnl) }}{{ t.v.pnl | inr:0 | mask }} ({{ t.v.pnlPct | pct | mask:'pct' }})</span></div>
            </div>
          }
          <div class="card p-4">
            <app-card-header class="mb-2" icon="pi pi-wallet" level="div">Realised vs unrealised</app-card-header>
            <div class="flex justify-between text-sm py-0.5"><span class="text-text-muted">Realised (sold + dividends)</span><span class="price" [class]="cls(o.totals.realisedPnl)">{{ plus(o.totals.realisedPnl) }}{{ o.totals.realisedPnl | inr:0 | mask }}</span></div>
            <div class="flex justify-between text-sm py-0.5"><span class="text-text-muted">Unrealised</span><span class="price" [class]="cls(o.totals.unrealisedPnl)">{{ plus(o.totals.unrealisedPnl) }}{{ o.totals.unrealisedPnl | inr:0 | mask }}</span></div>
          </div>
        </div>

        @if (o.benchmark; as b) {
          <div class="card p-4 mb-4 fade-up">
            <app-card-header class="mb-3" icon="pi pi-chart-line" level="div">vs {{ b.index }} <span class="text-xs text-text-muted font-normal">— same cash flows invested in the index since {{ b.since }}</span></app-card-header>
            <div class="grid grid-cols-2 gap-3 text-sm">
              <div><div class="text-text-muted text-xs">Your holdings (dated)</div><span class="price font-semibold">{{ b.portfolioValue | inr:0 | mask }}</span> · XIRR <span class="price" [class]="cls(b.portfolioXirr)">{{ x(b.portfolioXirr) | pct | mask:'pct' }}</span></div>
              <div><div class="text-text-muted text-xs">{{ b.index }}</div><span class="price font-semibold">{{ b.indexValue | inr:0 | mask }}</span> · XIRR <span class="price" [class]="cls(b.indexXirr)">{{ x(b.indexXirr) | pct | mask:'pct' }}</span></div>
            </div>
          </div>
        }

        <div class="grid md:grid-cols-2 2xl:grid-cols-4 gap-3 mb-4 stagger">
          @for (c of charts(); track c.title) {
            <div class="card p-4">
              <app-card-header class="mb-1" icon="pi pi-chart-pie" level="div">{{ c.title }}</app-card-header>
              @if (c.slices.length) {
                <div echarts [options]="c.options" class="h-64 w-full"></div>
              } @else {
                <div class="h-24 flex items-center justify-center text-sm text-text-faint">{{ c.empty }}</div>
              }
            </div>
          }
        </div>

        <div class="grid gap-3 xl:grid-cols-2 items-start">
        @if (o.movers.length) {
          <div class="card p-4 fade-up">
            <app-card-header class="mb-2" icon="pi pi-bolt" level="div">Today's biggest moves</app-card-header>
            @for (m of o.movers; track m.id) {
              <a [routerLink]="['/holdings', m.id]" class="flex justify-between py-1.5 px-1 -mx-1 rounded text-sm border-b last:border-0 border-divider hover:bg-surface-hover">
                <span class="truncate mr-2 font-semibold">{{ m.symbol || m.name }}</span>
                <span class="price" [class]="cls(m.dayChange)">{{ plus(m.dayChange) }}{{ m.dayChange | inr:0 | mask }} ({{ m.dayChangePct | pct | mask:'pct' }})</span>
              </a>
            }
          </div>
        }
        <div class="card p-4 fade-up">
          <div class="flex items-center justify-between gap-2 mb-2">
            <app-card-header icon="pi pi-building-columns" level="div">Accounts <span class="tab-badge price">{{ accounts().length }}</span></app-card-header>
            <a routerLink="/accounts" class="link text-xs">Manage</a>
          </div>
          @for (a of accounts(); track a.id) {
            <div class="flex items-center justify-between gap-2 py-1.5 border-b last:border-0 border-divider text-sm">
              <div class="min-w-0">
                <div class="font-semibold truncate">{{ a.label }}</div>
                <div class="text-xs text-text-muted capitalize truncate">{{ a.provider }} · <span class="price">{{ a.holdingCount }}</span> holding{{ a.holdingCount === 1 ? '' : 's' }} · <span class="price">{{ a.txnCount }}</span> txn{{ a.txnCount === 1 ? '' : 's' }}</div>
              </div>
              <button type="button" class="icon-btn danger shrink-0" (click)="delAccount(a)" [attr.aria-label]="'Delete ' + a.label" title="Delete account"><i class="pi pi-trash"></i></button>
            </div>
          }
        </div>
        </div>
      }
    } @else if (!error()) {
      <app-skeleton variant="tiles" [count]="4" />
      <div class="mt-4"><app-skeleton variant="cards" [count]="3" /></div>
    }
  `,
})
export class PortfolioOverview {
  private svc = inject(PortfolioService);
  ov = signal<Overview | null>(null);
  error = signal('');
  private theme = inject(ThemeService);
  private privacy = inject(PrivacyService);
  cls = changeClass;
  plus = plusSign;
  x = xirrPct;

  types = computed(() => {
    const o = this.ov();
    if (!o) return [];
    const labels: Record<string, string> = { stocks: 'Stocks & ETFs', mf: 'Mutual funds', other: 'Other assets' };
    const icons: Record<string, string> = { stocks: 'pi pi-chart-bar', mf: 'pi pi-briefcase', other: 'pi pi-box' };
    return Object.entries(o.byType).map(([key, v]) => ({ key, label: labels[key] ?? key, icon: icons[key] ?? 'pi pi-circle', v }));
  });

  charts = computed(() => {
    const o = this.ov();
    this.theme.resolved(); // rebuild with the new token colours on theme change
    const hidden = this.privacy.hidden(); // and with masked tooltips when values are hidden
    if (!o) return [];
    const mk = (title: string, slices: Slice[], empty: string) => ({ title, slices, empty, options: this.donut(slices, hidden) });
    return [
      mk('Asset class', o.allocation.assetClass, 'No holdings'),
      mk('By holding', o.allocation.holding, 'No holdings'),
      mk('Sector (direct stocks)', o.allocation.sector, 'No direct stocks'),
      mk('Market cap (direct stocks)', o.allocation.mcap, 'No direct stocks'),
    ];
  });

  accounts = signal<Account[]>([]);
  private confirm = inject(ConfirmService);
  private notify = inject(NotifyService);

  constructor() { this.load(); }

  load() {
    this.svc.overview().subscribe({ next: (o) => this.ov.set(o), error: (e) => this.error.set(apiError(e)) });
    this.svc.accounts().subscribe({ next: (a) => this.accounts.set(a), error: () => undefined });
  }

  async delAccount(a: Account) {
    if (!(await this.confirm.ask({ header: 'Delete account', message: deleteAccountMessage(a) }))) return;
    this.svc.deleteAccount(a.id).subscribe({
      next: () => { this.notify.success(`Account '${a.label}' deleted`); this.load(); },
      error: (e) => this.notify.error(e, `Could not delete '${a.label}'`),
    });
  }

  private donut(slices: Slice[], hidden: boolean) {
    const t = readChartTheme();
    const base = echartsBase(t);
    return {
      color: base.color,
      textStyle: base.textStyle,
      tooltip: { ...base.tooltip, trigger: 'item', formatter: (p: { name: string; value: number; percent: number }) => `${p.name}<br/>${maskValue(inr0.format(p.value), hidden)} (${p.percent}%)` },
      legend: { ...base.legend, type: 'scroll', bottom: 0 },
      series: [{
        type: 'pie', radius: ['45%', '70%'], center: ['50%', '42%'], avoidLabelOverlap: true,
        itemStyle: { borderColor: t.surface, borderWidth: 2, borderRadius: 4 },
        label: { show: false }, data: slices.map((s) => ({ name: s.label, value: Number(s.value) })),
      }],
    };
  }
}
