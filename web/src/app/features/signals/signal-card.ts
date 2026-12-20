import { DatePipe } from '@angular/common';
import { Component, effect, inject, input, signal } from '@angular/core';
import { Router } from '@angular/router';
import { ApiService } from '../../core/api.service';
import { NotifyService } from '../../core/notify.service';
import { InrPipe, PctPipe } from '../../shared/format.pipes';
import { Skeleton } from '../../shared/skeleton';
import { n, Num } from '../../shared/api-types';
import { ReportSummary } from '../reports/reports.types';
import { signalLabel, signalTone } from '../../shared/tone';
import { SignalDetail } from './signals.types';
import { CardHeader } from '../../shared/card-header';
import { changeClass, fmtFixed } from '../../shared/format';

/**
 * Standalone signal card for the company page: `<app-signal-card [symbol]="sym" />`.
 * GET /api/signals/{symbol}; shows signal, score, buy zone vs price, reasons, risks, technicals, valuation,
 * recent history and the signal track record. Renders "No signal yet" on 404 / empty.
 */
@Component({
  selector: 'app-signal-card',
  imports: [DatePipe, InrPipe, PctPipe, Skeleton, CardHeader],
  template: `
    <section class="card p-4 fade-up">
      <div class="flex flex-wrap items-center justify-between gap-2 mb-2">
        <app-card-header icon="pi pi-bolt">Signal</app-card-header>
        <div class="flex gap-2">
          <button type="button" class="btn btn-sm" [disabled]="busy()" (click)="fullAnalysis()">
            {{ busy() ? 'Starting…' : 'Full analysis' }}</button>
          <button type="button" class="btn btn-sm btn-quiet" (click)="ask()"><i class="pi pi-sparkles text-xs"></i>Ask AI</button>
        </div>
      </div>

      @if (loading()) { <app-skeleton [count]="4" /> }
      @else if (detail()?.latest; as g) {
        <div class="flex flex-wrap items-center gap-3 mb-3">
          <span class="px-3 py-0.5 rounded-full border text-sm font-semibold" [class]="tone(g.signal)">{{ g.label }}</span>
          @if (g.score !== null) { <span class="text-sm">Score <strong class="price">{{ round(g.score) }}</strong>/100</span> }
          <span class="text-xs text-text-muted">{{ g.date | date: 'd MMM y' }}@if (g.changed && g.prevSignal) { · was {{ label(g.prevSignal) }} }</span>
        </div>

        @if (g.buyZoneLow !== null) {
          <div class="mb-3">
            <div class="text-xs text-text-muted mb-1">Buy zone {{ g.buyZoneLow | inr: 0 }} – {{ g.buyZoneHigh | inr: 0 }}
              · price {{ g.price | inr }} @if (g.inBuyZone) { <span class="tag">in zone</span> }
              @else if (zoneGap(g.price, g.buyZoneHigh) !== null) { ({{ zoneGap(g.price, g.buyZoneHigh) | pct }} vs zone top) }</div>
            @if (bar(g.price, g.buyZoneLow, g.buyZoneHigh); as b) {
              <div class="relative h-2 rounded bg-surface-muted">
                <div class="absolute h-2 rounded bg-secondary/40" [style.left.%]="b.zl" [style.width.%]="b.zw" title="Buy zone"></div>
                <div class="absolute -top-1 h-4 w-0.5 bg-accent" [style.left.%]="b.p" title="Price"></div>
              </div>
            }
          </div>
        }

        <ul class="list-disc pl-5 text-sm space-y-0.5">@for (l of g.lines; track $index) { <li>{{ l }}</li> }</ul>
        @if (g.mainRisk) { <p class="text-sm mt-2"><span class="text-xs text-text-muted">Main risk:</span> {{ g.mainRisk }}</p> }
        @if (g.explanation) { <p class="text-sm mt-2 text-text">{{ g.explanation }}</p> }
        @if (g.redFlags.length) {
          <ul class="text-xs mt-2 space-y-0.5">@for (r of g.redFlags; track r.code) { <li [class.text-loss]="r.severe">⚑ {{ r.text }}</li> }</ul>
          @if (g.forcedAvoid) { <p class="text-xs text-loss">Red flags force Avoid regardless of score.</p> }
        }

        <div class="grid sm:grid-cols-2 gap-4 mt-4 text-xs">
          @if (detail()!.technicals; as t) {
            <div>
              <div class="text-text-muted mb-1">Technicals</div>
              <table class="w-full">
                <tr><td class="text-text-muted py-0.5">Trend</td><td class="text-right">{{ t['trend'] ?? '—' }}</td></tr>
                <tr><td class="text-text-muted py-0.5">DMA 50 / 200</td><td class="text-right price">{{ asNum(t['dma50']) | inr: 0 }} / {{ asNum(t['dma200']) | inr: 0 }}</td></tr>
                <tr><td class="text-text-muted py-0.5">RSI 14</td><td class="text-right price">{{ round(asNum(t['rsi14'])) }}</td></tr>
                <tr><td class="text-text-muted py-0.5">Support / resistance</td><td class="text-right price">{{ asNum(t['support']) | inr: 0 }} / {{ asNum(t['resistance']) | inr: 0 }}</td></tr>
                @if (t['date'] || t['tradeDate']) { <tr><td class="text-text-faint py-0.5" colspan="2">as of {{ $any(t['date'] ?? t['tradeDate']) | date: 'd MMM y' }}</td></tr> }
              </table>
            </div>
          }
          @if (detail()!.valuation; as v) {
            <div>
              <div class="text-text-muted mb-1">Valuation</div>
              <table class="w-full">
                <tr><td class="text-text-muted py-0.5">P/E (5y median · sector)</td>
                  <td class="text-right price">{{ fx(v['pe']) }} ({{ fx(v['pe5yMedian'] ?? v['pe_5y_median']) }} · {{ fx(v['sectorPeMedian'] ?? v['sector_pe_median']) }})</td></tr>
                <tr><td class="text-text-muted py-0.5">P/B</td><td class="text-right price">{{ fx(v['pb']) }}</td></tr>
                <tr><td class="text-text-muted py-0.5">EV/EBITDA</td><td class="text-right price">{{ fx(v['evEbitda'] ?? v['ev_ebitda']) }}</td></tr>
                <tr><td class="text-text-muted py-0.5">Fair value band</td>
                  <td class="text-right price">{{ asNum(v['fairLow'] ?? v['fair_low']) | inr: 0 }} – {{ asNum(v['fairHigh'] ?? v['fair_high']) | inr: 0 }}</td></tr>
              </table>
            </div>
          }
        </div>

        @if (detail()!.history.length) {
          <div class="mt-4">
            <div class="text-xs text-text-muted mb-1">Recent signals</div>
            <div class="flex gap-0.5 items-end" role="list">
              @for (h of strip(); track h.date) {
                <div role="listitem" class="h-4 flex-1 min-w-[3px] max-w-3 rounded-sm" [class]="dot(h.signal)" [title]="(h.date | date: 'd MMM y') + ': ' + label(h.signal)"></div>
              }
            </div>
            <div class="flex justify-between text-[10px] text-text-faint mt-0.5"><span>{{ strip()[0].date | date: 'd MMM' }}</span><span>{{ strip()[strip().length - 1].date | date: 'd MMM' }}</span></div>
          </div>
        }

        @if (detail()!.track?.bySignal?.length) {
          <div class="mt-4 overflow-x-auto">
            <div class="text-xs text-text-muted mb-1">Track record for {{ detail()!.symbol }} (paper results, not advice)</div>
            <table class="w-full text-xs">
              <thead class="text-text-muted text-left"><tr><th class="py-0.5">Signal</th><th class="text-right">n</th><th class="text-right">1m</th><th class="text-right">3m</th><th class="text-right">6m</th><th class="text-right">3m hit</th></tr></thead>
              <tbody>
                @for (r of detail()!.track!.bySignal; track r.signal) {
                  <tr><td class="py-0.5">{{ label(r.signal) }}</td><td class="text-right price">{{ r.n }}</td>
                    <td class="text-right price" [class]="gl(r.avg1m)">{{ r.avg1m | pct }}</td>
                    <td class="text-right price" [class]="gl(r.avg3m)">{{ r.avg3m | pct }}</td>
                    <td class="text-right price" [class]="gl(r.avg6m)">{{ r.avg6m | pct }}</td>
                    <td class="text-right price">{{ r.hit3m === null ? '—' : round(r.hit3m) + '%' }}</td></tr>
                }
              </tbody>
            </table>
          </div>
        }
        @if (g.dataGaps.length) { <p class="text-[11px] text-text-faint mt-3">Missing data: {{ g.dataGaps.join(', ') }}</p> }
      } @else {
        <p class="text-sm text-text-muted">No signal yet — signals are computed nightly for Nifty 500, starred and held stocks.</p>
      }
    </section>
  `,
})
export class SignalCard {
  private api = inject(ApiService);
  private router = inject(Router);
  private notify = inject(NotifyService);

  symbol = input.required<string>();
  detail = signal<SignalDetail | null>(null);
  loading = signal(true);
  busy = signal(false);
  error = signal<string | null>(null);
  label = signalLabel;
  tone = signalTone;

  constructor() {
    effect(() => {
      const s = this.symbol();
      if (!s) return;
      this.loading.set(true);
      this.api.get<SignalDetail>(`/api/signals/${encodeURIComponent(s)}`).subscribe({
        next: (d) => { this.detail.set(d); this.loading.set(false); },
        error: () => { this.detail.set(null); this.loading.set(false); },
      });
    });
  }

  strip() { return (this.detail()?.history ?? []).slice(-60); }
  asNum = (v: unknown): Num => (typeof v === 'number' || typeof v === 'string' ? v : null);
  round = (v: unknown) => { const x = n(this.asNum(v)); return x === null ? '—' : Math.round(x); };
  fx = (v: unknown) => fmtFixed(this.asNum(v), 1);
  gl = (v: unknown) => changeClass(this.asNum(v));

  zoneGap(price: Num, hi: Num): number | null {
    const p = n(price), h = n(hi);
    return p === null || h === null || h === 0 ? null : (p / h - 1) * 100;
  }

  /** Positions (in %) for a small bar: zone + price marker on a scale padded around both. */
  bar(price: Num, lo: Num, hi: Num): { zl: number; zw: number; p: number } | null {
    const p = n(price), l = n(lo), h = n(hi);
    if (p === null || l === null || h === null) return null;
    const min = Math.min(p, l) * 0.95, max = Math.max(p, h) * 1.05;
    const pc = (x: number) => ((x - min) / (max - min)) * 100;
    return { zl: pc(l), zw: Math.max(pc(h) - pc(l), 1), p: Math.min(Math.max(pc(p), 0), 99.5) };
  }

  dot(s: string): string {
    return ({ buy: 'bg-gain', accumulate: 'bg-gain/50', hold: 'bg-warn-border', wait: 'bg-gold', avoid: 'bg-loss' } as Record<string, string>)[s] ?? 'bg-border';
  }

  fullAnalysis() {
    this.busy.set(true);
    this.error.set(null);
    this.api.post<{ report: ReportSummary }>('/api/reports', { symbol: this.symbol() }).subscribe({
      next: (r) => { this.busy.set(false); this.notify.success(`Report on ${this.symbol()} started — it takes a minute or two`); this.router.navigate(['/reports', r.report.id]); },
      error: (e) => { this.busy.set(false); this.notify.error(e, 'Could not start the report'); },
    });
  }

  ask() {
    this.router.navigate(['/chat'], { queryParams: { q: `Should I invest in ${this.symbol()}? Give me the signal, buy zone and main risks.` } });
  }
}
