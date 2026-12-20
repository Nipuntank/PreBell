import { Component, inject, OnInit, signal } from '@angular/core';
import { ActivatedRoute, Router } from '@angular/router';
import { apiError } from '../../core/api.service';
import { NotifyService } from '../../core/notify.service';
import { EmptyState } from '../../shared/empty-state';
import { PageHeader } from '../../shared/page-header';
import { AppTabPanel, AppTabs } from '../../shared/tabs';
import { REPORT_TABS, WeeklyItem, WeeklyListItem } from './reports.types';
import { ReportsService } from './reports.service';
import { ErrorBanner } from '../../shared/error-banner';
import { CardHeader } from '../../shared/card-header';
import { MaskPipe } from '../../shared/privacy';

/** Weekly report viewer: the Sunday brief's sections (Phase 6 portfolio sections + other phases' weekly items). */
@Component({
  selector: 'p6-weekly',
  imports: [PageHeader, EmptyState, AppTabs, AppTabPanel, ErrorBanner, CardHeader, MaskPipe],
  template: `
    <app-page-header title="Reports" subtitle="Your week in one page — built every Sunday morning">
      <button type="button" class="btn" [disabled]="busy()" (click)="generate()"><i class="pi pi-refresh" [class.pi-spin]="busy()"></i>Build this week's now</button>
    </app-page-header>
    <app-tabs [items]="tabs" ariaLabel="Reports" #t />
    <app-tab-panel [for]="t" [card]="false">
    <app-error-banner class="mb-3" [message]="error()" />
    @if (!list().length && loaded()) {
      <div class="card"><app-empty-state icon="pi pi-calendar" title="No weekly reports yet" text="They are built every Sunday morning. You can build this week's report now.">
        <button type="button" class="btn btn-sm" (click)="generate()" [disabled]="busy()"><i class="pi pi-refresh"></i>Build this week's now</button>
      </app-empty-state></div>
    } @else {
    <div class="grid md:grid-cols-[14rem_minmax(0,1fr)] xl:grid-cols-[16rem_minmax(0,1fr)] gap-4 items-start">
      <div class="card p-2 flex md:flex-col gap-1 overflow-x-auto md:sticky md:top-4">
        @for (r of list(); track r.date) {
          <button type="button" class="text-left px-3 py-2 rounded-control text-sm whitespace-nowrap md:whitespace-normal hover:bg-surface-hover"
            [class.bg-accent-soft]="r.date === date()" [class.text-accent-text]="r.date === date()" [attr.aria-pressed]="r.date === date()" (click)="open(r.date)">
            <div class="font-semibold">Week ending {{ r.date }}</div>
            <div class="text-xs text-text-muted hidden md:block">{{ r.headline }}</div>
          </button>
        }
      </div>
      <div class="stagger grid xl:grid-cols-2 2xl:grid-cols-3 gap-3 items-start min-w-0">
        @for (it of items(); track $index) {
          <div class="card p-4 min-w-0">
            <div class="flex justify-between gap-2"><app-card-header icon="pi pi-file" level="div">{{ it.content.title || it.section }}</app-card-header>
              @if (it.shared) { <span class="tag">market</span> }</div>
            @if (it.content.text) { <p class="text-sm mt-2 priv">{{ it.shared ? it.content.text : (it.content.text | mask:'prose') }}</p> }
            @if (it.content.lines?.length) {
              <ul class="text-sm text-text mt-2 list-disc pl-5 space-y-0.5">@for (l of it.content.lines; track $index) { <li class="priv">{{ it.shared ? l : (l | mask:'prose') }}</li> }</ul>
            }
          </div>
        } @empty { @if (date()) { <div class="card xl:col-span-2 2xl:col-span-3"><app-empty-state icon="pi pi-inbox" title="Nothing in this week's report" /></div> } }
      </div>
    </div>
    }
    </app-tab-panel>
  `,
})
export class WeeklyReport implements OnInit {
  private svc = inject(ReportsService);
  private route = inject(ActivatedRoute);
  private router = inject(Router);
  list = signal<WeeklyListItem[]>([]);
  items = signal<WeeklyItem[]>([]);
  date = signal('');
  error = signal('');
  busy = signal(false);
  loaded = signal(false);
  readonly tabs = REPORT_TABS;
  private notify = inject(NotifyService);

  ngOnInit() { this.refresh(this.route.snapshot.queryParamMap.get('date')); }

  refresh(want: string | null) {
    this.svc.weeklyList().subscribe({
      next: (r) => {
        this.list.set(r.reports);
        this.loaded.set(true);
        const d = want && r.reports.some((x) => x.date === want) ? want : r.reports[0]?.date;
        if (d) this.open(d);
      },
      error: (e) => { this.loaded.set(true); this.error.set(apiError(e)); },
    });
  }

  open(d: string) {
    this.date.set(d);
    this.router.navigate([], { queryParams: { date: d }, replaceUrl: true });
    this.svc.weekly(d).subscribe({ next: (r) => this.items.set(r.items), error: (e) => this.error.set(apiError(e)) });
  }

  generate() {
    this.busy.set(true);
    this.svc.generateWeekly().subscribe({
      next: (r) => { this.busy.set(false); this.notify.success(`Weekly report for the week ending ${r.date} built`); this.refresh(r.date); },
      error: (e) => { this.busy.set(false); this.notify.error(e, 'Could not build the weekly report'); },
    });
  }
}
