import { DatePipe, JsonPipe, KeyValuePipe } from '@angular/common';
import { Component, inject, OnInit, signal } from '@angular/core';
import { ActivatedRoute, RouterLink } from '@angular/router';
import { Skeleton } from '../../shared/skeleton';
import { InrPipe, PctPipe } from '../../shared/format.pipes';
import { directionArrow, directionTone } from '../../shared/tone';
import { HORIZON_LABEL, P4ImpactDetail, SIZE_LABEL, SOURCE_LABEL } from './news.types';
import { NewsService } from './news.service';
import { ErrorBanner } from '../../shared/error-banner';
import { CardHeader } from '../../shared/card-header';

const ACTION_LABEL: Record<string, string> = {
  no_action: 'No action', review: 'Review', consider_adding: 'Consider adding', consider_trimming: 'Consider trimming',
};

/** /news/impact/:id — one AI impact analysis (§11.2) with the context it saw and the next-day accuracy check. */
@Component({
  selector: 'app-impact-detail',
  imports: [DatePipe, JsonPipe, KeyValuePipe, RouterLink, InrPipe, PctPipe, Skeleton, ErrorBanner, CardHeader],
  template: `
    <div class="w-full">
      <a routerLink="/news" class="link text-sm">← News</a>
      <app-error-banner class="mt-4" [message]="error()" />
      @if (d(); as x) {
        <h1 class="text-2xl font-bold tracking-tight mt-2 fade-up">
          <a [routerLink]="['/company', x.symbol]" class="hover:underline">{{ x.symbol }}</a>
          <span class="text-text-muted font-normal text-base"> · {{ x.name }}</span></h1>
        @if (x.item; as it) {
          <p class="mt-2 text-sm">
            @if (it.url) { <a [href]="it.url" target="_blank" rel="noopener noreferrer" class="hover:underline">{{ it.title }}</a> } @else { {{ it.title }} }
          </p>
          <p class="text-xs text-text-muted">{{ it.kind === 'filing' ? it.source + ' filing' : (it.publisher || source(it.source)) }}
            · {{ it.publishedAt | date: 'd MMM y, HH:mm' }} @if (x.eventLabel) { · {{ x.eventLabel }} }</p>
        }

        <section class="card p-4 mt-4 fade-up" style="--i: 1">
          <app-card-header class="mb-3" icon="pi pi-sparkles">AI impact</app-card-header>
          <div class="flex flex-wrap gap-2 items-center">
            <span class="px-3 py-1 rounded-full border text-sm font-semibold" [class]="tone(x.direction)">{{ arrow(x.direction) }} {{ x.direction }}</span>
            <span class="px-3 py-1 rounded-full border border-border text-sm">{{ size[x.size] }}</span>
            <span class="px-3 py-1 rounded-full border border-border text-sm">{{ horizon[x.horizon] }}</span>
            <span class="px-3 py-1 rounded-full border border-border text-sm" [attr.title]="x.score ? 'AI said ' + x.confidence : null">confidence {{ x.score ? x.score.value + '/100' : x.confidence }}</span>
            @if (x.actionHint) { <span class="px-3 py-1 rounded-full bg-accent-soft text-accent-text font-semibold text-sm">{{ action(x.actionHint) }}</span> }
          </div>
          @if (x.score) { <p class="text-xs text-text-muted mt-2">Confidence score: {{ x.score.why }}</p> }
          @if (x.summary) { <p class="text-sm mt-3">{{ x.summary }}</p> }
          <ul class="list-disc pl-5 text-sm mt-3 space-y-1">@for (w of x.why; track $index) { <li>{{ w }}</li> }</ul>
          @if (x.alreadyPricedIn) { <p class="text-sm mt-3"><span class="text-xs text-text-muted">Already priced in:</span> {{ x.alreadyPricedIn }}</p> }
          @if (x.watchNext) { <p class="text-sm mt-1"><span class="text-xs text-text-muted">Watch next:</span> {{ x.watchNext }}</p> }
          @if (x.priceAtNews !== null) { <p class="text-xs text-text-muted mt-3">Price when the news came out: <span class="price">{{ x.priceAtNews | inr }}</span></p> }
          <p class="text-xs text-text-faint mt-3">AI estimate ({{ x.model }}), {{ x.createdAt | date: 'd MMM y, HH:mm' }}. Not a forecast guarantee —
            see the <a routerLink="/news/scorecard" class="link">scorecard</a> for how reliable it has been.</p>
        </section>

        <section class="card p-4 mt-4 fade-up" style="--i: 2">
          <app-card-header class="mb-2" icon="pi pi-check-square">Next-session check</app-card-header>
          @if (x.check; as c) {
            <p class="text-sm">{{ c.checkDate | date: 'd MMM y' }}: stock <span class="price">{{ c.stockReturnPct | pct }}</span>, NIFTY 50 <span class="price">{{ c.indexReturnPct | pct }}</span>,
              excess <strong class="price" [class.text-gain]="(c.excessReturnPct ?? 0) > 0" [class.text-loss]="(c.excessReturnPct ?? 0) < 0">{{ c.excessReturnPct | pct }}</strong>
              — direction @if (c.directionCorrect === null) { not scored (mixed) } @else if (c.directionCorrect) { <span class="text-secondary font-semibold">✓ correct</span> } @else { <span class="text-loss font-semibold">✗ wrong</span> }</p>
          } @else { <p class="text-sm text-text-muted">Checked after the next session closes (job runs ~4:15 pm IST).</p> }
        </section>

        <details class="mt-4 text-xs text-text-muted">
          <summary class="cursor-pointer">Context the analyst saw</summary>
          <table class="mt-2">
            @for (kv of x.context | keyvalue; track kv.key) {
              <tr><td class="pr-4 py-0.5 align-top text-text-muted">{{ kv.key }}</td>
                <td class="font-mono whitespace-pre-wrap break-all">{{ isObj(kv.value) ? (kv.value | json) : kv.value }}</td></tr>
            }
          </table>
        </details>
      } @else if (!error()) { <div class="mt-4"><app-skeleton variant="cards" [count]="2" /></div> }
    </div>
  `,
})
export class ImpactDetail implements OnInit {
  private svc = inject(NewsService);
  private route = inject(ActivatedRoute);
  d = signal<P4ImpactDetail | null>(null);
  error = signal<string | null>(null);
  size = SIZE_LABEL;
  horizon = HORIZON_LABEL;
  tone = directionTone;
  arrow = directionArrow;

  ngOnInit(): void {
    this.route.paramMap.subscribe((p) => {
      this.d.set(null);
      this.svc.impact(p.get('id')).subscribe({
        next: (x) => this.d.set(x),
        error: (e) => this.error.set(e?.status === 404 ? 'Impact analysis not found.' : 'Could not load the analysis.'),
      });
    });
  }
  action(a: string): string {
    return ACTION_LABEL[a] ?? a;
  }
  source(s: string): string {
    return SOURCE_LABEL[s] ?? s;
  }
  isObj(v: unknown): boolean {
    return typeof v === 'object' && v !== null;
  }
}
