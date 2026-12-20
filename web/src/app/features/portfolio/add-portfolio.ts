import { NgTemplateOutlet } from '@angular/common';
import { Component, computed, inject, input, OnInit, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { Router, RouterLink } from '@angular/router';
import { ButtonModule } from 'primeng/button';
import { InputText } from 'primeng/inputtext';
import { RadioButton } from 'primeng/radiobutton';
import { InrPipe, NumPipe } from '../../shared/format.pipes';
import { ImportPanel } from './import-panel';
import { PortfolioService } from './portfolio.service';
import { Account, Asset, ASSET_KINDS, SecurityPick, TXN_KINDS } from './portfolio.types';
import { apiError } from '../../core/api.service';
import { ConfirmService } from '../../core/confirm.service';
import { NotifyService } from '../../core/notify.service';
import { AppDateField } from '../../shared/date-field';
import { EmptyState } from '../../shared/empty-state';
import { AppField } from '../../shared/field';
import { FormDialog } from '../../shared/form-dialog';
import { AppSelect } from '../../shared/select';
import { AppTabPanel, AppTabs, TabItem } from '../../shared/tabs';
import { SecuritySearch } from './security-search';
import { CardHeader } from '../../shared/card-header';
import { PageHeader } from '../../shared/page-header';
import { ActionBar } from '../../shared/action-bar';
import { MaskPipe } from '../../shared/privacy';

interface SipPreview { count: number; invested: string; units: string; navBackfilled: boolean; instalments: { scheduled: string; navDate: string; nav: string; units: string }[] }
interface AssetForm { kind: string; label: string; qty: string; purity: string; invested: string; value: string; rate: string; startDate: string; maturityDate: string }

const blankAsset = (kind = 'physical_gold'): AssetForm => ({ kind, label: '', qty: '', purity: '999', invested: '', value: '', rate: '', startDate: '', maturityDate: '' });
const isNum = (v: string) => v.trim() !== '' && Number.isFinite(Number(v)) && Number(v) > 0;
const METALS = ['physical_gold', 'physical_silver', 'sgb'];

@Component({
  selector: 'p2-add-portfolio',
  imports: [NgTemplateOutlet, FormsModule, RouterLink, ButtonModule, InputText, RadioButton, ImportPanel, SecuritySearch, InrPipe, NumPipe, MaskPipe,
    AppTabs, AppTabPanel, AppField, AppSelect, AppDateField, FormDialog, EmptyState, CardHeader, PageHeader, ActionBar],
  template: `
    <app-page-header title="Add portfolio" subtitle="Import a statement, or add stocks, funds, SIPs and other assets by hand">
    <a routerLink="/accounts" class="btn btn-quiet"><i class="pi pi-building-columns text-xs"></i>Accounts &amp; brokers</a>
    </app-page-header>

    <app-tabs #tabs [items]="tabItems" [active]="tabValue()" (activeChange)="setTab($event)" ariaLabel="Ways to add" />

    <app-tab-panel [for]="tabs" [card]="false">
      @switch (tabValue()) {
        @case ('import') { <p2-import-panel [importId]="importId() ?? null" /> }

        <!-- QUICK -->
        @case ('quick') {
          <div class="add-layout">
            <form class="card p-4 md:p-5 flex flex-col gap-4" novalidate (submit)="$event.preventDefault(); saveQuick()">
              <app-card-header icon="pi pi-bolt" level="div">Quick add a stock or ETF</app-card-header>
              <div class="grid grid-cols-1 md:grid-cols-2 2xl:grid-cols-4 gap-x-4 gap-y-3">
                <app-field label="Stock or ETF" [required]="true" class="md:col-span-2" [error]="triedQ() && !quickPick ? 'Search and pick a stock' : ''">
                  <p2-security-search type="stock" (picked)="quickPick = $event" /></app-field>
                <ng-container *ngTemplateOutlet="acct" />
                <app-field label="Quantity" [required]="true" [error]="triedQ() && !isNum(quick.qty) ? 'Enter a quantity above 0' : ''">
                  <input pInputText inputmode="decimal" class="price text-right" [(ngModel)]="quick.qty" name="qq" /></app-field>
                <app-field label="Average price (₹)" [required]="true" [error]="triedQ() && !isNum(quick.avgCost) ? 'Enter your average buy price' : ''">
                  <input pInputText inputmode="decimal" class="price text-right" [(ngModel)]="quick.avgCost" name="qa" /></app-field>
              </div>
              <app-action-bar [flush]="true" primaryLabel="Add holding" [busy]="busy()" ariaLabel="Quick add actions" />
            </form>
            <ng-container *ngTemplateOutlet="help; context: { $implicit: helpText['quick'] }" />
          </div>
        }

        <!-- DETAILED -->
        @case ('detailed') {
          <div class="add-layout">
            <form class="card p-4 md:p-5 flex flex-col gap-4" novalidate (submit)="$event.preventDefault(); saveDetailed()">
              <app-card-header icon="pi pi-calendar-plus" level="div">Record a dated trade</app-card-header>
              <div class="grid grid-cols-1 md:grid-cols-2 2xl:grid-cols-4 gap-x-4 gap-y-3">
                <app-field label="Stock, ETF or fund" [required]="true" class="md:col-span-2" [error]="triedD() && !detPick ? 'Search and pick a security' : ''">
                  <p2-security-search (picked)="detPick = $event" /></app-field>
                <ng-container *ngTemplateOutlet="acct" />
                <app-field label="Type" [required]="true"><app-select [options]="kinds" [(ngModel)]="det.kind" name="dk" ariaLabel="Type" /></app-field>
                <app-field label="Date" [required]="true" [error]="triedD() && !det.date ? 'Pick the trade date' : ''">
                  <app-date-field [(ngModel)]="det.date" name="dd" ariaLabel="Trade date" /></app-field>
                @if (det.kind !== 'dividend') {
                  <app-field label="Quantity" [required]="true" [error]="triedD() && !isNum(det.qty) ? 'Enter a quantity' : ''">
                    <input pInputText inputmode="decimal" class="price text-right" [(ngModel)]="det.qty" name="dq" /></app-field>
                  <app-field label="Price per unit (₹)"><input pInputText inputmode="decimal" class="price text-right" [(ngModel)]="det.price" name="dp" /></app-field>
                } @else {
                  <app-field label="Dividend amount (₹)" [required]="true" [error]="triedD() && !isNum(det.amount) ? 'Enter the amount received' : ''">
                    <input pInputText inputmode="decimal" class="price text-right" [(ngModel)]="det.amount" name="da" /></app-field>
                }
                <app-field label="Charges (₹)" hint="Optional: brokerage, STT, stamp duty"><input pInputText inputmode="decimal" class="price text-right" [(ngModel)]="det.charges" name="dc" placeholder="0" /></app-field>
              </div>
              <app-action-bar [flush]="true" primaryLabel="Save transaction" [busy]="busy()" ariaLabel="Trade actions">
                @if (lastSaved()) { <span slot="status" class="text-xs"><i class="pi pi-check-circle text-gain mr-1"></i>{{ lastSaved() }}</span> }
              </app-action-bar>
            </form>
            <ng-container *ngTemplateOutlet="help; context: { $implicit: helpText['detailed'] }" />
          </div>
        }

        <!-- MUTUAL FUND -->
        @case ('mf') {
          <div class="add-layout">
            <form class="card p-4 md:p-5 flex flex-col gap-4" novalidate (submit)="$event.preventDefault(); mfMode === 'sip' ? runSip(true) : saveMF()">
              <app-card-header icon="pi pi-briefcase" level="div">Add a mutual fund</app-card-header>
              <div class="grid grid-cols-1 md:grid-cols-2 2xl:grid-cols-4 gap-x-4 gap-y-3">
                <app-field label="Fund (AMFI)" [required]="true" class="md:col-span-2" [error]="triedM() && !mfPick ? 'Search and pick a fund' : ''">
                  <p2-security-search type="mf" placeholder="Search fund name, AMFI code or ISIN" (picked)="mfPick = $event" /></app-field>
                <ng-container *ngTemplateOutlet="acct" />
                <div class="field md:col-span-2 2xl:col-span-1">
                  <span class="field-label">How do you want to enter it?</span>
                  <div class="flex flex-wrap gap-x-4 gap-y-2 min-h-9 items-center">
                    @for (m of mfModes; track m.value) {
                      <label class="flex items-center gap-2 text-sm cursor-pointer"><p-radiobutton name="mfmode" [value]="m.value" [(ngModel)]="mfMode" (onClick)="sip.set(null)" />{{ m.label }}</label>
                    }
                  </div>
                </div>
              </div>
              @if (mfMode !== 'sip') {
                <div class="grid grid-cols-1 md:grid-cols-2 2xl:grid-cols-4 gap-x-4 gap-y-3">
                  <app-field label="Units" [required]="true" [error]="triedM() && !isNum(mf.qty) ? 'Enter the units you hold' : ''">
                    <input pInputText inputmode="decimal" class="price text-right" [(ngModel)]="mf.qty" name="mq" /></app-field>
                  @if (mfMode === 'nav') {
                    <app-field label="Average NAV (₹)" [required]="true" [error]="triedM() && !isNum(mf.avgCost) ? 'Enter the average NAV' : ''">
                      <input pInputText inputmode="decimal" class="price text-right" [(ngModel)]="mf.avgCost" name="mn" /></app-field>
                  } @else {
                    <app-field label="Amount invested (₹)" [required]="true" [error]="triedM() && !isNum(mf.amount) ? 'Enter the amount invested' : ''">
                      <input pInputText inputmode="decimal" class="price text-right" [(ngModel)]="mf.amount" name="ma" /></app-field>
                  }
                </div>
              } @else {
                <div class="grid grid-cols-1 sm:grid-cols-2 2xl:grid-cols-4 gap-x-4 gap-y-3">
                  <app-field label="SIP amount (₹)" [required]="true" [error]="triedM() && !isNum(sipForm.amount) ? 'Enter the SIP amount' : ''">
                    <input pInputText inputmode="decimal" class="price text-right" [(ngModel)]="sipForm.amount" name="sa" /></app-field>
                  <app-field label="SIP day (1–31)"><app-select [options]="days" [(ngModel)]="sipForm.day" name="sd" ariaLabel="SIP day" /></app-field>
                  <app-field label="Start date" [required]="true" [error]="triedM() && !sipForm.startDate ? 'Pick the first SIP date' : ''">
                    <app-date-field [(ngModel)]="sipForm.startDate" name="ss" ariaLabel="SIP start date" /></app-field>
                  <app-field label="End date" hint="Optional — leave empty if the SIP is running"><app-date-field [(ngModel)]="sipForm.endDate" name="se" [clearable]="true" ariaLabel="SIP end date" /></app-field>
                </div>
                @if (sip(); as s) {
                  <div class="text-sm text-text-muted"><span class="price font-semibold text-text">{{ s.count }}</span> instalments · invested <span class="price font-semibold text-text">{{ s.invested | inr:0 }}</span> · <span class="price">{{ s.units | num }}</span> units
                    @if (s.navBackfilled) { · NAV history fetched }</div>
                  <div class="max-h-72 overflow-auto border border-border rounded-control">
                    <table class="w-full text-xs"><thead class="bg-surface-muted text-text-muted sticky top-0"><tr><th class="p-2 text-left">Scheduled</th><th class="p-2 text-left">NAV date</th><th class="p-2 text-right">NAV</th><th class="p-2 text-right">Units</th></tr></thead><tbody>
                      @for (i of s.instalments; track i.scheduled) {
                        <tr class="border-t border-divider"><td class="p-2 price">{{ i.scheduled }}</td><td class="p-2 text-text-muted price">{{ i.navDate }}</td><td class="p-2 text-right price">{{ i.nav | inr }}</td><td class="p-2 text-right price">{{ i.units | num }}</td></tr>
                      }
                    </tbody></table>
                  </div>
                }
              }
              @if (mfMode !== 'sip') {
                <app-action-bar [flush]="true" primaryLabel="Add fund" [busy]="busy()" ariaLabel="Fund actions" />
              } @else if (sip(); as s) {
                <app-action-bar [flush]="true" primaryType="button" [primaryLabel]="'Add ' + s.count + ' instalments'" [busy]="busy()"
                                (primary)="runSip(false)" ariaLabel="SIP actions">
                  <span slot="status"><span class="price font-semibold text-text">{{ s.count }}</span> instalments · <span class="price font-semibold text-text">{{ s.invested | inr:0 }}</span></span>
                  <p-button type="submit" label="Preview again" icon="pi pi-refresh" severity="secondary" [outlined]="true" [disabled]="busy()" />
                </app-action-bar>
              } @else {
                <app-action-bar [flush]="true" primaryLabel="Preview SIP" primaryIcon="pi pi-eye" [busy]="busy()" ariaLabel="SIP actions" />
              }
            </form>
            <ng-container *ngTemplateOutlet="help; context: { $implicit: helpText['mf'] }" />
          </div>
        }

        <!-- OTHER ASSETS -->
        @case ('other') {
          <div class="add-layout">
            <form class="card p-4 md:p-5 flex flex-col gap-4" novalidate (submit)="$event.preventDefault(); saveAsset()">
              <app-card-header icon="pi pi-box" level="div">Add gold, FD, PPF, property…</app-card-header>
              <ng-container *ngTemplateOutlet="assetFields; context: { $implicit: asset, tried: triedA() }" />
              @if (isMetal(asset)) { <p class="text-xs text-text-muted -mt-1"><i class="pi pi-info-circle mr-1"></i>Valued daily at the IBJA rate for the purity.</p> }
              <app-action-bar [flush]="true" primaryLabel="Add asset" [busy]="busy()" ariaLabel="Asset actions" />
            </form>
            <section class="card p-4 md:p-5 min-w-0">
              <app-card-header class="mb-3" icon="pi pi-wallet" level="div">Your other assets <span class="tab-badge price">{{ assets().length }}</span></app-card-header>
              @for (a of assets(); track a.id) {
                <div class="flex items-center justify-between gap-2 py-2 border-b last:border-0 border-divider text-sm">
                  <div class="min-w-0">
                    <div class="font-semibold truncate">{{ a.label }}</div>
                    <div class="text-xs text-text-muted truncate">{{ kindLabel(a.kind) }}@if (a.qty) { · <span class="price">{{ a.qty | num | mask:'qty' }}</span> {{ a.kind === 'sgb' ? 'units' : 'g' }} }@if (a.purity) { · {{ a.purity }} }</div>
                  </div>
                  <div class="flex items-center gap-1 shrink-0">
                    <span class="price font-semibold mr-2">{{ a.value | inr:0 | mask }}</span>
                    <button type="button" class="icon-btn" (click)="editAsset(a)" [attr.aria-label]="'Edit ' + a.label" title="Edit"><i class="pi pi-pencil"></i></button>
                    <button type="button" class="icon-btn danger" (click)="delAsset(a)" [attr.aria-label]="'Delete ' + a.label" title="Delete"><i class="pi pi-trash"></i></button>
                  </div>
                </div>
              } @empty {
                <app-empty-state icon="pi pi-box" title="No other assets yet" text="Gold, FDs, PPF, EPF, NPS and property you add appear here and count in your portfolio value." />
              }
            </section>
          </div>
        }
      }
    </app-tab-panel>

    <app-form-dialog [(visible)]="assetDlg" title="Edit asset" icon="pi pi-pencil" saveLabel="Save changes" width="44rem"
                     [busy]="busy()" [error]="dlgError()" (save)="saveAssetEdit()">
      <ng-container *ngTemplateOutlet="assetFields; context: { $implicit: assetEdit, tried: triedE() }" />
    </app-form-dialog>

    <ng-template #assetFields let-f let-tried="tried">
      <div class="grid grid-cols-1 sm:grid-cols-2 2xl:grid-cols-3 gap-x-4 gap-y-3">
        <app-field label="Type" [required]="true"><app-select [options]="assetKinds" [(ngModel)]="f.kind" [ngModelOptions]="{ standalone: true }" ariaLabel="Asset type" /></app-field>
        <app-field label="Name" [required]="true" [error]="tried && !f.label.trim() ? 'Give it a name' : ''">
          <input pInputText [(ngModel)]="f.label" [ngModelOptions]="{ standalone: true }" maxlength="80" placeholder="e.g. Mom's bangles, SBI FD" /></app-field>
        @if (isMetal(f)) {
          <app-field [label]="f.kind === 'sgb' ? 'Units (1 unit = 1 g)' : 'Weight (grams)'" [required]="true" [error]="tried && !isNum(f.qty) ? 'Enter the weight' : ''">
            <input pInputText inputmode="decimal" class="price text-right" [(ngModel)]="f.qty" [ngModelOptions]="{ standalone: true }" /></app-field>
          @if (f.kind === 'physical_gold') {
            <app-field label="Purity"><app-select [options]="purities" [(ngModel)]="f.purity" [ngModelOptions]="{ standalone: true }" ariaLabel="Purity" /></app-field>
          }
        }
        <app-field label="Amount invested (₹)"><input pInputText inputmode="decimal" class="price text-right" [(ngModel)]="f.invested" [ngModelOptions]="{ standalone: true }" /></app-field>
        @if (!isMetal(f)) {
          <app-field label="Current value (₹)" [hint]="f.kind === 'fd' ? 'Leave empty to compute from the rate' : ''">
            <input pInputText inputmode="decimal" class="price text-right" [(ngModel)]="f.value" [ngModelOptions]="{ standalone: true }" /></app-field>
        }
        @if (f.kind === 'fd') {
          <app-field label="Interest rate (% p.a.)"><input pInputText inputmode="decimal" class="price text-right" [(ngModel)]="f.rate" [ngModelOptions]="{ standalone: true }" /></app-field>
          <app-field label="Start date"><app-date-field [(ngModel)]="f.startDate" [ngModelOptions]="{ standalone: true }" ariaLabel="FD start date" /></app-field>
          <app-field label="Maturity date"><app-date-field [(ngModel)]="f.maturityDate" [ngModelOptions]="{ standalone: true }" [allowFuture]="true" ariaLabel="FD maturity date" /></app-field>
        }
      </div>
    </ng-template>

    <ng-template #acct>
      <app-field label="Account" hint="Where this holding sits; 'Manual' if you don't care">
        <app-select [options]="accountOpts()" [(ngModel)]="accountId" [ngModelOptions]="{ standalone: true }" ariaLabel="Account" /></app-field>
    </ng-template>

    <ng-template #help let-h>
      <aside class="card p-4 md:p-5 text-sm flex flex-col gap-3 bg-surface-muted/40">
        <app-card-header icon="pi pi-lightbulb" level="div">{{ h.title }}</app-card-header>
        <ul class="flex flex-col gap-2 text-text-muted">
          @for (l of h.lines; track $index) { <li class="flex gap-2"><i class="pi pi-check text-xs text-secondary mt-1"></i><span>{{ l }}</span></li> }
        </ul>
        <div class="flex flex-wrap gap-2 mt-auto pt-2">
          <a routerLink="/holdings" class="btn btn-quiet btn-sm"><i class="pi pi-list text-xs"></i>View holdings</a>
          <a routerLink="/accounts" class="btn btn-quiet btn-sm"><i class="pi pi-building-columns text-xs"></i>Manage accounts</a>
        </div>
      </aside>
    </ng-template>
  `,
  styles: [`
    .add-layout { display: grid; gap: 1rem; align-items: start; grid-template-columns: minmax(0, 1fr); }
    @media (min-width: 1280px) { .add-layout { grid-template-columns: minmax(0, 2fr) minmax(0, 1fr); } }
    @media (min-width: 1920px) { .add-layout { grid-template-columns: minmax(0, 3fr) minmax(0, 1fr); } }
  `],
})
export class AddPortfolio implements OnInit {
  private svc = inject(PortfolioService);
  private router = inject(Router);
  private notify = inject(NotifyService);
  private confirm = inject(ConfirmService);
  tab = input<string | undefined>(undefined); // ?tab=
  importId = input<string | undefined>(undefined, { alias: 'import' }); // ?import=<id> (broker sync)

  readonly tabItems: TabItem[] = [
    { key: 'import', label: 'Import statement', icon: 'pi pi-upload' },
    { key: 'quick', label: 'Quick add', icon: 'pi pi-bolt' },
    { key: 'detailed', label: 'Dated trade', icon: 'pi pi-calendar-plus' },
    { key: 'mf', label: 'Mutual fund / SIP', icon: 'pi pi-briefcase' },
    { key: 'other', label: 'Other assets', icon: 'pi pi-box' },
  ];
  readonly helpText: Record<string, { title: string; lines: string[] }> = {
    quick: { title: 'Quick add', lines: [
      'Quantity and average price are enough to see value, P&L, day change and weight.',
      'No dates means no XIRR or tax terms yet — open the holding later and use "Add buy dates".',
      'Adding the same stock again to the same account updates it.'] },
    detailed: { title: 'Dated trades', lines: [
      'Each buy or sell with its date. Lots are matched FIFO.',
      'You get XIRR, realised P&L and short/long-term status per lot.',
      'Dividends need only the amount received.'] },
    mf: { title: 'Mutual funds', lines: [
      'Units + average NAV, or units + amount invested, for a quick entry.',
      'The SIP generator creates every instalment at the historical NAV — preview first, nothing is saved until you add.',
      'Many funds? Import instead (Import statement tab): a CAS PDF brings every transaction; the Groww mutual funds holdings statement (xlsx) brings units and amount invested.'] },
  };

  tabValue = signal('import');
  accounts = signal<Account[]>([]);
  assets = signal<Asset[]>([]);
  accountId: string | number = '';
  accountOpts = computed(() => [
    { label: 'Manual (default)', value: '' },
    ...this.accounts().filter((a) => !(a.provider === 'manual' && a.label === 'Manual')).map((a) => ({ label: a.label, value: a.id })),
  ]);
  kinds = TXN_KINDS.map((k) => ({ label: k.replace('_', ' ').replace(/^./, (c) => c.toUpperCase()), value: k }));
  assetKinds = ASSET_KINDS;
  purities = [{ label: '24K (999)', value: '999' }, { label: '995', value: '995' }, { label: '22K (916)', value: '916' }];
  days = Array.from({ length: 31 }, (_, i) => String(i + 1));
  isNum = isNum;
  busy = signal(false);
  lastSaved = signal('');
  dlgError = signal('');
  triedQ = signal(false);
  triedD = signal(false);
  triedM = signal(false);
  triedA = signal(false);
  triedE = signal(false);

  quickPick: SecurityPick | null = null;
  quick = { qty: '', avgCost: '' };
  detPick: SecurityPick | null = null;
  det = { kind: 'buy', date: '', qty: '', price: '', charges: '', amount: '' };
  mfPick: SecurityPick | null = null;
  mfModes = [{ value: 'nav', label: 'Units + average NAV' }, { value: 'amount', label: 'Units + amount invested' }, { value: 'sip', label: 'SIP generator' }];
  mfMode = 'nav';
  mf = { qty: '', avgCost: '', amount: '' };
  sipForm = { amount: '', day: '5', startDate: '', endDate: '' };
  sip = signal<SipPreview | null>(null);
  asset: AssetForm = blankAsset();
  assetDlg = false;
  assetEdit: AssetForm = blankAsset();
  private editingAsset: Asset | null = null;

  ngOnInit() {
    const t = this.tab();
    if (t && this.tabItems.some((x) => x.key === t)) this.tabValue.set(t);
    if (this.importId()) this.tabValue.set('import');
    this.svc.accounts().subscribe((a) => this.accounts.set(a));
    this.loadAssets();
  }

  setTab(k: string) {
    if (!k || k === this.tabValue()) return;
    this.tabValue.set(k);
    this.router.navigate([], { queryParams: { tab: k === 'import' ? null : k, import: null }, queryParamsHandling: 'merge', replaceUrl: true });
  }

  private acc(): Record<string, unknown> { return this.accountId ? { accountId: +this.accountId } : {}; }
  private sec(p: SecurityPick): Record<string, unknown> { return p.type === 'instrument' ? { instrumentId: p.id } : { schemeCode: p.id }; }
  private accName() { return this.accountId ? (this.accounts().find((a) => a.id === +this.accountId)?.label ?? 'account') : 'Manual'; }

  saveQuick() {
    this.triedQ.set(true);
    if (!this.quickPick || !isNum(this.quick.qty) || !isNum(this.quick.avgCost)) return;
    this.busy.set(true);
    const name = this.quickPick.label;
    this.svc.quick({ ...this.acc(), ...this.sec(this.quickPick), qty: this.quick.qty.trim(), avgCost: this.quick.avgCost.trim() }).subscribe({
      next: () => { this.busy.set(false); this.notify.success(`${name} added to '${this.accName()}'`); this.quick = { qty: '', avgCost: '' }; this.triedQ.set(false); },
      error: (e) => { this.busy.set(false); this.notify.error(e, `Could not add ${name}`); },
    });
  }

  saveDetailed() {
    this.triedD.set(true);
    const d = this.det;
    if (!this.detPick || !d.date || (d.kind === 'dividend' ? !isNum(d.amount) : !isNum(d.qty))) return;
    const body: Record<string, unknown> = { ...this.acc(), ...this.sec(this.detPick), kind: d.kind, date: d.date, qty: d.kind === 'dividend' ? '0' : d.qty.trim() };
    if (d.price.trim() && d.kind !== 'dividend') body['price'] = d.price.trim();
    if (d.charges.trim()) body['charges'] = d.charges.trim();
    if (d.amount.trim() && d.kind === 'dividend') body['amount'] = d.amount.trim();
    this.busy.set(true);
    const name = this.detPick.label;
    this.svc.addTxn(body).subscribe({
      next: (r) => {
        this.busy.set(false);
        const h = (r as { holding: { qty: string; avgCost: string } | null }).holding;
        this.lastSaved.set(h ? `Now holding ${+h.qty} @ ₹${h.avgCost}` : 'Saved.');
        this.notify.success(`${d.kind.replace('_', ' ')} of ${name} on ${d.date} saved`);
        this.det = { ...this.det, qty: '', price: '', charges: '', amount: '' };
        this.triedD.set(false);
      },
      error: (e) => { this.busy.set(false); this.notify.error(e, 'Could not save the transaction'); },
    });
  }

  saveMF() {
    this.triedM.set(true);
    if (!this.mfPick || !isNum(this.mf.qty) || (this.mfMode === 'nav' ? !isNum(this.mf.avgCost) : !isNum(this.mf.amount))) return;
    const body: Record<string, unknown> = { ...this.acc(), schemeCode: this.mfPick.id, qty: this.mf.qty.trim() };
    if (this.mfMode === 'nav') body['avgCost'] = this.mf.avgCost.trim();
    else body['amount'] = this.mf.amount.trim();
    this.busy.set(true);
    const name = this.mfPick.label;
    this.svc.quick(body).subscribe({
      next: () => { this.busy.set(false); this.notify.success(`${name} added`); this.mf = { qty: '', avgCost: '', amount: '' }; this.triedM.set(false); },
      error: (e) => { this.busy.set(false); this.notify.error(e, `Could not add ${name}`); },
    });
  }

  runSip(dryRun: boolean) {
    this.triedM.set(true);
    const f = this.sipForm;
    if (!this.mfPick || !isNum(f.amount) || !f.startDate) return;
    const body: Record<string, unknown> = { ...this.acc(), schemeCode: this.mfPick.id, amount: f.amount.trim(), day: +f.day, startDate: f.startDate, dryRun };
    if (f.endDate) body['endDate'] = f.endDate;
    this.busy.set(true);
    this.svc.sip(body).subscribe({
      next: (r) => {
        this.busy.set(false);
        if (dryRun) this.sip.set(r as unknown as SipPreview);
        else {
          this.notify.success(`Added ${r['added']} SIP instalments (${r['skippedExisting']} already there)`);
          this.sip.set(null);
          this.router.navigateByUrl('/mutual-funds');
        }
      },
      error: (e) => { this.busy.set(false); this.notify.error(e, dryRun ? 'Could not preview the SIP' : 'Could not add the SIP'); },
    });
  }

  isMetal(f: { kind: string }) { return METALS.includes(f.kind); }
  kindLabel(k: string) { return ASSET_KINDS.find((x) => x.value === k)?.label ?? k; }

  loadAssets() { this.svc.assets().subscribe((r) => this.assets.set(r.assets)); }

  private assetBody(a: AssetForm): Record<string, unknown> {
    const body: Record<string, unknown> = { kind: a.kind, label: a.label.trim() };
    if (this.isMetal(a)) body['qty'] = a.qty.trim();
    if (a.kind === 'physical_gold') body['purity'] = a.purity;
    if (a.invested.trim()) body['invested'] = a.invested.trim();
    if (a.value.trim() && !this.isMetal(a)) body['value'] = a.value.trim();
    if (a.kind === 'fd') {
      const meta: Record<string, unknown> = {};
      if (a.rate) meta['rate'] = Number(a.rate);
      if (a.startDate) meta['start_date'] = a.startDate;
      if (a.maturityDate) meta['maturity_date'] = a.maturityDate;
      body['meta'] = meta;
    }
    return body;
  }
  private assetValid(a: AssetForm) { return !!a.label.trim() && (!this.isMetal(a) || isNum(a.qty)); }

  saveAsset() {
    this.triedA.set(true);
    if (!this.assetValid(this.asset)) return;
    this.busy.set(true);
    this.svc.createAsset(this.assetBody(this.asset)).subscribe({
      next: (r) => {
        this.busy.set(false);
        this.notify.success(`${r.label} added — ₹${Number(r.value).toLocaleString('en-IN')}`);
        this.asset = blankAsset(this.asset.kind);
        this.triedA.set(false);
        this.loadAssets();
      },
      error: (e) => { this.busy.set(false); this.notify.error(e, 'Could not add the asset'); },
    });
  }

  editAsset(a: Asset) {
    const m = a.meta ?? {};
    this.editingAsset = a;
    this.assetEdit = {
      kind: a.kind, label: a.label, qty: a.qty ?? '', purity: a.purity ?? '999', invested: a.invested && a.invested !== '0' ? a.invested : '',
      value: a.enteredValue ?? '', rate: m['rate'] !== undefined ? String(m['rate']) : '', startDate: (m['start_date'] as string) ?? '', maturityDate: (m['maturity_date'] as string) ?? '',
    };
    this.triedE.set(false);
    this.dlgError.set('');
    this.assetDlg = true;
  }

  saveAssetEdit() {
    this.triedE.set(true);
    const a = this.editingAsset;
    if (!a || !this.assetValid(this.assetEdit)) return;
    this.busy.set(true);
    this.svc.updateAsset(a.id, this.assetBody(this.assetEdit)).subscribe({
      next: (r) => { this.busy.set(false); this.assetDlg = false; this.notify.success(`${r.label} updated`); this.loadAssets(); },
      error: (e) => { this.busy.set(false); this.dlgError.set(apiError(e)); },
    });
  }

  async delAsset(a: Asset) {
    const ok = await this.confirm.ask({ header: 'Delete asset', message: `Delete '${a.label}' (${this.kindLabel(a.kind)}, ₹${Number(a.value).toLocaleString('en-IN')})? This cannot be undone.` });
    if (!ok) return;
    this.svc.deleteAsset(a.id).subscribe({
      next: () => { this.notify.success(`'${a.label}' deleted`); this.loadAssets(); },
      error: (e) => this.notify.error(e, `Could not delete '${a.label}'`),
    });
  }
}
