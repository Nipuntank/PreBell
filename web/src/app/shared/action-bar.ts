import { afterNextRender, Component, DestroyRef, ElementRef, inject, input, output, signal } from '@angular/core';
import { ButtonModule } from 'primeng/button';

/**
 * Sticky action bar for long page-level forms and lists: stays at the bottom of the viewport while its
 * container (the form/section it is the LAST child of) is on screen, and rests at the container's end otherwise.
 * Status on the left, actions on the right: [projected extras] [secondary] [primary] — primary is rightmost.
 *
 *   <form class="card p-4 md:p-5 …" (submit)="$event.preventDefault(); save()">
 *     …fields…
 *     <app-action-bar [flush]="true" primaryLabel="Save" [busy]="busy()" secondaryLabel="Cancel" (secondary)="back()">
 *       <span slot="status">3 of 12 rows selected</span>
 *       <p-button label="Preview" …/>            <!-- optional extra actions, left of secondary -->
 *     </app-action-bar>
 *   </form>
 *
 * - Primary is a submit button by default (the surrounding <form> handles it); `primaryType="button"` emits (primary).
 * - `busy` shows a spinner on primary and disables it; `disabled` disables it.
 * - `flush`: the bar sits inside a padded card and bleeds to the card's edges (reads the parent's padding/radius;
 *   a `display: contents` parent such as `<form class="contents">` is skipped). Without it the bar is a standalone rounded panel.
 * - Ctrl/⌘+Enter clicks primary while focus is inside the bar's container (or when it is the only bar on the page).
 * - Phones (< 640px): the status goes on its own line, buttons share the row full-width.
 */
@Component({
  selector: 'app-action-bar',
  imports: [ButtonModule],
  host: {
    class: 'action-bar-host',
    '[class.flush]': 'flush()',
    '[class.stuck]': 'stuck()',
    '[style.margin-left]': 'bleed().l',
    '[style.margin-right]': 'bleed().r',
    '[style.margin-bottom]': 'bleed().b',
    '[style.--ab-radius]': 'bleed().radius',
    '[style.--ab-px]': 'bleed().px',
    '(document:keydown)': 'onKey($event)',
  },
  template: `
    <div class="action-bar" role="group" [attr.aria-label]="ariaLabel()">
      <div class="ab-status"><ng-content select="[slot=status]" /></div>
      <div class="ab-actions">
        <ng-content />
        @if (secondaryLabel()) {
          <p-button type="button" [label]="secondaryLabel()" [icon]="secondaryIcon()" severity="secondary" [outlined]="true"
                    [disabled]="busy()" (onClick)="secondary.emit()" />
        }
        @if (primaryLabel()) {
          <p-button class="ab-primary" [type]="primaryType()" [label]="primaryLabel()" [icon]="primaryIcon()" [loading]="busy()"
                    [disabled]="disabled() || busy()" [severity]="danger() ? 'danger' : undefined" (onClick)="clickPrimary()" />
        }
      </div>
    </div>
  `,
})
export class ActionBar {
  primaryLabel = input('');
  primaryIcon = input('pi pi-check');
  primaryType = input<'submit' | 'button'>('submit');
  secondaryLabel = input('');
  secondaryIcon = input('');
  busy = input(false);
  disabled = input(false);
  danger = input(false);
  flush = input(false);
  ariaLabel = input('Actions');
  primary = output<void>();
  secondary = output<void>();

  protected stuck = signal(false);
  protected bleed = signal({ l: '', r: '', b: '', radius: '', px: '' });
  private host = inject<ElementRef<HTMLElement>>(ElementRef);

  constructor() {
    const destroy = inject(DestroyRef);
    afterNextRender(() => {
      const el = this.host.nativeElement;
      // "Stuck" = pinned to the viewport bottom: the host sits at bottom:-1px, so it is never fully visible then.
      const io = new IntersectionObserver(([e]) => this.stuck.set(e.intersectionRatio > 0 && e.intersectionRatio < 1), { threshold: [0, 1] });
      io.observe(el);
      let ro: ResizeObserver | undefined;
      // The padded box to bleed into: the nearest ancestor that has a box (skips display:contents wrappers such as a <form class="contents">).
      let parent = el.parentElement;
      while (parent && getComputedStyle(parent).display === 'contents') parent = parent.parentElement;
      if (parent) {
        const measure = () => {
          if (!this.flush()) { this.bleed.set({ l: '', r: '', b: '', radius: '', px: '' }); return; }
          const cs = getComputedStyle(parent);
          this.bleed.set({ l: `-${cs.paddingLeft}`, r: `-${cs.paddingRight}`, b: `-${cs.paddingBottom}`,
            radius: cs.borderBottomLeftRadius, px: cs.paddingRight });
        };
        ro = new ResizeObserver(measure);
        ro.observe(parent);
        measure();
      }
      destroy.onDestroy(() => { io.disconnect(); ro?.disconnect(); });
    });
  }

  protected clickPrimary() {
    if (this.primaryType() === 'button' && !this.busy() && !this.disabled()) this.primary.emit();
  }

  protected onKey(e: KeyboardEvent) {
    if (e.key !== 'Enter' || !(e.ctrlKey || e.metaKey) || e.defaultPrevented || !this.primaryLabel() || this.busy() || this.disabled()) return;
    const el = this.host.nativeElement;
    const active = document.activeElement;
    const scope = el.parentElement ?? el;
    const inScope = !!active && active !== document.body && scope.contains(active);
    const onlyBar = (!active || active === document.body) && document.querySelectorAll('app-action-bar').length === 1;
    if (!inScope && !onlyBar) return;
    e.preventDefault();
    el.querySelector<HTMLButtonElement>('.ab-primary button')?.click();
  }
}
