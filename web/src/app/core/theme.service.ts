import { DestroyRef, Injectable, inject, signal } from '@angular/core';

export type ThemeChoice = 'light' | 'dark' | 'system';
export type ResolvedTheme = 'light' | 'dark';

/** Must match the inline boot script in index.html. */
export const THEME_KEY = 'prebell.theme';

/**
 * Light / Dark / System. The user's choice is saved in localStorage; the RESOLVED theme is
 * always written to <html data-theme>, so tokens.css, Tailwind `dark:` and PrimeNG all key
 * off one attribute. On 'system' it follows the OS live.
 */
@Injectable({ providedIn: 'root' })
export class ThemeService {
  private readonly media = window.matchMedia?.('(prefers-color-scheme: dark)');
  readonly choice = signal<ThemeChoice>(readChoice());
  readonly resolved = signal<ResolvedTheme>(this.resolve(this.choice()));

  constructor() {
    this.apply(false);
    const onOs = () => {
      if (this.choice() === 'system') this.apply(true);
    };
    this.media?.addEventListener?.('change', onOs);
    inject(DestroyRef).onDestroy(() => this.media?.removeEventListener?.('change', onOs));
  }

  set(choice: ThemeChoice) {
    this.choice.set(choice);
    try {
      localStorage.setItem(THEME_KEY, choice);
    } catch {
      /* private mode / storage disabled: keep it for this session only */
    }
    this.apply(true);
  }

  private resolve(c: ThemeChoice): ResolvedTheme {
    if (c === 'system') return this.media?.matches ? 'dark' : 'light';
    return c;
  }

  private apply(animate: boolean) {
    const next = this.resolve(this.choice());
    const root = document.documentElement;
    if (root.getAttribute('data-theme') !== next) {
      if (animate && !window.matchMedia?.('(prefers-reduced-motion: reduce)').matches) {
        root.classList.add('theme-anim');
        clearTimeout(this.animTimer);
        this.animTimer = setTimeout(() => root.classList.remove('theme-anim'), 320);
      }
      root.setAttribute('data-theme', next);
    }
    // Attribute first, then the signal: chart effects read CSS variables synchronously.
    this.resolved.set(next);
  }
  private animTimer: ReturnType<typeof setTimeout> | undefined;
}

function readChoice(): ThemeChoice {
  try {
    const v = localStorage.getItem(THEME_KEY);
    if (v === 'light' || v === 'dark' || v === 'system') return v;
  } catch {
    /* ignore */
  }
  return 'system';
}
