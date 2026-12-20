import { DatePipe } from '@angular/common';
import { Component, input, signal } from '@angular/core';
import { RouterLink } from '@angular/router';
import { ImpactChips } from './impact-chips';
import { timeAgo } from '../../shared/format';
import { directionTone } from '../../shared/tone';
import { P4ImpactChip, P4Item, SOURCE_LABEL } from './news.types';

const HORIZON_SHORT: Record<string, string> = { today: 'today', next_session: 'tomorrow', weeks: 'weeks', long_term: 'long term' };

/**
 * News / filing cards (News page, company News tab): source · time ago · event · impact badge, headline,
 * a 2–3 line gist (AI impact summary → feed description → filing text), company chips, "Read article",
 * and an expandable "Why it matters" with the AI analysis when one exists.
 */
@Component({
  selector: 'app-news-list',
  imports: [DatePipe, RouterLink, ImpactChips],
  template: `
    <ul class="divide-y divide-divider">
      @for (it of items(); track it.kind + it.id) {
        <li class="py-4 fade-up">
          <div class="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-text-muted mb-1.5">
            <span class="font-semibold" [class.text-secondary]="it.kind === 'filing'" [class.text-text]="it.kind !== 'filing'">
              {{ it.kind === 'filing' ? it.source + ' filing' : (it.publisher || source(it.source)) }}</span>
            <span aria-hidden="true">·</span>
            <time [attr.datetime]="it.publishedAt" [title]="it.publishedAt | date: 'd MMM y, h:mm a'">{{ ago(it.publishedAt) }}</time>
            @if (it.eventType && it.eventType !== 'other' && it.eventLabel) { <span class="tag">{{ it.eventLabel }}</span> }
            @if ((it.importance ?? 0) >= 4) { <span class="px-1.5 rounded bg-warn-bg text-warn-text font-semibold">★ important</span> }
            @for (c of badges(it); track c.id) {
              <span class="inline-flex items-center gap-1 px-2 py-0.5 rounded-full border font-semibold" [class]="tone(c.direction)"
                    [title]="c.symbol + ': ' + c.direction + ' impact, ' + c.size + ', ' + horizon(c.horizon) + ' (confidence ' + c.confidence + ')'">
                {{ c.direction === 'positive' ? '📈' : c.direction === 'negative' ? '📉' : '◆' }}
                @if (showCompanies() && it.impacts.length > 1) { {{ c.symbol }} } {{ c.size }} · {{ horizon(c.horizon) }}</span>
            }
          </div>

          <h3 class="text-sm font-semibold leading-snug text-text">
            @if (it.url) { <a [href]="it.url" target="_blank" rel="noopener noreferrer" class="hover:text-accent-text">{{ it.title }}</a> }
            @else { {{ it.title }} }
          </h3>

          @if (it.gist) {
            <p class="text-sm text-text-muted mt-1 line-clamp-3" [title]="it.gist">
              @if (it.gistSource === 'ai') { <span class="inline-flex items-center gap-1 text-[10px] font-semibold uppercase tracking-wide text-secondary mr-1"><i class="pi pi-sparkles text-[9px]"></i>AI</span> }
              {{ it.gist }}</p>
          }

          <div class="flex flex-wrap items-center gap-x-3 gap-y-1.5 mt-2">
            @if (showCompanies() && it.companies.length) {
              <div class="flex flex-wrap gap-1">
                @for (c of it.companies; track c.instrumentId) {
                  <a [routerLink]="['/company', c.symbol]" class="text-xs px-1.5 py-0.5 rounded border no-underline"
                     [class]="c.held ? 'border-accent/50 bg-accent-soft text-accent-text' : c.starred ? 'border-warn-border bg-warn-bg text-warn-text' : 'border-border text-text-muted hover:text-text'"
                     [title]="c.name + (c.held ? ' · you hold it' : c.starred ? ' · starred' : '')">{{ c.symbol }}</a>
                }
              </div>
            }
            @if (hasWhy(it)) {
              <button type="button" class="link text-xs" (click)="toggle(it)" [attr.aria-expanded]="isOpen(it)" [attr.aria-controls]="'why-' + it.kind + it.id">
                <i class="pi text-[10px] mr-0.5" [class.pi-chevron-down]="!isOpen(it)" [class.pi-chevron-up]="isOpen(it)"></i>Why it matters</button>
            }
            @if (it.url) {
              <a [href]="it.url" target="_blank" rel="noopener noreferrer" class="link text-xs">{{ it.kind === 'filing' ? 'Open filing' : 'Read article' }} <i class="pi pi-external-link text-[9px]"></i></a>
            }
          </div>

          @if (isOpen(it)) {
            <div [id]="'why-' + it.kind + it.id" class="mt-3 rounded-control bg-surface-muted/70 p-3 text-sm pop-in-top">
              @for (c of it.impacts; track c.id) {
                <div class="mb-3 last:mb-0">
                  <app-impact-chips [impacts]="[c]" [showSymbol]="true" />
                  @if (c.summary && c.summary !== it.gist) { <p class="mt-1.5 text-text">{{ c.summary }}</p> }
                  @if (c.why?.length) {
                    <ul class="list-disc pl-5 mt-1.5 space-y-0.5 text-text">@for (w of c.why; track $index) { <li>{{ w }}</li> }</ul>
                  }
                  @if (c.alreadyPricedIn) { <p class="mt-1.5 text-xs"><span class="text-text-muted">Priced in?</span> {{ c.alreadyPricedIn }}</p> }
                  @if (c.watchNext) { <p class="mt-1 text-xs"><span class="text-text-muted">Watch next:</span> {{ c.watchNext }}</p> }
                  <a [routerLink]="['/news/impact', c.id]" class="link text-xs mt-1 inline-block">Full analysis →</a>
                </div>
              }
            </div>
          }
        </li>
      } @empty {
        <li class="py-6 text-sm text-text-muted">{{ empty() }}</li>
      }
    </ul>
  `,
})
export class NewsList {
  items = input.required<P4Item[]>();
  showCompanies = input(true);
  empty = input('No news yet.');
  private open = signal<Set<string>>(new Set());
  tone = directionTone;
  ago = timeAgo;

  source(s: string): string {
    return SOURCE_LABEL[s] ?? s;
  }
  horizon(h: string): string {
    return HORIZON_SHORT[h] ?? h;
  }
  /** One badge per company analysed (first two). */
  badges(it: P4Item): P4ImpactChip[] {
    return it.impacts.slice(0, 2);
  }
  hasWhy(it: P4Item): boolean {
    return it.impacts.some((c) => !!(c.why?.length || c.summary || c.watchNext || c.alreadyPricedIn));
  }
  isOpen(it: P4Item): boolean {
    return this.open().has(it.kind + it.id);
  }
  toggle(it: P4Item): void {
    const k = it.kind + it.id;
    this.open.update((s) => {
      const n = new Set(s);
      if (n.has(k)) n.delete(k); else n.add(k);
      return n;
    });
  }
}
