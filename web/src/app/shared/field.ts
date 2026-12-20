import { Component, input } from '@angular/core';

/**
 * Form field: label above, control, then an error (red) or a hint (muted) underneath.
 *   <app-field label="Quantity" [error]="submitted && !qty ? 'Enter a quantity' : ''"><input pInputText … /></app-field>
 * Put several in a `grid sm:grid-cols-2 gap-x-4 gap-y-3` for multi-column forms.
 */
@Component({
  selector: 'app-field',
  host: { class: 'block min-w-0' },
  template: `
    <label class="field">
      <span class="field-label">{{ label() }}@if (required()) { <span class="text-loss" aria-hidden="true"> *</span> }</span>
      <ng-content />
      @if (error()) { <small class="field-error" role="alert"><i class="pi pi-exclamation-circle"></i>{{ error() }}</small> }
      @else if (hint()) { <small class="field-hint">{{ hint() }}</small> }
    </label>
  `,
})
export class AppField {
  label = input.required<string>();
  error = input<string | null | undefined>('');
  hint = input<string | null | undefined>('');
  required = input(false);
}
