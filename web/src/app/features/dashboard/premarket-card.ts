import { DatePipe } from '@angular/common';
import { Component, inject, OnInit, signal } from '@angular/core';
import { RouterLink } from '@angular/router';
import { RowLink } from '../../shared/row-link';
import { ApiService } from '../../core/api.service';
import { NumPipe, PctPipe } from '../../shared/format.pipes';
import { Skeleton } from '../../shared/skeleton';
import { MaskPipe } from '../../shared/privacy';

/** GET /api/premarket/today (api/internal/premarket/view.go). */
export interface PremarketLevel { key: string; label: string; value: number }
export interface PremarketStock {
  symbol: string; name?: string; call: 'buy' | 'watch' | 'avoid'; why: string;
  newsRef?: string; newsKind?: 'news' | 'filing'; newsId?: number; newsTitle?: string; newsUrl?: string;
}
export interface PremarketOutlook {
  tradeDate: string;
  mood: 'positive' | 'negative' | 'flat';
  moodWhy: string;
  drivers: string[];
  nifty?: { lastClose: number; lastDate: string; changePct?: number; trend: string; support: PremarketLevel[]; resistance: PremarketLevel[]; note?: string };
  global: { symbol: string; label: string; close: number; changePct?: number; date: string }[];
  sectors: { sector: string; view: 'positive' | 'negative' | 'watch'; why: string }[];
  stocks: PremarketStock[];
  disclaimer: string;
}
export interface PremarketView {
  status: 'ready' | 'not_generated' | 'failed' | 'ai_not_configured';
  aiConfigured: boolean;
  message?: string;
  schedule: string;
  today: string;
  isToday: boolean;
  tradeDate?: string;
  generatedAt?: string;
  model?: string;
  outlook: PremarketOutlook | null;
  portfolio: { text: string; exposed: { symbol: string; weightPct: number; reasons: string[] }[] } | null;
}

const DISCLAIMER = 'Ideas to check, not advice. Signals are not yet validated.';

/** Pre-market outlook card at the top of the Dashboard (Phase 7). */
@Component({
  selector: 'app-premarket-card',
  imports: [DatePipe, RouterLink, NumPipe, PctPipe, Skeleton, RowLink, MaskPipe],
  styles: [`
    .chip { display: inline-block; font-size: 11px; font-weight: 600; padding: 0 .45rem; border-radius: 999px; border: 1px solid; }
    .buy { color: var(--gain); background: var(--gain-soft); border-color: color-mix(in srgb, var(--gain) 35%, transparent); }
    .watch { color: var(--secondary); background: var(--secondary-soft); border-color: color-mix(in srgb, var(--secondary) 35%, transparent); }
    .avoid { color: var(--loss); background: var(--loss-soft); border-color: color-mix(in srgb, var(--loss) 35%, transparent); }
  `],
  template: `
    <section class="card p-4 mb-4 fade-up" aria-labelledby="pm-title">
      <div class="flex flex-wrap items-center justify-between gap-2 mb-3">
        <h2 id="pm-title" class="card-title"><span class="chip-icon"><i class="pi pi-sun"></i></span>Pre-market outlook
          @if (v()?.tradeDate) { <span class="text-xs text-text-muted font-normal">· {{ v()!.tradeDate | date: 'EEE d MMM' }}</span> }
        </h2>
        @if (v()?.generatedAt) { <span class="text-[11px] text-text-faint">Generated {{ v()!.generatedAt | date: 'd MMM, h:mm a' }}</span> }
      </div>

      @if (error()) {
        <p class="text-sm text-text-muted">{{ error() }}</p>
      } @else if (!v()) {
        <app-skeleton [count]="4" />
      } @else {
        @if (v()!.status !== 'ready') {
          <p class="mb-2"
             [class]="v()!.status === 'ai_not_configured' ? 'banner-warn' : 'text-sm rounded-control px-3 py-2 text-text-muted bg-surface-muted border border-border'">
            @if (v()!.status === 'ai_not_configured') { <i class="pi pi-exclamation-triangle mr-1"></i> }
            @switch (v()!.status) {
              @case ('ai_not_configured') { AI not configured — the outlook needs a model API key on the server. }
              @case ('failed') { Today's outlook could not be generated yet (it retries until 9:15 am). }
              @default { Not generated yet — runs 8:40 am on trading days. }
            }
          </p>
          @if (v()!.outlook) { <p class="text-xs text-text-muted mb-2">Showing the last outlook ({{ v()!.tradeDate | date: 'd MMM' }}) for reference.</p> }
        }

        @if (v()!.outlook; as o) {
          <div class="flex flex-wrap items-center gap-2 mb-3">
            <span class="px-2 py-0.5 rounded-full text-sm font-semibold"
                  [class]="o.mood === 'positive' ? 'bg-gain-soft text-gain' : o.mood === 'negative' ? 'bg-loss-soft text-loss' : 'bg-surface-muted text-text'">
              {{ o.mood === 'positive' ? '▲' : o.mood === 'negative' ? '▼' : '◆' }} {{ moodLabel(o.mood) }}</span>
            <span class="text-sm text-text">{{ o.moodWhy }}</span>
          </div>

          <div class="grid gap-4 md:grid-cols-3">
            <div>
              <h3 class="text-[11px] uppercase tracking-wider font-semibold text-text-muted mb-1">Key drivers</h3>
              <ul class="text-sm list-disc pl-4 space-y-1">
                @for (d of o.drivers; track $index) { <li>{{ d }}</li> }
              </ul>
            </div>
            <div>
              <h3 class="text-[11px] uppercase tracking-wider font-semibold text-text-muted mb-1">Nifty 50 levels</h3>
              @if (o.nifty; as n) {
                <p class="text-sm price">Last close {{ n.lastClose | num }}
                  @if (n.changePct !== undefined && n.changePct !== null) {
                    <span class="font-semibold" [class.text-gain]="n.changePct > 0" [class.text-loss]="n.changePct < 0">({{ n.changePct > 0 ? '▲' : n.changePct < 0 ? '▼' : '' }} {{ n.changePct | pct }})</span>
                  }
                  <span class="text-xs text-text-faint">· {{ n.lastDate | date: 'd MMM' }} · trend {{ n.trend }}</span></p>
                <p class="text-sm mt-1"><span class="text-text-muted">Support</span>
                  @for (l of n.support; track l.key) { <span class="price ml-2" [title]="l.label">{{ l.value | num }}</span> } @empty { <span class="ml-2">—</span> }</p>
                <p class="text-sm"><span class="text-text-muted">Resistance</span>
                  @for (l of n.resistance; track l.key) { <span class="price ml-2" [title]="l.label">{{ l.value | num }}</span> } @empty { <span class="ml-2">—</span> }</p>
                @if (n.note) { <p class="text-xs text-text-muted mt-1">{{ n.note }}</p> }
                <p class="text-[11px] text-text-faint mt-1">Levels are computed from recent Nifty highs, lows and pivots.</p>
              } @else { <p class="text-sm text-text-muted">No index data.</p> }
            </div>
            <div>
              <h3 class="text-[11px] uppercase tracking-wider font-semibold text-text-muted mb-1">Sectors to watch</h3>
              <ul class="text-sm space-y-1">
                @for (s of o.sectors; track s.sector) {
                  <li><span class="font-semibold" [class.text-gain]="s.view === 'positive'" [class.text-loss]="s.view === 'negative'">{{ s.view === 'positive' ? '▲ ' : s.view === 'negative' ? '▼ ' : '' }}{{ s.sector }}</span>
                    <span class="text-xs text-text-muted"> ({{ s.view }})</span>
                    @if (s.why) { <span class="block text-xs text-text-muted">{{ s.why }}</span> }</li>
                } @empty { <li class="text-text-muted">None flagged.</li> }
              </ul>
            </div>
          </div>

          <h3 class="text-[11px] uppercase tracking-wider font-semibold text-text-muted mt-4 mb-1">Stocks to watch today</h3>
          <ul class="divide-y divide-divider text-sm">
            @for (s of o.stocks; track s.symbol) {
              <li class="py-2 px-1 -mx-1 rounded-control flex flex-wrap items-start gap-2" [appRowLink]="['/company', s.symbol]">
                <a [routerLink]="['/company', s.symbol]" class="font-semibold text-text hover:text-accent-text min-w-20">{{ s.symbol }}</a>
                <span [class]="'chip ' + s.call">{{ callLabel(s.call) }}</span>
                <span class="flex-1 min-w-48">{{ s.why }}
                  @if (s.newsTitle) {
                    <span class="block text-xs text-text-muted">
                      @if (s.newsUrl) { <a [href]="s.newsUrl" target="_blank" rel="noopener noreferrer" class="hover:underline">{{ s.newsTitle }}</a> }
                      @else { {{ s.newsTitle }} }
                    </span>
                  }
                </span>
              </li>
            } @empty { <li class="py-2 text-text-muted">No stock-specific ideas today.</li> }
          </ul>

          @if (v()!.portfolio; as p) {
            <h3 class="text-[11px] uppercase tracking-wider font-semibold text-text-muted mt-4 mb-1">Your portfolio</h3>
            <p class="text-sm priv">{{ p.text | mask:'prose' }}</p>
          }
        }
        <p class="text-xs text-text-muted mt-3 italic">{{ v()!.outlook?.disclaimer || disclaimer }}</p>
      }
    </section>
  `,
})
export class PremarketCard implements OnInit {
  private api = inject(ApiService);
  v = signal<PremarketView | null>(null);
  error = signal<string | null>(null);
  disclaimer = DISCLAIMER;

  ngOnInit() {
    this.api.get<PremarketView>('/api/premarket/today').subscribe({
      next: (r) => this.v.set(r),
      error: () => this.error.set('Could not load the pre-market outlook.'),
    });
  }

  moodLabel(m: string) {
    return m === 'positive' ? 'Positive' : m === 'negative' ? 'Negative' : 'Flat';
  }
  callLabel(c: string) {
    return c === 'buy' ? 'Buy' : c === 'avoid' ? 'Avoid' : 'Watch';
  }
}
