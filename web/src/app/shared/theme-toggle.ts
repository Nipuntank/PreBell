import { Component, computed, inject, input } from '@angular/core';
import { ThemeChoice, ThemeService } from '../core/theme.service';

/** 3-way Light / Dark / System switch. `compact` shows icons only (mobile header). */
@Component({
  selector: 'app-theme-toggle',
  template: `
    <div class="seg" role="group" aria-label="Theme" [class.w-full]="!compact()">
      @for (o of options; track o.value) {
        <button type="button" [attr.aria-pressed]="theme.choice() === o.value" [title]="o.label"
                [attr.aria-label]="o.label + ' theme'" [class.flex-1]="!compact()" (click)="theme.set(o.value)">
          <span aria-hidden="true">{{ o.icon }}</span>
          @if (!compact()) { <span>{{ o.label }}</span> }
        </button>
      }
    </div>
  `,
})
export class ThemeToggle {
  theme = inject(ThemeService);
  compact = input(false);
  readonly options: { value: ThemeChoice; label: string; icon: string }[] = [
    { value: 'light', label: 'Light', icon: '☀️' },
    { value: 'dark', label: 'Dark', icon: '🌙' },
    { value: 'system', label: 'System', icon: '💻' },
  ];
}

/**
 * One-button Light ⇄ Dark switch (shell top bar). Shows the theme you'd switch TO (moon in light, sun in dark);
 * picking it stores an explicit choice, so "System" is only set from Settings → Appearance.
 */
@Component({
  selector: 'app-theme-switch',
  host: { class: 'inline-flex' },
  template: `
    <button type="button" class="icon-btn priv-toggle" (click)="flip()"
            [attr.aria-label]="dark() ? 'Switch to light theme' : 'Switch to dark theme'"
            [title]="dark() ? 'Light theme' : 'Dark theme'">
      <i class="pi" [class.pi-sun]="dark()" [class.pi-moon]="!dark()" aria-hidden="true"></i>
    </button>
  `,
})
export class ThemeSwitch {
  private theme = inject(ThemeService);
  dark = computed(() => this.theme.resolved() === 'dark');
  flip() { this.theme.set(this.dark() ? 'light' : 'dark'); }
}
