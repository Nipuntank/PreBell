import { Component, computed, inject, input, output, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { Router } from '@angular/router';
import { MenuItem } from 'primeng/api';
import { InputText } from 'primeng/inputtext';
import { Menu } from 'primeng/menu';
import { apiError } from '../../core/api.service';
import { ConfirmService } from '../../core/confirm.service';
import { NotifyService } from '../../core/notify.service';
import { AppField } from '../../shared/field';
import { FormDialog } from '../../shared/form-dialog';
import { fmtNum } from '../../shared/format';
import { maskValue } from '../../shared/privacy';
import { PrivacyService } from '../../core/privacy.service';
import { instrumentLink } from '../../shared/row-link';
import { PortfolioService } from './portfolio.service';
import { Holding } from './portfolio.types';

/** What changed, so the host can reload (and e.g. drop a deleted row at once). */
export interface HoldingChange { kind: 'edited' | 'deleted'; id: number }

/** A holding is "transaction-based" when it has dated transactions: its qty / avg come from them. */
export function hasTxns(h: Pick<Holding, 'txnCount'>): boolean {
  return (h.txnCount ?? 0) > 0;
}

/** Positive decimal typed by the user ("1,250.5" allowed). */
export function parseAmount(v: string): number | null {
  const s = v.replace(/,/g, '').trim();
  if (!/^\d+(\.\d+)?$/.test(s)) return null;
  const x = Number(s);
  return Number.isFinite(x) ? x : null;
}

/**
 * Where a click on a holding row goes: the stock / ETF page (`/company/SYMBOL`, price chart + "Your holding"),
 * the fund page (`/fund/<scheme code>`) for a mutual fund, else (manual / unmatched holding) its detail page.
 * The detail page (lots & transactions) stays reachable from the "⋮" menu.
 */
export function holdingLink(h: Pick<Holding, 'id' | 'assetType' | 'symbol' | 'schemeCode'>): readonly unknown[] {
  let link = linkCache.get(h); // same array for the same row, so [routerLink] doesn't rebuild its href every check
  if (!link) {
    const sym = h.symbol?.trim() || null;
    link = (h.assetType === 'mf'
      ? h.schemeCode ? ['/fund', h.schemeCode] : null
      : instrumentLink({ symbol: sym, type: h.assetType })) ?? ['/holdings', h.id];
    linkCache.set(h, link);
  }
  return link;
}
const linkCache = new WeakMap<object, readonly unknown[]>();

let seq = 0;

/**
 * The "⋮" actions of one holding row (Holdings page, account detail): Edit quantity & price (quick entry /
 * holdings-only import) or Edit transactions (dated buys → holding detail), Add buy dates, Holding details (lots & transactions) and
 * Delete holding (confirm + toast). Edits happen in place; `(changed)` fires after a save or delete so the host
 * reloads its totals. The trigger is a real <button>, so a surrounding `appRowLink` never navigates on it; the
 * menu is appended to <body> (not clipped by the card) and is keyboard driven (Enter/Space opens, ↑/↓, Esc).
 */
@Component({
  selector: 'p2-holding-actions',
  imports: [Menu, FormDialog, AppField, InputText, FormsModule],
  host: { class: 'inline-flex', 'data-row-ignore': '' },
  template: `
    <button type="button" class="icon-btn" aria-haspopup="menu" [attr.aria-expanded]="open()" [attr.aria-controls]="open() ? menuId : null"
            [attr.aria-label]="'Actions for ' + label()" title="Edit or delete" (click)="menu.toggle($event)">
      <i class="pi pi-ellipsis-v" aria-hidden="true"></i>
    </button>
    <p-menu #menu [id]="menuId" [model]="items()" [popup]="true" appendTo="body" styleClass="holding-menu" [ariaLabel]="'Actions for ' + label()"
            (onShow)="open.set(true)" (onHide)="open.set(false)">
      <ng-template #item let-item>
        <!-- an <a> so the menu's Enter / Space key handling (it clicks the item's link) works with this template -->
        <a tabindex="-1" data-pc-section="itemlink" class="flex items-center gap-2.5 px-3 py-2 text-sm cursor-pointer" [class.text-loss]="item.state?.danger" [class.font-semibold]="item.state?.danger">
          <i [class]="item.icon" class="text-[0.85rem] w-4 text-center" [class.text-text-muted]="!item.state?.danger" aria-hidden="true"></i>
          <span>{{ item.label }}</span>
        </a>
      </ng-template>
    </p-menu>

    <app-form-dialog [(visible)]="editOpen" title="Edit quantity & price" icon="pi pi-pencil" [subtitle]="label() + ' · ' + holding().accountLabel"
                     saveLabel="Save" [busy]="busy()" [error]="dlgError()" width="30rem" (save)="save()">
      <div class="grid grid-cols-1 sm:grid-cols-2 gap-x-4 gap-y-3">
        <app-field [label]="fund() ? 'Units' : 'Quantity'" [required]="true" [error]="tried() && !qtyOk() ? 'Enter a quantity above 0' : ''">
          <input pInputText inputmode="decimal" class="price text-right" [(ngModel)]="qty" name="qty" autocomplete="off" />
        </app-field>
        <app-field [label]="fund() ? 'Average NAV (₹)' : 'Average price (₹)'" [required]="true" [error]="tried() && !avgOk() ? 'Enter the average price' : ''">
          <input pInputText inputmode="decimal" class="price text-right" [(ngModel)]="avg" name="avg" autocomplete="off" />
        </app-field>
      </div>
      <p class="text-xs text-text-muted">Invested becomes quantity × average price. Your totals update as soon as you save.</p>
    </app-form-dialog>
  `,
})
export class HoldingActions {
  holding = input.required<Holding>();
  changed = output<HoldingChange>();

  private svc = inject(PortfolioService);
  private router = inject(Router);
  private confirm = inject(ConfirmService);
  private notify = inject(NotifyService);
  private privacy = inject(PrivacyService);

  readonly menuId = `holding-menu-${++seq}`;
  open = signal(false);
  label = computed(() => this.holding().symbol || this.holding().name);
  fund = computed(() => this.holding().assetType === 'mf');

  items = computed<MenuItem[]>(() => {
    const h = this.holding();
    const txns = hasTxns(h);
    const list: MenuItem[] = txns
      ? [{ label: 'Edit transactions', icon: 'pi pi-list', command: () => this.openDetail() }]
      : [
          { label: 'Edit quantity & price', icon: 'pi pi-pencil', command: () => this.openEdit() },
          { label: 'Add buy dates', icon: 'pi pi-calendar-plus', command: () => this.openDetail('buy-dates') },
        ];
    list.push(
      { label: 'Holding details (lots & transactions)', icon: 'pi pi-arrow-up-right', command: () => this.openDetail() },
      { separator: true },
      { label: 'Delete holding', icon: 'pi pi-trash', state: { danger: true }, command: () => void this.del() },
    );
    return list;
  });

  // edit dialog
  editOpen = false;
  qty = '';
  avg = '';
  busy = signal(false);
  dlgError = signal('');
  tried = signal(false);
  qtyOk = () => { const x = parseAmount(this.qty); return x !== null && x > 0; };
  avgOk = () => parseAmount(this.avg) !== null;

  /** Quantity for messages, masked in hide-values mode. */
  private q(v: string) { return maskValue(fmtNum(v, 6), this.privacy.hidden(), 'qty'); }

  openDetail(action?: 'buy-dates') {
    void this.router.navigate(['/holdings', this.holding().id], action ? { queryParams: { action } } : undefined);
  }

  openEdit() {
    const h = this.holding();
    this.qty = fmtNum(h.qty, 6).replace(/,/g, '');
    this.avg = String(+h.avgCost);
    this.tried.set(false);
    this.dlgError.set('');
    this.editOpen = true;
  }

  save() {
    this.tried.set(true);
    if (!this.qtyOk() || !this.avgOk()) return;
    const h = this.holding();
    const body = { qty: String(parseAmount(this.qty)), avgCost: String(parseAmount(this.avg)) };
    this.busy.set(true);
    this.svc.updateHolding(h.id, body).subscribe({
      next: () => {
        this.busy.set(false);
        this.editOpen = false;
        this.notify.success(`${this.label()} updated: ${this.q(body.qty)} at ${maskValue('₹' + fmtNum(body.avgCost, 2), this.privacy.hidden())}`);
        this.changed.emit({ kind: 'edited', id: h.id });
      },
      error: (e) => { this.busy.set(false); this.dlgError.set(apiError(e, 'Could not save the holding')); },
    });
  }

  async del() {
    const h = this.holding();
    const n = h.txnCount ?? 0;
    const what = `${this.label()} (${this.q(h.qty)} in '${h.accountLabel}')`;
    const ok = await this.confirm.ask({
      header: 'Delete holding',
      message: n
        ? `Delete ${what} and its ${n} transaction${n === 1 ? '' : 's'} and tax lots? This cannot be undone.`
        : `Delete ${what}? This cannot be undone.`,
      acceptLabel: 'Delete',
    });
    if (!ok) return;
    this.svc.deleteHolding(h.id).subscribe({
      next: (r) => {
        this.notify.success(`${this.label()} deleted${r.txnsDeleted ? ` with ${r.txnsDeleted} transaction${r.txnsDeleted === 1 ? '' : 's'}` : ''}`);
        this.changed.emit({ kind: 'deleted', id: h.id });
      },
      error: (e) => this.notify.error(e, `Could not delete ${this.label()}`),
    });
  }
}
