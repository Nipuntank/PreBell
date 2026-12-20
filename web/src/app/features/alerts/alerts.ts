import { DatePipe } from '@angular/common';
import { Component, computed, inject, OnInit, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { RouterLink } from '@angular/router';
import { InputText } from 'primeng/inputtext';
import { ToggleSwitch } from 'primeng/toggleswitch';
import { Observable } from 'rxjs';
import { apiError, ApiService } from '../../core/api.service';
import { ConfirmService } from '../../core/confirm.service';
import { NotifyService } from '../../core/notify.service';
import { EmptyState } from '../../shared/empty-state';
import { AppField } from '../../shared/field';
import { FormDialog } from '../../shared/form-dialog';
import { InrPipe } from '../../shared/format.pipes';
import { PageHeader } from '../../shared/page-header';
import { AppSelect } from '../../shared/select';
import { Skeleton } from '../../shared/skeleton';
import { AlertItem, AlertRule, REASON_LABEL, RulesResponse, STATUS_LABEL } from './alerts.types';
import { CardHeader } from '../../shared/card-header';
import { ErrorBanner } from '../../shared/error-banner';
import { injectClientPager } from '../../shared/pagination';
import { AppPaginator } from '../../shared/paginator';

type Filter = 'all' | 'sent' | 'digested' | 'queued' | 'muted' | 'failed';
type Kind = 'target_price' | 'price_move';

/** Alerts (Phase 3): recent alerts with delivery status, target-price alerts per stock, muted symbols. */
@Component({
  selector: 'app-alerts',
  imports: [DatePipe, FormsModule, RouterLink, InputText, ToggleSwitch, InrPipe, PageHeader, Skeleton, EmptyState, AppField, AppSelect, FormDialog, CardHeader, ErrorBanner, AppPaginator],
  template: `
    <app-page-header title="Alerts" subtitle="What fired, how it was delivered, and your per-stock price alerts">
      <div class="flex items-center gap-3">
        <a routerLink="/settings" class="link text-sm">Alert settings →</a>
        <button type="button" class="btn" (click)="openNew()"><i class="pi pi-plus"></i>New price alert</button>
      </div>
    </app-page-header>

    <div class="grid gap-4 lg:grid-cols-[minmax(0,1fr)_22rem] xl:grid-cols-[minmax(0,1fr)_26rem] 2xl:grid-cols-[minmax(0,1fr)_30rem] items-start stagger">
      <!-- Recent alerts -->
      <section #recent class="card min-w-0">
        <div class="flex flex-wrap items-center justify-between gap-2 px-4 py-3 border-b border-divider">
          <app-card-header icon="pi pi-bell">Recent alerts</app-card-header>
          <div class="seg flex-wrap">
            @for (f of filters; track f.key) {
              <button type="button" [attr.aria-pressed]="filter() === f.key" (click)="setFilter(f.key)">
                {{ f.label }} @if (count(f.key); as c) { <span class="price opacity-70">{{ c }}</span> }
              </button>
            }
          </div>
        </div>
        @if (!loaded()) { <div class="p-4"><app-skeleton [count]="5" /></div> }
        @else if (error()) { <app-error-banner class="p-4" [message]="error()" /> }
        @else {
          <ul class="divide-y divide-divider">
            @for (a of cp.rows(); track a.id) {
              <li class="px-4 py-3 flex gap-3">
                <span class="mt-1.5 w-2 h-2 rounded-full shrink-0" [class]="sevDot(a.severity)" [attr.title]="a.severity"></span>
                <div class="min-w-0 flex-1">
                  <div class="flex flex-wrap items-baseline justify-between gap-x-3">
                    <div class="font-semibold break-words">
                      @if (a.symbol) { <a [routerLink]="['/company', a.symbol]" class="hover:underline">{{ a.title }}</a> } @else { {{ a.title }} }
                    </div>
                    <span class="text-xs text-text-muted whitespace-nowrap">{{ a.createdAt | date: 'd MMM, h:mm a' }}</span>
                  </div>
                  @for (l of a.lines; track $index) { <div class="text-sm text-text-muted break-words">{{ l }}</div> }
                  <div class="mt-1 flex flex-wrap items-center gap-2 text-xs">
                    <span class="px-1.5 py-0.5 rounded font-semibold" [class]="statusClass(a.status)">{{ statusLabel(a.status) }}</span>
                    @if (a.statusReason && a.status !== 'sent') { <span class="text-text-muted">{{ reason(a.statusReason) }}</span> }
                    @if (a.sentAt) { <span class="text-text-faint">sent {{ a.sentAt | date: 'h:mm a' }}</span> }
                    <span class="text-text-faint">{{ kindLabel(a.kind) }}</span>
                    @if (a.lastError && a.status !== 'sent') { <span class="text-loss truncate max-w-xs" [title]="a.lastError">{{ a.lastError }}</span> }
                  </div>
                </div>
              </li>
            } @empty {
              <li>
                @if (alerts().length) {
                  <app-empty-state icon="pi pi-filter-slash" title="Nothing in this filter" text="Try another status above.">
                    <button type="button" class="btn btn-quiet btn-sm" (click)="setFilter('all')">Show all</button>
                  </app-empty-state>
                } @else {
                  <app-empty-state icon="pi pi-bell" title="No alerts yet"
                    text="They appear here when a holding or starred stock moves past your thresholds, a target is hit, or a brief item is queued.">
                    <button type="button" class="btn btn-sm" (click)="openNew()"><i class="pi pi-plus"></i>New price alert</button>
                  </app-empty-state>
                }
              </li>
            }
          </ul>
          <app-paginator class="px-4 py-3 border-t border-divider" [page]="cp.page()" [total]="cp.total()" [scrollTarget]="recent"
                         (pageChange)="cp.go($event)" ariaLabel="Alert pages" />
        }
      </section>

      <div class="flex flex-col gap-4 min-w-0">
        <!-- Per-stock rules -->
        <section class="card">
          <div class="flex items-center justify-between gap-2 px-4 py-3 border-b border-divider">
            <app-card-header icon="pi pi-bullseye">Price alerts per stock</app-card-header>
            <button type="button" class="btn btn-quiet btn-sm" (click)="openNew()"><i class="pi pi-plus text-xs"></i>Add</button>
          </div>
          <ul class="divide-y divide-divider text-sm">
            @for (r of rules(); track r.id) {
              <li class="px-4 py-2.5 flex items-center justify-between gap-2">
                <div class="min-w-0" [class.text-text-faint]="!r.active">
                  <a [routerLink]="['/company', r.symbol]" class="font-semibold hover:underline">{{ r.symbol }}</a>
                  <span class="ml-1">{{ describe(r) }}</span>
                  @if (r.kind === 'target_price') { <span class="price ml-1">{{ $any(r.params['price']) | inr }}</span> }
                  @if (!r.active && r.kind === 'target_price') { <span class="text-xs ml-1">(hit / off)</span> }
                </div>
                <div class="flex items-center gap-1 shrink-0">
                  <p-toggleswitch [ngModel]="r.active" (ngModelChange)="toggle(r)" [ariaLabel]="(r.active ? 'Pause ' : 'Resume ') + r.symbol + ' alert'" />
                  <button type="button" class="icon-btn" (click)="openEdit(r)" [attr.aria-label]="'Edit ' + r.symbol + ' alert'" title="Edit"><i class="pi pi-pencil"></i></button>
                  <button type="button" class="icon-btn danger" (click)="remove(r)" [attr.aria-label]="'Delete ' + r.symbol + ' alert'" title="Delete"><i class="pi pi-trash"></i></button>
                </div>
              </li>
            } @empty {
              <li>
                <app-empty-state icon="pi pi-bullseye" title="No per-stock alerts" text="Get a Telegram alert when a stock crosses your price or moves more than you like. Starred targets (Review list) also alert you.">
                  <button type="button" class="btn btn-sm" (click)="openNew()"><i class="pi pi-plus"></i>New price alert</button>
                </app-empty-state>
              </li>
            }
          </ul>
        </section>

        @if (mutes().length) {
          <section class="card">
            <div class="px-4 py-3 border-b border-divider">
              <app-card-header icon="pi pi-volume-off">Muted stocks</app-card-header>
            </div>
            <ul class="text-sm divide-y divide-divider">
              @for (m of mutes(); track m.id) {
                <li class="px-4 py-2.5 flex items-center justify-between gap-2">
                  <span class="min-w-0">{{ m.symbol }} <span class="text-xs text-text-muted">until {{ $any(m.params['until']) | date: 'd MMM, h:mm a' }}</span></span>
                  <button type="button" class="btn btn-quiet btn-sm" (click)="unmute(m)"><i class="pi pi-volume-up text-xs"></i>Unmute</button>
                </li>
              }
            </ul>
          </section>
        }
      </div>
    </div>

    <app-form-dialog [(visible)]="dlgOpen" [title]="editing() ? 'Edit ' + editing()!.symbol + ' alert' : 'New price alert'"
                     [icon]="editing() ? 'pi pi-pencil' : 'pi pi-bullseye'" [saveLabel]="editing() ? 'Save changes' : 'Add alert'"
                     subtitle="Sent on Telegram. A target alert fires once; a day-move alert replaces your default threshold for this stock."
                     [busy]="busy()" [error]="formError()" (save)="save()">
      <div class="grid sm:grid-cols-2 gap-x-4 gap-y-3">
        <app-field label="Stock symbol" [required]="true" [error]="submitted() && !fSymbol.trim() ? 'Enter an NSE symbol, e.g. INFY' : ''">
          <input pInputText name="sym" [(ngModel)]="fSymbol" placeholder="e.g. INFY" class="uppercase w-full" [disabled]="!!editing()" autocomplete="off" />
        </app-field>
        <app-field label="Alert type">
          <app-select [options]="kindOptions" [(ngModel)]="fKind" ariaLabel="Alert type" [disabled]="!!editing()" />
        </app-field>
        @if (fKind === 'target_price') {
          <app-field label="Target price (₹)" [required]="true" [error]="submitted() && !(fPrice! > 0) ? 'Enter a price above 0' : ''">
            <input pInputText name="price" type="number" min="0" step="0.05" [(ngModel)]="fPrice" placeholder="e.g. 1500" class="w-full price" />
          </app-field>
          <app-field label="Direction" hint="Auto picks above/below from today's price.">
            <app-select [options]="dirOptions" [(ngModel)]="fDir" ariaLabel="Direction" />
          </app-field>
        } @else {
          <app-field label="Day move (±%)" [required]="true" [error]="submitted() && !validPct() ? 'Between 0.1 and 50' : ''" hint="Alert when the stock moves more than this in a day.">
            <input pInputText name="pct" type="number" min="0.1" max="50" step="0.5" [(ngModel)]="fPct" class="w-full price" />
          </app-field>
        }
      </div>
    </app-form-dialog>
  `,
})
export class Alerts implements OnInit {
  private api = inject(ApiService);
  private notify = inject(NotifyService);
  private confirm = inject(ConfirmService);

  alerts = signal<AlertItem[]>([]);
  loaded = signal(false);
  error = signal('');
  rules = signal<AlertRule[]>([]);
  mutes = signal<AlertRule[]>([]);
  kinds = signal<Record<string, string>>({});
  filter = signal<Filter>('all');
  busy = signal(false);

  // dialog
  dlgOpen = false;
  editing = signal<AlertRule | null>(null);
  submitted = signal(false);
  formError = signal('');
  fSymbol = '';
  fKind: Kind = 'target_price';
  fPrice: number | null = null;
  fDir = '';
  fPct: number | null = 4;
  readonly kindOptions = [{ label: 'Target price', value: 'target_price' }, { label: 'Day move %', value: 'price_move' }];
  readonly dirOptions = [{ label: 'Auto', value: '' }, { label: 'Goes above', value: 'above' }, { label: 'Falls below', value: 'below' }];

  filters: { key: Filter; label: string }[] = [
    { key: 'all', label: 'All' }, { key: 'sent', label: 'Sent' }, { key: 'digested', label: 'In brief' },
    { key: 'queued', label: 'Waiting' }, { key: 'muted', label: 'Muted' }, { key: 'failed', label: 'Failed' },
  ];

  shown = computed(() => (this.filter() === 'all' ? this.alerts() : this.alerts().filter((a) => a.status === this.filter())));
  /** Recent alerts (up to 100 from the API), 20 per page; the page is in the URL. */
  protected readonly cp = injectClientPager(() => this.shown());
  setFilter(f: Filter) {
    this.filter.set(f);
    this.cp.go(1, true);
  }

  ngOnInit() {
    this.loadAlerts();
    this.loadRules();
    this.api.get<{ kinds: { kind: string; label: string }[] }>('/api/notifications/settings').subscribe({
      next: (r) => this.kinds.set(Object.fromEntries(r.kinds.map((k) => [k.kind, k.label]))),
    });
  }

  loadAlerts() {
    this.api.get<{ alerts: AlertItem[] }>('/api/alerts', { limit: 100 }).subscribe({
      next: (r) => { this.alerts.set(r.alerts); this.loaded.set(true); },
      error: (e) => { this.error.set(apiError(e, 'Could not load alerts.')); this.loaded.set(true); },
    });
  }

  loadRules(r?: RulesResponse) {
    const set = (x: RulesResponse) => { this.rules.set(x.rules); this.mutes.set(x.mutes); };
    if (r) set(r);
    else this.api.get<RulesResponse>('/api/alerts/rules').subscribe({ next: set, error: (e) => this.notify.error(e, 'Could not load alert rules') });
  }

  count(f: Filter): number {
    return f === 'all' ? 0 : this.alerts().filter((a) => a.status === f).length;
  }
  statusLabel = (s: string) => STATUS_LABEL[s] ?? s;
  reason = (r: string) => REASON_LABEL[r] ?? r.replace(/_/g, ' ');
  kindLabel = (k: string) => this.kinds()[k] ?? k.replace(/_/g, ' ');
  sevDot(s: string): string {
    return s === 'critical' ? 'bg-accent' : s === 'normal' ? 'bg-gold' : 'bg-border';
  }
  statusClass(s: string): string {
    switch (s) {
      case 'sent': return 'bg-secondary-soft text-secondary';
      case 'failed': return 'bg-loss-soft text-loss';
      case 'queued': return 'bg-accent-soft text-accent-text';
      case 'digested': return 'bg-surface-muted text-text-muted';
      default: return 'bg-warn-bg text-warn-text';
    }
  }

  /** "goes above" / "falls below" / "moves ±4%". */
  describe(r: AlertRule): string {
    if (r.kind === 'target_price') return r.params['direction'] === 'below' ? 'falls below' : 'goes above';
    return `moves ±${r.params['normal']}% in a day`;
  }
  /** Plain-text summary for toasts and confirms: "RELIANCE goes above ₹1,500". */
  private summary(r: AlertRule): string {
    if (r.kind !== 'target_price') return `${r.symbol} ${this.describe(r)}`;
    const p = Number(r.params['price']);
    return `${r.symbol} ${this.describe(r)} ₹${p.toLocaleString('en-IN', { maximumFractionDigits: 2 })}`;
  }

  validPct() { const p = Number(this.fPct); return p >= 0.1 && p <= 50; }

  openNew() {
    this.editing.set(null);
    this.fSymbol = ''; this.fKind = 'target_price'; this.fPrice = null; this.fDir = ''; this.fPct = 4;
    this.submitted.set(false); this.formError.set('');
    this.dlgOpen = true;
  }

  openEdit(r: AlertRule) {
    this.editing.set(r);
    this.fSymbol = r.symbol ?? '';
    this.fKind = r.kind as Kind;
    this.fPrice = r.kind === 'target_price' ? Number(r.params['price']) : null;
    this.fDir = (r.params['direction'] as string) ?? '';
    this.fPct = r.kind === 'price_move' ? Number(r.params['normal']) : 4;
    this.submitted.set(false); this.formError.set('');
    this.dlgOpen = true;
  }

  save() {
    this.submitted.set(true);
    this.formError.set('');
    const symbol = this.fSymbol.trim().toUpperCase();
    if (!symbol) return;
    if (this.fKind === 'target_price' && !(Number(this.fPrice) > 0)) return;
    if (this.fKind === 'price_move' && !this.validPct()) return;
    const body: Record<string, unknown> = {};
    if (this.fKind === 'target_price') {
      body['price'] = Number(this.fPrice);
      if (this.fDir) body['direction'] = this.fDir;
    } else {
      body['pct'] = Number(this.fPct);
    }
    const ed = this.editing();
    this.busy.set(true);
    const req: Observable<unknown> = ed
      ? this.api.patch<RulesResponse>(`/api/alerts/rules/${ed.id}`, body)
      : this.api.post<AlertRule>('/api/alerts/rules', { symbol, kind: this.fKind, ...body });
    req.subscribe({
      next: (x) => {
        this.busy.set(false);
        this.dlgOpen = false;
        if (ed) { this.loadRules(x as RulesResponse); this.notify.success(`${symbol} alert updated`); }
        else { this.loadRules(); this.notify.success(this.fKind === 'target_price' ? `Alert added: ${symbol} at ₹${Number(this.fPrice).toLocaleString('en-IN')}` : `Alert added: ${symbol} moves ±${this.fPct}%`); }
      },
      error: (e: unknown) => { this.busy.set(false); this.formError.set(apiError(e, 'Could not save the alert.')); },
    });
  }

  toggle(r: AlertRule) {
    this.api.patch<RulesResponse>(`/api/alerts/rules/${r.id}`, { active: !r.active }).subscribe({
      next: (x) => { this.loadRules(x); this.notify.success(`${r.symbol} alert ${r.active ? 'paused' : 'resumed'}`); },
      error: (e) => { this.notify.error(e, 'Could not change the alert'); this.loadRules(); },
    });
  }

  async remove(r: AlertRule) {
    const ok = await this.confirm.ask({ header: 'Delete price alert', message: `Delete the alert "${this.summary(r)}"? You won't be notified for it any more.` });
    if (!ok) return;
    this.api.delete(`/api/alerts/rules/${r.id}`).subscribe({
      next: () => { this.loadRules(); this.notify.success(`Alert "${this.summary(r)}" deleted`); },
      error: (e) => this.notify.error(e, 'Could not delete the alert'),
    });
  }

  unmute(m: AlertRule) {
    this.api.delete(`/api/alerts/rules/${m.id}`).subscribe({
      next: () => { this.loadRules(); this.notify.success(`${m.symbol} unmuted — alerts resume`); },
      error: (e) => this.notify.error(e, 'Could not unmute'),
    });
  }
}
