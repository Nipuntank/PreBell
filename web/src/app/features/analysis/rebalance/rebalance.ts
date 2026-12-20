import { Component, computed, inject, OnInit, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { NgxEchartsDirective, provideEchartsCore } from 'ngx-echarts';
import { InputText } from 'primeng/inputtext';
import { NotifyService } from '../../../core/notify.service';
import { AppField } from '../../../shared/field';
import { PageHeader } from '../../../shared/page-header';
import { RouterLink } from '@angular/router';
import { InrPipe, PctPipe } from '../../../shared/format.pipes';
import { Skeleton } from '../../../shared/skeleton';
import { ThemeService } from '../../../core/theme.service';
import { echartsBase, readChartTheme } from '../../../../styles/theme/chart-theme';
import { AnalysisService } from '../analysis.service';
import { apiError } from '../../../core/api.service';
import { RebalanceResp } from '../analysis.types';
import { ErrorBanner } from '../../../shared/error-banner';
import { CardHeader } from '../../../shared/card-header';
import { ActionBar } from '../../../shared/action-bar';
import { MaskPipe } from '../../../shared/privacy';

/** Targets editor (asset classes), drift vs actual and what to add/trim. */
@Component({
  selector: 'p6-rebalance',
  imports: [FormsModule, RouterLink, NgxEchartsDirective, InputText, InrPipe, PctPipe, Skeleton, PageHeader, AppField, ErrorBanner, CardHeader, ActionBar, MaskPipe],
  providers: [provideEchartsCore({ echarts: () => import('echarts') })],
  template: `
    <app-page-header title="Rebalance" subtitle="Set target allocations and see what to add or trim">
      <a routerLink="/analysis" [queryParams]="{ tab: 'settings' }" class="btn btn-quiet"><i class="pi pi-sliders-h"></i>Drift band</a>
    </app-page-header>
    <app-error-banner class="mb-4" [message]="error()" />
    @if (data(); as d) {
      <div class="stagger grid lg:grid-cols-[20rem_minmax(0,1fr)] xl:grid-cols-[22rem_minmax(0,1fr)] 2xl:grid-cols-[24rem_minmax(0,1fr)] gap-4 items-start">
        <form class="card p-4 text-sm lg:sticky lg:top-4" novalidate (submit)="$event.preventDefault(); save()">
          <app-card-header class="mb-3" icon="pi pi-sliders-h" level="div">Target allocation</app-card-header>
          @for (b of d.buckets; track b.key) {
            <label class="flex items-center justify-between gap-2 mb-2"><span>{{ b.label }}</span>
              <span class="flex items-center gap-1"><input pInputText type="number" min="0" max="100" step="1" class="w-20 text-right price" [name]="'t-' + b.key" [(ngModel)]="edit[b.key]" [attr.aria-label]="b.label + ' target %'" />%</span></label>
          }
          @if (tried() && sum() !== 100 && sum() !== 0) { <small class="field-error mt-2" role="alert"><i class="pi pi-exclamation-circle"></i>Targets add up to {{ sum() }}% — make them 100%.</small> }
          <p class="text-xs text-text-muted mt-2">Targets must add up to 100%. Assets you hold without a target count as 0% target. Drift beyond {{ d.bandPct }} pp is flagged (change the band in Analysis → Settings).</p>
          <app-action-bar class="mt-3" [flush]="true" primaryLabel="Save targets" [busy]="saving()" ariaLabel="Target actions">
            <span slot="status" class="price font-semibold" [class.text-warn-text]="sum() !== 100" [class.text-secondary]="sum() === 100">
              <i class="pi text-xs mr-1" [class.pi-check]="sum() === 100" [class.pi-exclamation-triangle]="sum() !== 100"></i>Total {{ sum() }} / 100%</span>
          </app-action-bar>
        </form>

        <div class="min-w-0">
          @if (d.result.note) { <div class="card p-4 text-sm text-text-muted mb-3"><i class="pi pi-info-circle mr-1"></i>{{ d.result.note }}</div> }
          <div class="card p-4 mb-3"><div class="card-title text-sm mb-1"><span class="chip-icon"><i class="pi pi-chart-bar"></i></span>Actual vs target</div>
            <div echarts [options]="chart()" class="h-64 w-full"></div></div>
          <div class="card overflow-x-auto mb-3">
            <table class="w-full text-sm min-w-[36rem]">
              <thead class="text-xs text-text-muted"><tr class="border-b border-divider">
                <th class="text-left p-2">Asset class</th><th class="text-right p-2">Actual</th><th class="text-right p-2">Target</th>
                <th class="text-right p-2">Drift</th><th class="text-right p-2">To rebalance</th></tr></thead>
              <tbody>
                @for (r of d.result.rows; track r.bucket) {
                  <tr class="border-b border-divider" [class.bg-warn-bg]="r.outOfBand">
                    <td class="p-2">{{ r.label }}</td>
                    <td class="p-2 text-right price">{{ r.actual | inr:0 | mask }} <span class="text-xs text-text-muted">({{ r.actualPct | pct:false }})</span></td>
                    <td class="p-2 text-right price">{{ r.targetPct }}%</td>
                    <td class="p-2 text-right price" [class.text-warn-text]="r.outOfBand" [class.font-semibold]="r.outOfBand">{{ r.driftPct | pct }}</td>
                    <td class="p-2 text-right price">@switch (r.action) {
                      @case ('add') { <span class="text-secondary font-semibold">▲ Add {{ r.amount | inr:0 | mask }}</span> }
                      @case ('trim') { <span class="text-accent-text font-semibold">▼ Trim {{ r.amount | inr:0 | mask }}</span> }
                      @default { <span class="text-text-muted">OK</span> } }</td>
                  </tr>
                }
              </tbody>
            </table>
          </div>
          <form class="card p-4 text-sm" novalidate (submit)="$event.preventDefault(); split()">
            <app-card-header class="mb-3" icon="pi pi-wallet" level="div">Rebalance with new money only (no selling)</app-card-header>
            <div class="flex flex-wrap gap-3 items-end">
              <app-field label="Amount to invest (₹)" class="w-56" [error]="moneyErr()">
                <input pInputText type="number" min="0" name="money" [(ngModel)]="newMoney" class="w-full price" placeholder="e.g. 50000" /></app-field>
              <button type="submit" class="btn btn-quiet" [class.mb-5]="!!moneyErr()"><i class="pi pi-calculator"></i>Split it</button>
            </div>
            @if (d.result.newMoney > 0) {
              <ul class="mt-3 grid sm:grid-cols-2 xl:grid-cols-3 gap-2">@for (r of d.result.rows; track r.bucket) { @if (r.addNew > 0) {
                <li class="flex justify-between gap-2 rounded-control border border-border px-3 py-2"><span>{{ r.label }}</span><span class="price font-semibold text-secondary">▲ {{ r.addNew | inr:0 | mask }}</span></li> } }</ul>
            }
          </form>
          <p class="text-xs text-text-muted mt-2">Total {{ d.result.total | inr:0 | mask }} across holdings and other assets. Amounts are arithmetic to reach your own targets, not advice.</p>
        </div>
      </div>
    } @else if (!error()) { <app-skeleton variant="cards" [count]="2" /> }
  `,
})
export class Rebalance implements OnInit {
  private svc = inject(AnalysisService);
  private theme = inject(ThemeService);
  private notify = inject(NotifyService);
  data = signal<RebalanceResp | null>(null);
  saving = signal(false);
  tried = signal(false);
  moneyErr = signal('');
  error = signal('');
  edit: Record<string, number> = {};
  newMoney = 0;

  ngOnInit() { this.load(); }

  sum(): number {
    return Math.round(Object.values(this.edit).reduce((a, b) => a + (Number(b) || 0), 0) * 100) / 100;
  }

  load() {
    this.svc.rebalance(Number(this.newMoney) || 0).subscribe({
      next: (d) => {
        this.data.set(d);
        this.edit = {};
        for (const b of d.buckets) this.edit[b.key] = d.targets.find((t) => t.bucket === b.key)?.targetPct ?? 0;
        this.error.set('');
      },
      error: (e) => this.error.set(apiError(e)),
    });
  }

  split() {
    const m = Number(this.newMoney);
    this.moneyErr.set(!(m > 0) ? 'Enter an amount above ₹0' : '');
    if (this.moneyErr()) return;
    this.load();
  }

  save() {
    this.tried.set(true);
    if (this.sum() !== 100 && this.sum() !== 0) return;
    const targets = Object.entries(this.edit).filter(([, v]) => Number(v) > 0).map(([bucket, v]) => ({ bucket, targetPct: Number(v) }));
    this.saving.set(true);
    this.svc.saveTargets(targets).subscribe({
      next: (d) => {
        this.saving.set(false); this.tried.set(false); this.data.set(d); this.error.set('');
        this.notify.success(targets.length ? `Targets saved across ${targets.length} asset class${targets.length > 1 ? 'es' : ''}` : 'Targets cleared');
      },
      error: (e) => { this.saving.set(false); this.notify.error(e, 'Could not save targets'); },
    });
  }

  chart = computed(() => {
    const d = this.data();
    this.theme.resolved();
    if (!d) return {};
    const rows = d.result.rows;
    const t = readChartTheme();
    const { axis, ...base } = echartsBase(t);
    return {
      ...base,
      // Actual = teal secondary, target = silver.
      color: [t.secondary, t.silver],
      tooltip: { ...base.tooltip, trigger: 'axis' },
      legend: { ...base.legend, bottom: 0 },
      grid: { left: 40, right: 12, top: 12, bottom: 40 },
      xAxis: { ...axis, type: 'category', data: rows.map((r) => r.label) },
      yAxis: { ...axis, type: 'value', axisLabel: { ...axis.axisLabel, formatter: '{value}%' } },
      series: [
        { name: 'Actual', type: 'bar', itemStyle: { borderRadius: [4, 4, 0, 0] }, data: rows.map((r) => r.actualPct) },
        { name: 'Target', type: 'bar', itemStyle: { borderRadius: [4, 4, 0, 0] }, data: rows.map((r) => r.targetPct) },
      ],
    };
  });
}
