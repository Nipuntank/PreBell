import { afterNextRender, Component, ElementRef, forwardRef, input, signal, viewChildren } from '@angular/core';
import { ControlValueAccessor, NG_VALUE_ACCESSOR } from '@angular/forms';

const LEN = 6;

/**
 * 6-digit code as segmented boxes. Paste (or SMS/email autofill) of the whole code fills every box;
 * typing moves forward, Backspace on an empty box moves back, ←/→ move between boxes. Works with ngModel.
 */
@Component({
  selector: 'app-code-input',
  providers: [{ provide: NG_VALUE_ACCESSOR, useExisting: forwardRef(() => CodeInput), multi: true }],
  template: `
    <div class="flex gap-2 justify-between" role="group" [attr.aria-label]="label()">
      @for (i of idx; track i) {
        <input #box type="text" inputmode="numeric" pattern="[0-9]*" [attr.maxlength]="i === 0 ? null : 1"
               [attr.id]="i === 0 ? inputId() : null" [attr.autocomplete]="i === 0 ? 'one-time-code' : 'off'"
               [attr.aria-label]="'Digit ' + (i + 1) + ' of ' + len" [value]="digits()[i]" [disabled]="disabled"
               class="price w-full min-w-0 h-12 text-center text-lg font-bold rounded-control border bg-surface text-text outline-none focus:border-accent"
               [class.border-border]="!digits()[i]" [class.border-accent]="!!digits()[i]"
               (input)="onInput(i, $event)" (keydown)="onKey(i, $event)" (paste)="onPaste(i, $event)"
               (focus)="select(i)" (blur)="onTouched()" />
      }
    </div>
  `,
})
export class CodeInput implements ControlValueAccessor {
  inputId = input.required<string>();
  label = input('6-digit code');
  autofocus = input(false);
  readonly len = LEN;
  readonly idx = Array.from({ length: LEN }, (_, i) => i);
  digits = signal<string[]>(Array(LEN).fill(''));
  disabled = false;
  private boxes = viewChildren<ElementRef<HTMLInputElement>>('box');
  private onChange: (v: string) => void = () => {};
  onTouched: () => void = () => {};

  constructor() {
    afterNextRender(() => {
      if (this.autofocus()) this.focus(0);
    });
  }

  onInput(i: number, e: Event) {
    const el = e.target as HTMLInputElement;
    const typed = el.value.replace(/\D/g, '');
    if (typed.length > 1) return this.fill(i, typed); // autofill / IME
    this.setDigit(i, typed);
    el.value = typed; // drop non-digits
    if (typed && i < LEN - 1) this.focus(i + 1);
  }

  onKey(i: number, e: KeyboardEvent) {
    if (e.key === 'Backspace' && !this.digits()[i] && i > 0) {
      e.preventDefault();
      this.setDigit(i - 1, '');
      this.focus(i - 1);
    } else if (e.key === 'ArrowLeft' && i > 0) {
      e.preventDefault();
      this.focus(i - 1);
    } else if (e.key === 'ArrowRight' && i < LEN - 1) {
      e.preventDefault();
      this.focus(i + 1);
    }
  }

  onPaste(i: number, e: ClipboardEvent) {
    const text = (e.clipboardData?.getData('text') ?? '').replace(/\D/g, '');
    if (!text) return;
    e.preventDefault();
    this.fill(i, text);
  }

  select(i: number) {
    queueMicrotask(() => this.boxes()[i]?.nativeElement.select());
  }

  private fill(from: number, text: string) {
    const d = [...this.digits()];
    const start = text.length >= LEN ? 0 : from; // a full code always starts at box 1
    for (let k = 0; k < text.length && start + k < LEN; k++) d[start + k] = text[k];
    this.update(d);
    this.focus(Math.min(start + text.length, LEN - 1));
  }

  private setDigit(i: number, v: string) {
    const d = [...this.digits()];
    d[i] = v.slice(-1);
    this.update(d);
  }

  private update(d: string[]) {
    this.digits.set(d);
    this.onChange(d.join(''));
  }

  private focus(i: number) {
    this.boxes()[i]?.nativeElement.focus();
  }

  writeValue(v: string | null) {
    const s = (v ?? '').replace(/\D/g, '').slice(0, LEN);
    this.digits.set(Array.from({ length: LEN }, (_, i) => s[i] ?? ''));
  }
  registerOnChange(fn: (v: string) => void) { this.onChange = fn; }
  registerOnTouched(fn: () => void) { this.onTouched = fn; }
  setDisabledState(d: boolean) { this.disabled = d; }
}
