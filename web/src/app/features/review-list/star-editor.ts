import { Component, inject, input, output, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { ButtonModule } from 'primeng/button';
import { InputText } from 'primeng/inputtext';
import { ConfirmService } from '../../core/confirm.service';
import { NotifyService } from '../../core/notify.service';
import { AppField } from '../../shared/field';
import { FormDialog } from '../../shared/form-dialog';
import { StarRef } from './review-list.types';
import { ReviewListService } from './review-list.service';
import { apiError } from '../../core/api.service';

/**
 * Bookmark button for a stock (symbol) or a fund (schemeCode). A bookmark puts it on the Review list
 * (tagged "Bookmarked"); target price + note are edited in a dialog. Selector kept for existing pages.
 */
@Component({
  selector: 'app-star-button',
  imports: [FormsModule, ButtonModule, InputText, AppField, FormDialog],
  template: `
    <div class="flex flex-wrap items-center gap-2">
      <button type="button" (click)="star() ? openEdit() : add()" [disabled]="busy()"
              class="inline-flex items-center gap-2 px-3 h-9 rounded-control border text-sm font-semibold"
              [class.border-accent]="star()" [class.bg-accent-soft]="star()" [class.text-accent-text]="star()"
              [class.border-border]="!star()" [class.bg-surface]="!star()" [class.text-text]="!star()"
              [attr.aria-label]="star() ? 'Bookmarked — edit target and note' : 'Bookmark ' + name()">
        <i [class]="star() ? 'pi pi-bookmark-fill text-accent-text' : 'pi pi-bookmark text-text-muted'"></i>
        {{ star() ? 'Bookmarked' : 'Bookmark' }}
      </button>
      @if (star(); as s) {
        @if (s.targetPrice !== null) { <span class="text-xs text-text-muted">Target <span class="price font-semibold text-text">₹{{ s.targetPrice }}</span></span> }
      }
    </div>

    <app-form-dialog [(visible)]="editOpen" title="Bookmark" icon="pi pi-bookmark-fill" [subtitle]="name() + ' is on your Review list. Add a target price to get an alert when it is reached.'"
                     saveLabel="Save" width="32rem" [busy]="busy()" [error]="error()" (save)="save()">
      <div class="grid grid-cols-1 sm:grid-cols-[minmax(0,12rem)_minmax(0,1fr)] gap-x-4 gap-y-3">
        <app-field label="Target price (₹)" [error]="!validTarget() ? 'Enter a price above 0' : ''">
          <input pInputText inputmode="decimal" class="price text-right" [(ngModel)]="target" /></app-field>
        <app-field label="Note"><input pInputText [(ngModel)]="note" maxlength="1000" placeholder="Why you are watching it" /></app-field>
      </div>
      <div class="flex justify-start -mt-1">
        <p-button label="Remove bookmark" icon="pi pi-trash" severity="danger" [text]="true" size="small" (onClick)="remove()" />
      </div>
    </app-form-dialog>
  `,
})
export class StarButton {
  private svc = inject(ReviewListService);
  private notify = inject(NotifyService);
  private confirm = inject(ConfirmService);
  symbol = input<string | null>(null);
  schemeCode = input<number | null>(null);
  /** Display name for messages (defaults to the symbol). */
  label = input<string | null>(null);
  star = signal<StarRef | null>(null);
  initial = input<StarRef | null | undefined>(null);
  changed = output<StarRef | null>();
  editOpen = false;
  busy = signal(false);
  error = signal<string | null>(null);
  target = '';
  note = '';

  ngOnInit() {
    this.setStar(this.initial() ?? null);
  }

  name() { return this.label() || this.symbol() || 'This fund'; }
  validTarget() { const v = String(this.target ?? '').trim(); return v === '' || (Number.isFinite(Number(v)) && Number(v) > 0); }

  private setStar(s: StarRef | null) {
    this.star.set(s);
    this.target = s?.targetPrice != null ? String(s.targetPrice) : '';
    this.note = s?.note ?? '';
  }

  openEdit() { this.setStar(this.star()); this.error.set(null); this.editOpen = true; }

  add() {
    this.busy.set(true);
    const body = this.schemeCode() ? { schemeCode: this.schemeCode() } : { symbol: this.symbol() };
    this.svc.addStar(body).subscribe({
      next: (s) => { this.setStar(s); this.busy.set(false); this.changed.emit(s); this.notify.success(`${this.name()} bookmarked — added to your Review list`); },
      error: (e) => { this.busy.set(false); this.notify.error(e, 'Could not bookmark'); },
    });
  }

  save() {
    const s = this.star();
    if (!s || !this.validTarget()) return;
    this.busy.set(true);
    const t = String(this.target ?? '').trim();
    this.svc.updateStar(s.id, { targetPrice: t === '' ? null : t, note: this.note.trim() || null }).subscribe({
      next: (r) => { this.setStar(r); this.editOpen = false; this.busy.set(false); this.changed.emit(r); this.notify.success(`${this.name()}: target and note saved`); },
      error: (e) => { this.error.set(apiError(e, 'Could not save')); this.busy.set(false); },
    });
  }

  async remove() {
    const s = this.star();
    if (!s) return;
    const ok = await this.confirm.ask({ header: 'Remove bookmark', message: `Remove the bookmark on ${this.name()}? Its target price and note are deleted.`, acceptLabel: 'Remove' });
    if (!ok) return;
    this.busy.set(true);
    this.svc.removeStar(s.id).subscribe({
      next: () => { this.setStar(null); this.editOpen = false; this.busy.set(false); this.changed.emit(null); this.notify.success(`Bookmark on ${this.name()} removed`); },
      error: (e) => { this.busy.set(false); this.notify.error(e, 'Could not remove the bookmark'); },
    });
  }
}
