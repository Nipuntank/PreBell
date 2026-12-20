import { Component, computed, forwardRef, input, signal } from '@angular/core';
import { ControlValueAccessor, FormsModule, NG_VALUE_ACCESSOR } from '@angular/forms';
import { DatePicker } from 'primeng/datepicker';

/** 'YYYY-MM-DD' (local) ⇄ Date. The API speaks ISO dates; the picker speaks Date. */
export function isoToDate(s: string | null | undefined): Date | null {
  if (!s) return null;
  const m = /^(\d{4})-(\d{2})-(\d{2})/.exec(s);
  return m ? new Date(+m[1], +m[2] - 1, +m[3]) : null;
}
export function dateToIso(d: Date | null | undefined): string {
  if (!d) return '';
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
}

/**
 * Themed date picker (PrimeNG DatePicker). Use instead of <input type="date">.
 * Value is an ISO 'YYYY-MM-DD' string ('' when empty); shown as "04 Dec 2026".
 * Future dates are blocked unless [allowFuture]="true" (trade dates, SIP starts …).
 *   <app-date-field [(ngModel)]="from" ariaLabel="From" />
 */
@Component({
  selector: 'app-date-field',
  imports: [FormsModule, DatePicker],
  providers: [{ provide: NG_VALUE_ACCESSOR, useExisting: forwardRef(() => AppDateField), multi: true }],
  host: { class: 'block min-w-0' },
  template: `
    <p-datepicker [ngModel]="inner()" (ngModelChange)="onPick($event)" (onBlur)="onTouched()" (onClose)="onTouched()"
                  dateFormat="dd M yy" [showIcon]="true" iconDisplay="input" [showButtonBar]="true" [showClear]="clearable()"
                  [maxDate]="maxD()" [minDate]="minD()" [placeholder]="placeholder()" [disabled]="disabled()"
                  [inputId]="inputId()" [ariaLabel]="ariaLabel()" [readonlyInput]="false" [fluid]="true" appendTo="body"
                  [firstDayOfWeek]="1" [size]="size()" />
  `,
})
export class AppDateField implements ControlValueAccessor {
  /** ISO max date. Default: today, unless allowFuture. */
  max = input<string | null>(null);
  min = input<string | null>(null);
  allowFuture = input(false);
  clearable = input(false);
  placeholder = input('dd Mmm yyyy');
  inputId = input<string | undefined>(undefined);
  ariaLabel = input<string | undefined>(undefined);
  size = input<'small' | 'large' | undefined>(undefined);

  protected inner = signal<Date | null>(null);
  protected disabled = signal(false);
  protected maxD = computed(() => isoToDate(this.max()) ?? (this.allowFuture() ? null : new Date()));
  protected minD = computed(() => isoToDate(this.min()));

  private onChange: (v: string) => void = () => undefined;
  protected onTouched: () => void = () => undefined;

  writeValue(v: string | null) { this.inner.set(isoToDate(v)); }
  registerOnChange(fn: (v: string) => void) { this.onChange = fn; }
  registerOnTouched(fn: () => void) { this.onTouched = fn; }
  setDisabledState(d: boolean) { this.disabled.set(d); }

  protected onPick(d: Date | null) {
    this.inner.set(d);
    this.onChange(dateToIso(d));
  }
}
