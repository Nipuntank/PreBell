import { DatePipe } from '@angular/common';
import { Component, effect, inject, signal } from '@angular/core';
import { ApiService } from '../../core/api.service';
import { PageHeader } from '../../shared/page-header';
import { Skeleton } from '../../shared/skeleton';
import { EmptyState } from '../../shared/empty-state';
import { MarketStatus } from '../market/market.types';
import { StatusPill } from '../market/status-pill';

interface Holiday { date: string; weekday: string; description: string; specialSession: boolean; source: string; past: boolean }
interface Resp { year: number; holidays: Holiday[]; status: MarketStatus; published: boolean }

/** NSE equity trading holidays for a year + current market status. */
@Component({
  selector: 'app-holidays',
  imports: [DatePipe, PageHeader, StatusPill, Skeleton, EmptyState],
  template: `
    <app-page-header title="Market holidays" subtitle="NSE equity trading holidays and the current market status">
      <div class="flex items-center gap-1">
        <button type="button" class="btn btn-quiet btn-sm !px-0 w-8" aria-label="Previous year" (click)="year.set(year() - 1)"><i class="pi pi-chevron-left text-xs"></i></button>
        <span class="px-2 font-semibold price">{{ year() }}</span>
        <button type="button" class="btn btn-quiet btn-sm !px-0 w-8" aria-label="Next year" (click)="year.set(year() + 1)"><i class="pi pi-chevron-right text-xs"></i></button>
      </div>
    </app-page-header>
    @if (d(); as d) {
      <div class="mb-4 fade-up"><app-status-pill [s]="d.status" /></div>
      <section class="card p-4 fade-up" style="--i: 1">
        <h2 class="card-title mb-3"><span class="chip-icon"><i class="pi pi-calendar"></i></span>{{ year() }} trading holidays
          @if (d.holidays.length) { <span class="text-xs text-text-muted font-normal price">· {{ d.holidays.length }}</span> }</h2>
        @if (d.holidays.length) {
          <ul class="grid gap-3 sm:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4 text-sm stagger">
            @for (h of d.holidays; track h.date) {
              <li class="flex items-center gap-3 p-3 rounded-control border border-border min-w-0" [class.opacity-60]="h.past"
                  [class.bg-accent-soft]="!h.past && !h.specialSession">
                <div class="w-12 shrink-0 text-center rounded-control bg-surface border border-border py-1">
                  <div class="text-[10px] font-semibold uppercase text-text-muted">{{ h.date | date: 'MMM' }}</div>
                  <div class="text-lg font-bold price leading-tight" [class.text-accent-text]="!h.past && !h.specialSession">{{ h.date | date: 'd' }}</div>
                </div>
                <div class="min-w-0">
                  <div class="font-semibold truncate text-text" [title]="h.description">{{ h.description }}</div>
                  <div class="text-xs text-text-muted">{{ h.weekday }}@if (isWeekend(h.weekday)) { · weekend }@if (h.specialSession) { · special session (market open) }@if (h.past) { · past }</div>
                </div>
              </li>
            }
          </ul>
        } @else {
          <app-empty-state icon="pi pi-calendar-times" title="{{ year() }} list not published yet"
                           text="NSE usually publishes next year's holidays in mid-December. The monthly job picks it up automatically.">
            <button type="button" class="btn btn-quiet btn-sm" (click)="year.set(year() - 1)"><i class="pi pi-chevron-left text-xs"></i>See {{ year() - 1 }}</button>
          </app-empty-state>
        }
      </section>
      <p class="text-[11px] text-text-faint mt-3">NSE equity segment. Source: NSE holiday list (+ Upstox API when configured).</p>
    } @else { <app-skeleton variant="table" [count]="8" /> }
  `,
})
export class Holidays {
  private api = inject(ApiService);
  year = signal(new Date().getFullYear());
  d = signal<Resp | null>(null);

  constructor() {
    effect(() => {
      const y = this.year();
      this.api.get<Resp>('/api/holidays', { year: y }).subscribe({ next: (r) => this.d.set(r) });
    });
  }
  isWeekend = (w: string) => w === 'Saturday' || w === 'Sunday';
}
