import { DatePipe, NgTemplateOutlet } from '@angular/common';
import { Component, computed, DestroyRef, inject, OnInit, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, Router, RouterLink } from '@angular/router';
import { InputText } from 'primeng/inputtext';
import { debounceTime, distinctUntilChanged, Subject, Subscription } from 'rxjs';
import { apiError } from '../../core/api.service';
import { AppDateField } from '../../shared/date-field';
import { EmptyState } from '../../shared/empty-state';
import { ErrorBanner } from '../../shared/error-banner';
import { AppField } from '../../shared/field';
import { PageHeader } from '../../shared/page-header';
import { CursorPager, injectPageParam, loadCursorPage, parsePage } from '../../shared/pagination';
import { AppPaginator } from '../../shared/paginator';
import { AppSelect } from '../../shared/select';
import { Skeleton } from '../../shared/skeleton';
import { MaskPipe } from '../../shared/privacy';
import { AuditService } from './audit.service';
import {
  ACTIONS, actionMeta, AuditFilter, AuditItem, auditParams, diffRows, EMPTY_FILTER, ENTITIES, entityMeta,
  filterActive, groupActivity, SOURCES,
} from './audit.types';

/** Entries per page. */
const LIMIT = 50;

/**
 * Activity log (/activity): every change to holdings, transactions, accounts, imports, alerts and settings, written by
 * DB triggers whatever made it (web, Telegram, broker sync, imports, jobs). Newest first, grouped by day; changes made
 * together in one go (an import commit, an account delete) fold into one expandable entry. Each entry expands into a
 * field · before · after table. Filters live in the URL (?entity=&action=&from=&to=&q=&page=), so
 * "/activity?entity=import" links straight to the import history. Cursor paged, 50 per page.
 */
@Component({
  selector: 'app-activity-log',
  imports: [DatePipe, NgTemplateOutlet, FormsModule, RouterLink, InputText, AppField, AppSelect, AppDateField, AppPaginator,
    EmptyState, ErrorBanner, PageHeader, Skeleton, MaskPipe],
  styles: [`
    .day-head { display: flex; align-items: baseline; gap: .5rem; padding: 1rem 1rem .25rem; font-size: .75rem; font-weight: 700;
      letter-spacing: .04em; text-transform: uppercase; color: var(--text-muted); }
    .tl { position: relative; list-style: none; margin: 0; padding: 0; }
    .tl::before { content: ''; position: absolute; left: calc(1rem + .875rem - 1px); top: .75rem; bottom: .75rem; width: 2px;
      background: var(--border); }
    .entry { position: relative; display: flex; align-items: flex-start; gap: .75rem; padding: .625rem 1rem; }
    .act { position: relative; z-index: 1; display: inline-flex; align-items: center; justify-content: center; flex-shrink: 0;
      width: 1.75rem; height: 1.75rem; border-radius: 9999px; font-size: .75rem; box-shadow: 0 0 0 3px var(--surface); }
    .act-create { background: var(--gain-soft); color: var(--gain); }
    .act-update { background: color-mix(in srgb, var(--info) 14%, var(--surface)); color: var(--info); }
    .act-delete { background: var(--loss-soft); color: var(--loss); }
    .ent { background: var(--surface-muted); color: var(--text-muted); border-color: var(--border); }
    .ent i, .tag i { font-size: .625rem; }
    .nested { list-style: none; margin: 0 1rem .5rem 3.5rem; padding: 0; border-left: 2px dashed var(--border); }
    .nested .entry { padding-left: .75rem; }
    .nested .act { width: 1.375rem; height: 1.375rem; font-size: .625rem; }
    .diff { margin: 0 1rem .75rem 3.5rem; border: 1px solid var(--border); border-radius: var(--radius-control); overflow-x: auto; }
    .nested .diff { margin-left: 2.875rem; }
    .diff table { width: 100%; font-size: .8125rem; border-collapse: collapse; }
    .diff th { text-align: left; font-size: .6875rem; font-weight: 600; color: var(--text-muted); background: var(--surface-muted);
      padding: .375rem .75rem; white-space: nowrap; }
    .diff td { padding: .375rem .75rem; border-top: 1px solid var(--border-divider); vertical-align: top; overflow-wrap: anywhere; }
    .diff td:first-child { color: var(--text-muted); white-space: nowrap; }
    .was { color: var(--text-muted); text-decoration: line-through; text-decoration-color: color-mix(in srgb, var(--text-muted) 50%, transparent); }
  `],
  template: `
    <app-page-header title="Activity log"
                     subtitle="What changed and when: holdings, transactions, accounts, imports, alerts and settings, made on the web, in Telegram or by a broker sync">
      <a routerLink="/portfolio" class="btn btn-quiet"><i class="pi pi-chart-pie text-xs"></i>Portfolio</a>
    </app-page-header>

    <form class="card p-4 mb-4 grid grid-cols-1 sm:grid-cols-2 xl:grid-cols-[minmax(0,1.2fr)_minmax(0,1fr)_minmax(0,1fr)_minmax(0,1fr)_minmax(0,1.6fr)] gap-x-4 gap-y-3 items-end fade-up"
          (submit)="$event.preventDefault()" aria-label="Filter activity">
      <app-field label="What changed">
        <app-select [options]="entityOpts" [ngModel]="f().entity" (ngModelChange)="set('entity', $event)" [ngModelOptions]="{ standalone: true }" ariaLabel="What changed" /></app-field>
      <app-field label="Action">
        <app-select [options]="actionOpts" [ngModel]="f().action" (ngModelChange)="set('action', $event)" [ngModelOptions]="{ standalone: true }" ariaLabel="Action" /></app-field>
      <app-field label="From">
        <app-date-field [ngModel]="f().from" (ngModelChange)="set('from', $event)" [ngModelOptions]="{ standalone: true }" [max]="f().to || null" [clearable]="true" ariaLabel="From date" /></app-field>
      <app-field label="To">
        <app-date-field [ngModel]="f().to" (ngModelChange)="set('to', $event)" [ngModelOptions]="{ standalone: true }" [min]="f().from || null" [clearable]="true" ariaLabel="To date" /></app-field>
      <app-field label="Search">
        <input pInputText type="search" class="w-full" placeholder="Symbol, account, file…" maxlength="100" [ngModel]="q()" (ngModelChange)="onSearch($event)"
               [ngModelOptions]="{ standalone: true }" aria-label="Search activity" /></app-field>
    </form>

    <section #list class="card fade-up" aria-label="Activity" [attr.aria-busy]="loading()">
      <div class="flex flex-wrap items-center gap-x-3 gap-y-1 px-4 py-3 border-b border-divider text-xs text-text-muted">
        <span class="card-title !text-sm"><span class="chip-icon"><i class="pi pi-history"></i></span>Activity</span>
        @if (!loading() && items().length) {
          <span><span class="price font-semibold text-text">{{ items().length }}</span> entr{{ items().length === 1 ? 'y' : 'ies' }} on this page</span>
        }
        @if (active()) { <button type="button" class="link ml-auto" (click)="clear()"><i class="pi pi-filter-slash text-xs mr-1"></i>Clear filters</button> }
      </div>

      <app-error-banner class="m-4" [message]="error()" />

      @if (loading()) {
        <div class="p-4"><app-skeleton [count]="8" /></div>
      } @else if (!items().length && !error()) {
        @if (active()) {
          <app-empty-state icon="pi pi-filter" title="Nothing matches these filters" text="Try a wider date range or another type of change.">
            <button type="button" class="btn btn-quiet btn-sm" (click)="clear()"><i class="pi pi-filter-slash text-xs"></i>Clear filters</button>
          </app-empty-state>
        } @else {
          <app-empty-state icon="pi pi-history" title="No activity yet"
                           text="When you add or edit holdings, transactions, accounts, alerts or settings (here, on Telegram, or through an import or broker sync), it shows up here.">
            <a routerLink="/add-portfolio" class="btn btn-sm"><i class="pi pi-plus text-xs"></i>Add portfolio</a>
          </app-empty-state>
        }
      } @else {
        @for (d of days(); track d.key) {
          <h2 class="day-head">{{ d.label }} <span class="price font-semibold normal-case tracking-normal text-text-faint">{{ d.count }}</span></h2>
          <ol class="tl">
            @for (b of d.batches; track b.key) {
              <li>
                <ng-container *ngTemplateOutlet="entry; context: { $implicit: b.lead, batch: b }" />
                @if (b.items.length > 1 && openBatches().has(b.key)) {
                  <ol class="nested" [id]="'b-' + b.key" [attr.aria-label]="'Changes made together with: ' + b.lead.summary">
                    @for (x of b.items; track x.id) {
                      @if (x !== b.lead) { <li><ng-container *ngTemplateOutlet="entry; context: { $implicit: x, batch: null }" /></li> }
                    }
                  </ol>
                }
              </li>
            }
          </ol>
        }
      }

      <app-paginator class="px-4 py-3 border-t border-divider mt-2" [page]="page()" [pageSize]="limit" [pages]="pager.known()"
                     [hasNext]="pager.hasNext(page())" [shown]="loading() ? 0 : items().length" [busy]="loading()"
                     [scrollTarget]="list" (pageChange)="pg.go($event)" ariaLabel="Activity pages" />
    </section>

    <ng-template #entry let-it let-b="batch">
      <div class="entry">
        <span [class]="'act act-' + it.action" [attr.title]="act(it).label" role="img" [attr.aria-label]="act(it).label">
          <i [class]="act(it).icon" aria-hidden="true"></i></span>
        <div class="min-w-0 flex-1">
          <div class="text-sm text-text break-words priv">{{ it.summary | mask:'prose' }}</div>
          <div class="flex flex-wrap items-center gap-x-2 gap-y-1 mt-1 text-xs text-text-muted">
            <span class="chip ent"><i [class]="ent(it).icon" aria-hidden="true"></i>{{ ent(it).label }}</span>
            @if (src(it); as s) { <span class="tag" [attr.title]="'Source: ' + s.label"><i [class]="s.icon" aria-hidden="true"></i>{{ s.label }}</span> }
            <time class="price" [attr.datetime]="it.at" [attr.title]="it.at | date: 'EEE d MMM y, HH:mm:ss'">{{ it.at | date: 'HH:mm' }}</time>
            @if (b && b.items.length > 1) {
              <button type="button" class="link text-xs" (click)="toggleBatch(b.key)" [attr.aria-expanded]="openBatches().has(b.key)" [attr.aria-controls]="'b-' + b.key">
                {{ openBatches().has(b.key) ? 'Hide' : '+' }} {{ b.items.length - 1 }} more change{{ b.items.length === 2 ? '' : 's' }}@if (b.rest) {: {{ b.rest }}}
              </button>
            }
          </div>
        </div>
        @if (hasChanges(it)) {
          <button type="button" class="icon-btn shrink-0" (click)="toggle(it.id)" [attr.aria-expanded]="openItems().has(it.id)"
                  [attr.aria-controls]="'d-' + it.id" [attr.aria-label]="(openItems().has(it.id) ? 'Hide' : 'Show') + ' details of: ' + it.summary"
                  [attr.title]="openItems().has(it.id) ? 'Hide details' : 'Show details'">
            <i class="pi text-xs" [class.pi-chevron-up]="openItems().has(it.id)" [class.pi-chevron-down]="!openItems().has(it.id)"></i></button>
        }
      </div>
      @if (openItems().has(it.id)) {
        <div class="diff" [id]="'d-' + it.id">
          <table>
            @if (it.action === 'update') {
              <thead><tr><th scope="col">Field</th><th scope="col">Before</th><th scope="col">After</th></tr></thead>
              <tbody>@for (r of rows(it); track r.field) { <tr><td>{{ r.field }}</td><td class="was price">{{ r.mask ? (r.before | mask:r.mask) : r.before }}</td><td class="price font-semibold">{{ r.mask ? (r.after | mask:r.mask) : r.after }}</td></tr> }</tbody>
            } @else {
              <thead><tr><th scope="col">Field</th><th scope="col">{{ it.action === 'create' ? 'Value' : 'Value before delete' }}</th></tr></thead>
              <tbody>@for (r of rows(it); track r.field) { <tr><td>{{ r.field }}</td><td class="price">{{ r.mask ? ((it.action === 'create' ? r.after : r.before) | mask:r.mask) : (it.action === 'create' ? r.after : r.before) }}</td></tr> }</tbody>
            }
          </table>
        </div>
      }
    </ng-template>
  `,
})
export class ActivityLog implements OnInit {
  private svc = inject(AuditService);
  private route = inject(ActivatedRoute);
  private router = inject(Router);
  private destroyRef = inject(DestroyRef);

  protected readonly pg = injectPageParam();
  protected readonly page = this.pg.page;
  protected readonly limit = LIMIT;
  readonly pager = new CursorPager();

  readonly entityOpts = [{ label: 'Everything', value: '' }, ...ENTITIES.map((e) => ({ label: e.label, value: e.value, icon: e.icon }))];
  readonly actionOpts = [{ label: 'Any action', value: '' }, ...ACTIONS.map((a) => ({ label: a.label, value: a.value, icon: a.icon }))];

  f = signal<AuditFilter>({ ...EMPTY_FILTER });
  q = signal('');
  items = signal<AuditItem[]>([]);
  loading = signal(true);
  error = signal<string | null>(null);
  openItems = signal(new Set<number>());
  openBatches = signal(new Set<string>());

  active = computed(() => filterActive(this.f()));
  days = computed(() => groupActivity(this.items(), new Date()));

  private search$ = new Subject<string>();
  private feedKey = '';
  private sub?: Subscription;

  ngOnInit(): void {
    this.route.queryParamMap.pipe(takeUntilDestroyed(this.destroyRef)).subscribe((m) => {
      const f: AuditFilter = {
        entity: m.get('entity') ?? '', action: m.get('action') ?? '', from: m.get('from') ?? '', to: m.get('to') ?? '', q: m.get('q') ?? '',
      };
      this.f.set(f);
      if (this.q().trim() !== f.q.trim()) this.q.set(f.q);
      const key = JSON.stringify(f);
      if (key !== this.feedKey) {
        this.feedKey = key;
        this.pager.reset();
      }
      this.load(parsePage(m.get('page')));
    });
    this.search$.pipe(debounceTime(350), distinctUntilChanged(), takeUntilDestroyed(this.destroyRef)).subscribe((v) => this.set('q', v.trim()));
    this.destroyRef.onDestroy(() => this.sub?.unsubscribe());
  }

  set(k: keyof AuditFilter, v: string | null): void {
    if ((this.f()[k] ?? '') === (v ?? '')) return;
    this.router.navigate([], { queryParams: { [k]: v || null, page: null }, queryParamsHandling: 'merge' });
  }

  onSearch(v: string): void {
    this.q.set(v);
    this.search$.next(v);
  }

  clear(): void {
    this.q.set('');
    this.router.navigate([], { queryParams: { entity: null, action: null, from: null, to: null, q: null, page: null }, queryParamsHandling: 'merge' });
  }

  toggle(id: number): void {
    this.openItems.update((s) => {
      const n = new Set(s);
      if (!n.delete(id)) n.add(id);
      return n;
    });
  }

  toggleBatch(key: string): void {
    this.openBatches.update((s) => {
      const n = new Set(s);
      if (!n.delete(key)) n.add(key);
      return n;
    });
  }

  act(it: AuditItem) { return actionMeta(it.action); }
  ent(it: AuditItem) { return entityMeta(it.entity); }
  src(it: AuditItem) { return it.source ? (SOURCES[it.source] ?? { label: it.source, icon: 'pi pi-circle' }) : null; }
  hasChanges(it: AuditItem): boolean { return !!it.changes && Object.keys(it.changes).length > 0; }
  rows(it: AuditItem) { return diffRows(it.changes); }

  /** Page `page` of the current filter: directly when its cursor is known, else walking forward (deep links). */
  private load(page: number): void {
    const f = this.f();
    this.sub?.unsubscribe();
    this.loading.set(true);
    this.error.set(null);
    this.sub = loadCursorPage(this.pager, page, (cursor) => this.svc.list(auditParams(f, LIMIT, cursor))).subscribe({
      next: (r) => {
        if ('redirect' in r) { this.pg.go(r.redirect, true); return; }
        this.items.set(r.response.items);
        this.openItems.set(new Set());
        this.openBatches.set(new Set());
        this.loading.set(false);
      },
      error: (e) => {
        this.error.set(apiError(e, 'Could not load the activity log'));
        this.items.set([]);
        this.loading.set(false);
      },
    });
  }
}

