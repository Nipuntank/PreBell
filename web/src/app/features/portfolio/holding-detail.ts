import { DatePipe, Location } from '@angular/common';
import { Component, inject, input, OnInit, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, Router, RouterLink } from '@angular/router';
import { ButtonModule } from 'primeng/button';
import { InputText } from 'primeng/inputtext';
import { InrPipe, NumPipe, PctPipe } from '../../shared/format.pipes';
import { FlashDirective } from '../../shared/motion.directives';
import { Skeleton } from '../../shared/skeleton';
import { PortfolioService } from './portfolio.service';
import { apiError } from '../../core/api.service';
import { ConfirmService } from '../../core/confirm.service';
import { NotifyService } from '../../core/notify.service';
import { AppDateField } from '../../shared/date-field';
import { AppField } from '../../shared/field';
import { FormDialog } from '../../shared/form-dialog';
import { TxnDialog, TxnTarget } from './txn-dialog';
import { HoldingDetail as Detail, Txn, xirrPct } from './portfolio.types';
import { ErrorBanner } from '../../shared/error-banner';
import { changeClass, plusSign } from '../../shared/format';
import { MaskPipe } from '../../shared/privacy';

@Component({
  selector: 'p2-holding-detail',
  imports: [RouterLink, FormsModule, DatePipe, ButtonModule, InputText, InrPipe, PctPipe, NumPipe, FlashDirective, Skeleton, FormDialog, AppField, AppDateField, TxnDialog, ErrorBanner, MaskPipe],
  styles: [`
    .conv-grid, .conv-row { display: grid; gap: 0.5rem; align-items: center;
      grid-template-columns: minmax(0, 1.35fr) minmax(0, 1fr) minmax(0, 1fr) minmax(0, 1fr) 2rem; }
    @media (max-width: 639px) {
      .conv-row { grid-template-columns: minmax(0, 1fr) minmax(0, 1fr); gap: 0.625rem 0.75rem; padding: 0.75rem;
        border: 1px solid var(--border); border-radius: var(--radius-control); background: var(--surface-muted); }
    }
  `],
  template: `
    <a routerLink="/holdings" class="link text-sm"><i class="pi pi-arrow-left mr-1 text-xs"></i>Holdings</a>
    <app-error-banner class="my-3" [message]="error()" />
    @if (d(); as d) {
      <div class="flex flex-wrap items-end justify-between gap-3 mt-2 mb-5 fade-up">
        <div class="min-w-0">
          <h1 class="text-2xl font-bold tracking-tight truncate">{{ d.holding ? (d.holding.symbol || d.holding.name) : 'Closed position' }}</h1>
          @if (d.holding; as h) {
            <div class="page-sub">{{ h.symbol ? h.name + ' · ' : '' }}{{ h.accountLabel }} · {{ h.assetType.toUpperCase() }}@if (h.isin) { · {{ h.isin }} }</div>
          }
        </div>
        <div class="flex flex-wrap items-center gap-3">
          @if (d.holding; as h) {
            <div class="text-right mr-2">
              <div class="text-2xl font-bold price" [appFlash]="h.ltp">{{ h.ltp | inr }}</div>
              <div class="text-xs text-text-muted">{{ h.priceSource === 'quote' ? 'live' : h.priceSource === 'nav' ? 'NAV' : 'last close' }}@if (h.priceAsOf) { · {{ h.priceAsOf.slice(0, 10) }} }</div>
            </div>
          }
          @if (d.txns.length) { <p-button label="Add transaction" icon="pi pi-plus" (onClick)="openTxn(null)" /> }
          @else if (d.holding) { <p-button label="Edit" icon="pi pi-pencil" severity="secondary" [outlined]="true" (onClick)="openQuick()" ariaLabel="Edit quantity and average price" /> }
          <p-button label="Delete holding" icon="pi pi-trash" severity="danger" [outlined]="true" (onClick)="delHolding()" />
        </div>
      </div>

      @if (d.holding; as h) {
        <div class="grid grid-cols-2 md:grid-cols-3 xl:grid-cols-6 gap-3 mb-5 text-sm stagger">
          <div class="card p-4"><div class="text-xs font-semibold text-text-muted">Quantity</div><div class="text-lg price font-bold mt-0.5">{{ h.qty | num | mask:'qty' }}</div></div>
          <div class="card p-4"><div class="text-xs font-semibold text-text-muted">Avg cost</div><div class="text-lg price font-bold mt-0.5">{{ h.avgCost | inr | mask }}</div></div>
          <div class="card p-4"><div class="text-xs font-semibold text-text-muted">Invested → Value</div><div class="text-lg price font-bold mt-0.5">{{ h.value | inr:0 | mask }}</div><div class="text-xs text-text-muted price">from {{ h.invested | inr:0 | mask }}</div></div>
          <div class="card p-4"><div class="text-xs font-semibold text-text-muted">Unrealised P&amp;L</div><div class="text-lg price font-bold mt-0.5" [class]="cls(h.pnl)" [appFlash]="h.pnl">{{ plus(h.pnl) }}{{ h.pnl | inr:0 | mask }}</div><div class="text-xs price font-semibold" [class]="cls(h.pnl)">{{ h.pnlPct | pct | mask:'pct' }}</div></div>
          <div class="card p-4"><div class="text-xs font-semibold text-text-muted">Realised P&amp;L</div><div class="text-lg price font-bold mt-0.5" [class]="cls(h.realisedPnl)">{{ plus(h.realisedPnl) }}{{ h.realisedPnl | inr:0 | mask }}</div></div>
          <div class="card p-4"><div class="text-xs font-semibold text-text-muted">XIRR</div>
            <div class="text-lg price font-bold mt-0.5">@if (h.xirr !== null) { <span [class]="cls(h.xirr)">{{ x(h.xirr) | pct | mask:'pct' }}</span> } @else { <span class="text-sm font-normal text-text-muted">{{ h.xirrHint || '—' }}</span> }</div></div>
        </div>
      } @else {
        <p class="text-sm text-text-muted mb-4">Fully sold. Realised P&amp;L: <span class="price font-semibold" [class]="cls(d.raw.realisedPnl)">{{ plus(d.raw.realisedPnl) }}{{ d.raw.realisedPnl | inr | mask }}</span></p>
      }

      @if (!d.txns.length) {
        <div class="card p-4 md:p-5 mb-5 fade-up flex flex-wrap items-center justify-between gap-4">
          <div class="flex items-start gap-3 min-w-0">
            <span class="chip-icon"><i class="pi pi-calendar"></i></span>
            <div class="min-w-0">
              <div class="font-semibold">{{ d.raw.entryMode === 'quick' ? 'Quick entry' : 'Imported holding' }} — no buy dates</div>
              <p class="text-sm text-text-muted">Quantity <span class="price">{{ d.raw.qty | num | mask:'qty' }}</span> at <span class="price">{{ d.raw.avgCost | inr | mask }}</span>. Add the dates you bought on to get XIRR and short/long-term tax status.</p>
            </div>
          </div>
          <div class="flex flex-wrap gap-2">
            <p-button label="Edit quantity & price" icon="pi pi-pencil" severity="secondary" [outlined]="true" (onClick)="openQuick()" />
            <p-button label="Add buy dates" icon="pi pi-calendar-plus" (onClick)="openConvert()" />
          </div>
        </div>
      }

      <div class="grid gap-4" [class.2xl:grid-cols-2]="d.lots.length && d.txns.length">
        @if (d.lots.length) {
          <section class="card overflow-hidden fade-up">
            <div class="card-title px-4 pt-4 pb-3"><span class="chip-icon"><i class="pi pi-objects-column"></i></span>Open lots (FIFO)</div>
            <div class="overflow-x-auto">
              <table class="w-full text-sm min-w-[40rem]">
                <thead class="text-xs text-text-muted bg-surface-muted"><tr class="border-y border-divider">
                  <th class="text-left p-2 pl-4">Bought</th><th class="text-right p-2">Qty</th><th class="text-right p-2">Cost/unit</th>
                  <th class="text-right p-2">Value</th><th class="text-right p-2">P&amp;L</th><th class="text-left p-2 pr-4">Tax term</th></tr></thead>
                <tbody>
                  @for (l of d.lots; track $index) {
                    <tr class="border-b last:border-0 border-divider hover:bg-surface-hover">
                      <td class="p-2 pl-4 whitespace-nowrap"><span class="price">{{ l.buyDate | date: 'd MMM y' }}</span> <span class="text-xs text-text-faint">({{ l.holdingDays }} d)</span>@if (l.bonus) { <span class="tag ml-1">bonus</span> }</td>
                      <td class="p-2 text-right price">{{ l.qty | num | mask:'qty' }}</td>
                      <td class="p-2 text-right price">{{ l.costPerUnit | inr | mask }}</td>
                      <td class="p-2 text-right price">{{ l.value | inr:0 | mask }}</td>
                      <td class="p-2 text-right price" [class]="cls(l.pnl)">{{ plus(l.pnl) }}{{ l.pnl | inr:0 | mask }}</td>
                      <td class="p-2 pr-4">
                        @switch (l.term) {
                          @case ('long') { <span class="tag">Long-term</span> }
                          @case ('short') { <span class="text-warn-text font-semibold">Short-term</span> <span class="text-xs text-text-muted">· LT from {{ l.longTermFrom | date: 'd MMM y' }}</span> }
                          @default { <span class="text-text-muted">Slab rate</span> }
                        }
                      </td>
                    </tr>
                  }
                </tbody>
              </table>
            </div>
          </section>
        }

        @if (d.txns.length) {
          <section class="card overflow-hidden fade-up">
            <div class="card-title px-4 pt-4 pb-3"><span class="chip-icon"><i class="pi pi-list"></i></span>Transactions <span class="tab-badge price">{{ d.txns.length }}</span></div>
            <div class="overflow-x-auto">
              <table class="w-full text-sm min-w-[42rem]">
                <thead class="text-xs text-text-muted bg-surface-muted"><tr class="border-y border-divider">
                  <th class="text-left p-2 pl-4">Date</th><th class="text-left p-2">Type</th><th class="text-right p-2">Qty</th><th class="text-right p-2">Price</th>
                  <th class="text-right p-2">Amount</th><th class="text-right p-2">Charges</th><th class="text-left p-2">Source</th><th class="p-2 pr-4 relative"><span class="sr-only">Actions</span></th></tr></thead>
                <tbody>
                  @for (t of d.txns; track t.id) {
                    <tr class="border-b last:border-0 border-divider hover:bg-surface-hover">
                      <td class="p-2 pl-4 whitespace-nowrap price">{{ t.txnDate | date: 'd MMM y' }}</td><td class="p-2 capitalize">{{ t.kind.replace('_', ' ') }}</td>
                      <td class="p-2 text-right price">{{ t.qty | num | mask:'qty' }}</td><td class="p-2 text-right price">{{ t.price | inr | mask }}</td>
                      <td class="p-2 text-right price">{{ t.amount | inr | mask }}</td><td class="p-2 text-right price">{{ t.charges | inr | mask }}</td>
                      <td class="p-2 text-xs text-text-muted">{{ t.source }}</td>
                      <td class="p-2 pr-4 text-right whitespace-nowrap">
                        <button type="button" class="icon-btn" (click)="openTxn(t)" [attr.aria-label]="'Edit ' + t.kind + ' on ' + t.txnDate" title="Edit"><i class="pi pi-pencil"></i></button>
                        <button type="button" class="icon-btn danger" (click)="delTxn(t)" [attr.aria-label]="'Delete ' + t.kind + ' on ' + t.txnDate" title="Delete"><i class="pi pi-trash"></i></button>
                      </td>
                    </tr>
                  }
                </tbody>
              </table>
            </div>
          </section>
        }
      </div>

      <!-- edit quick entry -->
      <app-form-dialog [(visible)]="quickOpen" title="Edit quantity & price" icon="pi pi-pencil" [subtitle]="(d.holding?.symbol || d.holding?.name || '') + ' · ' + (d.holding?.accountLabel || '')"
                       saveLabel="Save" [busy]="busy()" [error]="dlgError()" width="30rem" (save)="saveQuick()">
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-x-4 gap-y-3">
          <app-field label="Quantity" [required]="true" [error]="tried() && !num(qEdit.qty) ? 'Enter a quantity above 0' : ''">
            <input pInputText inputmode="decimal" class="price text-right" [(ngModel)]="qEdit.qty" /></app-field>
          <app-field label="Average price (₹)" [required]="true" [error]="tried() && !num(qEdit.avgCost) ? 'Enter the average price' : ''">
            <input pInputText inputmode="decimal" class="price text-right" [(ngModel)]="qEdit.avgCost" /></app-field>
        </div>
      </app-form-dialog>

      <!-- Phase 6: quick entry → dated buys -->
      <app-form-dialog [(visible)]="convOpen" title="Add buy dates" icon="pi pi-calendar-plus" width="min(760px, 95vw)"
                       saveLabel="Convert" [busy]="convBusy()" [error]="convError()" (save)="saveConvert()"
                       subtitle="Enter each purchase with its date. This replaces the quick entry with dated transactions, so XIRR and tax terms work.">
        <div class="hidden sm:grid conv-grid text-xs font-semibold text-text-muted px-0.5">
          <span>Date</span><span class="text-right">Quantity</span><span class="text-right">Price / unit (₹)</span><span class="text-right">Charges (₹)</span><span></span>
        </div>
        <div class="flex flex-col gap-3 sm:gap-2 -mt-2">
          @for (b of convRows; track $index; let i = $index) {
            <div class="conv-row">
              <div class="flex items-center justify-between sm:hidden col-span-2">
                <span class="text-xs font-semibold text-text-muted">Buy {{ i + 1 }}</span>
                <button type="button" class="icon-btn danger" (click)="convRows.splice(i, 1)" [disabled]="convRows.length === 1" [attr.aria-label]="'Remove buy ' + (i + 1)"><i class="pi pi-times"></i></button>
              </div>
              <label class="field col-span-2 sm:col-span-1"><span class="field-label sm:sr-only">Date</span><app-date-field [(ngModel)]="b.date" [ariaLabel]="'Date of buy ' + (i + 1)" /></label>
              <label class="field"><span class="field-label sm:sr-only">Quantity</span><input pInputText inputmode="decimal" class="price text-right" [(ngModel)]="b.qty" [attr.aria-label]="'Quantity of buy ' + (i + 1)" /></label>
              <label class="field"><span class="field-label sm:sr-only">Price / unit (₹)</span><input pInputText inputmode="decimal" class="price text-right" [(ngModel)]="b.price" [attr.aria-label]="'Price of buy ' + (i + 1)" /></label>
              <label class="field col-span-2 sm:col-span-1"><span class="field-label sm:sr-only">Charges (₹)</span><input pInputText inputmode="decimal" class="price text-right" [(ngModel)]="b.charges" placeholder="0" [attr.aria-label]="'Charges of buy ' + (i + 1)" /></label>
              <button type="button" class="icon-btn danger hidden sm:inline-flex" (click)="convRows.splice(i, 1)" [disabled]="convRows.length === 1" [attr.aria-label]="'Remove buy ' + (i + 1)"><i class="pi pi-times"></i></button>
            </div>
          }
        </div>
        <div class="text-sm">
          <p-button label="Another buy" icon="pi pi-plus" size="small" [text]="true" (onClick)="convRows.push({ date: '', qty: '', price: '', charges: '' })" />
        </div>
        <span slot="status" class="price font-semibold" [class.text-loss]="convSum() !== +d.raw.qty" [class.text-secondary]="convSum() === +d.raw.qty"><i class="pi mr-1 text-xs" [class.pi-check-circle]="convSum() === +d.raw.qty" [class.pi-exclamation-circle]="convSum() !== +d.raw.qty"></i>Total {{ convSum() | num }} / {{ d.raw.qty | num }}</span>
      </app-form-dialog>

      <p2-txn-dialog [(visible)]="txnOpen" [txn]="txnEdit()" [target]="txnTarget()" [name]="(d.holding?.symbol || d.holding?.name || '') + (d.holding ? ' · ' + d.holding.accountLabel : '')" (saved)="afterTxn($event)" />
    } @else if (!error()) {
      <div class="mt-3"><app-skeleton variant="tiles" [count]="6" /></div>
      <div class="mt-4"><app-skeleton variant="table" [count]="5" /></div>
    }
  `,
})
export class HoldingDetail implements OnInit {
  private svc = inject(PortfolioService);
  private router = inject(Router);
  private route = inject(ActivatedRoute);
  private location = inject(Location);
  private actionDone = false;
  private confirm = inject(ConfirmService);
  private notify = inject(NotifyService);
  id = input.required<string>(); // route param (withComponentInputBinding)
  d = signal<Detail | null>(null);
  error = signal('');
  cls = changeClass;
  plus = plusSign;
  x = xirrPct;
  num = (v: string) => v.trim() !== '' && Number(v) > 0;

  // edit quick entry
  quickOpen = false;
  qEdit = { qty: '', avgCost: '' };
  busy = signal(false);
  dlgError = signal('');
  tried = signal(false);

  // add / edit transaction
  txnOpen = false;
  txnEdit = signal<Txn | null>(null);
  txnTarget = signal<TxnTarget | null>(null);

  // Phase 6 "Add buy dates"
  convOpen = false;
  convRows: { date: string; qty: string; price: string; charges: string }[] = [];
  convError = signal('');
  convBusy = signal(false);

  ngOnInit() { this.load(); }

  /** `?action=edit|buy-dates` (from the Holdings "⋮" menu) opens that dialog once, then leaves the URL clean. */
  private runAction() {
    const a = this.route.snapshot.queryParamMap.get('action');
    if (!a || this.actionDone) return;
    this.actionDone = true;
    this.location.replaceState(this.router.url.split('?')[0]); // no router navigation (it would cut the view transition)
    if (this.d()!.txns.length || !this.d()!.holding) return;
    if (a === 'edit') this.openQuick();
    else if (a === 'buy-dates') this.openConvert();
  }

  private label() {
    const d = this.d()!;
    return d.holding?.symbol || d.holding?.name || 'this holding';
  }

  load() {
    this.svc.holding(+this.id()).subscribe({
      next: (d) => { this.d.set(d); this.error.set(''); this.runAction(); },
      error: (e) => this.error.set(apiError(e)),
    });
  }

  openQuick() {
    const r = this.d()!.raw;
    this.qEdit = { qty: r.qty, avgCost: r.avgCost };
    this.tried.set(false);
    this.dlgError.set('');
    this.quickOpen = true;
  }

  saveQuick() {
    this.tried.set(true);
    if (!this.num(this.qEdit.qty) || !this.num(this.qEdit.avgCost)) return;
    this.busy.set(true);
    this.svc.updateHolding(this.d()!.raw.id, { qty: this.qEdit.qty.trim(), avgCost: this.qEdit.avgCost.trim() }).subscribe({
      next: () => { this.busy.set(false); this.quickOpen = false; this.notify.success(`${this.label()} updated`); this.load(); },
      error: (e) => { this.busy.set(false); this.dlgError.set(apiError(e)); },
    });
  }

  openTxn(t: Txn | null) {
    const r = this.d()!.raw;
    this.txnEdit.set(t);
    this.txnTarget.set({ accountId: r.accountId, instrumentId: r.instrumentId, schemeCode: r.schemeCode, label: this.label() });
    this.txnOpen = true;
  }

  afterTxn(r: { holding: unknown }) {
    if (r?.holding === null) { this.router.navigateByUrl('/holdings'); return; }
    this.load();
  }

  openConvert() {
    const r = this.d()!.raw;
    this.convRows = [{ date: '', qty: r.qty, price: r.avgCost, charges: '' }];
    this.convError.set('');
    this.convOpen = true;
  }

  convSum(): number {
    // integer-safe sum to 6 decimals (units)
    const s = this.convRows.reduce((a, b) => a + Math.round((Number(b.qty) || 0) * 1e6), 0);
    return s / 1e6;
  }

  saveConvert() {
    const buys = this.convRows.map((b) => ({ date: b.date, qty: b.qty.trim(), price: b.price.trim() || '0', ...(b.charges.trim() ? { charges: b.charges.trim() } : {}) }));
    if (buys.some((b) => !b.date || !b.qty)) { this.convError.set('Every buy needs a date and a quantity.'); return; }
    if (this.convSum() !== +this.d()!.raw.qty) { this.convError.set(`The quantities add up to ${this.convSum()}, but the holding has ${+this.d()!.raw.qty}.`); return; }
    this.convBusy.set(true);
    this.svc.addBuyDates(this.d()!.raw.id, buys).subscribe({
      next: () => { this.convBusy.set(false); this.convOpen = false; this.notify.success(`${buys.length} dated buy(s) added to ${this.label()}`); this.load(); },
      error: (e) => { this.convBusy.set(false); this.convError.set(apiError(e)); },
    });
  }

  async delTxn(t: Txn) {
    const ok = await this.confirm.ask({ header: 'Delete transaction', message: `Delete the ${t.kind.replace('_', ' ')} of ${+t.qty} on ${t.txnDate}? Lots and P&L are recalculated.` });
    if (!ok) return;
    this.svc.deleteTxn(t.id).subscribe({
      next: (r) => {
        this.notify.success(`${t.kind.replace('_', ' ')} on ${t.txnDate} deleted`);
        if ((r as { holding: unknown }).holding) this.load(); else this.router.navigateByUrl('/holdings');
      },
      error: (e) => this.notify.error(e, 'Could not delete the transaction'),
    });
  }

  async delHolding() {
    const d = this.d()!;
    const n = d.txns.length;
    const what = `${this.label()}${d.holding ? ` (${+d.holding.qty} in '${d.holding.accountLabel}')` : ''}`;
    const ok = await this.confirm.ask({
      header: 'Delete holding',
      message: n ? `Delete ${what} and its ${n} transaction${n === 1 ? '' : 's'} and tax lots? This cannot be undone.` : `Delete ${what}? This cannot be undone.`,
    });
    if (!ok) return;
    this.svc.deleteHolding(d.raw.id).subscribe({
      next: () => { this.notify.success(`${this.label()} deleted`); this.router.navigateByUrl('/holdings'); },
      error: (e) => this.notify.error(e, 'Could not delete the holding'),
    });
  }
}
