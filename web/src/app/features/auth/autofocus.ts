import { afterNextRender, Directive, ElementRef, inject } from '@angular/core';

/** Focus the host once it has rendered (SPA-safe replacement for the autofocus attribute). */
@Directive({ selector: '[appAutofocus]' })
export class Autofocus {
  constructor() {
    const el = inject<ElementRef<HTMLElement>>(ElementRef).nativeElement;
    afterNextRender(() => el.focus({ preventScroll: true }));
  }
}
