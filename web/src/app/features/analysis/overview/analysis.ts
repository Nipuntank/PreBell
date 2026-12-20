import { Component, computed, inject, OnInit, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, Router, RouterLink } from '@angular/router';
import { NgxEchartsDirective, provideEchartsCore } from 'ngx-echarts';
import { ButtonModule } from 'primeng/button';
import { InputText } from 'primeng/inputtext';
import { NotifyService } from '../../../core/notify.service';
import { EmptyState } from '../../../shared/empty-state';
import { AppField } from '../../../shared/field';
import { PageHeader } from '../../../shared/page-header';
import { AppTabPanel, AppTabs, TabItem } from '../../../shared/tabs';
import { InrPipe, NumPipe, PctPipe } from '../../../shared/format.pipes';
import { Skeleton } from '../../../shared/skeleton';
import { ThemeService } from '../../../core/theme.service';
import { ChartTheme, echartsBase, mix, readChartTheme, withAlpha } from '../../../../styles/theme/chart-theme';
import {
  AnalysisOverview, Bucket, CostResult, DividendResult, Exposure, OverlapMatrix, Prefs, RiskResp, SIPRow,
} from '../analysis.types';
import { AnalysisService } from '../analysis.service';
import { apiError } from '../../../core/api.service';
import { ErrorBanner } from '../../../shared/error-banner';
import { CardHeader } from '../../../shared/card-header';
import { ActionBar } from '../../../shared/action-bar';
import { changeArrow, changeClass } from '../../../shared/format';
import { MaskPipe, maskValue } from '../../../shared/privacy';
import { PrivacyService } from '../../../core/privacy.service';

type Tab = 'overview' | 'exposure' | 'overlap' | 'risk' | 'cost' | 'sips' | 'dividends' | 'settings';

const TABS: (TabItem & { key: Tab })[] = [
  { key: 'overview', label: 'Overview', icon: 'pi pi-th-large' }, { key: 'exposure', label: 'Real exposure', icon: 'pi pi-chart-pie' },
  { key: 'overlap', label: 'Fund overlap', icon: 'pi pi-clone' }, { key: 'risk', label: 'Risk', icon: 'pi pi-chart-line' },
  { key: 'cost', label: 'Regular vs Direct', icon: 'pi pi-percentage' }, { key: 'sips', label: 'SIPs', icon: 'pi pi-calendar' },
  { key: 'dividends', label: 'Dividends', icon: 'pi pi-wallet' }, { key: 'settings', label: 'Settings', icon: 'pi pi-cog' },
];

const inr0 = new Intl.NumberFormat('en-IN', { style: 'currency', currency: 'INR', maximumFractionDigits: 0 });

/** Donut from the token palette (teal first). */
function donut(slices: Bucket[], t: ChartTheme, hidden = false) {
  const { axis: _axis, ...base } = echartsBase(t);
  return {
    ...base,
    tooltip: { ...base.tooltip, trigger: 'item', formatter: (p: { name: string; value: number; percent: number }) => `${p.name}<br/>${maskValue(inr0.format(p.value), hidden)} (${p.percent}%)` },
    legend: { ...base.legend, type: 'scroll', bottom: 0 },
    series: [{
      type: 'pie', radius: ['45%', '70%'], center: ['50%', '42%'], avoidLabelOverlap: true, label: { show: false },
      itemStyle: { borderColor: t.surface, borderWidth: 2 },
      data: slices.slice(0, 12).map((s) => ({ name: s.label, value: s.value })),
    }],
  };
}

@Component({
  selector: 'p6-analysis',
  imports: [NgxEchartsDirective, FormsModule, RouterLink, ButtonModule, InputText, InrPipe, PctPipe, NumPipe, Skeleton, PageHeader, AppTabs, AppTabPanel, EmptyState, AppField, ErrorBanner, CardHeader, ActionBar, MaskPipe],
  providers: [provideEchartsCore({ echarts: () => import('echarts') })],
  styles: [`
    .sev-high { border-left: 4px solid var(--loss); } .sev-medium { border-left: 4px solid var(--warn-border); } .sev-info { border-left: 4px solid var(--text-faint); }
    /* Tiles inside the tab panel card (lighter than a nested .card). */
    .tile { display: block; background: color-mix(in srgb, var(--surface-muted) 55%, transparent); border: 1px solid var(--border); border-radius: var(--radius-control); }
    .sec-title { margin: 1.25rem 0 0.5rem; }
  `],
  template: `
    <app-page-header title="Analysis" subtitle="Real exposure, overlap, risk and costs across stocks and funds">
      <a routerLink="/weekly-report" class="btn btn-quiet"><i class="pi pi-calendar"></i>Weekly report</a>
    </app-page-header>
    <app-tabs [items]="tabs" [active]="tab()" (activeChange)="go($any($event))" ariaLabel="Analysis sections" #t />
    <app-tab-panel [for]="t">
    <app-error-banner class="mb-4" [message]="error()" />

    @switch (tab()) {
      @case ('overview') {
        @if (ov(); as o) {
          <div class="stagger grid grid-cols-2 lg:grid-cols-4 gap-3 mb-4">
            <div class="tile p-4"><div class="text-xs text-text-muted">Market holdings</div>
              <div class="text-lg md:text-2xl font-semibold price">{{ o.exposure.total | inr:0 | mask }}</div>
              <div class="text-xs text-text-muted">{{ o.exposure.stockCount }} stocks after look-through</div></div>
            <div class="tile p-4"><div class="text-xs text-text-muted">Funds looked through</div>
              <div class="text-lg md:text-2xl font-semibold price">{{ o.exposure.coveragePct | pct:false }}</div>
              <div class="text-xs text-text-muted">of {{ o.exposure.fundValue | inr:0 | mask }} in funds</div></div>
            <div class="tile p-4"><div class="text-xs text-text-muted">Volatility (1Y)</div>
              <div class="text-lg md:text-2xl font-semibold price">{{ o.risk.volatilityPct | pct:false }}</div>
              <div class="text-xs text-text-muted">NIFTY 50 {{ o.risk.benchVolatilityPct | pct:false }}</div></div>
            <div class="tile p-4"><div class="text-xs text-text-muted">Beta · Sharpe</div>
              <div class="text-lg md:text-2xl font-semibold price">{{ o.risk.beta ?? '—' }} · {{ o.risk.sharpe ?? '—' }}</div>
              <div class="text-xs text-text-muted">Max drawdown <span class="text-loss price">▼ {{ o.risk.maxDrawdown.maxPct | pct }}</span></div></div>
          </div>
          <div class="stagger grid md:grid-cols-3 gap-3 mb-4 text-sm">
            <button type="button" class="tile lift p-4 text-left" (click)="go('cost')">
              <div class="text-xs text-text-muted">Regular-plan funds</div>
              <div class="font-semibold">{{ o.cost.regularFunds }} · extra {{ o.cost.yearlyExtra | inr:0 | mask }}/yr</div></button>
            <button type="button" class="tile lift p-4 text-left" (click)="go('sips')">
              <div class="text-xs text-text-muted">SIPs</div>
              <div class="font-semibold">{{ o.sips.count }} running · <span [class.text-warn-text]="o.sips.missed">{{ o.sips.missed }} missed</span></div></button>
            <button type="button" class="tile lift p-4 text-left" (click)="go('dividends')">
              <div class="text-xs text-text-muted">Dividends (12 months)</div>
              <div class="font-semibold">{{ o.dividends.received | inr:0 | mask }} · upcoming {{ o.dividends.upcoming | inr:0 | mask }}</div></button>
          </div>
          <app-card-header class="mb-2" icon="pi pi-exclamation-triangle">Warnings</app-card-header>
          <div class="grid gap-2 lg:grid-cols-2 2xl:grid-cols-3">
            @for (w of o.warnings; track $index) {
              <div class="tile p-3 text-sm" [class]="'sev-' + w.severity">
                <div class="font-semibold">{{ w.title }}</div><div class="text-text-muted">{{ w.detail | mask:'prose' }}</div>
              </div>
            } @empty { <div class="tile p-3 text-sm text-text-muted"><i class="pi pi-check-circle text-secondary mr-1"></i>No concentration or overlap warnings at your limits. <button type="button" class="link" (click)="go('settings')">Change limits</button></div> }
          </div>
          @if (o.overlap.maxPair; as p) {
            <p class="text-xs text-text-muted mt-2">Highest fund overlap: {{ p.overlapPct | pct:false }} ({{ p.commonCount }} common stocks).</p>
          }
        } @else if (!error()) { <app-skeleton variant="cards" [count]="3" /> }
      }

      @case ('exposure') {
        @if (ex(); as e) {
          <p class="text-sm text-text-muted mb-3">Your stocks plus what your mutual funds own (each fund's latest monthly portfolio × your fund value).
            {{ e.coveragePct | pct:false }} of fund value is looked through.
            @if (e.missingFunds.length) { No portfolio yet for: {{ e.missingFunds.join(', ') }}. }</p>
          <div class="stagger grid md:grid-cols-3 gap-3 mb-4">
            @for (c of exCharts(); track c.title) {
              <div class="tile p-4"><div class="card-title text-sm mb-1"><span class="chip-icon"><i class="pi pi-chart-pie"></i></span>{{ c.title }}</div>
                <div echarts [options]="c.options" class="h-64 w-full"></div></div>
            }
          </div>
          <div class="tile overflow-x-auto">
            <table class="w-full text-sm min-w-[44rem]">
              <thead class="text-xs text-text-muted"><tr class="border-b border-divider">
                <th class="text-left p-2">Stock</th><th class="text-left p-2">Sector</th><th class="text-right p-2">Direct</th>
                <th class="text-right p-2">Via funds</th><th class="text-right p-2">Total</th><th class="text-right p-2">% of portfolio</th></tr></thead>
              <tbody>
                @for (s of e.stocks.slice(0, showAll() ? 1000 : 30); track s.key) {
                  <tr class="border-b border-divider align-top" [class.bg-warn-bg]="s.pct > (prefs()?.stockMaxPct ?? 10)">
                    <td class="p-2"><div class="font-semibold">{{ s.symbol || s.name }}</div>
                      @if (s.sources.length > 1 || s.viaFunds) { <div class="text-xs text-text-muted">@for (src of s.sources; track src.name) { {{ src.name }} {{ src.value | inr:0 | mask }}@if (!$last) {, } }</div> }</td>
                    <td class="p-2 text-xs">{{ s.sector }}</td>
                    <td class="p-2 text-right price">{{ s.direct | inr:0 | mask }}</td><td class="p-2 text-right price">{{ s.viaFunds | inr:0 | mask }}</td>
                    <td class="p-2 text-right price font-semibold">{{ s.total | inr:0 | mask }}</td><td class="p-2 text-right price">{{ s.pct | pct:false }}</td>
                  </tr>
                }
              </tbody>
            </table>
          </div>
          @if (e.stocks.length > 30 && !showAll()) { <p-button label="Show all {{ e.stocks.length }}" [text]="true" size="small" (onClick)="showAll.set(true)" /> }
        } @else if (!error()) { <app-skeleton variant="cards" [count]="3" /> }
      }

      @case ('overlap') {
        @if (olp(); as m) {
          @if (m.funds.length < 2) {
            <app-empty-state icon="pi pi-clone" title="Overlap needs at least two mutual funds"
              [text]="m.funds.length ? 'You hold one fund. Add another to see how much of their portfolios is the same.' : 'Add your mutual funds to see how much their portfolios repeat each other.'">
              <a routerLink="/add-portfolio" [queryParams]="{ tab: 'mf' }" class="btn btn-sm"><i class="pi pi-plus"></i>Add a mutual fund</a>
            </app-empty-state>
          } @else {
            <p class="text-sm text-text-muted mb-3">Common-weight overlap: for each stock both funds hold, the smaller of the two weights, summed. 100% = identical portfolios.</p>
            <div class="tile p-4 mb-4"><div echarts [options]="heatmap()" class="w-full" [style.height.px]="120 + m.funds.length * 48"></div></div>
            <div class="grid gap-2 xl:grid-cols-2 items-start">
            @for (p of m.pairs; track $index) {
              <details class="tile p-3 text-sm">
                <summary class="cursor-pointer"><b class="price">{{ p.overlapPct | pct:false }}</b> · {{ fundName(p.schemeA) }} ↔ {{ fundName(p.schemeB) }} <span class="text-xs text-text-muted">({{ p.commonCount }} common)</span></summary>
                <table class="w-full mt-2 text-xs"><thead class="text-text-muted"><tr><th class="text-left p-1">Stock</th><th class="text-right p-1">Weight A</th><th class="text-right p-1">Weight B</th><th class="text-right p-1">Shared</th></tr></thead>
                  <tbody>@for (c of p.top; track c.key) { <tr><td class="p-1">{{ c.name }}</td><td class="p-1 text-right price">{{ c.weightA }}%</td><td class="p-1 text-right price">{{ c.weightB }}%</td><td class="p-1 text-right price">{{ c.min }}%</td></tr> }</tbody></table>
              </details>
            }
            </div>
            @for (f of m.funds; track f.schemeCode) { @if (!f.hasData) { <p class="text-xs text-text-muted">No portfolio data yet for {{ f.name }}.</p> } }
          }
        } @else if (!error()) { <app-skeleton variant="cards" [count]="3" /> }
      }

      @case ('risk') {
        <div class="seg mb-3">
          @for (w of ['3m', '6m', '1y', '3y']; track w) {
            <button type="button" class="text-sm" [attr.aria-pressed]="riskWin() === w" (click)="loadRisk(w)">{{ w.toUpperCase() }}</button>
          }
        </div>
        @if (rk(); as r) {
          @if (r.metrics.note) { <p class="text-xs text-warn-text mb-2">{{ r.metrics.note }}</p> }
          <div class="stagger grid grid-cols-2 md:grid-cols-3 lg:grid-cols-6 gap-3 mb-4 text-sm">
            <div class="tile p-3"><div class="text-xs text-text-muted">Return (window)</div><div class="price font-semibold" [class]="sc(r.metrics.returnPct)">{{ arrow(r.metrics.returnPct) }} {{ r.metrics.returnPct | pct }}</div><div class="text-xs text-text-muted">NIFTY {{ r.metrics.benchReturnPct | pct }}</div></div>
            <div class="tile p-3"><div class="text-xs text-text-muted">Volatility (yr)</div><div class="price font-semibold">{{ r.metrics.volatilityPct | pct:false }}</div><div class="text-xs text-text-muted">NIFTY {{ r.metrics.benchVolatilityPct | pct:false }}</div></div>
            <div class="tile p-3"><div class="text-xs text-text-muted">Beta vs NIFTY 50</div><div class="price font-semibold">{{ r.metrics.beta ?? '—' }}</div><div class="text-xs text-text-muted">{{ r.metrics.betaDays }} days</div></div>
            <div class="tile p-3"><div class="text-xs text-text-muted">Max drawdown</div><div class="price font-semibold text-loss">▼ {{ r.metrics.maxDrawdown.maxPct | pct }}</div><div class="text-xs text-text-muted">{{ r.metrics.maxDrawdown.peakDate }} → {{ r.metrics.maxDrawdown.troughDate }}</div></div>
            <div class="tile p-3"><div class="text-xs text-text-muted">Sharpe</div><div class="price font-semibold">{{ r.metrics.sharpe ?? '—' }}</div><div class="text-xs text-text-muted">risk-free {{ r.metrics.riskFreePct }}%</div></div>
            <div class="tile p-3"><div class="text-xs text-text-muted">CAGR</div><div class="price font-semibold" [class]="sc(r.metrics.cagrPct)">{{ arrow(r.metrics.cagrPct) }} {{ r.metrics.cagrPct | pct }}</div><div class="text-xs text-text-muted">{{ r.metrics.from }} → {{ r.metrics.to }}</div></div>
          </div>
          <div class="tile p-4">
            <div class="card-title text-sm mb-1"><span class="chip-icon"><i class="pi pi-chart-line"></i></span>Growth of ₹100 (money added/withdrawn removed) vs NIFTY 50</div>
            <div echarts [options]="riskChart()" class="h-72 w-full"></div>
          </div>
          <p class="text-xs text-text-muted mt-2">Daily values come from nightly snapshots; older days are rebuilt from your transactions and price history (holdings without buy dates are assumed held throughout).
            <button type="button" class="link" (click)="rebuild()">Rebuild history</button></p>
        } @else if (!error()) { <app-skeleton variant="cards" [count]="3" /> }
      }

      @case ('cost') {
        @if (cost(); as c) {
          <div class="stagger grid grid-cols-2 gap-3 mb-4">
            <div class="tile p-4"><div class="text-xs text-text-muted">Extra cost of Regular plans</div><div class="text-xl font-bold price text-warn-text">{{ c.yearlyExtra | inr:0 | mask }}/yr</div></div>
            <div class="tile p-4"><div class="text-xs text-text-muted">Over 10 years (at {{ c.growthPct }}% growth)</div><div class="text-xl font-bold price text-warn-text">{{ c.tenYearExtra | inr:0 | mask }}</div></div>
          </div>
          @if (!c.rows.length) {
            <div class="tile p-4 text-sm text-text-muted mb-4"><i class="pi pi-check-circle text-secondary mr-1"></i>{{ c.funds.length ? 'All your funds are Direct plans — no extra commission.' : 'No mutual funds yet.' }}
              @if (!c.funds.length) { <a routerLink="/add-portfolio" [queryParams]="{ tab: 'mf' }" class="link ml-1">Add a mutual fund</a> }</div>
          }
          <div class="grid gap-2 xl:grid-cols-2">
          @for (r of c.rows; track r.schemeCode) {
            <div class="tile p-4 text-sm">
              <div class="font-semibold">{{ r.name }} <span class="text-xs text-text-muted">Regular · {{ r.value | inr:0 | mask }}</span></div>
              @if (r.direct; as d) {
                <div class="text-text-muted">Direct twin: {{ d.name }} (code {{ d.schemeCode }}) · TER {{ r.regularTer ?? '—' }}% → {{ d.ter ?? '—' }}%</div>
                @if (r.yearlyExtra !== null) { <div class="mt-1">You pay about <b class="text-warn-text price">{{ r.yearlyExtra | inr:0 | mask }}</b> a year more ({{ r.terGap }} pp); <span class="price">{{ r.tenYearExtra | inr:0 | mask }}</span> over 10 years.</div> }
              }
              @if (r.note) { <div class="text-xs text-warn-text mt-1">{{ r.note }}</div> }
            </div>
          }
          </div>
          <h2 class="card-title sec-title"><span class="chip-icon"><i class="pi pi-percentage"></i></span>Expense ratio of every fund you hold</h2>
          <div class="tile overflow-x-auto"><table class="w-full text-sm min-w-[30rem]">
            <thead class="text-xs text-text-muted"><tr class="border-b border-divider"><th class="text-left p-2">Fund</th><th class="text-left p-2">Plan</th><th class="text-right p-2">TER</th><th class="text-right p-2">Value</th><th class="text-right p-2">Cost/yr</th></tr></thead>
            <tbody>@for (f of c.funds; track f.schemeCode) { <tr class="border-b border-divider"><td class="p-2">{{ f.name }}</td><td class="p-2 capitalize">{{ f.plan }}</td><td class="p-2 text-right price">{{ f.ter !== null ? f.ter + '%' : '—' }}</td><td class="p-2 text-right price">{{ f.value | inr:0 | mask }}</td><td class="p-2 text-right price">{{ f.yearlyCost | inr:0 | mask }}</td></tr> }</tbody>
          </table></div>
        } @else if (!error()) { <app-skeleton variant="cards" [count]="3" /> }
      }

      @case ('sips') {
        @if (sips(); as list) {
          <div class="grid gap-2 lg:grid-cols-2 2xl:grid-cols-3">
          @for (s of list; track s.schemeCode + '-' + s.accountId) {
            <div class="tile p-4 text-sm">
              <div class="flex flex-wrap justify-between gap-2">
                <div class="font-semibold">{{ s.name }} <span class="text-xs text-text-muted">{{ s.accountLabel }}</span></div>
                <span class="text-xs px-2 py-0.5 rounded-full" [class]="s.status === 'active' ? 'tag' : s.status === 'stopped' ? 'bg-surface-muted text-text-muted font-semibold' : 'bg-warn-bg text-warn-text font-semibold'">{{ s.status === 'missed_recent' ? 'missed last' : s.status }}</span>
              </div>
              <div class="text-text-muted price">{{ s.amount | inr:0 | mask }} on day {{ s.day }} · {{ s.actual }}/{{ s.expected }} instalments since {{ s.first }} · invested {{ s.totalInvested | inr:0 | mask }}
                @if (s.nextDue) { · next {{ s.nextDue }} }</div>
              @if (s.missed.length) { <div class="text-xs text-warn-text mt-1"><i class="pi pi-exclamation-triangle mr-1"></i>Missed: {{ s.missed.join(', ') }}</div> }
            </div>
          } @empty {
            <div class="lg:col-span-2 2xl:col-span-3">
              <app-empty-state icon="pi pi-calendar" title="No SIPs found"
                text="SIPs are detected from SIP transactions — import a CAS statement, or generate the instalments of a SIP you already run.">
                <a routerLink="/add-portfolio" [queryParams]="{ tab: 'mf' }" class="btn btn-sm"><i class="pi pi-plus"></i>Add a SIP</a>
                <a routerLink="/add-portfolio" [queryParams]="{ tab: 'import' }" class="btn btn-quiet btn-sm"><i class="pi pi-upload"></i>Import a statement</a>
              </app-empty-state>
            </div>
          }
          </div>
        } @else if (!error()) { <app-skeleton variant="cards" [count]="3" /> }
      }

      @case ('dividends') {
        @if (divs(); as d) {
          <div class="stagger grid grid-cols-1 sm:grid-cols-3 gap-3 mb-4 text-sm">
            <div class="tile p-3"><div class="text-xs text-text-muted">Received since {{ d.from }}</div><div class="price font-semibold">{{ d.received | inr:0 | mask }}</div></div>
            <div class="tile p-3"><div class="text-xs text-text-muted">Upcoming</div><div class="price font-semibold">{{ d.upcoming | inr:0 | mask }}</div></div>
            <div class="tile p-3"><div class="text-xs text-text-muted">Recorded as transactions</div><div class="price font-semibold">{{ d.recordedTxns | inr:0 | mask }}</div></div>
          </div>
          @if (d.note) { <p class="text-xs text-text-muted mb-2">{{ d.note }}</p> }
          @if (d.rows.length) {
            <div class="tile overflow-x-auto"><table class="w-full text-sm min-w-[32rem]">
              <thead class="text-xs text-text-muted"><tr class="border-b border-divider"><th class="text-left p-2">Stock</th><th class="text-left p-2">Ex-date</th><th class="text-right p-2">Per share</th><th class="text-right p-2">Shares</th><th class="text-right p-2">Amount</th></tr></thead>
              <tbody>@for (r of d.rows; track $index) {
                <tr class="border-b border-divider"><td class="p-2">{{ r.symbol || r.name }}@if (r.upcoming) { <span class="text-xs text-accent-text ml-1">upcoming</span> }</td><td class="p-2">{{ r.exDate }}</td>
                  <td class="p-2 text-right price">{{ r.perShare | inr }}</td><td class="p-2 text-right price">{{ r.qty | num | mask:'qty' }}@if (r.estimated) { <span class="text-xs text-text-faint">*</span> }</td><td class="p-2 text-right price">{{ r.amount | inr:0 | mask }}</td></tr>
              }</tbody></table></div>
            <p class="text-xs text-text-muted mt-1">* holding has no buy dates — today's quantity assumed.</p>
          } @else {
            <app-empty-state icon="pi pi-wallet" title="No dividends in this period" text="Dividends show up for stocks you hold on their ex-dates.">
              <a routerLink="/holdings" class="btn btn-quiet btn-sm"><i class="pi pi-list"></i>View holdings</a>
            </app-empty-state>
          }
        } @else if (!error()) { <app-skeleton variant="cards" [count]="3" /> }
      }

      @case ('settings') {
        @if (prefsEdit(); as p) {
          <form class="contents" novalidate (submit)="$event.preventDefault(); savePrefs()">
            <div class="flex flex-wrap items-start justify-between gap-2 mb-4">
              <div>
                <app-card-header icon="pi pi-sliders-h">Limits and assumptions</app-card-header>
                <p class="text-xs text-text-muted mt-1">Used for the warnings on Overview, the risk numbers and the rebalance band.</p>
              </div>
            </div>
            <div class="grid sm:grid-cols-2 lg:grid-cols-3 2xl:grid-cols-5 gap-x-4 gap-y-3">
              <app-field label="Single stock limit (%)" hint="Warn when one stock is above this share." [error]="bad(p.stockMaxPct, 1, 100)">
                <input pInputText type="number" min="1" max="100" name="stock" [(ngModel)]="p.stockMaxPct" class="w-full price" /></app-field>
              <app-field label="Sector limit (%)" hint="Warn when one sector is above this share." [error]="bad(p.sectorMaxPct, 1, 100)">
                <input pInputText type="number" min="1" max="100" name="sector" [(ngModel)]="p.sectorMaxPct" class="w-full price" /></app-field>
              <app-field label="Fund overlap warning (%)" hint="Warn when two funds share more than this." [error]="bad(p.fundOverlapPct, 1, 100)">
                <input pInputText type="number" min="1" max="100" name="overlap" [(ngModel)]="p.fundOverlapPct" class="w-full price" /></app-field>
              <app-field label="Risk-free rate (% a year)" hint="For the Sharpe ratio." [error]="bad(p.riskFreePct, 0, 20)">
                <input pInputText type="number" step="0.1" min="0" max="20" name="rf" [(ngModel)]="p.riskFreePct" class="w-full price" /></app-field>
              <app-field label="Rebalance band (pp)" hint="Drift allowed before Rebalance suggests trades." [error]="bad(p.driftPct, 0, 50)">
                <input pInputText type="number" step="0.5" min="0" max="50" name="drift" [(ngModel)]="p.driftPct" class="w-full price" /></app-field>
            </div>
            <app-action-bar class="mt-5" [flush]="true" primaryLabel="Save limits" [busy]="savingPrefs()"
                            secondaryLabel="Reset to defaults" secondaryIcon="pi pi-replay" (secondary)="resetPrefs()" ariaLabel="Limit actions" />
          </form>
        }
      }
    }
    </app-tab-panel>
  `,
})
export class Analysis implements OnInit {
  private svc = inject(AnalysisService);
  private route = inject(ActivatedRoute);
  private router = inject(Router);
  private theme = inject(ThemeService);
  private privacy = inject(PrivacyService);
  private notify = inject(NotifyService);
  tabs = TABS;
  tab = signal<Tab>('overview');
  error = signal('');
  ov = signal<AnalysisOverview | null>(null);
  ex = signal<Exposure | null>(null);
  olp = signal<OverlapMatrix | null>(null);
  rk = signal<RiskResp | null>(null);
  riskWin = signal('1y');
  cost = signal<CostResult | null>(null);
  sips = signal<SIPRow[] | null>(null);
  divs = signal<DividendResult | null>(null);
  prefs = signal<Prefs | null>(null);
  prefsEdit = signal<Prefs | null>(null);
  defaults: Prefs | null = null;
  savingPrefs = signal(false);
  showAll = signal(false);

  ngOnInit() {
    this.route.queryParamMap.subscribe((q) => {
      const t = (q.get('tab') as Tab) || 'overview';
      this.tab.set(TABS.some((x) => x.key === t) ? t : 'overview');
      this.load();
    });
    this.svc.settings().subscribe({ next: (s) => { this.prefs.set(s.prefs); this.prefsEdit.set({ ...s.prefs }); this.defaults = s.defaults; } });
  }

  go(t: Tab) { this.router.navigate([], { queryParams: { tab: t === 'overview' ? null : t }, queryParamsHandling: 'merge' }); }

  private fail = (e: unknown) => this.error.set(apiError(e));

  load() {
    this.error.set('');
    switch (this.tab()) {
      case 'overview': this.svc.overview().subscribe({ next: (v) => this.ov.set(v), error: this.fail }); break;
      case 'exposure': this.svc.exposure().subscribe({ next: (v) => this.ex.set(v.exposure), error: this.fail }); break;
      case 'overlap': this.svc.overlap().subscribe({ next: (v) => this.olp.set(v.overlap), error: this.fail }); break;
      case 'risk': this.loadRisk(this.riskWin()); break;
      case 'cost': this.svc.cost().subscribe({ next: (v) => this.cost.set(v), error: this.fail }); break;
      case 'sips': this.svc.sips().subscribe({ next: (v) => this.sips.set(v.sips), error: this.fail }); break;
      case 'dividends': this.svc.dividends().subscribe({ next: (v) => this.divs.set(v), error: this.fail }); break;
    }
  }

  loadRisk(w: string) {
    this.riskWin.set(w);
    this.svc.risk(w).subscribe({ next: (v) => this.rk.set(v), error: this.fail });
  }

  rebuild() {
    this.notify.info('Rebuilding portfolio history…');
    this.svc.backfill().subscribe({
      next: () => { this.notify.success('Portfolio history rebuilt'); this.loadRisk(this.riskWin()); },
      error: (e) => this.notify.error(e, 'Could not rebuild history'),
    });
  }

  /** Field error for a number limit, or ''. */
  bad(v: unknown, min: number, max: number): string {
    const x = Number(v);
    return v === null || v === '' || Number.isNaN(x) || x < min || x > max ? `Between ${min} and ${max}` : '';
  }

  arrow = changeArrow;
  sc = changeClass;

  fundName(code: number) { return this.olp()?.funds.find((f) => f.schemeCode === code)?.name ?? code; }

  exCharts = computed(() => {
    const e = this.ex();
    this.theme.resolved();
    const hidden = this.privacy.hidden(); // masked rupee tooltips while values are hidden
    if (!e) return [];
    const t = readChartTheme();
    return [
      { title: 'Sectors (look-through)', options: donut(e.sectors, t, hidden) },
      { title: 'Market cap', options: donut(e.mcap, t, hidden) },
      { title: 'Asset type', options: donut(e.assetTypes, t, hidden) },
    ];
  });

  heatmap = computed(() => {
    const m = this.olp();
    this.theme.resolved();
    if (!m) return {};
    const t = readChartTheme();
    const { axis, ...base } = echartsBase(t);
    const names = m.funds.map((f) => (f.name.length > 28 ? f.name.slice(0, 26) + '…' : f.name));
    const data: [number, number, number | string][] = [];
    m.matrix.forEach((row, i) => row.forEach((v, j) => data.push([j, i, v === null ? '-' : v])));
    return {
      ...base,
      tooltip: { ...base.tooltip, formatter: (p: { value: [number, number, number] }) => `${m.funds[p.value[1]].name}<br/>${m.funds[p.value[0]].name}<br/><b>${p.value[2]}%</b>` },
      grid: { left: 8, right: 8, top: 8, bottom: 60, containLabel: true },
      xAxis: { ...axis, type: 'category', data: names, axisLabel: { ...axis.axisLabel, rotate: 30, fontSize: 10, interval: 0 } },
      yAxis: { ...axis, type: 'category', data: names, axisLabel: { ...axis.axisLabel, fontSize: 10 } },
      // Teal ramp (secondary), surface → secondary.
      visualMap: { min: 0, max: 100, show: false, inRange: { color: [t.surfaceMuted, t.secondarySoft, mix(t.secondarySoft, t.secondary, 0.55), t.secondary] } },
      series: [{
        type: 'heatmap', data, itemStyle: { borderColor: t.surface, borderWidth: 2, borderRadius: 4 },
        label: { show: true, color: t.text, textBorderColor: t.surface, textBorderWidth: 2, formatter: (p: { value: [number, number, number] }) => `${p.value[2]}%` },
      }],
    };
  });

  riskChart = computed(() => {
    const r = this.rk();
    this.theme.resolved();
    if (!r) return {};
    const t = readChartTheme();
    const { axis, ...base } = echartsBase(t);
    return {
      ...base,
      // Portfolio = teal secondary; benchmark = muted dashed line.
      color: [t.secondary, t.textMuted],
      tooltip: { ...base.tooltip, trigger: 'axis' },
      legend: { ...base.legend, bottom: 0 },
      grid: { left: 40, right: 12, top: 12, bottom: 40 },
      xAxis: { ...axis, type: 'time', splitLine: { show: false } },
      yAxis: { ...axis, type: 'value', scale: true },
      series: [
        {
          name: 'Your portfolio', type: 'line', showSymbol: false, lineStyle: { width: 2 },
          areaStyle: { color: { type: 'linear', x: 0, y: 0, x2: 0, y2: 1, colorStops: [{ offset: 0, color: withAlpha(t.secondary, 0.18) }, { offset: 1, color: withAlpha(t.secondary, 0) }] } },
          data: r.growth.map((p) => [p.date, p.value]),
        },
        { name: 'NIFTY 50', type: 'line', showSymbol: false, lineStyle: { width: 1.5, type: 'dashed' }, data: r.benchmark.map((p) => [p.date, p.value]) },
      ],
    };
  });

  savePrefs() {
    const p = this.prefsEdit()!;
    if ([this.bad(p.stockMaxPct, 1, 100), this.bad(p.sectorMaxPct, 1, 100), this.bad(p.fundOverlapPct, 1, 100), this.bad(p.riskFreePct, 0, 20), this.bad(p.driftPct, 0, 50)].some(Boolean)) {
      this.notify.warn('Fix the highlighted fields first.');
      return;
    }
    const body: Prefs = { stockMaxPct: +p.stockMaxPct, sectorMaxPct: +p.sectorMaxPct, fundOverlapPct: +p.fundOverlapPct, riskFreePct: +p.riskFreePct, driftPct: +p.driftPct };
    this.savingPrefs.set(true);
    this.svc.saveSettings(body).subscribe({
      next: (r) => {
        this.savingPrefs.set(false);
        this.prefs.set(r.prefs);
        this.notify.success('Analysis limits saved');
        this.ov.set(null); // warnings depend on the limits
      },
      error: (e) => { this.savingPrefs.set(false); this.notify.error(e, 'Could not save limits'); },
    });
  }

  resetPrefs() {
    if (!this.defaults) return;
    this.prefsEdit.set({ ...this.defaults });
    this.notify.info('Defaults filled in — press Save limits to keep them.');
  }
}
