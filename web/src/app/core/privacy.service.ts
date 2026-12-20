import { DestroyRef, Injectable, inject, signal } from '@angular/core';

/** localStorage key of the "hide my values" switch ('1' = hidden). */
export const PRIVACY_KEY = 'prebell.hideValues';

/**
 * "Hide my values" (the eye button, like Groww): when `hidden()` is true the `mask` pipe
 * (shared/privacy.ts) replaces the user's own money and quantities with dots. Market data
 * (prices, index levels, % moves) is never masked. Saved in localStorage, default off.
 * Writes `html.values-hidden` so CSS can blur charts of the user's money (`.priv-blur`),
 * and adds `html.privacy-anim` for ~260 ms on a toggle so numbers cross-fade (motion.css).
 * Shortcut: Shift+H anywhere outside a text field.
 */
@Injectable({ providedIn: 'root' })
export class PrivacyService {
  readonly hidden = signal<boolean>(readHidden());

  constructor() {
    this.apply(false);
    const onKey = (e: KeyboardEvent) => {
      if (!isToggleShortcut(e)) return;
      e.preventDefault();
      this.toggle();
    };
    document.addEventListener('keydown', onKey);
    inject(DestroyRef).onDestroy(() => document.removeEventListener('keydown', onKey));
  }

  toggle() {
    this.set(!this.hidden());
  }

  set(hidden: boolean) {
    if (hidden === this.hidden()) return;
    this.hidden.set(hidden);
    try {
      localStorage.setItem(PRIVACY_KEY, hidden ? '1' : '0');
    } catch {
      /* private mode / storage disabled: keep it for this session only */
    }
    this.apply(true);
  }

  private apply(animate: boolean) {
    const root = document.documentElement;
    if (animate && !window.matchMedia?.('(prefers-reduced-motion: reduce)').matches) {
      root.classList.remove('privacy-anim');
      void root.offsetWidth; // restart the cross-fade on quick double toggles
      root.classList.add('privacy-anim');
      clearTimeout(this.animTimer);
      this.animTimer = setTimeout(() => root.classList.remove('privacy-anim'), 300);
    }
    root.classList.toggle('values-hidden', this.hidden());
  }
  private animTimer: ReturnType<typeof setTimeout> | undefined;
}

/** Shift+H with no other modifier, not while typing in a field. */
export function isToggleShortcut(e: Pick<KeyboardEvent, 'key' | 'shiftKey' | 'ctrlKey' | 'metaKey' | 'altKey' | 'target' | 'repeat'>): boolean {
  if (!e.shiftKey || e.ctrlKey || e.metaKey || e.altKey || e.repeat) return false;
  if (e.key !== 'H' && e.key !== 'h') return false;
  const t = e.target as HTMLElement | null;
  if (!t || typeof t.closest !== 'function') return true;
  return !t.closest('input, textarea, select, [contenteditable=""], [contenteditable="true"], [role="combobox"], [role="textbox"]');
}

function readHidden(): boolean {
  try {
    return localStorage.getItem(PRIVACY_KEY) === '1';
  } catch {
    return false;
  }
}
