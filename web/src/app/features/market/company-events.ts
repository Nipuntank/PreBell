import { DatePipe } from '@angular/common';
import { Component, computed, effect, inject, input, signal } from '@angular/core';
import { NewsService } from '../news/news.service';
import { P4Page } from '../news/news.types';
import { Fundamentals } from './market.types';
import { CardHeader } from '../../shared/card-header';

const KIND: Record<string, { label: string; icon: string }> = {
  dividend: { label: 'Dividend', icon: 'pi pi-indian-rupee' }, split: { label: 'Split', icon: 'pi pi-clone' },
  bonus: { label: 'Bonus', icon: 'pi pi-gift' }, buyback: { label: 'Buyback', icon: 'pi pi-replay' },
  rights: { label: 'Rights issue', icon: 'pi pi-ticket' }, demerger: { label: 'Demerger', icon: 'pi pi-sitemap' },
  merger: { label: 'Merger', icon: 'pi pi-link' },
};

/** Company page "Events" tab: upcoming board meetings / results dates and corporate actions (dividends, splits, bonus, buybacks). */
@Component({
  selector: 'app-company-events',
  imports: [DatePipe, CardHeader],
  template: `
    <div class="grid gap-4 lg:grid-cols-2">
      <section class="card p-4 md:p-5">
        <app-card-header class="mb-3" icon="pi pi-calendar">Coming up</app-card-header>
        @if (loading()) { <span class="skeleton h-16 w-full"></span> }
        @else {
          <ul class="divide-y divide-divider">
            @for (u of upcoming(); track u.key) {
              <li class="py-2.5 flex items-start gap-3">
                <div class="w-12 shrink-0 text-center rounded-control bg-accent-soft text-accent-text py-1">
                  <div class="text-[10px] uppercase font-semibold">{{ u.date | date: 'MMM' }}</div>
                  <div class="text-lg font-bold leading-none price">{{ u.date | date: 'd' }}</div>
                </div>
                <div class="min-w-0 text-sm">
                  <div class="font-semibold text-text">{{ u.title }}</div>
                  <div class="text-xs text-text-muted">{{ u.sub }}</div>
                  @if (u.url) { <a [href]="u.url" target="_blank" rel="noopener noreferrer" class="link text-xs">Exchange notice ↗</a> }
                </div>
              </li>
            } @empty {
              <li class="py-2 text-sm text-text-muted">No board meetings, results dates or corporate actions announced for the coming weeks.</li>
            }
          </ul>
        }
      </section>

      <section class="card p-4 md:p-5">
        <app-card-header class="mb-3" icon="pi pi-history">Corporate actions</app-card-header>
        <ul class="divide-y divide-divider">
          @for (a of past(); track a.kind + a.exDate) {
            <li class="py-2.5 flex items-start gap-3 text-sm">
              <i [class]="icon(a.kind) + ' text-text-muted mt-1 text-xs'" aria-hidden="true"></i>
              <div class="min-w-0 flex-1">
                <div class="flex flex-wrap items-baseline gap-x-2">
                  <span class="font-semibold text-text">{{ label(a.kind) }}</span>
                  @if (a.amountPerShare !== null) { <span class="price">₹{{ a.amountPerShare }} / share</span> }
                  @if (a.ratioFrom !== null && a.ratioTo !== null) { <span class="price text-text-muted">{{ a.ratioFrom }} : {{ a.ratioTo }}</span> }
                </div>
                @if (a.description) { <div class="text-xs text-text-muted truncate" [title]="a.description">{{ a.description }}</div> }
              </div>
              <span class="text-xs text-text-muted whitespace-nowrap price">ex {{ a.exDate | date: 'd MMM y' }}</span>
            </li>
          } @empty {
            <li class="py-2 text-sm text-text-muted">No corporate actions on record.</li>
          }
        </ul>
        @if (fund()?.dividendsTtm; as d) {
          <p class="text-xs text-text-muted mt-3">Dividends in the last 12 months: <span class="price font-semibold text-text">₹{{ d }}</span> per share
            @if (fund()!.dividendYield !== null) { ({{ fund()!.dividendYield!.toFixed(2) }}% yield on the last close) }</p>
        }
      </section>
    </div>
  `,
})
export class CompanyEvents {
  private news = inject(NewsService);
  symbol = input.required<string>();
  fund = input<Fundamentals | null>(null);
  loading = signal(true);
  private meetings = signal<NonNullable<P4Page['upcoming']>>([]);

  constructor() {
    effect(() => {
      const s = this.symbol();
      this.loading.set(true);
      this.news.instrument(s, { limit: 1 }).subscribe({
        next: (p) => { this.meetings.set(p.upcoming ?? []); this.loading.set(false); },
        error: () => { this.meetings.set([]); this.loading.set(false); },
      });
    });
  }

  upcoming = computed(() => {
    const out: { key: string; date: string; title: string; sub: string; url: string | null }[] = this.meetings().map((m) => ({
      key: 'm' + m.date + m.subject, date: m.date, title: m.subject, sub: `${m.exchange} announcement`, url: m.url,
    }));
    for (const a of this.fund()?.corporateActions ?? []) {
      if (!a.upcoming) continue;
      const amt = a.amountPerShare !== null ? ` · ₹${a.amountPerShare} per share` : '';
      out.push({ key: 'a' + a.kind + a.exDate, date: a.exDate, title: `${this.label(a.kind)} — ex-date`, sub: (a.description ?? '') + amt, url: null });
    }
    return out.sort((x, y) => x.date.localeCompare(y.date));
  });
  past = computed(() => (this.fund()?.corporateActions ?? []).filter((a) => !a.upcoming));

  label = (k: string) => KIND[k]?.label ?? k;
  icon = (k: string) => KIND[k]?.icon ?? 'pi pi-info-circle';
}
