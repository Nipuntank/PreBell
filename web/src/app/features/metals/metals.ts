import { DatePipe } from '@angular/common';
import { Component, computed, inject, OnInit, signal } from '@angular/core';
import { ApiService } from '../../core/api.service';
import { InrPipe, PctPipe } from '../../shared/format.pipes';
import { PageHeader } from '../../shared/page-header';
import { MetalView } from './metals.types';
import { n, Num } from '../../shared/api-types';
import { TsChart, TsSeries } from '../../shared/ts-chart';
import { Skeleton } from '../../shared/skeleton';
import { EmptyState } from '../../shared/empty-state';
import { ErrorBanner } from '../../shared/error-banner';
import { CardHeader } from '../../shared/card-header';
import { changeArrow, fmtSigned } from '../../shared/format';

interface MetalDay { date: string; am: Num; pm: Num }
interface MetalsResp { latest: MetalView[]; history: Record<string, MetalDay[]>; labels: Record<string, string>; source: string; note: string }

/** Gold & silver: IBJA AM/PM benchmark rates, day change, history chart + recent table. */
@Component({
  selector: 'app-metals',
  imports: [DatePipe, InrPipe, PctPipe, PageHeader, TsChart, Skeleton, EmptyState, ErrorBanner, CardHeader],
  template: `
    <app-page-header title="Gold & silver" subtitle="IBJA AM / PM benchmark rates and history" />
    <app-error-banner class="mb-4" [message]="error()" />
    @if (d(); as d) {
      <section class="stagger grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-3 mb-4">
        @for (m of d.latest; track m.metal) {
          <button type="button" class="card lift text-left p-4 border-t-4" (click)="metal.set(m.metal)"
                  [attr.aria-pressed]="metal() === m.metal"
                  [class.!border-t-gold]="!isSilver(m.metal)" [class.!border-t-silver]="isSilver(m.metal)"
                  [class.!border-accent]="metal() === m.metal" [class.bg-accent-soft]="metal() === m.metal">
            <div class="text-sm font-semibold text-text-muted">{{ m.label }} <span class="text-xs font-normal">/ {{ m.unit === '1kg' ? 'kg' : '10 g' }}</span></div>
            <div class="text-2xl font-bold price text-text">{{ m.rate | inr: 0 }}</div>
            <div class="text-sm price font-semibold" [class.text-gain]="(num(m.change) ?? 0) > 0" [class.text-loss]="(num(m.change) ?? 0) < 0"
                 [class.text-text-muted]="!(num(m.change) ?? 0)">
              {{ arrow(m.change) }} {{ signed(m.change) }} ({{ m.changePct | pct }})
            </div>
            <div class="text-[11px] text-text-faint mt-1">{{ m.session.toUpperCase() }} · {{ m.date | date: 'd MMM' }}
              @if (m.prevDate) { · vs {{ m.prevDate | date: 'd MMM' }} }</div>
            @if (m.am || m.pm) { <div class="text-xs text-text-muted mt-1">AM {{ m.am | inr: 0 }} · PM {{ m.pm | inr: 0 }}</div> }
          </button>
        }
      </section>

      <div class="grid gap-4 xl:grid-cols-3 items-start">
      <section class="card p-4 fade-up xl:col-span-2 min-w-0">
        <app-card-header class="mb-3" icon="pi pi-chart-line">{{ d.labels[metal()] }} — daily closing rate</app-card-header>
        @if (series()[0].data.length > 1) { <app-ts-chart [series]="series()" [height]="280" /> }
        @else { <app-empty-state icon="pi pi-chart-line" title="Not enough history yet" text="The chart fills in as the daily IBJA rate job runs." /> }
      </section>

      <section class="card p-4 fade-up min-w-0">
        <app-card-header class="mb-3" icon="pi pi-list">Recent rates (₹)</app-card-header>
        <div class="overflow-auto xl:max-h-[22rem]">
        <table class="w-full text-sm">
          <thead class="text-xs text-text-muted text-left sticky top-0 bg-surface">
            <tr><th class="py-2 pr-3">Date</th><th class="py-2 px-3 text-right">AM</th><th class="py-2 pl-3 text-right">PM</th></tr>
          </thead>
          <tbody>
            @for (r of recent(); track r.date) {
              <tr class="border-t border-divider">
                <td class="py-1.5 pr-3">{{ r.date | date: 'EEE d MMM y' }}</td>
                <td class="py-1.5 px-3 text-right price">{{ r.am | inr: 0 }}</td>
                <td class="py-1.5 pl-3 text-right price">{{ r.pm | inr: 0 }}</td>
              </tr>
            }
          </tbody>
        </table>
        </div>
        <p class="text-[11px] text-text-faint mt-3">Source: {{ d.source }}. {{ d.note }}</p>
      </section>
      </div>
    } @else if (!error()) {
      <div class="space-y-4"><app-skeleton variant="cards" [count]="4" /><app-skeleton variant="table" [count]="6" /></div>
    }
  `,
})
export class Metals implements OnInit {
  private api = inject(ApiService);
  d = signal<MetalsResp | null>(null);
  error = signal<string | null>(null);
  metal = signal('gold_999');
  num = n;

  ngOnInit() {
    this.api.get<MetalsResp>('/api/metals', { days: 365 }).subscribe({
      next: (r) => this.d.set(r),
      error: () => this.error.set('Could not load metal rates.'),
    });
  }

  series = computed<TsSeries[]>(() => {
    const h = this.d()?.history[this.metal()] ?? [];
    // Commodity accents from the tokens (resolved by TsChart, follows the theme).
    return [{ name: this.metal(), type: 'area', color: this.isSilver(this.metal()) ? '--silver' : '--gold',
      data: h.map((x) => ({ time: x.date, value: n(x.pm) ?? n(x.am) ?? 0 })).filter((p) => p.value > 0) }];
  });
  recent = computed(() => [...(this.d()?.history[this.metal()] ?? [])].reverse().slice(0, 15));
  isSilver = (metal: string) => metal.toLowerCase().startsWith('silver');
  arrow = changeArrow;
  signed = (v: Num) => fmtSigned(v);
}
