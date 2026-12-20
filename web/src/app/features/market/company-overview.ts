import { DatePipe } from '@angular/common';
import { Component, computed, effect, inject, input, output, signal } from '@angular/core';
import { RouterLink } from '@angular/router';
import { n } from '../../shared/api-types';
import { NewsService } from '../news/news.service';
import { HORIZON_LABEL, P4Item, SIZE_LABEL } from '../news/news.types';
import { directionArrow, signalTone } from '../../shared/tone';
import { SignalDetail } from '../signals/signals.types';
import { Fundamentals, InstrumentDetail } from './market.types';
import { CardHeader } from '../../shared/card-header';
import { fmtChange, fmtCrore, fmtFixed, fmtPct, fmtRupees } from '../../shared/format';

interface BriefLine { icon: string; label: string; text: string; tone?: 'gain' | 'loss' | null }

const inr = new Intl.NumberFormat('en-IN', { maximumFractionDigits: 2 });
const int = new Intl.NumberFormat('en-IN', { maximumFractionDigits: 0 });
const money = fmtRupees;
const pct = (x: number | null | undefined, signed = true) => fmtPct(x, signed, 1);
const fx1 = (x: number | null | undefined) => fmtFixed(x, 1);
const growth = (a: number | null | undefined, b: number | null | undefined) =>
  a !== null && a !== undefined && b !== null && b !== undefined && b > 0 ? (a / b - 1) * 100 : null;

/** "below / close to / above" with a ±10% band. */
function rel(x: number, ref: number): string {
  const r = x / ref;
  return r < 0.9 ? 'below' : r > 1.1 ? 'above' : 'close to';
}

/**
 * Company page "Overview" tab: the PreBell brief (plain-words summary built only from stored data) and a stat grid.
 * Inputs come from the page (no extra calls except the 14-day news glance for the brief).
 */
@Component({
  selector: 'app-company-overview',
  imports: [DatePipe, RouterLink, CardHeader],
  template: `
    <div class="grid gap-4 lg:grid-cols-5">
      <!-- PreBell brief -->
      <section class="card p-4 md:p-5 lg:col-span-3" aria-labelledby="brief-title">
        <div class="flex flex-wrap items-center justify-between gap-2 mb-3">
          <app-card-header icon="pi pi-sparkles" headingId="brief-title">PreBell brief</app-card-header>
          @if (signal()?.latest; as g) {
            <span class="px-3 py-0.5 rounded-full border text-sm font-semibold" [class]="tone(g.signal)">{{ g.label }}</span>
          }
        </div>
        @if (brief().length) {
          <ul class="space-y-2.5">
            @for (b of brief(); track b.label) {
              <li class="flex gap-3 text-sm leading-relaxed">
                <i [class]="b.icon + ' text-text-muted mt-1 text-xs shrink-0'" aria-hidden="true"></i>
                <p><span class="font-semibold text-text">{{ b.label }}.</span>
                  <span [class.text-gain]="b.tone === 'gain'" [class.text-loss]="b.tone === 'loss'"> {{ b.text }}</span></p>
              </li>
            }
          </ul>
        } @else {
          <p class="text-sm text-text-muted">Not enough data for a brief yet: valuation, signals and news fill in after the nightly jobs run.</p>
        }
        @if (signal()?.latest?.explanation; as ex) {
          <div class="mt-4 rounded-control bg-surface-muted p-3 text-sm">
            <div class="text-xs font-semibold text-text-muted mb-1"><i class="pi pi-sparkles text-[10px] mr-1"></i>AI explanation</div>
            <p class="text-text">{{ ex }}</p>
          </div>
        }
        <div class="flex flex-wrap items-center gap-3 mt-4 text-xs">
          @if (fund()?.latestReport; as r) {
            <a [routerLink]="['/reports', r.id]" class="link"><i class="pi pi-file mr-1"></i>Your full analysis ({{ r.createdAt | date: 'd MMM' }}{{ r.signal ? ' · ' + r.signal : '' }})</a>
          }
          @if (signal()?.latest) { <button type="button" class="link" (click)="openTab.emit('signals')">Signal details →</button> }
          <button type="button" class="link" (click)="openTab.emit('news')">News →</button>
        </div>
        <p class="text-[11px] text-text-faint mt-3">Built from PreBell's stored prices, valuation, signal and news data{{ asOf() ? ' (' + asOf() + ')' : '' }}.
          Not investment advice.</p>
      </section>

      <!-- Key stats -->
      <section class="card p-4 md:p-5 lg:col-span-2" aria-labelledby="stats-title">
        <app-card-header class="mb-3" icon="pi pi-table" headingId="stats-title">Key stats</app-card-header>
        @if (range52(); as r) {
          <div class="mb-4" data-co="range52">
            <div class="flex justify-between text-xs text-text-muted"><span>52-week low</span><span>52-week high</span></div>
            <div class="relative h-1.5 rounded-full bg-surface-muted my-1.5" role="img"
                 [attr.aria-label]="'Price is at ' + r.pos.toFixed(0) + '% of its 52-week range'">
              <div class="absolute inset-y-0 left-0 rounded-full bg-secondary/40" [style.width.%]="r.pos"></div>
              <div class="absolute -top-1 h-3.5 w-1 -ml-0.5 rounded bg-accent" [style.left.%]="r.pos"></div>
            </div>
            <div class="flex justify-between text-sm price font-semibold"><span>{{ r.lowText }}</span><span>{{ r.highText }}</span></div>
          </div>
        }
        <dl class="grid grid-cols-2 gap-x-5 gap-y-3 text-sm">
          @for (s of stats(); track s.label) {
            <div class="min-w-0">
              <dt class="text-xs text-text-muted truncate" [title]="s.hint ?? s.label">{{ s.label }}</dt>
              <dd class="price font-semibold truncate" [class.text-gain]="s.tone === 'gain'" [class.text-loss]="s.tone === 'loss'" [title]="s.value">{{ s.value }}</dd>
            </div>
          }
        </dl>
        <p class="text-[11px] text-text-faint mt-3">Prices are NSE end-of-day unless marked live. Valuation uses split/bonus-adjusted history.</p>
      </section>
    </div>
  `,
})
export class CompanyOverview {
  private news = inject(NewsService);
  symbol = input.required<string>();
  detail = input.required<InstrumentDetail>();
  fund = input<Fundamentals | null>(null);
  signal = input<SignalDetail | null>(null);
  price = input<number | null>(null);
  openTab = output<string>();
  tone = signalTone;

  private recent = signal<P4Item[]>([]);

  constructor() {
    effect(() => {
      const s = this.symbol();
      if (this.detail().instrument.kind === 'index') return;
      this.news.instrument(s, { limit: 15 }).subscribe({ next: (p) => this.recent.set(p.items ?? []), error: () => this.recent.set([]) });
    });
  }

  isIndex = computed(() => this.detail().instrument.kind === 'index');

  asOf = computed(() => {
    const parts: string[] = [];
    const d = this.detail().stats?.tradeDate;
    if (d) parts.push('prices ' + new Date(d).toLocaleDateString('en-IN', { day: 'numeric', month: 'short' }));
    const v = this.fund()?.valuation?.valDate;
    if (v) parts.push('valuation ' + new Date(v).toLocaleDateString('en-IN', { day: 'numeric', month: 'short' }));
    return parts.join(', ');
  });

  /** The brief: one sentence per topic, each only when its data exists. No numbers are invented. */
  brief = computed<BriefLine[]>(() => {
    const out: BriefLine[] = [];
    const d = this.detail();
    const f = this.fund();
    const g = this.signal()?.latest ?? null;
    const tech = this.signal()?.technicals ?? null;
    const price = this.price();

    // Valuation vs own history and sector
    const v = f?.valuation;
    if (v && v.pe !== null) {
      if (v.pe <= 0) {
        out.push({ icon: 'pi pi-percentage', label: 'Valuation', text: 'P/E is not meaningful: trailing earnings are negative.' });
      } else {
        const bits = [`P/E ${fx1(v.pe)}`];
        const cmp: string[] = [];
        if (v.pe5yMedian) cmp.push(`${rel(v.pe, v.pe5yMedian)} its own 5-year median (${fx1(v.pe5yMedian)})`);
        if (v.sectorPeMedian) cmp.push(`${rel(v.pe, v.sectorPeMedian)} the sector median (${fx1(v.sectorPeMedian)})`);
        let text = bits[0] + (cmp.length ? ' is ' + cmp.join(' and ') : '') + '.';
        if (v.fairLow !== null && v.fairHigh !== null && price !== null) {
          const where = price < v.fairLow ? `${pct((price / v.fairLow - 1) * 100, false).replace('-', '')} below the low end`
            : price > v.fairHigh ? `${pct((price / v.fairHigh - 1) * 100, false)} above the high end` : 'inside the band';
          text += ` PreBell's fair-value band is ${money(v.fairLow, 0)}–${money(v.fairHigh, 0)}; the price is ${where}.`;
        }
        out.push({ icon: 'pi pi-percentage', label: 'Valuation', text });
      }
    }

    // Trend: technicals trend, 200-day average, distance from 52-week high, 1-year return
    const s = d.stats;
    const trendBits: string[] = [];
    const trend = typeof tech?.['trend'] === 'string' ? (tech['trend'] as string) : null;
    if (trend) trendBits.push(`${trend === 'up' ? 'Uptrend' : trend === 'down' ? 'Downtrend' : 'Moving sideways'}`);
    const dma200 = n(tech?.['dma200'] as string | number | null | undefined);
    if (dma200 && price) trendBits.push(`price ${Math.abs(price / dma200 - 1) < 0.01 ? 'at' : price > dma200 ? `${pct((price / dma200 - 1) * 100, false)} above` : `${pct((1 - price / dma200) * 100, false)} below`} its 200-day average`);
    const hi = n(s?.high52w ?? null) ?? d.indexStats?.high52w ?? null;
    if (hi && price) {
      const off = (price / hi - 1) * 100;
      trendBits.push(off > -1 ? 'at its 52-week high' : `${pct(-off, false)} below its 52-week high`);
    }
    const r1y = n(s?.return1y ?? null) ?? d.indexStats?.return1y ?? null;
    if (r1y !== null) trendBits.push(`1-year return ${pct(r1y)}`);
    if (trendBits.length) {
      const t = trendBits.join('; ');
      out.push({ icon: 'pi pi-chart-line', label: 'Trend', text: t.charAt(0).toUpperCase() + t.slice(1) + '.' });
    }

    // Growth: latest FY and latest quarter vs a year earlier
    const a = f?.annual ?? [];
    if (a.length >= 2 && a[0].revenue !== null) {
      const rg = growth(a[0].revenue, a[1].revenue), pg = growth(a[0].pat, a[1].pat);
      let text = `FY${String(a[0].fiscalYear).slice(2)} revenue ${fmtCrore(a[0].revenue)}${rg !== null ? ` (${pct(rg)} YoY)` : ''}`;
      if (a[0].pat !== null) text += `, net profit ${fmtCrore(a[0].pat)}${pg !== null ? ` (${pct(pg)})` : ''}`;
      const q = f?.quarterly ?? [];
      if (q.length) {
        const ly = q.find((x) => x.quarterEnd.slice(5) === q[0].quarterEnd.slice(5) && x.quarterEnd.slice(0, 4) === String(+q[0].quarterEnd.slice(0, 4) - 1));
        const qr = ly ? growth(q[0].revenue, ly.revenue) : null;
        const qp = ly ? growth(q[0].pat, ly.pat) : null;
        if (qr !== null || qp !== null) {
          text += `. Latest quarter (${new Date(q[0].quarterEnd).toLocaleDateString('en-IN', { month: 'short', year: 'numeric' })}): revenue ${pct(qr)}, profit ${pct(qp)} vs a year ago`;
        }
      }
      out.push({ icon: 'pi pi-wallet', label: 'Growth', text: text + '.' });
    }

    // Signal + buy zone
    if (g) {
      let text = `${g.label}${n(g.score) !== null ? ` (score ${Math.round(n(g.score)!)}/100)` : ''} as of ${new Date(g.date).toLocaleDateString('en-IN', { day: 'numeric', month: 'short' })}`;
      const lo = n(g.buyZoneLow), hiZ = n(g.buyZoneHigh), p = price ?? n(g.price);
      if (lo !== null && hiZ !== null) {
        text += `. Buy zone ${money(lo, 0)}–${money(hiZ, 0)}`;
        if (p !== null) text += p < lo ? `; the price is below it` : p > hiZ ? `; the price is ${pct((p / hiZ - 1) * 100, false)} above it` : `; the price is inside it`;
      }
      if (g.mainRisk) text += `. Main risk: ${g.mainRisk.replace(/\.$/, '')}`;
      out.push({ icon: 'pi pi-bolt', label: 'Signal', text: text + '.' });
    }

    // News impact over the last 14 days
    if (!this.isIndex()) {
      const since = Date.now() - 14 * 86400_000;
      const recent = this.recent().filter((x) => new Date(x.publishedAt).getTime() >= since);
      const sym = d.instrument.symbol;
      const calls = recent.flatMap((x) => x.impacts.filter((c) => c.symbol === sym || c.instrumentId === d.instrument.id).map((c) => ({ c, x })));
      if (calls.length) {
        const pos = calls.filter((k) => k.c.direction === 'positive').length;
        const neg = calls.filter((k) => k.c.direction === 'negative').length;
        const top = calls[0];
        const arrow = directionArrow(top.c.direction);
        out.push({
          icon: 'pi pi-megaphone', label: 'News',
          text: `${calls.length} AI-analysed item${calls.length > 1 ? 's' : ''} in 14 days (${pos} positive, ${neg} negative). Latest: ${arrow} ${top.c.direction}, ${SIZE_LABEL[top.c.size] ?? top.c.size}, ${HORIZON_LABEL[top.c.horizon] ?? top.c.horizon} — "${top.x.title}".`,
          tone: null,
        });
      } else if (recent.length) {
        out.push({ icon: 'pi pi-megaphone', label: 'News', text: `${recent.length} news item${recent.length > 1 ? 's' : ''} or filing${recent.length > 1 ? 's' : ''} in 14 days; none has an AI impact call yet.` });
      } else if (this.recent().length || f) {
        out.push({ icon: 'pi pi-megaphone', label: 'News', text: 'No news or filings in the last 14 days.' });
      }
    }
    return out;
  });

  /** 52-week range bar (moved here from the old page header): low, high and where today's price sits (0–100). */
  range52 = computed(() => {
    const d = this.detail();
    const p = this.price();
    const low = n(d.stats?.low52w ?? null) ?? d.indexStats?.low52w ?? null;
    const high = n(d.stats?.high52w ?? null) ?? d.indexStats?.high52w ?? null;
    if (p === null || low === null || high === null || high <= low) return null;
    const m = (x: number) => (this.isIndex() ? '' : '₹') + inr.format(x);
    return { lowText: m(low), highText: m(high), pos: Math.min(100, Math.max(0, ((p - low) / (high - low)) * 100)) };
  });

  stats = computed(() => {
    const d = this.detail();
    const f = this.fund();
    const v = f?.valuation;
    const idx = this.isIndex();
    const m = (x: number | null | undefined) => (x === null || x === undefined ? '—' : (idx ? '' : '₹') + inr.format(x));
    const bar = d.lastBar;
    const out: { label: string; value: string; hint?: string; tone?: 'gain' | 'loss' | null }[] = [];
    const tone = (x: number | null) => (x === null || x === 0 ? null : x > 0 ? 'gain' : 'loss');
    if (!idx) {
      out.push({ label: 'Market cap', value: v?.mcapCr ? fmtCrore(v.mcapCr) : d.instrument.mcapBucket ? d.instrument.mcapBucket[0].toUpperCase() + d.instrument.mcapBucket.slice(1) + ' cap' : '—' });
      out.push({ label: 'P/E (TTM)', value: v?.pe !== null && v?.pe !== undefined ? fx1(v.pe) : '—', hint: v?.pe5yMedian ? `5-yr median ${fx1(v.pe5yMedian)} · sector ${fx1(v.sectorPeMedian)}` : undefined });
      out.push({ label: 'P/B', value: fx1(v?.pb), hint: v?.pb5yMedian ? `5-yr median ${fx1(v.pb5yMedian)}` : undefined });
      out.push({ label: 'EV/EBITDA', value: fx1(v?.evEbitda) });
      out.push({ label: 'Dividend yield', value: f?.dividendYield !== null && f?.dividendYield !== undefined ? `${f.dividendYield.toFixed(2)}%` : '—',
        hint: f?.dividendsTtm ? `₹${f.dividendsTtm} per share in the last 12 months` : 'No dividend in the last 12 months' });
      const a0 = f?.annual[0];
      out.push({ label: a0 ? `EPS (FY${String(a0.fiscalYear).slice(2)})` : 'EPS', value: a0?.eps !== null && a0?.eps !== undefined ? '₹' + inr.format(a0.eps) : '—' });
    }
    const s = d.stats, i = d.indexStats;
    const prev = n(s?.prevClose ?? null) ?? i?.prevClose ?? null;
    out.push({ label: 'Previous close', value: m(prev) });
    out.push({ label: 'Day range', value: bar?.low != null && bar?.high != null ? `${m(bar.low)} – ${m(bar.high)}` : '—' });
    // 52-week high / low: shown as the range bar above the grid (only when it can be drawn).
    if (!this.range52()) {
      out.push({ label: '52-week high', value: m(n(s?.high52w ?? null) ?? i?.high52w ?? null) });
      out.push({ label: '52-week low', value: m(n(s?.low52w ?? null) ?? i?.low52w ?? null) });
    }
    const r1m = n(s?.return1m ?? null) ?? i?.return1m ?? null, r1y = n(s?.return1y ?? null) ?? i?.return1y ?? null;
    out.push({ label: '1-month return', value: fmtChange(r1m), tone: tone(r1m) });
    out.push({ label: '1-year return', value: fmtChange(r1y), tone: tone(r1y) });
    if (s) {
      out.push({ label: 'Volume', value: s.volume != null ? int.format(s.volume) : '—' });
      out.push({ label: 'Avg volume (20d)', value: s.avgVolume20d != null ? int.format(s.avgVolume20d) : '—' });
      out.push({ label: 'Delivery', value: n(s.deliveryPct) === null ? '—' : `${n(s.deliveryPct)!.toFixed(2)}%` });
    }
    if (d.instrument.sector) out.push({ label: 'Sector', value: d.instrument.sector });
    if (d.instrument.industry && d.instrument.industry !== d.instrument.sector) out.push({ label: 'Industry', value: d.instrument.industry });
    if (d.instrument.isin) out.push({ label: 'ISIN', value: d.instrument.isin });
    return out;
  });
}
