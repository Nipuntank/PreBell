import { Component, computed, forwardRef, input, signal } from '@angular/core';
import { ControlValueAccessor, FormsModule, NG_VALUE_ACCESSOR } from '@angular/forms';
import { Select } from 'primeng/select';

export interface SelectOption { label: string; value: unknown; disabled?: boolean; icon?: string }
export type SelectOptions = readonly (string | SelectOption)[];

/** '' and null are valid option values for us ("All accounts"), but PrimeNG treats them as "no value". */
const EMPTY = '\u0000empty';
const enc = (v: unknown) => (v === '' || v === null || v === undefined ? EMPTY : v);
const dec = (v: unknown, hasEmpty: boolean, emptyVal: unknown) => (v === EMPTY ? emptyVal : v === null && hasEmpty ? emptyVal : v);

/**
 * Themed dropdown (PrimeNG Select + Saffron preset). Use instead of a native <select>.
 *   <app-select [options]="[{ label: 'All', value: '' }, …]" [(ngModel)]="x" ariaLabel="Account" />
 * Options may be plain strings. A search box appears automatically above 8 options (or set [filter]).
 */
@Component({
  selector: 'app-select',
  imports: [FormsModule, Select],
  providers: [{ provide: NG_VALUE_ACCESSOR, useExisting: forwardRef(() => AppSelect), multi: true }],
  host: { class: 'block min-w-0' },
  template: `
    <p-select [options]="opts()" optionLabel="label" optionValue="value" optionDisabled="disabled"
              [ngModel]="inner()" (ngModelChange)="onPick($event)" (onBlur)="onTouched()"
              [placeholder]="placeholder()" [filter]="useFilter()" filterBy="label" [resetFilterOnHide]="true"
              [showClear]="clearable()" [disabled]="disabled()" [inputId]="inputId()" [ariaLabel]="ariaLabel()"
              [size]="size()" appendTo="body" [fluid]="true" scrollHeight="18rem" emptyFilterMessage="No matches">
      <ng-template #item let-o>
        <span class="flex items-center gap-2">@if (o.icon) { <i [class]="o.icon + ' text-text-muted text-xs'"></i> }{{ o.label }}</span>
      </ng-template>
    </p-select>
  `,
})
export class AppSelect implements ControlValueAccessor {
  options = input<SelectOptions>([]);
  placeholder = input('Select…');
  filter = input<boolean | undefined>(undefined);
  clearable = input(false);
  inputId = input<string | undefined>(undefined);
  ariaLabel = input<string | undefined>(undefined);
  size = input<'small' | 'large' | undefined>(undefined);

  protected inner = signal<unknown>(null);
  protected disabled = signal(false);
  private emptyVal = computed(() => {
    const o = this.norm().find((x) => x.value === '' || x.value === null);
    return o ? o.value : null;
  });
  private norm = computed<SelectOption[]>(() => this.options().map((o) => (typeof o === 'string' ? { label: o, value: o } : o)));
  private hasEmpty = computed(() => this.norm().some((x) => x.value === '' || x.value === null));
  protected opts = computed(() => this.norm().map((o) => ({ ...o, value: enc(o.value) })));
  protected useFilter = computed(() => this.filter() ?? this.norm().length > 8);

  private onChange: (v: unknown) => void = () => undefined;
  protected onTouched: () => void = () => undefined;

  writeValue(v: unknown) { this.inner.set(v === '' || v === null || v === undefined ? (this.hasEmpty() ? EMPTY : null) : v); }
  registerOnChange(fn: (v: unknown) => void) { this.onChange = fn; }
  registerOnTouched(fn: () => void) { this.onTouched = fn; }
  setDisabledState(d: boolean) { this.disabled.set(d); }

  protected onPick(v: unknown) {
    this.inner.set(v === null && this.hasEmpty() ? EMPTY : v);
    this.onChange(dec(v, this.hasEmpty(), this.emptyVal()));
  }
}
