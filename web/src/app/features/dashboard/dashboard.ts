import { DatePipe } from '@angular/common';
import { Component, computed, inject, OnInit, signal } from '@angular/core';
import { RouterLink } from '@angular/router';
import { ApiService } from '../../core/api.service';
import { ThemeService } from '../../core/theme.service';
import { CountUpDirective, FlashDirective } from '../../shared/motion.directives';
import { Skeleton } from '../../shared/skeleton';
import { readChartTheme, withAlpha } from '../../../styles/theme/chart-theme';
import { InrPipe, NumPipe, PctPipe } from '../../shared/format.pipes';
import { PageHeader } from '../../shared/page-header';
import { Dashboard as DashboardData } from './dashboard.types';
import { Mover } from '../market/market.types';
import { n } from '../../shared/api-types';
import { StatusPill } from '../market/status-pill';
import { TsChart, TsSeries } from '../../shared/ts-chart';
import { PremarketCard } from './premarket-card';
import { RowLink } from '../../shared/row-link';
import { NewsCarousel } from './news-carousel';

interface JobRun { jobName: string; runner: string; startedAt: string; status: string; error?: string | null }

/** Market dashboard (home): top stories carousel, pre-market outlook (Phase 7), indices, gold & silver, movers, 52-week extremes, sectors, FII/DII, global cues. */
@Component({
  selector: 'app-dashboard',
  imports: [
    DatePipe, RouterLink, InrPipe, PctPipe, NumPipe, PageHeader, StatusPill, TsChart, PremarketCard,
    CountUpDirective, FlashDirective, Skeleton, RowLink, NewsCarousel,
  ],
  template: `
    <div class="glow-saffron">
      <app-page-header title="Market" subtitle="Indices, movers, sectors and flows — before the bell">
        <app-status-pill [s]="d()?.marketStatus" />
      </app-page-header>

      <!-- Index ticker: CSS marquee, pauses on hover (motion.css .ticker) -->
      @if (ticker().length) {
        <div class="ticker card mb-4 py-1.5 fade-up" aria-label="Market ticker">
          <div class="ticker-track">
            @for (copy of [0, 1]; track copy) {
              <ul class="flex items-center shrink-0" [attr.aria-hidden]="copy === 1 ? 'true' : null">
                @for (t of ticker(); track t.label) {
                  <li class="flex items-center gap-2 px-4 text-xs whitespace-nowrap border-r border-border">
                    <span class="font-semibold text-text">{{ t.label }}</span>
                    <span class="price text-text">{{ t.value }}</span>
                    @if (t.pct !== null) {
                      <span class="price font-semibold" [class.text-gain]="t.pct > 0" [class.text-loss]="t.pct < 0"
                            [class.text-text-muted]="t.pct === 0">{{ arrow(t.pct) }} {{ t.pct | pct }}</span>
                    }
                  </li>
                }
              </ul>
            }
          </div>
        </div>
      }
    </div>

    <app-news-carousel />

    <app-premarket-card />

    @if (error()) { <div class="banner-error mb-4" role="alert"><i class="pi pi-exclamation-triangle"></i><span>{{ error() }}</span></div> }

    @if (d(); as d) {
      <!-- Indices -->
      <section class="stagger grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-4 xl:grid-cols-7 gap-3 mb-4">
        @for (i of d.indices; track i.code) {
          <a [routerLink]="['/company', i.symbol]" class="card lift p-3 block cursor-pointer" [attr.aria-label]="i.name + ' index page'">
            <div class="text-xs font-semibold text-text-muted truncate">{{ i.name }}</div>
            <div class="text-lg font-bold price text-text" [appCountUp]="i.value" [format]="fmt" [appFlash]="i.value"></div>
            <div class="text-xs price font-semibold" [class.text-gain]="up(i.changePct)" [class.text-loss]="down(i.changePct)"
                 [class.text-text-muted]="!up(i.changePct) && !down(i.changePct)" [appFlash]="i.changePct">
              {{ arrow(i.changePct) }} {{ signed(i.change) }} ({{ i.changePct | pct }})
            </div>
            <div class="text-[10px] text-text-faint mt-1">{{ i.source === 'live' ? 'Live' : 'Close' }} · {{ i.asOf | date: 'd MMM' }}</div>
          </a>
        }
      </section>

      <div class="stagger grid gap-4 lg:grid-cols-3 mb-4">
        <!-- Metals -->
        <section class="card p-4">
          <div class="h2"><span class="card-title"><span class="chip-icon"><i class="pi pi-circle-fill"></i></span>Gold &amp; silver</span><a routerLink="/metals" class="link text-xs">Details</a></div>
          <ul class="divide-y divide-divider text-sm">
            @for (m of d.metals; track m.metal) {
              <li class="py-2 flex justify-between gap-3">
                <span class="flex items-center gap-2">
                  <span class="w-2 h-2 rounded-full" [class.bg-gold]="!isSilver(m.metal)" [class.bg-silver]="isSilver(m.metal)"></span>
                  <span>{{ m.label }} <span class="text-text-faint text-xs">/ {{ m.unit === '1kg' ? 'kg' : '10 g' }}</span></span>
                </span>
                <span class="text-right price font-semibold">
                  {{ m.rate | inr: 0 }}
                  <span class="block text-xs" [class.text-gain]="up(m.changePct)" [class.text-loss]="down(m.changePct)"
                        [class.text-text-muted]="!up(m.changePct) && !down(m.changePct)">{{ arrow(m.changePct) }} {{ m.changePct | pct }}</span>
                </span>
              </li>
            } @empty { <li class="py-2 text-text-muted">No IBJA rates yet.</li> }
          </ul>
          @if (d.metals.length) { <p class="text-[11px] text-text-faint mt-2">IBJA {{ d.metals[0].session.toUpperCase() }} rate · {{ d.metals[0].date | date: 'd MMM' }}</p> }
        </section>

        <!-- Global -->
        <section class="card p-4">
          <div class="h2"><span class="card-title"><span class="chip-icon"><i class="pi pi-globe"></i></span>Global cues</span></div>
          <ul class="divide-y divide-divider text-sm">
            @for (g of d.global; track g.symbol) {
              <li class="py-2 flex justify-between gap-3">
                <span>{{ g.label }}</span>
                <span class="text-right price font-semibold">{{ g.close | num }}
                  <span class="block text-xs" [class.text-gain]="up(g.changePct)" [class.text-loss]="down(g.changePct)"
                        [class.text-text-muted]="!up(g.changePct) && !down(g.changePct)">{{ arrow(g.changePct) }} {{ g.changePct | pct }}</span>
                </span>
              </li>
            } @empty { <li class="py-2 text-text-muted">No data yet.</li> }
          </ul>
        </section>

        <!-- FII / DII -->
        <section class="card p-4">
          <div class="h2"><span class="card-title"><span class="chip-icon"><i class="pi pi-building-columns"></i></span>FII / DII (₹ cr)</span>
            @if (d.fiiDii.latest; as f) { <span class="text-xs text-text-muted">{{ f.tradeDate | date: 'd MMM' }}</span> }
          </div>
          @if (d.fiiDii.latest; as f) {
            <div class="grid grid-cols-2 gap-3 text-sm mb-2">
              <div><div class="text-xs text-text-muted">FII net</div><div class="price font-semibold" [class.text-gain]="up(f.fiiNet)" [class.text-loss]="down(f.fiiNet)">{{ arrow(f.fiiNet) }} {{ signed(f.fiiNet) }}</div></div>
              <div><div class="text-xs text-text-muted">DII net</div><div class="price font-semibold" [class.text-gain]="up(f.diiNet)" [class.text-loss]="down(f.diiNet)">{{ arrow(f.diiNet) }} {{ signed(f.diiNet) }}</div></div>
            </div>
            @if (d.fiiDii.series.length > 1) {
              <app-ts-chart [series]="fiiSeries()" [height]="140" />
              <p class="text-[11px] text-text-faint mt-1">Bars: FII net (green buy / red sell) · line: DII net</p>
            } @else {
              <p class="text-[11px] text-text-faint">The 10-day chart fills in as the daily job runs.</p>
            }
          } @else { <p class="text-sm text-text-muted">No FII/DII data yet.</p> }
        </section>
      </div>

      <!-- Movers -->
      <div class="stagger grid gap-4 md:grid-cols-2 2xl:grid-cols-4 mb-4">
        @for (box of moverBoxes(); track box.title) {
          <section class="card p-4">
            <div class="h2"><span class="card-title"><span class="chip-icon"><i [class]="box.icon"></i></span>{{ box.title }}</span><span class="text-xs text-text-muted">{{ box.sub }}</span></div>
            <table class="w-full text-sm">
              <tbody>
                @for (m of box.rows; track m.symbol) {
                  <tr class="border-t border-divider" [appRowLink]="['/company', m.symbol]">
                    <td class="py-1.5 pr-2 max-w-0 w-full">
                      <a [routerLink]="['/company', m.symbol]" class="block truncate font-semibold text-text hover:text-accent-text" [title]="m.symbol">{{ m.symbol }}</a>
                      <span class="block text-xs text-text-muted truncate">{{ m.name }}</span>
                    </td>
                    <td class="py-1.5 px-2 text-right price whitespace-nowrap">{{ m.close | inr }}</td>
                    <td class="py-1.5 pl-2 text-right price font-semibold whitespace-nowrap" [class.text-gain]="up(m.changePct)" [class.text-loss]="down(m.changePct)"
                        [appFlash]="m.changePct">{{ arrow(m.changePct) }} {{ m.changePct | pct }}</td>
                  </tr>
                } @empty { <tr><td class="py-2 text-text-muted">None today.</td></tr> }
              </tbody>
            </table>
          </section>
        }
      </div>

      <!-- Sector heat map -->
      <section class="card p-4 mb-4 fade-up">
        <div class="h2"><span class="card-title"><span class="chip-icon"><i class="pi pi-th-large"></i></span>Sectors (Nifty 500, avg day change)</span>
          @if (d.breadth; as b) { <span class="text-xs text-text-muted">All NSE stocks: {{ b.advances }} ▲ · {{ b.declines }} ▼</span> }
        </div>
        <div class="stagger grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-5 2xl:grid-cols-8 gap-2">
          @for (s of sectorTiles(); track s.sector) {
            <div class="rounded-control p-2 text-xs" [style.background]="s.bg" [style.color]="s.fg">
              <div class="font-semibold truncate" [title]="s.sector">{{ s.sector }}</div>
              <div class="price text-sm font-bold">{{ arrow(s.avgChangePct) }} {{ s.avgChangePct | pct }}</div>
              <div class="opacity-80 price">{{ s.advances }}▲ {{ s.declines }}▼ · {{ s.stocks }}</div>
            </div>
          } @empty { <p class="text-sm text-text-muted">No sector data yet.</p> }
        </div>
      </section>

      <p class="text-xs text-text-faint mb-6">EOD data for {{ d.tradeDate | date: 'EEE d MMM y' }} (NSE bhavcopy). Movers: {{ d.moversUniverse }}.</p>
    } @else if (!error()) {
      <div class="space-y-4 mb-6">
        <app-skeleton variant="tiles" [count]="7" />
        <app-skeleton variant="cards" [count]="3" />
      </div>
    }

    <section class="card p-4">
      <div class="h2"><span class="card-title"><span class="chip-icon"><i class="pi pi-server"></i></span>System status</span></div>
      @if (jobsError()) { <p class="banner-warn"><i class="pi pi-exclamation-triangle mr-1"></i>{{ jobsError() }}</p> }
      <ul class="text-sm grid md:grid-cols-2 2xl:grid-cols-3 gap-x-8">
        @for (j of jobs(); track j.jobName + j.runner) {
          <li class="py-2 flex justify-between items-center gap-4 border-b border-divider min-w-0">
            <span class="truncate">{{ j.jobName }} <span class="text-text-faint">({{ j.runner }})</span></span>
            <span class="whitespace-nowrap flex items-center gap-2 text-xs">
              @switch (j.status) {
                @case ('ok') { <span class="tag"><i class="pi pi-check text-[10px]"></i>ok</span> }
                @case ('failed') { <span class="text-loss font-semibold" [title]="j.error ?? ''"><i class="pi pi-times-circle mr-1"></i>failed</span> }
                @default { <span class="text-text-muted font-semibold">{{ j.status }}</span> }
              }
              <span class="text-text-muted price">{{ j.startedAt | date: 'd MMM, HH:mm' }}</span>
            </span>
          </li>
        } @empty { <li class="py-2 text-text-muted">No job runs yet.</li> }
      </ul>
    </section>
  `,
  styles: [`
    .h2 { margin-bottom: 0.75rem; display: flex; justify-content: space-between; align-items: center; gap: .5rem; }
  `],
})
export class Dashboard implements OnInit {
  private api = inject(ApiService);
  private theme = inject(ThemeService);
  d = signal<DashboardData | null>(null);
  error = signal<string | null>(null);
  jobs = signal<JobRun[]>([]);
  jobsError = signal<string | null>(null);

  moverBoxes = computed(() => {
    const d = this.d();
    if (!d) return [];
    const b = d.breadth;
    return [
      { title: 'Top gainers', icon: 'pi pi-arrow-up-right', sub: d.moversUniverse, rows: d.gainers },
      { title: 'Top losers', icon: 'pi pi-arrow-down-right', sub: d.moversUniverse, rows: d.losers },
      { title: '52-week highs', icon: 'pi pi-angle-double-up', sub: b ? `${b.highs} stocks` : '', rows: d.highs52w },
      { title: '52-week lows', icon: 'pi pi-angle-double-down', sub: b ? `${b.lows} stocks` : '', rows: d.lows52w },
    ] as { title: string; icon: string; sub: string; rows: Mover[] }[];
  });

  /** Slim ticker: Nifty, Sensex, Bank Nifty, VIX, gold, silver, USD/INR (whatever exists). */
  ticker = computed(() => {
    const d = this.d();
    if (!d) return [];
    const want = ['NIFTY50', 'SENSEX', 'BANKNIFTY', 'INDIAVIX'];
    const picked = want.map((c) => d.indices.find((i) => i.code === c)).filter((i) => !!i);
    const idx = picked.length ? picked : d.indices;
    const items: { label: string; value: string; pct: number | null }[] = idx.map((i) => ({
      label: i.code === 'INDIAVIX' ? 'India VIX' : i.name, value: this.fmt(n(i.value) ?? NaN), pct: n(i.changePct),
    }));
    for (const m of d.metals) items.push({ label: m.label, value: '₹' + this.fmt0(n(m.rate) ?? NaN), pct: n(m.changePct) });
    const fx = d.global.find((g) => g.symbol === 'INR=X' || /USD\/?INR/i.test(g.label));
    if (fx) items.push({ label: 'USD/INR', value: this.fmt(n(fx.close) ?? NaN), pct: n(fx.changePct) });
    return items;
  });

  /** Sector heat tiles: gain/loss tint by intensity; recomputed on theme change. */
  sectorTiles = computed(() => {
    const dark = this.theme.resolved() === 'dark';
    const t = readChartTheme();
    return (this.d()?.sectors ?? []).map((s) => {
      const x = Math.max(-3, Math.min(3, n(s.avgChangePct) ?? 0));
      const k = Math.abs(x) / 3;
      // Tint caps keep --text at 4.5:1+ on every tile (dark: light text on dim tints; past ~45% the bright
      // green tint has no text colour that passes, so it stops there).
      const a = 0.1 + k * (dark ? 0.35 : 0.55);
      return {
        ...s,
        bg: withAlpha(x >= 0 ? t.gain : t.loss, a),
        fg: 'var(--text)',
      };
    });
  });

  /** FII net as gain/loss bars (it is a buy/sell flow), DII net as a teal line. */
  fiiSeries = computed<TsSeries[]>(() => {
    this.theme.resolved();
    const t = readChartTheme();
    const s = this.d()?.fiiDii.series ?? [];
    return [
      {
        name: 'FII', type: 'histogram', color: t.gain,
        data: s.map((r) => {
          const x = n(r.fiiNet) ?? 0;
          return { time: r.tradeDate.slice(0, 10), value: x, color: withAlpha(x >= 0 ? t.gain : t.loss, 0.75) };
        }),
      },
      { name: 'DII', type: 'line', color: '--secondary', data: s.map((r) => ({ time: r.tradeDate.slice(0, 10), value: n(r.diiNet) ?? 0 })) },
    ];
  });

  ngOnInit() {
    this.api.get<DashboardData>('/api/dashboard').subscribe({
      next: (r) => this.d.set(r),
      error: () => this.error.set('Could not load market data (is the API running?)'),
    });
    this.api.get<{ jobs: JobRun[] }>('/api/system/heartbeat').subscribe({
      next: (r) => this.jobs.set(r.jobs ?? []),
      error: () => this.jobsError.set('Could not reach the API (is `make api` running?)'),
    });
  }

  private nf = new Intl.NumberFormat('en-IN', { maximumFractionDigits: 2 });
  private nf0 = new Intl.NumberFormat('en-IN', { maximumFractionDigits: 0 });
  fmt = (x: number) => (Number.isFinite(x) ? this.nf.format(x) : '—');
  fmt0 = (x: number) => (Number.isFinite(x) ? this.nf0.format(x) : '—');
  isSilver = (metal: string) => metal.toLowerCase().startsWith('silver');
  arrow(v: unknown) {
    const x = n(v as string) ?? 0;
    return x > 0 ? '▲' : x < 0 ? '▼' : '';
  }

  up = (v: unknown) => (n(v as string) ?? 0) > 0;
  down = (v: unknown) => (n(v as string) ?? 0) < 0;
  signed(v: unknown) {
    const x = n(v as string);
    if (x === null) return '—';
    return (x > 0 ? '+' : '') + new Intl.NumberFormat('en-IN', { maximumFractionDigits: 2 }).format(x);
  }
}
