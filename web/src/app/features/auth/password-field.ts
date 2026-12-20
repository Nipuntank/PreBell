import { afterNextRender, Component, ElementRef, forwardRef, input, signal, viewChild } from '@angular/core';
import { ControlValueAccessor, NG_VALUE_ACCESSOR } from '@angular/forms';

/** Password input with a lock icon, show/hide toggle and a Caps Lock warning. Works with ngModel. */
@Component({
  selector: 'app-password-field',
  providers: [{ provide: NG_VALUE_ACCESSOR, useExisting: forwardRef(() => PasswordField), multi: true }],
  template: `
    <div class="relative">
      <i class="pi pi-lock absolute left-3 top-1/2 -translate-y-1/2 text-text-faint text-sm pointer-events-none" aria-hidden="true"></i>
      <input #box class="input w-full h-10 pl-9 pr-11 text-sm" [id]="inputId()" [type]="show() ? 'text' : 'password'"
             [attr.autocomplete]="autocomplete()" [value]="value" [disabled]="disabled" spellcheck="false"
             [attr.aria-describedby]="caps() ? inputId() + '-caps' : null"
             (input)="onInput($event)" (blur)="onTouched(); caps.set(false)"
             (keydown)="checkCaps($event)" (keyup)="checkCaps($event)" />
      <button type="button" class="absolute right-1.5 top-1/2 -translate-y-1/2 w-8 h-8 inline-flex items-center justify-center rounded-control text-text-muted hover:text-text hover:bg-surface-hover"
              [attr.aria-label]="show() ? 'Hide password' : 'Show password'" [attr.aria-pressed]="show()"
              [attr.aria-controls]="inputId()" (click)="show.set(!show())">
        <i class="pi text-sm" [class.pi-eye]="!show()" [class.pi-eye-slash]="show()"></i>
      </button>
    </div>
    @if (caps()) {
      <p [id]="inputId() + '-caps'" role="status"
         class="fade-up mt-1.5 flex items-center gap-1.5 rounded-control border border-warn-border bg-warn-bg text-warn-text text-xs font-semibold px-2 py-1">
        <i class="pi pi-exclamation-triangle text-[11px]"></i>Caps Lock is on
      </p>
    }
  `,
})
export class PasswordField implements ControlValueAccessor {
  inputId = input.required<string>();
  autocomplete = input('current-password');
  autofocus = input(false);
  show = signal(false);
  caps = signal(false);
  value = '';
  disabled = false;
  private box = viewChild.required<ElementRef<HTMLInputElement>>('box');
  private onChange: (v: string) => void = () => {};
  onTouched: () => void = () => {};

  constructor() {
    afterNextRender(() => {
      if (this.autofocus()) this.box().nativeElement.focus({ preventScroll: true });
    });
  }

  onInput(e: Event) {
    this.value = (e.target as HTMLInputElement).value;
    this.onChange(this.value);
  }
  checkCaps(e: KeyboardEvent) {
    if (typeof e.getModifierState === 'function') this.caps.set(e.getModifierState('CapsLock'));
  }
  writeValue(v: string | null) { this.value = v ?? ''; }
  registerOnChange(fn: (v: string) => void) { this.onChange = fn; }
  registerOnTouched(fn: () => void) { this.onTouched = fn; }
  setDisabledState(d: boolean) { this.disabled = d; }
}
