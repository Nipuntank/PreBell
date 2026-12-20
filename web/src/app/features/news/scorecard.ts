import { DatePipe } from '@angular/common';
import { Component, inject, OnInit, signal } from '@angular/core';
import { RouterLink } from '@angular/router';
import { PctPipe } from '../../shared/format.pipes';
import { P4ScoreRow, P4Scorecard } from './news.types';
import { NewsService } from './news.service';
import { AppTabs } from '../../shared/tabs';
import { newsTabs } from './news-tabs';
import { ErrorBanner } from '../../shared/error-banner';
import { CardHeader } from '../../shared/card-header';
import { PageHeader } from '../../shared/page-header';

/** Impact scorecard (§11.5): % of predictions whose direction matched the next-session move vs NIFTY 50. */
@Component({
  selector: 'app-impact-scorecard',
  imports: [DatePipe, RouterLink, PctPipe, AppTabs, ErrorBanner, CardHeader, PageHeader],
  template: `
    <div class="w-full">
      <app-tabs class="mb-5" [items]="newsTabs" active="scorecard" ariaLabel="News sections" />
      <app-page-header title="Impact scorecard" subtitle="How often the AI news calls got the next-session direction right">
      <div class="seg" role="group" aria-label="Period">
        @for (d of [30, 90, 365]; track d) {
          <button type="button" class="!text-sm !px-3 !py-1" [attr.aria-pressed]="days() === d" (click)="load(d)"><span class="price">{{ d }}</span> days</button>
        }
      </div>
      </app-page-header>
      <p class="text-xs text-text-muted mb-4">Each AI prediction is compared with the stock's next-session return minus NIFTY 50's.
        Positive is correct when the stock beat the index, negative when it lagged, neutral when within ±1%; mixed is not scored.</p>
      <app-error-banner [message]="error()" />
      @if (s(); as x) {
        <section class="card p-4 mb-4 flex flex-wrap gap-8 fade-up">
          <div><div class="text-xs text-text-muted">Direction correct</div>
            <div class="text-2xl font-bold price text-accent-text">{{ x.overall.accuracyPct === null ? '—' : x.overall.accuracyPct + '%' }}</div></div>
          <div><div class="text-xs text-text-muted">Checked</div><div class="text-2xl font-bold price">{{ x.overall.checked }}</div></div>
          <div><div class="text-xs text-text-muted">Predictions</div><div class="text-2xl font-bold price">{{ x.overall.predicted }}</div></div>
        </section>
        @if (!x.overall.predicted) {
          <p class="text-sm text-text-muted mb-4">No predictions yet. They start when the AI key is set and news touches a holding or a starred stock.</p>
        }
        <div class="grid md:grid-cols-2 gap-4 stagger">
          @for (g of groups(x); track g.title) {
            <section class="card p-4">
              <app-card-header class="mb-2" icon="pi pi-chart-bar">{{ g.title }}</app-card-header>
              <table class="w-full text-sm">
                <tr class="text-xs text-text-muted"><th class="text-left font-normal">Group</th><th class="text-right font-normal">Checked</th>
                  <th class="text-right font-normal">Correct</th><th class="text-right font-normal">Avg excess</th></tr>
                @for (r of g.rows; track r.key) {
                  <tr class="border-t border-divider">
                    <td class="py-1">{{ r.label }}</td>
                    <td class="text-right price">{{ r.checked }}/{{ r.predicted }}</td>
                    <td class="text-right price" [class.text-loss]="r.accuracyPct !== null && r.accuracyPct < 50">{{ r.accuracyPct === null ? '—' : r.accuracyPct + '%' }}</td>
                    <td class="text-right price">{{ r.avgExcessReturnPct | pct }}</td>
                  </tr>
                } @empty { <tr><td colspan="4" class="py-2 text-text-faint">—</td></tr> }
              </table>
            </section>
          }
        </div>
        @if (x.recent.length) {
          <section class="card p-4 mt-4 fade-up">
            <app-card-header class="mb-2" icon="pi pi-history">Latest checks</app-card-header>
            <table class="w-full text-sm">
              @for (r of x.recent; track r.impactId) {
                <tr class="border-t border-divider">
                  <td class="py-1 pr-2 text-xs text-text-muted">{{ r.checkDate | date: 'd MMM' }}</td>
                  <td class="pr-2 font-semibold"><a [routerLink]="['/news/impact', r.impactId]" class="hover:text-accent-text">{{ r.symbol }}</a></td>
                  <td class="pr-2 text-xs text-text">{{ r.title }}</td>
                  <td class="pr-2 text-xs">{{ r.direction }} · {{ r.confidence }}</td>
                  <td class="text-right price">{{ r.excessReturnPct | pct }}</td>
                  <td class="pl-2">@if (r.directionCorrect === null) { <span class="text-text-faint">–</span> } @else if (r.directionCorrect) { <span class="text-secondary font-semibold" title="Correct">✓</span> } @else { <span class="text-loss font-semibold" title="Wrong">✗</span> }</td>
                </tr>
              }
            </table>
          </section>
        }
      }
    </div>
  `,
})
export class ImpactScorecard implements OnInit {
  private svc = inject(NewsService);
  newsTabs = newsTabs();
  s = signal<P4Scorecard | null>(null);
  days = signal(90);
  error = signal<string | null>(null);

  ngOnInit(): void {
    this.load(90);
  }
  load(d: number): void {
    this.days.set(d);
    this.svc.scorecard(d).subscribe({
      next: (x) => this.s.set(x),
      error: () => this.error.set('Could not load the scorecard.'),
    });
  }
  groups(x: P4Scorecard): { title: string; rows: P4ScoreRow[] }[] {
    return [
      { title: 'By event type', rows: x.byEventType },
      { title: 'By confidence', rows: x.byConfidence },
      { title: 'By predicted direction', rows: x.byDirection },
      { title: 'By model', rows: x.byModel },
      { title: 'News picks (market-wide ideas)', rows: x.byNewsPick ?? [] },
    ];
  }
}
