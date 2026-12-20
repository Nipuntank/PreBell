import { DatePipe, NgTemplateOutlet } from '@angular/common';
import { Component, DestroyRef, effect, inject, signal, untracked } from '@angular/core';
import { RouterLink } from '@angular/router';
import { Carousel, CarouselSlide } from '../../shared/carousel';
import { timeAgo } from '../../shared/format';
import { directionTone } from '../../shared/tone';
import { NewsService } from '../news/news.service';
import { P4Item, SOURCE_LABEL } from '../news/news.types';

type Feed = 'all' | 'mine';
const STORIES = 10;
const REFRESH_MS = 5 * 60_000;

/** True for stories with an AI impact analysis or importance ≥ 4. */
export function isTopStory(it: P4Item): boolean {
  return it.impacts.length > 0 || (it.importance ?? 0) >= 4;
}

/** News articles only (no filings), analysed / important ones first, then newest; at most `limit`. */
export function rankStories(items: readonly P4Item[], limit = STORIES): P4Item[] {
  const t = (it: P4Item) => new Date(it.publishedAt).getTime() || 0;
  return items
    .filter((it) => it.kind !== 'filing')
    .sort((a, b) => Number(isTopStory(b)) - Number(isTopStory(a)) || t(b) - t(a))
    .slice(0, limit);
}

/**
 * Dashboard "Top stories": the latest market (or my-stocks) news as a one-story-at-a-time banner
 * (`<app-carousel>`): source · time · companies · impact badge, headline, 2-line gist. The slide opens the article;
 * a company chip opens its page. Refreshes every 5 min and keeps the story on screen in place.
 */
@Component({
  selector: 'app-news-carousel',
  imports: [DatePipe, NgTemplateOutlet, RouterLink, Carousel, CarouselSlide],
  template: `
    <ng-template #head>
      <div class="flex flex-wrap items-center gap-x-3 gap-y-1.5 min-w-0">
        <h2 id="ts-title" class="card-title"><span class="chip-icon"><i class="pi pi-megaphone"></i></span>Top stories</h2>
        <div class="seg" role="group" aria-label="News feed">
          <button type="button" [attr.aria-pressed]="feed() === 'all'" (click)="pick('all')">Market</button>
          <button type="button" [attr.aria-pressed]="feed() === 'mine'" (click)="pick('mine')">My stocks</button>
        </div>
        <a routerLink="/news" [queryParams]="{ filter: feed() }" class="link text-xs ml-auto whitespace-nowrap">View all news <i class="pi pi-arrow-right text-[10px]"></i></a>
      </div>
    </ng-template>

    <section class="card p-4 mb-4 fade-up" aria-labelledby="ts-title">
      @if (loading() && !stories().length) {
        <div class="ts-bar mb-2"><ng-container *ngTemplateOutlet="head" /></div>
        <div class="ts-slide space-y-2.5" aria-busy="true">
          <span class="sr-only">Loading…</span>
          <span class="skeleton h-3 w-1/3"></span>
          <span class="skeleton h-4 w-11/12"></span>
          <span class="skeleton h-4 w-3/4"></span>
          <span class="skeleton h-3 w-full"></span>
          <span class="skeleton h-3 w-2/3"></span>
        </div>
        <div class="h-0.5 mt-2"></div>
      } @else if (error()) {
        <div class="ts-bar mb-2"><ng-container *ngTemplateOutlet="head" /></div>
        <p class="banner-warn text-xs" role="status"><i class="pi pi-exclamation-triangle mr-1"></i>{{ error() }}</p>
      } @else if (!stories().length) {
        <div class="ts-bar mb-2"><ng-container *ngTemplateOutlet="head" /></div>
        <p class="text-sm text-text-muted">{{ feed() === 'mine' ? 'No news on your stocks yet.' : 'No news yet.' }}
          <a routerLink="/news" class="link text-xs ml-1">Open News <i class="pi pi-arrow-right text-[10px]"></i></a></p>
      } @else {
        <app-carousel [items]="stories()" [(index)]="index" [interval]="6000" ariaLabel="Top stories" [itemKey]="key">
          <div carouselHead class="ts-bar"><ng-container *ngTemplateOutlet="head" /></div>
          <ng-template appCarouselSlide [appCarouselSlideOf]="stories()" let-it>
            <article class="ts-slide relative">
              <div class="flex items-center gap-2 h-5 text-xs text-text-muted whitespace-nowrap overflow-hidden">
                <span class="font-semibold text-text truncate max-w-[40%]">{{ it.publisher || source(it.source) }}</span>
                <span aria-hidden="true">·</span>
                <time class="shrink-0" [attr.datetime]="it.publishedAt" [title]="it.publishedAt | date: 'd MMM y, h:mm a'">{{ ago(it.publishedAt) }}</time>
                @if (it.impacts[0]; as c) {
                  <span class="shrink-0 inline-flex items-center gap-1 px-2 leading-[18px] rounded-full border font-semibold" [class]="tone(c.direction)"
                        [title]="c.symbol + ': ' + c.direction + ' impact, ' + c.size + ' (confidence ' + c.confidence + ')'">
                    {{ c.direction === 'positive' ? '📈' : c.direction === 'negative' ? '📉' : '◆' }} {{ c.size }}</span>
                } @else if ((it.importance ?? 0) >= 4) {
                  <span class="shrink-0 px-1.5 rounded bg-warn-bg text-warn-text font-semibold">★ important</span>
                }
                @for (co of it.companies.slice(0, 3); track co.instrumentId) {
                  <a [routerLink]="['/company', co.symbol]" class="relative z-[2] shrink-0 px-1.5 leading-[18px] rounded border no-underline"
                     [class]="co.held ? 'border-accent/50 bg-accent-soft text-accent-text' : 'border-border text-text-muted hover:text-text'"
                     [title]="co.name + (co.held ? ' · you hold it' : '')">{{ co.symbol }}</a>
                }
              </div>
              <h3 class="mt-1 text-[15px] font-semibold leading-5 text-text line-clamp-2">
                @if (it.url) {
                  <a [href]="it.url" target="_blank" rel="noopener noreferrer" class="ts-link">{{ it.title }}<span class="sr-only"> (opens in a new tab)</span></a>
                } @else if (it.companies[0]; as co) {
                  <a [routerLink]="['/company', co.symbol]" class="ts-link">{{ it.title }}</a>
                } @else {
                  <a routerLink="/news" class="ts-link">{{ it.title }}</a>
                }
              </h3>
              @if (it.gist) {
                <p class="mt-1 text-[13px] leading-[18px] text-text-muted line-clamp-2">
                  @if (it.gistSource === 'ai') { <span class="inline-flex items-center gap-1 text-[10px] font-semibold uppercase tracking-wide text-secondary mr-1"><i class="pi pi-sparkles text-[9px]"></i>AI</span> }
                  {{ it.gist }}</p>
              }
            </article>
          </ng-template>
        </app-carousel>
      }
    </section>
  `,
  styles: [`
    /* Same height in every state and on every slide: meta row + 2-line headline + 2-line gist. */
    .ts-slide { min-height: 104px; }
    .ts-bar { min-height: 28px; display: flex; align-items: center; }
    .ts-bar > * { flex: 1 1 auto; }
    /* The headline link covers the whole slide; company chips sit above it. */
    .ts-link { color: inherit; text-decoration: none; }
    .ts-link::after { content: ''; position: absolute; inset: 0; z-index: 1; border-radius: var(--radius-control); }
    .ts-slide:hover .ts-link { color: var(--accent-text); }
    .ts-link:focus-visible { outline: none; }
    .ts-link:focus-visible::after { outline: 2px solid var(--accent); outline-offset: 2px; }
  `],
})
export class NewsCarousel {
  private svc = inject(NewsService);
  feed = signal<Feed>('all');
  stories = signal<P4Item[]>([]);
  index = signal(0);
  loading = signal(true);
  error = signal<string | null>(null);
  readonly key = (it: P4Item) => it.kind + it.id;
  readonly tone = directionTone;
  readonly ago = timeAgo;

  constructor() {
    effect(() => {
      const f = this.feed();
      untracked(() => this.load(f));
    });
    const timer = setInterval(() => this.load(this.feed(), true), REFRESH_MS);
    inject(DestroyRef).onDestroy(() => clearInterval(timer));
  }

  source(s: string): string {
    return SOURCE_LABEL[s] ?? s;
  }

  pick(f: Feed): void {
    if (f !== this.feed()) this.feed.set(f);
  }

  /** `quiet`: background refresh — keep the current story on screen (by id) instead of jumping back to slide 1. */
  private load(feed: Feed, quiet = false): void {
    if (!quiet) { this.loading.set(true); this.stories.set([]); this.index.set(0); this.error.set(null); }
    this.svc.feed({ filter: feed, limit: '40' }).subscribe({
      next: (p) => {
        if (feed !== this.feed()) return;
        const cur = this.stories()[this.index()];
        const next = rankStories(p.items);
        const at = cur ? next.findIndex((s) => this.key(s) === this.key(cur)) : -1;
        this.stories.set(next);
        this.index.set(at >= 0 ? at : Math.min(this.index(), Math.max(0, next.length - 1)));
        this.error.set(null);
        this.loading.set(false);
      },
      error: () => {
        if (feed !== this.feed()) return;
        this.loading.set(false);
        // A failed background refresh keeps the stories already on screen.
        if (!quiet || !this.stories().length) this.error.set('Could not load news.');
      },
    });
  }
}
