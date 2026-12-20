import { Component, computed, inject, OnInit, signal } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, Router, RouterLink } from '@angular/router';
import { map } from 'rxjs';
import { ButtonModule } from 'primeng/button';
import { InputText } from 'primeng/inputtext';
import { PortfolioService } from './portfolio.service';
import { Account, BrokerState, deleteAccountMessage, Holding } from './portfolio.types';
import { AccountDetail } from './account-detail';
import { AccountSummary, groupByAccount, kindLabel, providerLabel, summarizeHoldings } from './account-summary';
import { apiError } from '../../core/api.service';
import { ConfirmService } from '../../core/confirm.service';
import { NotifyService } from '../../core/notify.service';
import { EmptyState } from '../../shared/empty-state';
import { AppField } from '../../shared/field';
import { FormDialog } from '../../shared/form-dialog';
import { AppSelect } from '../../shared/select';
import { ErrorBanner } from '../../shared/error-banner';
import { CardHeader } from '../../shared/card-header';
import { PageHeader } from '../../shared/page-header';
import { Skeleton } from '../../shared/skeleton';
import { AgoPipe, ChangePipe, InrPipe } from '../../shared/format.pipes';
import { changeClass } from '../../shared/format';
import { MaskPipe } from '../../shared/privacy';

const STATE_KEY = 'p2.angel.state';

/**
 * Accounts & brokers (/accounts?account=<id>): master–detail.
 * Left (sticky from xl): every account with its value and day change, then the broker connections.
 * Right: the selected account (`p2-account-detail`). The selection is in the URL; without one, desktop shows
 * the first account. Below xl it is one pane at a time: the list, or (with ?account=) the detail + a back link.
 */
@Component({
  selector: 'p2-accounts',
  imports: [FormsModule, RouterLink, ButtonModule, InputText, EmptyState, AppField, FormDialog, AppSelect, ErrorBanner, CardHeader, PageHeader,
    Skeleton, AccountDetail, InrPipe, ChangePipe, AgoPipe, MaskPipe],
  template: `
    <app-page-header title="Accounts & brokers" subtitle="Each demat account or MF folio with everything in it, plus read-only broker links." />
    <app-error-banner class="mb-4" [message]="error()" />

    <div class="acct-layout" [class.acct-split]="accounts().length > 0 || !loaded()">
      <!-- Master: accounts + broker connections -->
      <aside class="acct-master flex-col gap-4 min-w-0" [class]="explicit() ? 'hidden xl:flex' : 'flex'" aria-label="Accounts and broker connections">
        <section class="card overflow-hidden" aria-labelledby="acct-list-title">
          <div class="flex items-center justify-between gap-2 px-4 pt-4 pb-3">
            <app-card-header icon="pi pi-building-columns" headingId="acct-list-title">Accounts <span class="tab-badge price">{{ accounts().length }}</span></app-card-header>
            <p-button label="New account" icon="pi pi-plus" size="small" (onClick)="openCreate()" />
          </div>
          @if (!loaded()) {
            <div class="px-4 pb-4"><app-skeleton variant="lines" [count]="3" /></div>
          } @else if (!accounts().length) {
            <app-empty-state icon="pi pi-building-columns" title="No accounts yet"
              text="Accounts are created by imports and manual entries. You can also add one for a broker or MF folio.">
              <p-button label="New account" icon="pi pi-plus" (onClick)="openCreate()" />
              <a routerLink="/add-portfolio" class="btn btn-quiet"><i class="pi pi-upload text-xs" aria-hidden="true"></i>Import a statement</a>
            </app-empty-state>
          } @else {
            <nav aria-label="Accounts">
              <ul class="border-t border-divider divide-y divide-divider">
                @for (a of accounts(); track a.id) {
                  @let s = summaryOf(a.id);
                  @let on = selected()?.id === a.id;
                  <li>
                    <a routerLink="/accounts" [queryParams]="{ account: a.id }" class="acct-row" [class.on]="on" [attr.aria-current]="on ? 'page' : null">
                      <span class="acct-chip w-10 h-10" aria-hidden="true">
                        @if (a.kind === 'manual') { <i class="pi pi-pencil text-sm"></i> } @else { {{ initial(a) }} }
                      </span>
                      <span class="min-w-0 flex-1">
                        <span class="flex items-baseline justify-between gap-2">
                          <span class="font-semibold truncate" [title]="a.label">{{ a.label }}</span>
                          @if (s) { <span class="price font-semibold text-sm shrink-0">{{ s.value | inr:0 | mask }}</span> }
                        </span>
                        <span class="flex items-baseline justify-between gap-2 text-xs text-text-muted mt-0.5">
                          <span class="truncate">{{ provider(a) }} · {{ kind(a) }}@if (a.externalRefMasked) { · <span class="price">{{ a.externalRefMasked }}</span> }</span>
                          @if (s && s.dayChangePct !== null) { <span class="price font-semibold shrink-0" [class]="tone(s.dayChangePct)">{{ s.dayChangePct | change }}</span> }
                        </span>
                        <span class="block text-xs text-text-faint mt-0.5">
                          <span class="price">{{ s ? s.count : a.holdingCount }}</span> holding{{ (s ? s.count : a.holdingCount) === 1 ? '' : 's' }}@if (a.txnCount) { · <span class="price">{{ a.txnCount }}</span> transaction{{ a.txnCount === 1 ? '' : 's' }} }
                        </span>
                      </span>
                      <i class="pi pi-chevron-right text-xs text-text-faint self-center xl:hidden" aria-hidden="true"></i>
                    </a>
                  </li>
                }
              </ul>
            </nav>
          }
        </section>

        <section class="card p-4" aria-labelledby="acct-brokers-title">
          <app-card-header icon="pi pi-link" headingId="acct-brokers-title" class="mb-1">Broker connections</app-card-header>
          @for (b of brokers(); track b.broker) {
            <div class="py-3 border-b border-divider last-of-type:border-b-0">
              <div class="flex flex-wrap items-center justify-between gap-2">
                <div class="min-w-0">
                  <div class="font-semibold text-sm">{{ b.name }}</div>
                  <div class="text-xs flex items-center gap-1.5 mt-0.5" [class]="statusClass(b.status)">
                    <span class="w-1.5 h-1.5 rounded-full bg-current shrink-0" aria-hidden="true"></span>
                    <span class="truncate">{{ statusLabel(b.status) }}@if (b.lastSyncAt) { · synced {{ b.lastSyncAt | ago }} }</span>
                  </div>
                </div>
                <div class="flex flex-wrap gap-1.5">
                  @if (b.status === 'connected') {
                    <p-button label="Sync" icon="pi pi-refresh" size="small" [loading]="busy()" (onClick)="sync(b.broker, b.name)" />
                    <p-button label="Disconnect" size="small" severity="danger" [text]="true" (onClick)="disconnect(b.broker, b.name)" />
                  } @else {
                    <p-button [label]="b.status === 'expired' ? 'Reconnect' : 'Connect'" icon="pi pi-link" size="small" [outlined]="true" [disabled]="!b.configured || !b.encryptionReady" (onClick)="connect(b.broker)" />
                    @if (b.status === 'expired' || b.status === 'error') { <p-button label="Disconnect" size="small" severity="danger" [text]="true" (onClick)="disconnect(b.broker, b.name)" /> }
                  }
                </div>
              </div>
              @if (b.message) { <p class="text-xs text-text-muted mt-2">{{ b.message }}</p> }
              @if (b.lastError) { <p class="text-xs text-loss mt-2"><i class="pi pi-exclamation-triangle mr-1" aria-hidden="true"></i>{{ b.lastError }}</p> }
            </div>
          } @empty {
            @if (loaded()) { <p class="text-sm text-text-muted py-2">No broker integrations on this server.</p> }
          }
          <p class="text-[0.7rem] leading-snug text-text-faint mt-2">Read-only: holdings only, never orders. You log in on the broker's own page; we never see your password. Sessions end daily at 5 AM, so reconnect before syncing.</p>
        </section>
      </aside>

      <!-- Detail: the selected account -->
      @if (selected(); as a) {
        <section class="min-w-0" [class]="explicit() ? 'block' : 'hidden xl:block'" aria-label="Selected account">
          <p2-account-detail [account]="a" [holdings]="selectedHoldings()" [loading]="!holdingsLoaded()" [broker]="brokerFor(a)"
                             (rename)="openRename(a)" (remove)="del(a)" (holdingsChanged)="load()" />
        </section>
      } @else if (!loaded()) {
        <section class="min-w-0 hidden xl:flex flex-col gap-4"><app-skeleton variant="tiles" [count]="6" /><app-skeleton variant="table" [count]="8" /></section>
      }
    </div>

    <app-form-dialog [(visible)]="createOpen" title="New account" icon="pi pi-building-columns" saveLabel="Add account"
                     subtitle="For a demat account, an MF folio or anything you track by hand."
                     [busy]="saving()" [error]="dlgError()" (save)="create()">
      <div class="grid grid-cols-1 sm:grid-cols-2 gap-x-4 gap-y-3">
        <app-field label="Name" [required]="true" class="sm:col-span-2" [error]="tried() && !form.label.trim() ? 'Give the account a name' : ''" hint="e.g. Zerodha – Mom, CAMS folio">
          <input pInputText [(ngModel)]="form.label" maxlength="80" /></app-field>
        <app-field label="Broker / RTA"><app-select [options]="providers" [(ngModel)]="form.provider" ariaLabel="Broker or RTA" /></app-field>
        <app-field label="Type"><app-select [options]="kinds" [(ngModel)]="form.kind" ariaLabel="Account type" /></app-field>
      </div>
    </app-form-dialog>

    <app-form-dialog [(visible)]="renameOpen" title="Rename account" icon="pi pi-pencil" saveLabel="Save" width="30rem"
                     [busy]="saving()" [error]="dlgError()" (save)="saveLabel()">
      <app-field label="Name" [required]="true" [error]="tried() && !editLabel.trim() ? 'The name cannot be empty' : ''">
        <input pInputText [(ngModel)]="editLabel" maxlength="80" /></app-field>
    </app-form-dialog>
  `,
  styles: `
    .acct-layout { display: flex; flex-direction: column; gap: 1.25rem; }
    @media (min-width: 1280px) {
      .acct-layout.acct-split { display: grid; grid-template-columns: 20rem minmax(0, 1fr); align-items: start; }
      .acct-master { position: sticky; top: 1.5rem; max-height: calc(100dvh - 3rem); overflow-y: auto; scrollbar-width: thin; }
    }
    @media (min-width: 1536px) { .acct-layout.acct-split { grid-template-columns: 22rem minmax(0, 1fr); } }
    .acct-chip { display: grid; place-items: center; flex-shrink: 0; border-radius: var(--radius-control); background: var(--accent-soft); color: var(--accent-text); font-weight: 700; }
    .acct-row { display: flex; gap: 0.75rem; padding: 0.75rem 1rem 0.75rem calc(1rem - 3px); border-left: 3px solid transparent; color: var(--text);
      transition: background-color var(--dur, 160ms) ease; }
    .acct-row:hover { background: color-mix(in srgb, var(--surface-muted) 70%, transparent); }
    .acct-row.on { border-left-color: var(--accent); background: color-mix(in srgb, var(--accent-soft) 70%, transparent); }
    .acct-row:focus-visible { outline: 2px solid var(--accent); outline-offset: -2px; }
  `,
})
export class Accounts implements OnInit {
  private svc = inject(PortfolioService);
  private route = inject(ActivatedRoute);
  private router = inject(Router);
  private confirm = inject(ConfirmService);
  private notify = inject(NotifyService);
  accounts = signal<Account[]>([]);
  brokers = signal<BrokerState[]>([]);
  holdings = signal<Holding[]>([]);
  loaded = signal(false);
  holdingsLoaded = signal(false);
  error = signal('');
  busy = signal(false);
  saving = signal(false);
  dlgError = signal('');
  tried = signal(false);
  createOpen = false;
  renameOpen = false;
  renaming: Account | null = null;
  editLabel = '';
  providers = ['zerodha', 'groww', 'upstox', 'angel', 'icici', 'hdfc', 'kotak', 'cams', 'kfintech', 'nsdl', 'cdsl', 'manual', 'other']
    .map((p) => ({ label: p === 'angel' ? 'Angel' : providerLabel(p), value: p }));
  kinds = [{ label: 'Demat', value: 'demat' }, { label: 'MF folio', value: 'mf_folio' }, { label: 'Manual', value: 'manual' }];
  form = { label: '', provider: 'zerodha', kind: 'demat' };
  tone = changeClass;

  /** ?account=<id> as written in the URL. */
  private param = toSignal(this.route.queryParamMap.pipe(map((q) => q.get('account'))), { initialValue: this.route.snapshot.queryParamMap.get('account') });
  /** The account in the URL, else the first one (desktop default). */
  selected = computed<Account | null>(() => {
    const list = this.accounts();
    const p = this.param();
    return list.find((a) => String(a.id) === p) ?? list[0] ?? null;
  });
  /** True when the URL names an existing account: phones/tablets then show the detail instead of the list. */
  explicit = computed(() => !!this.param() && this.accounts().some((a) => String(a.id) === this.param()));

  private groups = computed(() => groupByAccount(this.holdings()));
  private summaries = computed(() => {
    const out = new Map<number, AccountSummary>();
    for (const [id, hs] of this.groups()) out.set(id, summarizeHoldings(hs));
    return out;
  });
  selectedHoldings = computed(() => {
    const a = this.selected();
    return a ? (this.groups().get(a.id) ?? []) : [];
  });

  ngOnInit() {
    // Angel One publisher login redirects back here with ?auth_token=&refresh_token=&feed_token=&state=
    const q = this.route.snapshot.queryParamMap;
    const auth = q.get('auth_token');
    if (auth) {
      let state = q.get('state') ?? '';
      try { state = state || sessionStorage.getItem(STATE_KEY) || ''; } catch { /* storage blocked */ }
      this.svc.brokerCallback('angel', { state, authToken: auth, refreshToken: q.get('refresh_token') ?? '', feedToken: q.get('feed_token') ?? '' }).subscribe({
        next: () => { this.notify.success('Angel One connected'); this.load(); },
        error: (e) => this.notify.error(e, 'Could not connect Angel One'),
      });
      this.router.navigate([], { queryParams: {}, replaceUrl: true }); // drop tokens from the URL
    }
    this.load();
  }

  load() {
    this.svc.accounts().subscribe({ next: (a) => { this.accounts.set(a); this.loaded.set(true); }, error: (e) => { this.loaded.set(true); this.error.set(apiError(e, 'Could not load accounts')); } });
    this.svc.brokers().subscribe({ next: (b) => this.brokers.set(b), error: (e) => this.error.set(apiError(e, 'Could not load broker connections')) });
    this.svc.holdings().subscribe({
      next: (d) => { this.holdings.set(d.holdings); this.holdingsLoaded.set(true); },
      error: (e) => { this.holdingsLoaded.set(true); this.error.set(apiError(e, 'Could not load holdings')); },
    });
  }

  /** Totals of an account once holdings have loaded (an account with none gets zeros). */
  summaryOf(id: number): AccountSummary | null {
    if (!this.holdingsLoaded()) return null;
    return this.summaries().get(id) ?? summarizeHoldings([]);
  }

  brokerFor(a: Account): BrokerState | null { return this.brokers().find((b) => b.broker === a.provider) ?? null; }
  provider(a: Account) { return providerLabel(a.provider); }
  kind(a: Account) { return kindLabel(a.kind); }
  initial(a: Account) { return (providerLabel(a.provider) || a.label || '?').charAt(0).toUpperCase(); }

  statusLabel(s: string) {
    return ({ not_configured: 'Not configured on this server', disconnected: 'Not connected', connected: 'Connected', expired: 'Session expired', error: 'Error' } as Record<string, string>)[s] ?? s;
  }

  statusClass(s: string) {
    return s === 'connected' ? 'text-secondary font-semibold' : s === 'error' ? 'text-loss' : s === 'expired' ? 'text-warn-text' : 'text-text-muted';
  }

  connect(b: string) {
    this.svc.brokerConnect(b).subscribe({
      next: (r) => {
        try { sessionStorage.setItem(STATE_KEY, r.state); } catch { /* storage blocked */ }
        window.location.href = r.authUrl;
      },
      error: (e) => this.notify.error(e, 'Could not start the broker login'),
    });
  }

  sync(b: string, name: string) {
    this.busy.set(true);
    this.svc.brokerSync(b).subscribe({
      next: (r) => {
        this.busy.set(false);
        this.notify.success(`${name}: ${r.rows} holding(s) fetched — review them before saving`);
        this.router.navigate(['/add-portfolio'], { queryParams: { import: r.importId } });
      },
      error: (e) => { this.busy.set(false); this.notify.error(e, `${name} sync failed`); this.load(); },
    });
  }

  async disconnect(b: string, name: string) {
    const ok = await this.confirm.ask({ header: `Disconnect ${name}`, message: `Disconnect ${name} and delete the stored broker session? Your holdings stay.`, acceptLabel: 'Disconnect' });
    if (!ok) return;
    this.svc.brokerDisconnect(b).subscribe({ next: () => { this.notify.success(`${name} disconnected`); this.load(); }, error: (e) => this.notify.error(e, 'Could not disconnect') });
  }

  openCreate() {
    this.form = { label: '', provider: 'zerodha', kind: 'demat' };
    this.tried.set(false);
    this.dlgError.set('');
    this.createOpen = true;
  }

  create() {
    this.tried.set(true);
    if (!this.form.label.trim()) return;
    this.saving.set(true);
    this.svc.createAccount({ ...this.form, label: this.form.label.trim() }).subscribe({
      next: (a) => {
        this.saving.set(false);
        this.createOpen = false;
        this.notify.success(`Account '${a.label}' added`);
        this.load();
        void this.router.navigate(['/accounts'], { queryParams: { account: a.id } }); // open the new account
      },
      error: (e) => { this.saving.set(false); this.dlgError.set(apiError(e)); },
    });
  }

  openRename(a: Account) {
    this.renaming = a;
    this.editLabel = a.label;
    this.tried.set(false);
    this.dlgError.set('');
    this.renameOpen = true;
  }

  saveLabel() {
    const a = this.renaming;
    this.tried.set(true);
    if (!a || !this.editLabel.trim()) return;
    this.saving.set(true);
    this.svc.updateAccount(a.id, { label: this.editLabel.trim() }).subscribe({
      next: () => { this.saving.set(false); this.renameOpen = false; this.notify.success(`Renamed to '${this.editLabel.trim()}'`); this.load(); },
      error: (e) => { this.saving.set(false); this.dlgError.set(apiError(e)); },
    });
  }

  async del(a: Account) {
    const ok = await this.confirm.ask({ header: 'Delete account', message: deleteAccountMessage(a) });
    if (!ok) return;
    this.svc.deleteAccount(a.id).subscribe({
      next: () => {
        this.notify.success(`Account '${a.label}' deleted`);
        if (this.param() === String(a.id)) void this.router.navigate(['/accounts'], { replaceUrl: true });
        this.load();
      },
      error: (e) => this.notify.error(e, `Could not delete '${a.label}'`),
    });
  }
}
