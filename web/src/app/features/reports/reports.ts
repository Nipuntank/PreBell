import { DatePipe } from '@angular/common';
import { Component, inject, OnInit, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { Router, RouterLink } from '@angular/router';
import { InputText } from 'primeng/inputtext';
import { apiError } from '../../core/api.service';
import { NotifyService } from '../../core/notify.service';
import { EmptyState } from '../../shared/empty-state';
import { ErrorBanner } from '../../shared/error-banner';
import { AppField } from '../../shared/field';
import { FormDialog } from '../../shared/form-dialog';
import { PageHeader } from '../../shared/page-header';
import { injectClientPager } from '../../shared/pagination';
import { AppPaginator } from '../../shared/paginator';
import { Skeleton } from '../../shared/skeleton';
import { AppTabPanel, AppTabs } from '../../shared/tabs';
import { ReportSummary } from './reports.types';
import { ReportsService } from './reports.service';
import { signalLabel, signalTone } from '../../shared/tone';
import { REPORT_TABS } from './reports.types';

/** "Should I invest in X?" reports: list + start a new one (generated in the background by the agent). */
@Component({
  selector: 'app-reports',
  imports: [DatePipe, FormsModule, RouterLink, InputText, PageHeader, Skeleton, EmptyState, AppField, FormDialog, AppTabs, AppTabPanel,
    ErrorBanner, AppPaginator],
  template: `
    <app-page-header title="Reports" subtitle="AI &quot;Should I invest?&quot; deep-dives on any NSE stock, and your weekly report">
      <button type="button" class="btn" (click)="openNew()"><i class="pi pi-plus"></i>New report</button>
    </app-page-header>
    <app-tabs [items]="tabs" ariaLabel="Reports" #t />
    <app-tab-panel [for]="t" [card]="false">
      <app-error-banner class="mb-3" [message]="error()" />
      <p class="text-xs text-text-muted mb-3"><i class="pi pi-info-circle mr-1"></i>Full "Should I invest?" analysis: snapshot, business, financials, valuation, technicals, ownership,
        red flags, news, bull/bear case, portfolio fit and verdict. Takes a minute or two. Personal research, not advice.</p>

      <div #list class="card overflow-hidden fade-up">
        @if (loading()) { <div class="p-4"><app-skeleton [count]="4" /></div> }
        @else if (!reports().length) {
          <app-empty-state icon="pi pi-file" title="No reports yet" text="Pick any NSE stock and the AI agent writes a full 'Should I invest?' report from our data.">
            <button type="button" class="btn btn-sm" (click)="openNew()"><i class="pi pi-plus"></i>New report</button>
          </app-empty-state>
        } @else {
          <div class="grid lg:grid-cols-2 2xl:grid-cols-3 gap-px bg-border">
            @for (r of cp.rows(); track r.id) {
              <a [routerLink]="['/reports', r.id]" class="nav-item flex items-center gap-3 p-3 bg-surface hover:bg-surface-hover min-w-0">
                <span class="chip-icon"><i class="pi pi-file"></i></span>
                <div class="min-w-0 flex-1">
                  <div class="font-semibold text-sm truncate">{{ r.title || (r.symbol + ' — Should I invest?') }}</div>
                  <div class="text-xs text-text-muted truncate">{{ r.symbol }} · {{ r.name }} · {{ r.createdAt | date: 'd MMM y, HH:mm' }}</div>
                </div>
                @if (r.signal) { <span class="text-xs font-semibold px-2 rounded-full border shrink-0" [class]="tone(r.signal)">{{ label(r.signal) }}</span> }
                <span class="text-xs shrink-0 capitalize" [class.text-text-muted]="r.status === 'done'" [class.text-loss]="r.status === 'failed'" [class.text-warn-text]="r.status === 'queued' || r.status === 'running'">
                  @if (r.status === 'queued' || r.status === 'running') { <i class="pi pi-spin pi-spinner text-[10px]"></i> }
                  {{ r.status }}</span>
              </a>
            }
          </div>
          <app-paginator class="px-4 py-3 border-t border-divider" [page]="cp.page()" [total]="cp.total()" [scrollTarget]="list"
                         (pageChange)="cp.go($event)" ariaLabel="Report pages" />
        }
      </div>
    </app-tab-panel>

    <app-form-dialog [(visible)]="dlgOpen" title="New report" icon="pi pi-file" saveLabel="Start report" saveIcon="pi pi-sparkles"
                     subtitle="The AI agent gathers data and writes the report in the background (a minute or two)."
                     [busy]="creating()" [error]="dlgError()" (save)="create()">
      <app-field label="NSE symbol" [required]="true" [error]="tried() && !symbol.trim() ? 'Enter an NSE symbol, e.g. INFY' : ''">
        <input pInputText [(ngModel)]="symbol" placeholder="e.g. INFY" maxlength="30" autocapitalize="characters" class="w-full uppercase" autocomplete="off" />
      </app-field>
    </app-form-dialog>
  `,
})
export class Reports implements OnInit {
  private svc = inject(ReportsService);
  private router = inject(Router);
  reports = signal<ReportSummary[]>([]);
  protected readonly cp = injectClientPager(() => this.reports());
  loading = signal(true);
  creating = signal(false);
  error = signal<string | null>(null);
  symbol = '';
  dlgOpen = false;
  tried = signal(false);
  dlgError = signal('');
  readonly tabs = REPORT_TABS;
  private notify = inject(NotifyService);
  label = signalLabel;
  tone = signalTone;

  ngOnInit() {
    this.svc.list().subscribe({
      next: (r) => { this.reports.set(r.reports ?? []); this.loading.set(false); },
      error: () => { this.error.set('Could not load reports.'); this.loading.set(false); },
    });
  }

  openNew() {
    this.symbol = '';
    this.tried.set(false);
    this.dlgError.set('');
    this.dlgOpen = true;
  }

  create() {
    this.tried.set(true);
    const s = this.symbol.trim().toUpperCase();
    if (!s) return;
    this.creating.set(true);
    this.dlgError.set('');
    this.svc.create(s).subscribe({
      next: (r) => {
        this.creating.set(false);
        this.dlgOpen = false;
        this.notify.success(`Report on ${s} started — it takes a minute or two`);
        this.router.navigate(['/reports', r.report.id]);
      },
      error: (e) => { this.creating.set(false); this.dlgError.set(apiError(e, 'Could not start the report.')); },
    });
  }
}
