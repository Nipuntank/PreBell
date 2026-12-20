import { Component, ElementRef, input, model, output, viewChild } from '@angular/core';
import { ButtonModule } from 'primeng/button';
import { Dialog } from 'primeng/dialog';

/**
 * Create/edit dialog: icon + title, the form (projected), an optional error, Cancel + primary Save.
 * Enter saves (native form submit), Esc / Cancel / mask click close, the first field gets focus.
 * The footer is pinned (the body scrolls under it): optional status on the left (`<span slot="status">…</span>`),
 * Cancel then the primary button on the right. Bottom sheet on phones (< 640px), buttons side by side.
 *   <app-form-dialog [(visible)]="open" title="New account" icon="pi pi-building" saveLabel="Add account"
 *                    [busy]="busy()" [error]="err()" (save)="create()">
 *     <div class="grid sm:grid-cols-2 gap-x-4 gap-y-3"> <app-field …> … </div>
 *   </app-form-dialog>
 */
@Component({
  selector: 'app-form-dialog',
  imports: [Dialog, ButtonModule],
  template: `
    <p-dialog [visible]="visible()" (visibleChange)="visible.set($event)" [modal]="true" [draggable]="false" [resizable]="false"
              [dismissableMask]="true" [closeOnEscape]="true" [focusOnShow]="false" [blockScroll]="true" appendTo="body"
              [position]="phone() ? 'bottom' : 'center'" [style]="{ width: width(), maxWidth: '100vw' }"
              [breakpoints]="{ '640px': '100vw' }" styleClass="form-dialog" (onShow)="focusFirst()" (onHide)="closed.emit()">
      <ng-template #header>
        <div class="card-title text-base"><span class="chip-icon"><i [class]="icon()"></i></span>{{ title() }}</div>
      </ng-template>
      <form #form novalidate (submit)="$event.preventDefault(); submit()" class="flex flex-col gap-4">
        @if (subtitle()) { <p class="text-sm text-text-muted -mt-1">{{ subtitle() }}</p> }
        <ng-content />
        @if (error()) { <div class="banner-error" role="alert"><i class="pi pi-exclamation-triangle"></i><span>{{ error() }}</span></div> }
        <div class="form-dialog-footer">
          <div class="fd-status"><ng-content select="[slot=status]" /></div>
          <div class="fd-actions">
            <p-button type="button" label="Cancel" severity="secondary" [outlined]="true" (onClick)="visible.set(false)" />
            <p-button type="submit" [label]="saveLabel()" [icon]="saveIcon()" [loading]="busy()" [disabled]="disabled()"
                      [severity]="danger() ? 'danger' : undefined" />
          </div>
        </div>
      </form>
    </p-dialog>
  `,
})
export class FormDialog {
  visible = model(false);
  title = input.required<string>();
  subtitle = input('');
  icon = input('pi pi-plus');
  saveLabel = input('Save');
  saveIcon = input('pi pi-check');
  width = input('36rem');
  busy = input(false);
  disabled = input(false);
  danger = input(false);
  error = input<string | null | undefined>('');
  save = output<void>();
  closed = output<void>();
  private form = viewChild<ElementRef<HTMLFormElement>>('form');

  protected phone() { return typeof window !== 'undefined' && window.innerWidth < 640; }

  protected submit() { if (!this.busy() && !this.disabled()) this.save.emit(); }

  protected focusFirst() {
    const f = this.form()?.nativeElement;
    if (!f) return;
    const els = f.querySelectorAll<HTMLElement>('input:not([type=hidden]):not([disabled]), textarea:not([disabled]), [role="combobox"][tabindex="0"]');
    const vis = Array.from(els).filter((e) => e.offsetParent !== null && !e.closest('.p-hidden-accessible'));
    // A date input would pop its calendar open on focus, so start at the first other field when there is one.
    (vis.find((e) => !e.classList.contains('p-datepicker-input')) ?? vis[0])?.focus();
  }
}
