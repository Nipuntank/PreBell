import { DatePipe } from '@angular/common';
import { Component, computed, inject, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { RouterLink } from '@angular/router';
import { InrPipe, NumPipe } from '../../shared/format.pipes';
import { PortfolioService } from './portfolio.service';
import { Account, Txn } from './portfolio.types';
import { apiError } from '../../core/api.service';
import { ConfirmService } from '../../core/confirm.service';
import { NotifyService } from '../../core/notify.service';
import { AppDateField } from '../../shared/date-field';
import { EmptyState } from '../../shared/empty-state';
import { ErrorBanner } from '../../shared/error-banner';
import { AppField } from '../../shared/field';
import { PageHeader } from '../../shared/page-header';
import { injectClientPager } from '../../shared/pagination';
import { AppPaginator } from '../../shared/paginator';
import { AppSelect } from '../../shared/select';
import { TxnDialog } from './txn-dialog';
import { MaskPipe } from '../../shared/privacy';

@Component({
  selector: 'p2-transactions',
  imports: [FormsModule, DatePipe, InrPipe, NumPipe, RouterLink, AppField, AppSelect, AppDateField, EmptyState, TxnDialog,
    PageHeader, ErrorBanner, AppPaginator, MaskPipe],
  template: `
    <app-page-header title="Transactions" subtitle="Every buy, sell, dividend and SIP instalment">
      <a routerLink="/add-portfolio" [queryParams]="{ tab: 'detailed' }" class="btn"><i class="pi pi-plus text-xs"></i>Add transaction</a>
    </app-page-header>
    <div class="card p-4 mb-4 grid grid-cols-1 sm:grid-cols-3 xl:grid-cols-[minmax(0,2fr)_minmax(0,1fr)_minmax(0,1fr)_auto] gap-x-4 gap-y-3 items-end fade-up">
      <app-field label="Account"><app-select [options]="accountOpts()" [(ngModel)]="accountId" (ngModelChange)="filterChanged()" ariaLabel="Account" /></app-field>
      <app-field label="From"><app-date-field [(ngModel)]="from" (ngModelChange)="filterChanged()" [clearable]="true" ariaLabel="From date" /></app-field>
      <app-field label="To"><app-date-field [(ngModel)]="to" (ngModelChange)="filterChanged()" [clearable]="true" ariaLabel="To date" /></app-field>
      <div class="text-xs text-text-muted xl:pb-2.5"><span class="price font-semibold text-text">{{ txns().length }}</span> transaction{{ txns().length === 1 ? '' : 's' }}</div>
    </div>
    <app-error-banner class="mb-4" [message]="error()" />
    <div #list class="card overflow-hidden fade-up">
      <div class="overflow-x-auto">
      <table class="w-full text-sm min-w-[52rem]">
        <thead class="text-xs text-text-muted bg-surface-muted"><tr class="border-b border-divider">
          <th class="text-left p-2 pl-4">Date</th><th class="text-left p-2">Security</th><th class="text-left p-2">Type</th>
          <th class="text-right p-2">Qty</th><th class="text-right p-2">Price</th><th class="text-right p-2">Amount</th>
          <th class="text-right p-2">Charges</th><th class="text-left p-2">Account</th><th class="text-left p-2">Source</th><th class="p-2 pr-4 relative"><span class="sr-only">Actions</span></th></tr></thead>
        <tbody>
          @for (t of cp.rows(); track t.id) {
            <tr class="border-b last:border-0 border-divider hover:bg-surface-hover">
              <td class="p-2 pl-4 whitespace-nowrap price">{{ t.txnDate | date: 'd MMM y' }}</td>
              <td class="p-2 max-w-56 truncate font-semibold">{{ t.symbol || t.name }}</td>
              <td class="p-2"><span class="capitalize text-xs font-semibold px-1.5 py-0.5 rounded" [class]="t.kind === 'sell' || t.kind === 'redeem' || t.kind === 'dividend' ? 'bg-secondary-soft text-secondary' : 'bg-surface-muted text-text-muted'">{{ t.kind.replace('_', ' ') }}</span></td>
              <td class="p-2 text-right price">{{ t.qty | num | mask:'qty' }}</td><td class="p-2 text-right price">{{ t.price | inr | mask }}</td>
              <td class="p-2 text-right price">{{ t.amount | inr | mask }}</td><td class="p-2 text-right price">{{ t.charges | inr | mask }}</td>
              <td class="p-2 text-xs">{{ t.accountLabel }}</td><td class="p-2 text-xs text-text-muted">{{ t.source }}</td>
              <td class="p-2 pr-4 text-right whitespace-nowrap">
                <button type="button" class="icon-btn" (click)="edit(t)" [attr.aria-label]="'Edit ' + t.kind + ' of ' + (t.symbol || t.name)" title="Edit"><i class="pi pi-pencil"></i></button>
                <button type="button" class="icon-btn danger" (click)="del(t)" [attr.aria-label]="'Delete ' + t.kind + ' of ' + (t.symbol || t.name)" title="Delete"><i class="pi pi-trash"></i></button>
              </td>
            </tr>
          } @empty {
            <tr><td colspan="10"><app-empty-state icon="pi pi-history" title="No transactions"
              text="Quick-entry holdings have none. Add dated trades to get XIRR and tax lots.">
              <a routerLink="/add-portfolio" [queryParams]="{ tab: 'detailed' }" class="btn"><i class="pi pi-plus text-xs"></i>Add a dated trade</a>
            </app-empty-state></td></tr>
          }
        </tbody>
      </table>
      </div>
      <app-paginator class="px-4 py-3 border-t border-divider" [page]="cp.page()" [(pageSize)]="cp.size" [pageSizes]="[20, 50, 100]"
                     [total]="cp.total()" [scrollTarget]="list" (pageChange)="cp.go($event)" ariaLabel="Transaction pages" />
    </div>
    <p2-txn-dialog [(visible)]="dlgOpen" [txn]="editing()" [name]="editName()" (saved)="load()" />
  `,
})
export class Transactions {
  private svc = inject(PortfolioService);
  accounts = signal<Account[]>([]);
  txns = signal<Txn[]>([]);
  protected readonly cp = injectClientPager(() => this.txns());
  error = signal('');
  accountId: string | number = '';
  from = '';
  to = '';
  accountOpts = computed(() => [{ label: 'All accounts', value: '' }, ...this.accounts().map((a) => ({ label: a.label, value: a.id }))]);
  dlgOpen = false;
  editing = signal<Txn | null>(null);
  editName = computed(() => { const t = this.editing(); return t ? `${t.symbol || t.name} · ${t.accountLabel}` : ''; });
  private confirm = inject(ConfirmService);
  private notify = inject(NotifyService);

  edit(t: Txn) { this.editing.set(t); this.dlgOpen = true; }

  async del(t: Txn) {
    const name = t.symbol || t.name;
    const ok = await this.confirm.ask({ header: 'Delete transaction', message: `Delete the ${t.kind.replace('_', ' ')} of ${+t.qty} ${name} on ${t.txnDate} ('${t.accountLabel}')? The holding is recalculated.` });
    if (!ok) return;
    this.svc.deleteTxn(t.id).subscribe({
      next: () => { this.notify.success(`${t.kind.replace('_', ' ')} of ${name} deleted`); this.load(); },
      error: (e) => this.notify.error(e, 'Could not delete the transaction'),
    });
  }

  constructor() {
    this.svc.accounts().subscribe((a) => this.accounts.set(a));
    this.load();
  }

  /** A filter changed: back to page 1 and reload. */
  filterChanged() {
    this.cp.go(1);
    this.load();
  }

  load() {
    const p: Record<string, string> = {};
    if (this.accountId) p['accountId'] = String(this.accountId);
    if (this.from) p['from'] = this.from;
    if (this.to) p['to'] = this.to;
    this.svc.txns(p).subscribe({ next: (t) => this.txns.set(t), error: (e) => this.error.set(apiError(e)) });
  }
}
