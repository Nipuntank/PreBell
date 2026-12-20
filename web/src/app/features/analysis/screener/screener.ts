import { Component, computed, inject, OnInit, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, RouterLink } from '@angular/router';
import { ButtonModule } from 'primeng/button';
import { Checkbox } from 'primeng/checkbox';
import { InputText } from 'primeng/inputtext';
import { MultiSelect } from 'primeng/multiselect';
import { ToggleSwitch } from 'primeng/toggleswitch';
import { ConfirmService } from '../../../core/confirm.service';
import { NotifyService } from '../../../core/notify.service';
import { EmptyState } from '../../../shared/empty-state';
import { AppField } from '../../../shared/field';
import { FormDialog } from '../../../shared/form-dialog';
import { ChangePipe, InrPipe, NumPipe, PctPipe } from '../../../shared/format.pipes';
import { PageHeader } from '../../../shared/page-header';
import { injectClientPager } from '../../../shared/pagination';
import { AppPaginator } from '../../../shared/paginator';
import { AppSelect } from '../../../shared/select';
import { AnalysisService } from '../analysis.service';
import { apiError } from '../../../core/api.service';
import { FieldsResp, SavedScreen, ScreenField, ScreenFilter, ScreenRow } from '../analysis.types';
import { ErrorBanner } from '../../../shared/error-banner';
import { CardHeader } from '../../../shared/card-header';
import { ActionBar } from '../../../shared/action-bar';
import { changeClass } from '../../../shared/format';

interface Row { field: string; op: string; a: string; b: string; list: string[]; bool: boolean }

const SORTS = [
  { value: 'mcap_cr_desc', label: 'Market cap ↓' }, { value: 'return_1y_desc', label: '1Y return ↓' }, { value: 'pe_asc', label: 'P/E ↑' },
  { value: 'roe_desc', label: 'ROE ↓' }, { value: 'roce_desc', label: 'ROCE ↓' }, { value: 'off_high_pct_asc', label: 'Closest to 52W high' },
  { value: 'score_desc', label: 'Score ↓' },
];
const OPS = [{ value: 'gte', label: '≥ at least' }, { value: 'lte', label: '≤ at most' }, { value: 'between', label: 'between' }];
const UNIVERSES = [{ value: 'nifty500', label: 'Nifty 500' }, { value: 'all', label: 'All stocks with data' }];

@Component({
  selector: 'p6-screener',
  imports: [FormsModule, RouterLink, ButtonModule, Checkbox, InputText, MultiSelect, ToggleSwitch, InrPipe, PctPipe, NumPipe, ChangePipe, AppPaginator,
    PageHeader, EmptyState, AppField, AppSelect, FormDialog, ErrorBanner, CardHeader, ActionBar],
  template: `
    <app-page-header title="Screener" [subtitle]="'Filter NSE stocks by valuation, quality and momentum' + (meta()?.disclaimer ? ' · ' + meta()!.disclaimer : '')">
      <button type="button" class="btn" (click)="openSave(false)"><i class="pi pi-save"></i>{{ current() ? 'Save changes' : 'Save screen' }}</button>
    </app-page-header>
    <app-error-banner class="mb-4" [message]="error()" />

    <div class="grid xl:grid-cols-[minmax(0,1fr)_20rem] 2xl:grid-cols-[minmax(0,1fr)_24rem] gap-4 items-start">
      <div class="min-w-0">
        <form class="card p-4 mb-4 text-sm fade-up" novalidate (submit)="$event.preventDefault(); run()">
          <div class="flex flex-wrap items-center justify-between gap-2 mb-3">
            <h2 class="card-title"><span class="chip-icon"><i class="pi pi-filter"></i></span> Filters
              @if (current(); as c) { <span class="tag ml-1">{{ c.name }}</span> }</h2>
            <p-button type="button" label="Add filter" icon="pi pi-plus" size="small" [text]="true" (onClick)="addRow()" />
          </div>
          <div class="flex flex-col gap-3">
            @for (r of rows; track $index) {
              <div class="grid gap-2 items-start sm:grid-cols-[minmax(0,15rem)_minmax(0,1fr)_auto] rounded-control border border-border bg-surface-muted/40 p-2.5">
                <app-select [options]="fieldOptions()" [(ngModel)]="r.field" (ngModelChange)="resetRow(r)" [name]="'f' + $index" ariaLabel="Field" />
                <div class="flex flex-wrap gap-2 items-center min-w-0">
                  @switch (field(r.field)?.kind) {
                    @case ('number') {
                      <app-select class="w-36" [options]="ops" [(ngModel)]="r.op" [name]="'o' + $index" ariaLabel="Operator" />
                      <input pInputText type="number" class="w-28 price" [(ngModel)]="r.a" [name]="'a' + $index" aria-label="Value" />
                      @if (r.op === 'between') { <span class="text-text-muted">and</span><input pInputText type="number" class="w-28 price" [(ngModel)]="r.b" [name]="'b' + $index" aria-label="Maximum" /> }
                      @if (field(r.field)?.unit) { <span class="text-text-muted">{{ field(r.field)?.unit }}</span> }
                    }
                    @case ('text') {
                      <p-multiselect class="min-w-0 w-full sm:w-80" [options]="optionsFor(r.field)" [(ngModel)]="r.list" [name]="'l' + $index"
                                     placeholder="Any" [filter]="true" display="chip" [showClear]="true" appendTo="body" [maxSelectedLabels]="4"
                                     ariaLabel="Values" [fluid]="true" />
                    }
                    @case ('bool') { <label class="flex items-center gap-2"><p-checkbox [(ngModel)]="r.bool" [binary]="true" [name]="'c' + $index" /> yes</label> }
                  }
                </div>
                <button type="button" class="icon-btn danger justify-self-end" (click)="rows.splice($index, 1)" [attr.aria-label]="'Remove filter ' + (field(r.field)?.label ?? '')" title="Remove filter"><i class="pi pi-times"></i></button>
                @if (field(r.field)?.help) { <span class="sm:col-span-3 text-xs text-text-faint">{{ field(r.field)?.help }} · data for <span class="price">{{ meta()?.coverage?.[r.field] ?? '?' }}</span> stocks</span> }
              </div>
            } @empty {
              <p class="text-sm text-text-muted">No filters — every stock in the universe matches. <button type="button" class="link" (click)="addRow()">Add a filter</button></p>
            }
          </div>
          <div class="flex flex-wrap gap-3 items-end mt-4 pt-4 border-t border-divider">
            <app-field label="Universe" class="w-52"><app-select [options]="universes" [(ngModel)]="universe" name="universe" ariaLabel="Universe" /></app-field>
            <app-field label="Sort by" class="w-56"><app-select [options]="sorts" [(ngModel)]="sort" name="sort" ariaLabel="Sort" /></app-field>
          </div>
          <app-action-bar class="mt-4" [flush]="true" primaryLabel="Run screen" primaryIcon="pi pi-search" [busy]="busy()" ariaLabel="Screen actions">
            <span slot="status"><span class="price font-semibold text-text">{{ rows.length }}</span> filter{{ rows.length === 1 ? '' : 's' }}</span>
          </app-action-bar>
        </form>

        @if (result(); as res) {
          <div #resList class="card overflow-hidden fade-up">
            <div class="flex flex-wrap items-center justify-between gap-2 px-4 py-3 border-b border-divider">
              <app-card-header icon="pi pi-list">Results</app-card-header>
              <span class="text-sm text-text-muted"><span class="price font-semibold text-text">{{ res.total }}</span> match(es){{ res.total > res.rows.length ? ', showing ' + res.rows.length : '' }}</span>
            </div>
            @if (res.rows.length) {
              <div class="overflow-x-auto">
                <table class="w-full text-sm min-w-[56rem]">
                  <thead class="text-xs text-text-muted bg-surface-muted/60"><tr class="border-b border-divider">
                    <th class="text-left p-2 pl-4">Stock</th><th class="text-left p-2">Sector</th><th class="text-right p-2">Price</th><th class="text-right p-2">Mcap (₹cr)</th>
                    <th class="text-right p-2">P/E</th><th class="text-right p-2">ROE</th><th class="text-right p-2">ROCE</th><th class="text-right p-2">D/E</th>
                    <th class="text-right p-2">1Y</th><th class="text-right p-2">Below high</th><th class="text-right p-2 pr-4">Score</th></tr></thead>
                  <tbody>
                    @for (s of cp.rows(); track s.instrumentId) {
                      <tr class="border-b last:border-0 border-divider hover:bg-surface-muted/60">
                        <td class="p-2 pl-4"><a [routerLink]="['/company', s.symbol]" class="font-semibold text-accent-text hover:underline">{{ s.symbol || s.name }}</a>
                          <div class="text-xs text-text-muted truncate max-w-64">{{ s.name }}</div></td>
                        <td class="p-2 text-xs">{{ s.sector }}</td>
                        <td class="p-2 text-right price">{{ s.price | inr }}</td><td class="p-2 text-right price">{{ s.mcapCr | num }}</td>
                        <td class="p-2 text-right price">{{ s.pe | num }}</td><td class="p-2 text-right price">{{ s.roe | num }}</td>
                        <td class="p-2 text-right price">{{ s.roce | num }}</td><td class="p-2 text-right price">{{ s.de | num }}</td>
                        <td class="p-2 text-right price" [class]="tone(s.return1y)">{{ s.return1y | change }}</td>
                        <td class="p-2 text-right price">{{ s.offHighPct | pct:false }}</td>
                        <td class="p-2 pr-4 text-right price">{{ s.score ?? '—' }}@if (s.signal) { <span class="text-xs text-text-muted ml-1">{{ s.signal }}</span> }</td>
                      </tr>
                    }
                  </tbody>
                </table>
              </div>
              <app-paginator class="px-4 py-3 border-t border-divider" [page]="cp.page()" [total]="cp.total()" [scrollTarget]="resList"
                             (pageChange)="cp.go($event)" ariaLabel="Result pages" />
            } @else {
              <app-empty-state icon="pi pi-filter-slash" title="No stocks match" text="Metrics with little data (see the counts under each filter) narrow results a lot. Loosen a filter or switch the universe.">
                <button type="button" class="btn btn-quiet btn-sm" (click)="universe = 'all'; run()"><i class="pi pi-globe"></i>Search all stocks</button>
              </app-empty-state>
            }
          </div>
        }
      </div>

      <section class="card min-w-0 xl:sticky xl:top-4">
        <div class="flex items-center justify-between gap-2 px-4 py-3 border-b border-divider">
          <app-card-header icon="pi pi-bookmark">Saved screens</app-card-header>
          @if (current()) { <button type="button" class="btn btn-quiet btn-sm" (click)="newScreen()"><i class="pi pi-plus text-xs"></i>New</button> }
        </div>
        <ul class="divide-y divide-divider">
          @for (s of saved(); track s.id) {
            <li class="px-4 py-3 text-sm" [class.bg-accent-soft]="current()?.id === s.id">
              <div class="flex items-start justify-between gap-2">
                <button type="button" class="font-semibold text-left text-accent-text hover:underline min-w-0 truncate" (click)="load(s)">{{ s.name }}</button>
                <span class="flex shrink-0 -mr-1.5 -mt-1">
                  <button type="button" class="icon-btn" (click)="load(s); openSave(false)" [attr.aria-label]="'Rename ' + s.name" title="Rename"><i class="pi pi-pencil"></i></button>
                  <button type="button" class="icon-btn danger" (click)="remove(s)" [attr.aria-label]="'Delete ' + s.name" title="Delete"><i class="pi pi-trash"></i></button>
                </span>
              </div>
              <div class="text-xs text-text-muted"><span class="price">{{ s.filters.length }}</span> filter(s) · <span class="price">{{ s.lastMatches }}</span> matched last run</div>
              <label class="flex items-center gap-2 mt-2 text-xs text-text-muted">
                <p-toggleswitch [ngModel]="s.alertsEnabled" (ngModelChange)="toggleAlerts(s)" [ariaLabel]="'Daily alerts for ' + s.name" /> Daily alert on new matches
              </label>
            </li>
          } @empty {
            <li><app-empty-state icon="pi pi-bookmark" title="Nothing saved yet" text="Save a screen to re-run it later and get new matches in your daily brief.">
              <button type="button" class="btn btn-sm" (click)="openSave(false)"><i class="pi pi-save"></i>Save this screen</button>
            </app-empty-state></li>
          }
        </ul>
      </section>
    </div>

    <app-form-dialog [(visible)]="dlgOpen" [title]="current() && !saveAsNew ? 'Save changes to screen' : 'Save screen'" icon="pi pi-save"
                     [saveLabel]="current() && !saveAsNew ? 'Save changes' : 'Save screen'" [busy]="saving()" [error]="dlgError()" (save)="save()"
                     subtitle="Saves the current filters, universe and sort.">
      <app-field label="Name" [required]="true" [error]="dlgTried() && !name.trim() ? 'Give the screen a name' : ''">
        <input pInputText [(ngModel)]="name" maxlength="80" placeholder="e.g. Quality at a fair price" class="w-full" />
      </app-field>
      <label class="flex items-center gap-2 text-sm"><p-toggleswitch [(ngModel)]="alerts" ariaLabel="Daily alerts" /> Alert me on new matches (daily, in my brief)</label>
      @if (current() && !saveAsNew) {
        <button type="button" class="link text-sm self-start" (click)="saveAsNew = true">Save as a new screen instead</button>
      }
    </app-form-dialog>
  `,
})
export class Screener implements OnInit {
  private svc = inject(AnalysisService);
  private route = inject(ActivatedRoute);
  private notify = inject(NotifyService);
  private confirm = inject(ConfirmService);
  meta = signal<FieldsResp | null>(null);
  saved = signal<SavedScreen[]>([]);
  current = signal<SavedScreen | null>(null);
  result = signal<{ rows: ScreenRow[]; total: number } | null>(null);
  error = signal('');
  /** Results 20 per page (the API returns up to 200 rows), page in the URL. */
  protected readonly cp = injectClientPager(() => this.result()?.rows ?? []);
  protected tone = changeClass;
  busy = signal(false);
  rows: Row[] = [];
  universe = 'nifty500';
  sort = 'mcap_cr_desc';
  readonly sorts = SORTS;
  readonly ops = OPS;
  readonly universes = UNIVERSES;
  name = '';
  alerts = false;
  // save dialog
  dlgOpen = false;
  saveAsNew = false;
  saving = signal(false);
  dlgTried = signal(false);
  dlgError = signal('');
  fieldMap = computed(() => new Map((this.meta()?.fields ?? []).map((f) => [f.key, f])));
  fieldOptions = computed(() => (this.meta()?.fields ?? []).map((f) => ({ label: f.label, value: f.key })));

  ngOnInit() {
    this.svc.fields().subscribe({
      next: (m) => {
        this.meta.set(m);
        if (!this.rows.length) {
          this.rows = [
            { field: 'roe', op: 'gte', a: '15', b: '', list: [], bool: true },
            { field: 'de', op: 'lte', a: '1', b: '', list: [], bool: true },
          ];
        }
      },
      error: (e) => this.error.set(apiError(e)),
    });
    this.svc.saved().subscribe({
      next: (r) => {
        this.saved.set(r.screens);
        const want = Number(this.route.snapshot.queryParamMap.get('saved'));
        const s = r.screens.find((x) => x.id === want);
        if (s) this.load(s);
      },
    });
  }

  field(k: string): ScreenField | undefined { return this.fieldMap().get(k); }

  optionsFor(k: string): string[] {
    if (k === 'sector') return this.meta()?.sectors ?? [];
    return this.field(k)?.options ?? [];
  }

  addRow() { this.rows.push({ field: 'pe', op: 'lte', a: '', b: '', list: [], bool: true }); }

  resetRow(r: Row) {
    const k = this.field(r.field)?.kind;
    r.op = k === 'number' ? 'gte' : k === 'text' ? 'in' : 'eq';
    r.a = r.b = '';
    r.list = [];
    r.bool = true;
  }

  filters(): ScreenFilter[] | null {
    const out: ScreenFilter[] = [];
    for (const r of this.rows) {
      const f = this.field(r.field);
      if (!f) continue;
      if (f.kind === 'number') {
        if (r.a === '' || r.a === null) continue;
        if (r.op === 'between') {
          if (r.b === '' || r.b === null) { this.notify.warn(`${f.label}: give both values for "between".`); return null; }
          out.push({ field: f.key, op: 'between', value: [+r.a, +r.b] });
        } else out.push({ field: f.key, op: r.op, value: +r.a });
      } else if (f.kind === 'text') {
        if (r.list.length) out.push({ field: f.key, op: 'in', value: r.list });
      } else out.push({ field: f.key, op: 'eq', value: r.bool });
    }
    return out;
  }

  run() {
    this.error.set('');
    const filters = this.filters();
    if (!filters) return;
    this.busy.set(true);
    this.svc.run({ filters, universe: this.universe, sort: this.sort, limit: 200 }).subscribe({
      next: (r) => { this.busy.set(false); this.result.set(r); this.cp.go(1, true); },
      error: (e) => { this.busy.set(false); this.notify.error(e, 'Could not run the screen'); },
    });
  }

  newScreen() {
    this.current.set(null);
    this.name = '';
    this.alerts = false;
    this.notify.info('Started a new screen — current filters kept.');
  }

  load(s: SavedScreen) {
    this.current.set(s);
    this.name = s.name;
    this.alerts = s.alertsEnabled;
    this.universe = s.universe || 'nifty500';
    this.sort = s.sort || 'mcap_cr_desc';
    this.rows = s.filters.map((f) => {
      const v = f.value;
      return {
        field: f.field, op: f.op,
        a: Array.isArray(v) && f.op === 'between' ? String(v[0]) : typeof v === 'number' ? String(v) : '',
        b: Array.isArray(v) && f.op === 'between' ? String(v[1]) : '',
        list: Array.isArray(v) && f.op !== 'between' ? (v as string[]) : typeof v === 'string' ? [v] : [],
        bool: v === true,
      };
    });
    this.run();
  }

  openSave(asNew: boolean) {
    this.saveAsNew = asNew;
    this.dlgTried.set(false);
    this.dlgError.set('');
    if (!this.current()) this.name = this.name || '';
    this.dlgOpen = true;
  }

  save() {
    this.dlgTried.set(true);
    this.dlgError.set('');
    if (!this.name.trim()) return;
    const filters = this.filters();
    if (!filters) return;
    const body = { name: this.name.trim(), filters, universe: this.universe, sort: this.sort, alertsEnabled: this.alerts };
    const cur = this.saveAsNew ? null : this.current();
    this.saving.set(true);
    const req = cur ? this.svc.updateSaved(cur.id, body) : this.svc.createSaved(body);
    req.subscribe({
      next: (s) => {
        this.saving.set(false);
        this.dlgOpen = false;
        this.current.set(s);
        this.error.set('');
        this.notify.success(cur ? `Screen "${s.name}" updated` : `Screen "${s.name}" saved`);
        this.svc.saved().subscribe((r) => this.saved.set(r.screens));
      },
      error: (e) => { this.saving.set(false); this.dlgError.set(apiError(e)); },
    });
  }

  toggleAlerts(s: SavedScreen) {
    const on = !s.alertsEnabled;
    this.svc.updateSaved(s.id, { name: s.name, filters: s.filters, universe: s.universe, sort: s.sort, alertsEnabled: on }).subscribe({
      next: () => { this.notify.success(`Daily alerts ${on ? 'on' : 'off'} for "${s.name}"`); this.svc.saved().subscribe((r) => this.saved.set(r.screens)); },
      error: (e) => { this.notify.error(e, 'Could not change alerts'); this.svc.saved().subscribe((r) => this.saved.set(r.screens)); },
    });
  }

  async remove(s: SavedScreen) {
    const ok = await this.confirm.ask({ header: 'Delete saved screen', message: `Delete the screen "${s.name}" (${s.filters.length} filter${s.filters.length === 1 ? '' : 's'})${s.alertsEnabled ? ' and its daily alerts' : ''}?` });
    if (!ok) return;
    this.svc.deleteSaved(s.id).subscribe({
      next: () => {
        if (this.current()?.id === s.id) this.current.set(null);
        this.saved.set(this.saved().filter((x) => x.id !== s.id));
        this.notify.success(`Screen "${s.name}" deleted`);
      },
      error: (e) => this.notify.error(e, 'Could not delete the screen'),
    });
  }
}
