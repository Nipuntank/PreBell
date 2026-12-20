import { DatePipe } from '@angular/common';
import { Component, computed, input, signal } from '@angular/core';
import { Fundamentals } from './market.types';
import { CardHeader } from '../../shared/card-header';
import { fmtChange, fmtCrore, fmtFixed, fmtNum, fmtPct } from '../../shared/format';

interface Row {
  key: string; label: string; revenue: number | null; revYoy: number | null; ebitda: number | null; ebitdaMargin: number | null;
  pat: number | null; patYoy: number | null; patMargin: number | null; eps: number | null; de: number | null; cfo: number | null;
}

const g = (a: number | null, b: number | null | undefined) => (a !== null && b !== null && b !== undefined && b > 0 ? (a / b - 1) * 100 : null);
const margin = (x: number | null, rev: number | null) => (x !== null && rev ? (x / rev) * 100 : null);

/**
 * Company page "Financials" tab: revenue / profit mini bar charts and tables (annual + quarterly),
 * margins and growth, valuation vs history and sector, shareholding pattern. Data: GET …/fundamentals (₹ crore).
 */
@Component({
  selector: 'app-company-financials',
  imports: [DatePipe, CardHeader],
  styles: [`
    .bars { display: flex; align-items: flex-end; gap: 6px; height: 120px; }
    .bar-col { flex: 1; min-width: 0; display: flex; flex-direction: column; align-items: center; justify-content: flex-end; height: 100%; gap: 4px; }
    .bar { width: 100%; max-width: 44px; border-radius: 4px 4px 0 0; min-height: 2px; }
    .stack { display: flex; height: 14px; border-radius: 999px; overflow: hidden; background: var(--surface-muted); }
  `],
  template: `
    @if (empty()) {
      <section class="card p-6 text-center">
        <i class="pi pi-wallet text-2xl text-text-faint"></i>
        <p class="text-sm text-text-muted mt-2">No financial statements loaded for this company yet. The nightly fundamentals job covers
          Nifty 500, starred and held stocks.</p>
      </section>
    } @else {
      <section class="card p-4 md:p-5 mb-4">
        <div class="flex flex-wrap items-center justify-between gap-2 mb-4">
          <app-card-header icon="pi pi-wallet">Revenue &amp; profit <span class="text-xs font-normal text-text-muted">₹ crore</span></app-card-header>
          <div class="seg" role="group" aria-label="Period">
            <button type="button" [attr.aria-pressed]="period() === 'annual'" (click)="period.set('annual')">Annual</button>
            <button type="button" [attr.aria-pressed]="period() === 'quarterly'" (click)="period.set('quarterly')">Quarterly</button>
          </div>
        </div>

        @if (rows().length) {
          <div class="grid sm:grid-cols-2 gap-6 mb-5">
            @for (m of minis(); track m.title) {
              <figure>
                <figcaption class="text-xs text-text-muted mb-2">{{ m.title }}</figcaption>
                <div class="bars" role="img" [attr.aria-label]="m.title + ': ' + m.aria">
                  @for (b of m.bars; track b.label) {
                    <div class="bar-col" [title]="b.label + ': ' + b.text">
                      <span class="text-[10px] price text-text-muted whitespace-nowrap">{{ b.short }}</span>
                      <div class="bar" [class]="b.neg ? 'bg-loss/70' : m.cls" [style.height.%]="b.h"></div>
                      <span class="text-[10px] text-text-faint whitespace-nowrap">{{ b.label }}</span>
                    </div>
                  }
                </div>
              </figure>
            }
          </div>

          <div class="overflow-x-auto -mx-1">
            <table class="w-full text-sm min-w-[640px]">
              <thead class="text-xs text-text-muted">
                <tr class="border-b border-divider">
                  <th class="text-left p-2">{{ period() === 'annual' ? 'Year' : 'Quarter' }}</th>
                  <th class="text-right p-2">Revenue</th><th class="text-right p-2">YoY</th>
                  @if (period() === 'annual') { <th class="text-right p-2">EBITDA</th><th class="text-right p-2">EBITDA margin</th> }
                  <th class="text-right p-2">Net profit</th><th class="text-right p-2">YoY</th><th class="text-right p-2">Net margin</th>
                  <th class="text-right p-2">EPS ₹</th>
                  @if (period() === 'annual') { <th class="text-right p-2" title="Total debt ÷ equity">Debt/Equity</th><th class="text-right p-2" title="Cash from operations">CFO</th> }
                </tr>
              </thead>
              <tbody>
                @for (r of rows(); track r.key) {
                  <tr class="border-b border-divider last:border-0">
                    <td class="p-2 font-semibold whitespace-nowrap">{{ r.label }}</td>
                    <td class="p-2 text-right price">{{ num(r.revenue) }}</td>
                    <td class="p-2 text-right price" [class.text-gain]="(r.revYoy ?? 0) > 0" [class.text-loss]="(r.revYoy ?? 0) < 0">{{ chg(r.revYoy) }}</td>
                    @if (period() === 'annual') {
                      <td class="p-2 text-right price">{{ num(r.ebitda) }}</td>
                      <td class="p-2 text-right price">{{ pc(r.ebitdaMargin) }}</td>
                    }
                    <td class="p-2 text-right price" [class.text-loss]="(r.pat ?? 0) < 0">{{ num(r.pat) }}</td>
                    <td class="p-2 text-right price" [class.text-gain]="(r.patYoy ?? 0) > 0" [class.text-loss]="(r.patYoy ?? 0) < 0">{{ chg(r.patYoy) }}</td>
                    <td class="p-2 text-right price">{{ pc(r.patMargin) }}</td>
                    <td class="p-2 text-right price">{{ r.eps === null ? '—' : r.eps.toFixed(2) }}</td>
                    @if (period() === 'annual') {
                      <td class="p-2 text-right price">{{ r.de === null ? '—' : r.de.toFixed(2) }}</td>
                      <td class="p-2 text-right price">{{ num(r.cfo) }}</td>
                    }
                  </tr>
                }
              </tbody>
            </table>
          </div>
          <p class="text-[11px] text-text-faint mt-2">YoY compares with the same period a year earlier. Source: company results via yfinance; ₹ crore.</p>
        } @else {
          <p class="text-sm text-text-muted">No {{ period() }} figures yet.</p>
        }
      </section>

      <div class="grid grid-cols-1 gap-4 lg:grid-cols-2">
        <section class="card p-4 md:p-5 min-w-0 overflow-x-auto">
          <app-card-header class="mb-3" icon="pi pi-percentage">Valuation</app-card-header>
          @if (fund().valuation; as v) {
            <table class="w-full text-sm">
              <thead class="text-xs text-text-muted"><tr class="border-b border-divider"><th class="text-left p-2">Multiple</th><th class="text-right p-2">Now</th><th class="text-right p-2">5-yr median</th><th class="text-right p-2">Sector median</th></tr></thead>
              <tbody>
                <tr class="border-b border-divider"><td class="p-2">P/E</td><td class="p-2 text-right price font-semibold">{{ f1(v.pe) }}</td><td class="p-2 text-right price">{{ f1(v.pe5yMedian) }}</td><td class="p-2 text-right price">{{ f1(v.sectorPeMedian) }}</td></tr>
                <tr class="border-b border-divider"><td class="p-2">P/B</td><td class="p-2 text-right price font-semibold">{{ f1(v.pb) }}</td><td class="p-2 text-right price">{{ f1(v.pb5yMedian) }}</td><td class="p-2 text-right price">{{ f1(v.sectorPbMedian) }}</td></tr>
                <tr><td class="p-2">EV/EBITDA</td><td class="p-2 text-right price font-semibold">{{ f1(v.evEbitda) }}</td><td class="p-2 text-right price">—</td><td class="p-2 text-right price">—</td></tr>
              </tbody>
            </table>
            @if (band(); as b) {
              <div class="mt-4">
                <div class="text-xs text-text-muted mb-1">Fair-value band ₹{{ int(v.fairLow) }} – ₹{{ int(v.fairHigh) }} · price ₹{{ int(v.price) }}</div>
                <div class="relative h-2 rounded bg-surface-muted">
                  <div class="absolute h-2 rounded bg-secondary/40" [style.left.%]="b.l" [style.width.%]="b.w"></div>
                  <div class="absolute -top-1 h-4 w-0.5 bg-accent" [style.left.%]="b.p"></div>
                </div>
              </div>
            }
            <p class="text-[11px] text-text-faint mt-3">As of {{ v.valDate | date: 'd MMM y' }} · market cap {{ cr(v.mcapCr) }}</p>
          } @else {
            <p class="text-sm text-text-muted">No valuation computed yet.</p>
          }
        </section>

        <section class="card p-4 md:p-5 min-w-0 overflow-x-auto">
          <app-card-header class="mb-3" icon="pi pi-users">Shareholding</app-card-header>
          @if (fund().shareholding.length) {
            @if (holders(); as h) {
              <div class="stack mb-2" role="img" [attr.aria-label]="h.aria">
                @for (x of h.parts; track x.label) { <div [class]="x.cls" [style.width.%]="x.v" [title]="x.label + ' ' + x.v.toFixed(1) + '%'"></div> }
              </div>
              <div class="flex flex-wrap gap-x-4 gap-y-1 text-xs mb-3">
                @for (x of h.parts; track x.label) {
                  <span class="inline-flex items-center gap-1.5"><span class="w-2.5 h-2.5 rounded-sm" [class]="x.cls"></span>{{ x.label }} <span class="price font-semibold">{{ x.v.toFixed(1) }}%</span></span>
                }
              </div>
            }
            <div class="overflow-x-auto">
              <table class="w-full text-xs">
                <thead class="text-text-muted"><tr class="border-b border-divider"><th class="text-left p-1.5">Quarter</th><th class="text-right p-1.5">Promoter</th><th class="text-right p-1.5">Pledged</th><th class="text-right p-1.5">FII</th><th class="text-right p-1.5">DII</th><th class="text-right p-1.5">MF</th><th class="text-right p-1.5">Public</th></tr></thead>
                <tbody>
                  @for (s of fund().shareholding; track s.quarterEnd) {
                    <tr class="border-b border-divider last:border-0">
                      <td class="p-1.5 whitespace-nowrap">{{ s.quarterEnd | date: 'MMM y' }}</td>
                      <td class="p-1.5 text-right price">{{ p2(s.promoterPct) }}</td>
                      <td class="p-1.5 text-right price" [class.text-loss]="(s.pledgedPct ?? 0) > 0">{{ p2(s.pledgedPct) }}</td>
                      <td class="p-1.5 text-right price">{{ p2(s.fiiPct) }}</td><td class="p-1.5 text-right price">{{ p2(s.diiPct) }}</td>
                      <td class="p-1.5 text-right price">{{ p2(s.mfPct) }}</td><td class="p-1.5 text-right price">{{ p2(s.publicPct) }}</td>
                    </tr>
                  }
                </tbody>
              </table>
            </div>
            <p class="text-[11px] text-text-faint mt-2">Pledged is % of the promoter holding. Blank cells were not disclosed in the source.</p>
          } @else {
            <p class="text-sm text-text-muted">No shareholding pattern loaded yet.</p>
          }
        </section>
      </div>
    }
  `,
})
export class CompanyFinancials {
  fund = input.required<Fundamentals>();
  period = signal<'annual' | 'quarterly'>('annual');

  empty = computed(() => {
    const f = this.fund();
    return !f.annual.length && !f.quarterly.length && !f.valuation && !f.shareholding.length;
  });

  /** Oldest → newest rows for the selected period. */
  rows = computed<Row[]>(() => {
    const f = this.fund();
    if (this.period() === 'annual') {
      const a = [...f.annual].sort((x, y) => x.fiscalYear - y.fiscalYear);
      return a.map((r, i) => ({
        key: String(r.fiscalYear), label: `FY${String(r.fiscalYear).slice(2)}`, revenue: r.revenue, revYoy: g(r.revenue, a[i - 1]?.revenue),
        ebitda: r.ebitda, ebitdaMargin: margin(r.ebitda, r.revenue), pat: r.pat, patYoy: g(r.pat, a[i - 1]?.pat), patMargin: margin(r.pat, r.revenue),
        eps: r.eps, de: r.totalDebt !== null && r.equity ? r.totalDebt / r.equity : null, cfo: r.cfo,
      })).reverse();
    }
    const q = [...f.quarterly].sort((x, y) => x.quarterEnd.localeCompare(y.quarterEnd));
    const lastYear = (d: string) => q.find((x) => x.quarterEnd === `${+d.slice(0, 4) - 1}${d.slice(4)}`);
    return q.map((r) => ({
      key: r.quarterEnd, label: new Date(r.quarterEnd).toLocaleDateString('en-IN', { month: 'short', year: '2-digit' }),
      revenue: r.revenue, revYoy: g(r.revenue, lastYear(r.quarterEnd)?.revenue), ebitda: null, ebitdaMargin: null,
      pat: r.pat, patYoy: g(r.pat, lastYear(r.quarterEnd)?.pat), patMargin: margin(r.pat, r.revenue), eps: r.eps, de: null, cfo: null,
    })).reverse();
  });

  minis = computed(() => {
    const rows = [...this.rows()].reverse().slice(-8);
    const mk = (title: string, cls: string, pick: (r: Row) => number | null) => {
      const vals = rows.map(pick);
      const max = Math.max(1, ...vals.map((v) => Math.abs(v ?? 0)));
      const bars = rows.map((r, i) => {
        const v = vals[i];
        return { label: r.label, h: v === null ? 0 : (Math.abs(v) / max) * 82 + 2, neg: (v ?? 0) < 0, text: this.cr(v), short: this.short(v) };
      });
      return { title, cls, bars, aria: bars.map((b) => `${b.label} ${b.text}`).join(', ') };
    };
    return [mk('Revenue', 'bg-secondary/70', (r) => r.revenue), mk('Net profit', 'bg-accent/70', (r) => r.pat)];
  });

  band = computed(() => {
    const v = this.fund().valuation;
    if (!v || v.fairLow === null || v.fairHigh === null || v.price === null) return null;
    const min = Math.min(v.price, v.fairLow) * 0.95, max = Math.max(v.price, v.fairHigh) * 1.05;
    const pc = (x: number) => ((x - min) / (max - min)) * 100;
    return { l: pc(v.fairLow), w: Math.max(pc(v.fairHigh) - pc(v.fairLow), 1), p: Math.min(Math.max(pc(v.price), 0), 99.5) };
  });

  holders = computed(() => {
    const s = this.fund().shareholding[0];
    if (!s) return null;
    const parts = [
      { label: 'Promoter', v: s.promoterPct, cls: 'bg-accent' },
      { label: 'FII', v: s.fiiPct, cls: 'bg-secondary' },
      { label: 'DII', v: s.diiPct, cls: 'bg-info' },
      { label: 'Public', v: s.publicPct, cls: 'bg-silver' },
    ].filter((x): x is { label: string; v: number; cls: string } => x.v !== null && x.v > 0);
    return parts.length ? { parts, aria: parts.map((p) => `${p.label} ${p.v.toFixed(1)}%`).join(', ') } : null;
  });

  cr = (v: number | null | undefined) => fmtCrore(v);
  num = (v: number | null) => fmtNum(v, 0);
  short = (v: number | null) => {
    if (v === null) return '';
    const a = Math.abs(v);
    return a >= 100000 ? `${(v / 100000).toFixed(1)}L` : a >= 1000 ? `${(v / 1000).toFixed(1)}k` : v.toFixed(0);
  };
  chg = (v: number | null) => fmtChange(v, 1);
  pc = (v: number | null) => fmtPct(v, false, 1);
  p2 = (v: number | null) => fmtPct(v, false);
  f1 = (v: number | null | undefined) => fmtFixed(v, 1);
  int = (v: number | null) => (v === null ? '—' : Math.round(v).toLocaleString('en-IN'));
}
