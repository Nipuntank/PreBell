import { AfterViewInit, Component, computed, effect, ElementRef, inject, input, OnDestroy, signal, viewChild } from '@angular/core';
import {
  AreaSeries, ColorType, createChart, HistogramSeries, IChartApi, ISeriesApi, LineSeries, MouseEventParams, Time,
} from 'lightweight-charts';
import { ApiService } from '../../core/api.service';
import { ThemeService } from '../../core/theme.service';
import { PricePoint } from '../../shared/api-types';
import { FlashDirective } from '../../shared/motion.directives';
import { changeClass, fmtInr } from '../../shared/format';
import { lwcOptions, readChartTheme, withAlpha } from '../../../styles/theme/chart-theme';

export const CHART_RANGES = ['1M', '3M', '6M', '1Y', '3Y', '5Y', 'MAX'] as const;
export type ChartRange = (typeof CHART_RANGES)[number];

/** Each view range is cut from a longer fetch so the 50/200-day averages are already "warm" at the left edge. */
const FETCH_FOR: Record<ChartRange, string> = { '1M': '1Y', '3M': '1Y', '6M': '3Y', '1Y': '3Y', '3Y': '5Y', '5Y': 'MAX', MAX: 'MAX' };
const MONTHS: Record<ChartRange, number | null> = { '1M': 1, '3M': 3, '6M': 6, '1Y': 12, '3Y': 36, '5Y': 60, MAX: null };

function sma(closes: number[], n: number): (number | null)[] {
  const out: (number | null)[] = new Array(closes.length).fill(null);
  let sum = 0;
  for (let i = 0; i < closes.length; i++) {
    sum += closes[i];
    if (i >= n) sum -= closes[i - n];
    if (i >= n - 1) out[i] = sum / n;
  }
  return out;
}

const inr = new Intl.NumberFormat('en-IN', { maximumFractionDigits: 2 });
const compact = new Intl.NumberFormat('en-IN', { notation: 'compact', maximumFractionDigits: 1 });
const abs2 = new Intl.NumberFormat('en-IN', { minimumFractionDigits: 2, maximumFractionDigits: 2 });
const fmtDay = (iso: string) => new Date(iso).toLocaleDateString('en-IN', { day: 'numeric', month: 'short', year: 'numeric' });

/** The page's current price facts, shown in the chart's top-left corner (Groww-style). */
export interface ChartQuote {
  price: number | null;
  /** Change vs previous close (₹ or index points) and %. */
  chgAbs: number | null;
  chgPct: number | null;
  /** "Live · 14:05" / "Close · 30 Nov 2026". */
  note: string;
}

interface HeadChange { abs: number | null; pct: number | null; label: string }

/**
 * Company page price chart (Overview card and Chart tab), Groww-style: top-left the price (large) with its change
 * ("+143.40 (7.80%) 1D", then the selected range's change) and a Live/Close note; hovering the chart shows the
 * hovered day's close, its change since the range start and its date instead. Top-right: range buttons 1M–Max,
 * moving-average / volume toggles and any projected action. Below: close (area) with 50/200-day moving averages
 * and daily volume, theme-aware colours (tokens).
 * `<app-price-chart [symbol]="sym" [isIndex]="…" [quote]="{ price, chgAbs, chgPct, note }" />`
 */
@Component({
  selector: 'app-price-chart',
  imports: [FlashDirective],
  template: `
    <div class="flex flex-wrap items-start justify-between gap-x-4 gap-y-3 mb-3">
      <div class="min-w-0" data-chart="price">
        @if (headline(); as h) {
          <div class="text-2xl md:text-3xl font-bold tracking-tight price leading-tight" [appFlash]="quote()?.price">{{ h.priceText }}</div>
          <div class="flex flex-wrap items-baseline gap-x-3 gap-y-0.5 mt-0.5 text-sm font-semibold price" data-chart="change">
            @for (c of h.changes; track c.label) {
              <span class="whitespace-nowrap" [class]="tone(c.abs ?? c.pct)" data-chart-chg>{{ changeText(c) }} <span class="text-xs font-normal text-text-muted">{{ c.label }}</span></span>
            }
          </div>
          <div class="text-xs text-text-faint mt-0.5" data-chart="note">{{ h.note }}</div>
        } @else {
          <span class="skeleton h-8 w-36 block"></span><span class="skeleton h-4 w-28 block mt-1.5"></span>
        }
      </div>
      <div class="flex flex-col items-start sm:items-end gap-2 max-w-full">
        <div class="seg max-w-full overflow-x-auto" role="group" aria-label="Chart range">
          @for (r of ranges; track r) {
            <button type="button" [attr.aria-pressed]="range() === r" (click)="range.set(r)">{{ r === 'MAX' ? 'Max' : r }}</button>
          }
        </div>
        <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
          <label class="text-xs text-text-muted inline-flex items-center gap-1.5">
            <input type="checkbox" [checked]="showMa()" (change)="showMa.set(!showMa())" /> Moving averages
          </label>
          @if (!isIndex()) {
            <label class="text-xs text-text-muted inline-flex items-center gap-1.5">
              <input type="checkbox" [checked]="showVol()" (change)="showVol.set(!showVol())" /> Volume
            </label>
          }
          <ng-content />
        </div>
      </div>
    </div>

    <div class="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs mb-2 min-h-5 price" aria-live="off">
      @if (legend(); as l) {
        @if (showMa() && l.ma50) { <span class="inline-flex items-center gap-1"><span class="w-3 h-0.5 rounded bg-accent"></span><span class="text-text-muted">50D</span> {{ l.ma50 }}</span> }
        @if (showMa() && l.ma200) { <span class="inline-flex items-center gap-1"><span class="w-3 h-0.5 rounded bg-info"></span><span class="text-text-muted">200D</span> {{ l.ma200 }}</span> }
        @if (showVol() && l.vol) { <span><span class="text-text-muted">Vol</span> {{ l.vol }}</span> }
      }
    </div>

    <div class="relative">
      <div #host class="w-full" [style.height.px]="height()" [class.invisible]="view().length < 2"></div>
      @if (view().length < 2) {
        <div class="absolute inset-0 flex items-center justify-center">
          @if (loading()) { <span class="skeleton h-full w-full"></span> }
          @else { <p class="text-sm text-text-muted">Not enough price history for this range yet.</p> }
        </div>
      }
    </div>
    <p class="text-[11px] text-text-faint mt-2">Daily closes (NSE end-of-day, split/bonus-adjusted where known). Moving averages: simple 50- and
      200-day means of the close. Hover or drag across the chart for a day's values.</p>
  `,
})
export class PriceChart implements AfterViewInit, OnDestroy {
  private api = inject(ApiService);
  private theme = inject(ThemeService);
  symbol = input.required<string>();
  isIndex = input(false);
  height = input(420);
  /** The page's price facts (falls back to the series' last close). */
  quote = input<ChartQuote | null>(null);

  ranges = CHART_RANGES;
  range = signal<ChartRange>('1Y');
  showMa = signal(true);
  showVol = signal(true);
  loading = signal(true);
  private cache = new Map<string, PricePoint[]>();
  private full = signal<PricePoint[]>([]);
  private hover = signal<string | null>(null);

  private host = viewChild.required<ElementRef<HTMLDivElement>>('host');
  private chart?: IChartApi;
  private area?: ISeriesApi<'Area'>;
  private ma50?: ISeriesApi<'Line'>;
  private ma200?: ISeriesApi<'Line'>;
  private vol?: ISeriesApi<'Histogram'>;

  /** Full fetched series + averages, then cut to the view range. */
  private enriched = computed(() => {
    const pts = this.full();
    const closes = pts.map((p) => p.close);
    const m50 = sma(closes, 50), m200 = sma(closes, 200);
    return pts.map((p, i) => ({ ...p, ma50: m50[i], ma200: m200[i] }));
  });
  view = computed(() => {
    const all = this.enriched();
    const months = MONTHS[this.range()];
    if (months === null || !all.length) return all;
    const last = new Date(all[all.length - 1].time);
    last.setMonth(last.getMonth() - months);
    const cut = last.toISOString().slice(0, 10);
    return all.filter((p) => p.time >= cut);
  });
  /** Top-left price block: page price + 1D and range change, or the hovered day. */
  headline = computed(() => {
    const v = this.view();
    const q = this.quote();
    const first = v.length > 1 ? v[0].close : null;
    const label = this.range() === 'MAX' ? 'Max' : this.range();
    const since = (x: number): HeadChange => ({ abs: first ? x - first : null, pct: first ? (x / first - 1) * 100 : null, label });
    const t = this.hover();
    const hp = t ? v.find((x) => x.time === t) : undefined;
    if (hp) return { price: hp.close, priceText: this.money(hp.close), changes: [since(hp.close)], note: fmtDay(hp.time) };
    const last = v.length ? v[v.length - 1] : undefined;
    const price = q?.price ?? last?.close ?? null;
    if (price === null) return null;
    const changes: HeadChange[] = [];
    if (q && q.chgPct !== null) changes.push({ abs: q.chgAbs, pct: q.chgPct, label: '1D' });
    if (first) changes.push(since(price));
    return { price, priceText: this.money(price), changes, note: q?.note || (last ? 'Close · ' + fmtDay(last.time) : '') };
  });
  private money = (x: number) => (this.isIndex() ? abs2.format(x) : fmtInr(x, 2));
  /** "+143.40 (7.80%)": 2 decimals, en-IN grouping, the sign carries the direction (like Groww); "+7.80%" without an amount. */
  changeText(c: HeadChange): string {
    const x = c.abs ?? c.pct;
    if (x === null) return '—';
    const sign = x > 0 ? '+' : x < 0 ? '-' : '';
    const pct = c.pct === null ? '' : Math.abs(c.pct).toFixed(2) + '%';
    return c.abs === null ? sign + pct : `${sign}${abs2.format(Math.abs(c.abs))}${pct ? ` (${pct})` : ''}`;
  }
  tone = changeClass;

  legend = computed(() => {
    const v = this.view();
    if (!v.length) return null;
    const t = this.hover();
    const p = (t && v.find((x) => x.time === t)) || v[v.length - 1];
    const money = (x: number | null | undefined) => (x === null || x === undefined ? null : (this.isIndex() ? '' : '₹') + inr.format(x));
    return {
      ma50: money(p.ma50), ma200: money(p.ma200), vol: p.volume ? compact.format(p.volume) : null,
    };
  });

  constructor() {
    effect(() => {
      const sym = this.symbol();
      const want = FETCH_FOR[this.range()];
      const key = `${sym}|${want}`;
      const hit = this.cache.get(key);
      if (hit) { this.full.set(hit); this.loading.set(false); return; }
      this.loading.set(true);
      this.api.get<{ points: PricePoint[] }>(`/api/instruments/${encodeURIComponent(sym)}/prices`, { range: want }).subscribe({
        next: (r) => { this.cache.set(key, r.points ?? []); this.full.set(r.points ?? []); this.loading.set(false); },
        error: () => { this.full.set([]); this.loading.set(false); },
      });
    });
    effect(() => {
      this.theme.resolved();
      const v = this.view();
      const ma = this.showMa(), vol = this.showVol() && !this.isIndex();
      if (this.chart) this.render(v, ma, vol);
    });
  }

  ngAfterViewInit(): void {
    const base = lwcOptions();
    this.chart = createChart(this.host().nativeElement, {
      ...base,
      autoSize: true,
      layout: { ...base.layout, background: { type: ColorType.Solid, color: 'transparent' } },
      rightPriceScale: { borderVisible: false, scaleMargins: { top: 0.08, bottom: 0.24 } },
      timeScale: { borderVisible: false },
      localization: { priceFormatter: (p: number) => inr.format(p) },
      handleScroll: false,
      handleScale: false,
    });
    this.area = this.chart.addSeries(AreaSeries, { lineWidth: 2, priceLineVisible: false, lastValueVisible: true });
    this.ma50 = this.chart.addSeries(LineSeries, { lineWidth: 1, priceLineVisible: false, lastValueVisible: false, crosshairMarkerVisible: false });
    this.ma200 = this.chart.addSeries(LineSeries, { lineWidth: 1, priceLineVisible: false, lastValueVisible: false, crosshairMarkerVisible: false });
    this.vol = this.chart.addSeries(HistogramSeries, { priceScaleId: 'vol', priceFormat: { type: 'volume' }, lastValueVisible: false, priceLineVisible: false });
    this.chart.priceScale('vol').applyOptions({ scaleMargins: { top: 0.8, bottom: 0 }, visible: false });
    this.chart.subscribeCrosshairMove((p: MouseEventParams<Time>) => this.hover.set(p.time ? String(p.time) : null));
    this.render(this.view(), this.showMa(), this.showVol() && !this.isIndex());
  }

  private render(v: ReturnType<typeof this.view>, ma: boolean, vol: boolean): void {
    if (!this.chart || !this.area || !this.ma50 || !this.ma200 || !this.vol) return;
    const t = readChartTheme();
    this.chart.applyOptions(lwcOptions(t));
    // Price in the teal secondary token; gain/loss stay reserved for P&L (design system rule 2).
    this.area.applyOptions({ lineColor: t.secondary, topColor: withAlpha(t.secondary, 0.22), bottomColor: withAlpha(t.secondary, 0.02) });
    this.ma50.applyOptions({ color: t.accent, visible: ma });
    this.ma200.applyOptions({ color: t.info, visible: ma });
    this.vol.applyOptions({ visible: vol });
    this.area.setData(v.map((p) => ({ time: p.time as Time, value: p.close })));
    this.ma50.setData(v.filter((p) => p.ma50 !== null).map((p) => ({ time: p.time as Time, value: p.ma50! })));
    this.ma200.setData(v.filter((p) => p.ma200 !== null).map((p) => ({ time: p.time as Time, value: p.ma200! })));
    this.vol.setData(v.filter((p) => p.volume).map((p, i, arr) => ({
      time: p.time as Time, value: p.volume!,
      color: withAlpha(t.textFaint, i > 0 && p.close < arr[i - 1].close ? 0.3 : 0.5),
    })));
    this.chart.timeScale().fitContent();
  }

  ngOnDestroy(): void {
    this.chart?.remove();
  }
}
