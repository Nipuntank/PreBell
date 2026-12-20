import { DatePipe } from '@angular/common';
import { Component, computed, inject, OnInit, signal } from '@angular/core';
import { RouterLink } from '@angular/router';
import { CardHeader } from '../../shared/card-header';
import { ErrorBanner } from '../../shared/error-banner';
import { changeClass } from '../../shared/format';
import { InrPipe, PctPipe } from '../../shared/format.pipes';
import { injectClientPager } from '../../shared/pagination';
import { AppPaginator } from '../../shared/paginator';
import { Skeleton } from '../../shared/skeleton';
import { RowLink } from '../../shared/row-link';
import { TONE_PILL } from '../../shared/tone';
import { NewsPick, NewsPicksResponse } from './news.types';
import { NewsService } from './news.service';

/**
 * "News picks" on the News page: market-wide material news turned into Buy / Watch / Avoid ideas, with the move since.
 * The API returns every pick of the period; shown 20 per page (?page=N), grouped Today / Recent within the page.
 */
@Component({
  selector: 'app-news-picks',
  imports: [DatePipe, RouterLink, InrPipe, PctPipe, Skeleton, RowLink, CardHeader, ErrorBanner, AppPaginator],
  template: `
    <section #box id="picks" class="card p-4 mb-4 fade-up" aria-labelledby="picks-title">
      <app-card-header class="mb-2" icon="pi pi-bolt" headingId="picks-title">News picks <span class="text-xs font-normal text-text-muted">· any listed stock, last {{ r()?.days ?? 7 }} days</span>
        @if (overall(); as t) {
          <span actions class="text-xs text-text-muted">Track record (90 d): <span class="price">{{ t.checked }}</span> checked
            @if (t.accuracyPct !== null) { · <span class="price font-semibold text-text">{{ t.accuracyPct }}%</span> right direction } </span>
        }
      </app-card-header>
      @if (r() && !r()!.aiConfigured) {
        <p class="banner-warn text-xs mb-2"><i class="pi pi-exclamation-triangle mr-1"></i>
          AI not configured — news picks start when the server has a model API key.</p>
      }
      @if (error()) { <app-error-banner [message]="error()" /> }
      @else if (!r()) { <app-skeleton [count]="4" /> }
      @else {
        @for (g of groups(); track g.label) {
          <h3 class="text-xs font-semibold uppercase tracking-wide text-text-muted mt-2">{{ g.label }}</h3>
          <ul class="divide-y divide-divider">
            @for (p of g.picks; track p.id) {
              <li class="py-2 px-2 -mx-2 rounded-control text-sm" [appRowLink]="['/company', p.symbol]">
                <div class="flex flex-wrap items-center gap-2">
                  <a [routerLink]="['/company', p.symbol]" class="font-semibold hover:underline">{{ p.symbol }}</a>
                  <span class="inline-block text-[11px] font-semibold px-1.5 rounded-full border" [class]="suggestionTone(p.suggestion)">{{ p.suggestion === 'buy' ? '▲ ' : p.suggestion === 'avoid' ? '▼ ' : '' }}{{ label(p.suggestion) }}</span>
                  <span class="text-xs text-text-muted">{{ p.direction }} · {{ p.size }} · {{ horizon(p.horizon) }} · <span [attr.title]="p.scoreWhy || null">confidence {{ p.score ? p.score + '/100' : p.confidence }}</span></span>
                  <span class="ml-auto text-xs price whitespace-nowrap">
                    {{ p.priceAtPick | inr }} → {{ p.currentPrice | inr }}
                    <span [class]="tone(p.changePct)">{{ p.changePct | pct }}</span>
                    @if (p.favourable === true) { <span class="text-gain" title="Move agrees with the call so far">✓</span> }
                    @if (p.favourable === false) { <span class="text-loss" title="Move goes against the call so far">✗</span> }
                  </span>
                </div>
                <div class="mt-0.5">
                  @if (p.url) { <a [href]="p.url" target="_blank" rel="noopener noreferrer" class="hover:underline">{{ p.title }}</a> }
                  @else { {{ p.title }} }
                  @if (p.eventLabel) { <span class="ml-1 tag">{{ p.eventLabel }}</span> }
                </div>
                @if (p.summary && p.summary !== p.why) { <p class="text-sm text-text-muted mt-1 line-clamp-3">{{ p.summary }}</p> }
                <p class="text-xs mt-1"><span class="font-semibold text-text">Why it's a pick:</span> <span class="text-text-muted">{{ p.why }}</span></p>
                @if (p.url) { <a [href]="p.url" target="_blank" rel="noopener noreferrer" class="link text-xs">Read article <i class="pi pi-external-link text-[9px]"></i></a> }
                <p class="text-[11px] text-text-faint mt-0.5">Picked {{ p.createdAt | date: 'd MMM, h:mm a' }}
                  @if (p.impactId) { · <a [routerLink]="['/news/impact', p.impactId]" class="link font-normal">impact analysis</a> }
                  @if (p.checkDirectionCorrect !== null) { · next session vs Nifty: {{ p.checkExcessReturnPct | pct }} ({{ p.checkDirectionCorrect ? 'right' : 'wrong' }}) }
                </p>
              </li>
            }
          </ul>
        } @empty {
          <p class="text-sm text-text-muted py-2">No picks yet. Material news on liquid stocks shows up here (at most {{ r()!.dailyCap }} analyses a day).</p>
        }
        <app-paginator class="mt-3 pt-3 border-t border-divider" [page]="cp.page()" [total]="cp.total()" [scrollTarget]="box"
                       (pageChange)="cp.go($event)" ariaLabel="News picks pages" />
        <p class="text-xs text-text-muted mt-2 italic">{{ r()!.disclaimer }}</p>
      }
    </section>
  `,
})
export class NewsPicks implements OnInit {
  private svc = inject(NewsService);
  r = signal<NewsPicksResponse | null>(null);
  error = signal<string | null>(null);

  protected readonly cp = injectClientPager(() => this.r()?.picks ?? []);
  protected tone = changeClass;

  overall = computed(() => this.r()?.trackRecord.find((t) => t.key === 'all') ?? null);
  groups = computed(() => {
    const picks = this.cp.rows();
    const today = new Date().toLocaleDateString('en-CA', { timeZone: 'Asia/Kolkata' });
    const out: { label: string; picks: NewsPick[] }[] = [];
    const t = picks.filter((p) => p.pickDate === today);
    const rest = picks.filter((p) => p.pickDate !== today);
    if (t.length) out.push({ label: 'Today', picks: t });
    if (rest.length) out.push({ label: 'Recent', picks: rest });
    return out;
  });

  ngOnInit() {
    this.svc.picks(7).subscribe({
      next: (r) => this.r.set(r),
      error: () => this.error.set('Could not load news picks.'),
    });
  }

  suggestionTone(s: string) {
    return TONE_PILL[s === 'buy' ? 'gain' : s === 'avoid' ? 'loss' : 'warn'];
  }
  label(s: string) {
    return s === 'buy' ? 'Buy' : s === 'avoid' ? 'Avoid' : 'Watch';
  }
  horizon(h: string) {
    return h === 'weeks' ? 'next few weeks' : h;
  }
}
