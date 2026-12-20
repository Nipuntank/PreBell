import { Component, effect, inject, input, model, output, signal, untracked } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { InputText } from 'primeng/inputtext';
import { NotifyService } from '../../core/notify.service';
import { apiError } from '../../core/api.service';
import { AppDateField } from '../../shared/date-field';
import { AppField } from '../../shared/field';
import { FormDialog } from '../../shared/form-dialog';
import { AppSelect } from '../../shared/select';
import { PortfolioService } from './portfolio.service';
import { Txn, TXN_KINDS } from './portfolio.types';

interface Form { kind: string; date: string; qty: string; price: string; charges: string; amount: string; note: string }

/** Where a new transaction goes (account + security). Not needed when editing. */
export interface TxnTarget { accountId: number; instrumentId: number | null; schemeCode: number | null; label: string }

const blank = (): Form => ({ kind: 'buy', date: '', qty: '', price: '', charges: '', amount: '', note: '' });
const isNum = (s: string) => s.trim() !== '' && Number.isFinite(Number(s)) && Number(s) >= 0;

/**
 * Add / edit one transaction in a dialog. Used by the holding page and the Transactions page.
 *   <p2-txn-dialog [(visible)]="open" [txn]="editing" [target]="target" (saved)="reload()" />
 */
@Component({
  selector: 'p2-txn-dialog',
  imports: [FormsModule, InputText, FormDialog, AppField, AppSelect, AppDateField],
  template: `
    <app-form-dialog [(visible)]="visible" [title]="txn() ? 'Edit transaction' : 'Add transaction'" [icon]="txn() ? 'pi pi-pencil' : 'pi pi-plus'"
                     [subtitle]="subtitle()" [saveLabel]="txn() ? 'Save changes' : 'Add transaction'" width="44rem"
                     [busy]="busy()" [error]="err()" (save)="save()">
      <div class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-x-4 gap-y-3">
        <app-field label="Type" [required]="true"><app-select [options]="kinds" [(ngModel)]="f.kind" ariaLabel="Type" /></app-field>
        <app-field label="Date" [required]="true" [error]="tried() && !f.date ? 'Pick the trade date' : ''">
          <app-date-field [(ngModel)]="f.date" ariaLabel="Date" /></app-field>
        <app-field label="Quantity" [required]="f.kind !== 'dividend'" [error]="tried() && f.kind !== 'dividend' && !isNum(f.qty) ? 'Enter a quantity' : ''">
          <input pInputText inputmode="decimal" class="price text-right" [(ngModel)]="f.qty" /></app-field>
        <app-field label="Price per unit (₹)" [error]="tried() && f.price && !isNum(f.price) ? 'Not a number' : ''">
          <input pInputText inputmode="decimal" class="price text-right" [(ngModel)]="f.price" /></app-field>
        <app-field label="Amount (₹)" hint="Dividend amount, or total when there is no price">
          <input pInputText inputmode="decimal" class="price text-right" [(ngModel)]="f.amount" /></app-field>
        <app-field label="Charges (₹)" hint="Brokerage, STT, stamp duty">
          <input pInputText inputmode="decimal" class="price text-right" [(ngModel)]="f.charges" placeholder="0" /></app-field>
        <app-field label="Note" class="sm:col-span-2 lg:col-span-3"><input pInputText [(ngModel)]="f.note" maxlength="500" /></app-field>
      </div>
    </app-form-dialog>
  `,
})
export class TxnDialog {
  private svc = inject(PortfolioService);
  private notify = inject(NotifyService);
  visible = model(false);
  /** Transaction to edit; null = add a new one to `target`. */
  txn = input<Txn | null>(null);
  target = input<TxnTarget | null>(null);
  /** Name shown in the subtitle (e.g. "RELIANCE · Manual"). */
  name = input('');
  saved = output<{ holding: unknown }>();

  kinds = TXN_KINDS.map((k) => ({ label: k.replace('_', ' ').replace(/^./, (c) => c.toUpperCase()), value: k }));
  f: Form = blank();
  busy = signal(false);
  err = signal('');
  tried = signal(false);
  isNum = isNum;

  constructor() {
    // Reset the form whenever the dialog opens.
    let wasOpen = false;
    effect(() => {
      const open = this.visible();
      untracked(() => { if (open && !wasOpen) this.reset(); wasOpen = open; });
    });
  }

  subtitle() { return this.name() || this.target()?.label || ''; }

  open() { this.reset(); this.visible.set(true); }

  private reset() {
    const t = this.txn();
    this.f = t
      ? { kind: t.kind, date: t.txnDate, qty: t.qty, price: t.price ?? '', charges: t.charges === '0' ? '' : t.charges, amount: t.kind === 'dividend' ? t.amount ?? '' : '', note: t.note ?? '' }
      : blank();
    this.err.set('');
    this.tried.set(false);
    this.busy.set(false);
  }

  save() {
    this.tried.set(true);
    const f = this.f;
    if (!f.date || (f.kind !== 'dividend' && !isNum(f.qty)) || (f.price && !isNum(f.price))) return;
    const body: Record<string, unknown> = { kind: f.kind, date: f.date, qty: f.qty.trim() || '0' };
    if (f.price.trim()) body['price'] = f.price.trim();
    if (f.amount.trim()) body['amount'] = f.amount.trim();
    if (f.charges.trim()) body['charges'] = f.charges.trim();
    if (f.note.trim()) body['note'] = f.note.trim();
    const t = this.txn();
    const tg = this.target();
    if (!t && !tg) return;
    const req = t
      ? this.svc.updateTxn(t.id, body)
      : this.svc.addTxn({ ...body, accountId: tg!.accountId, ...(tg!.instrumentId ? { instrumentId: tg!.instrumentId } : { schemeCode: tg!.schemeCode }) });
    this.busy.set(true);
    req.subscribe({
      next: (r) => {
        this.busy.set(false);
        this.visible.set(false);
        this.notify.success(t ? `Transaction on ${f.date} updated` : `${f.kind.replace('_', ' ')} of ${f.qty || f.amount} added`);
        this.saved.emit(r as { holding: unknown });
      },
      error: (e) => { this.busy.set(false); this.err.set(apiError(e)); },
    });
  }
}
