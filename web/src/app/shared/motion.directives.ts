import { Directive, ElementRef, effect, inject, input, OnDestroy, untracked } from '@angular/core';

const reducedMotion = () => window.matchMedia?.('(prefers-reduced-motion: reduce)').matches ?? false;
const toNum = (v: unknown): number | null => {
  if (v === null || v === undefined || v === '') return null;
  const n = typeof v === 'number' ? v : Number(v);
  return Number.isFinite(n) ? n : null;
};

/**
 * Briefly flashes the host gain-soft / loss-soft when the bound number changes
 * (up = gain, down = loss). No flash on first render.
 *   <td class="price" [appFlash]="row.ltp">…</td>
 */
@Directive({ selector: '[appFlash]' })
export class FlashDirective implements OnDestroy {
  appFlash = input<unknown>();
  private el = inject<ElementRef<HTMLElement>>(ElementRef).nativeElement;
  private prev: number | null | undefined = undefined;
  private timer: ReturnType<typeof setTimeout> | undefined;

  constructor() {
    effect(() => {
      const next = toNum(this.appFlash());
      untracked(() => {
        if (this.prev !== undefined && this.prev !== null && next !== null && next !== this.prev) {
          this.flash(next > this.prev ? 'flash-gain' : 'flash-loss');
        }
        this.prev = next;
      });
    });
  }

  private flash(cls: string) {
    const el = this.el;
    el.classList.remove('flash-gain', 'flash-loss');
    void el.offsetWidth; // restart the animation
    el.classList.add(cls);
    clearTimeout(this.timer);
    this.timer = setTimeout(() => el.classList.remove(cls), 1000);
  }

  ngOnDestroy() {
    clearTimeout(this.timer);
  }
}

/**
 * Counts the host text up from 0 to the value on first render (then jumps on later changes).
 *   <div class="price" [appCountUp]="i.value" [format]="fmt"></div>
 */
@Directive({ selector: '[appCountUp]' })
export class CountUpDirective implements OnDestroy {
  appCountUp = input<unknown>();
  format = input<(n: number) => string>((n) => new Intl.NumberFormat('en-IN', { maximumFractionDigits: 2 }).format(n));
  duration = input(700);
  private el = inject<ElementRef<HTMLElement>>(ElementRef).nativeElement;
  private raf = 0;
  private done = false;

  constructor() {
    effect(() => {
      const target = toNum(this.appCountUp());
      const fmt = this.format();
      const ms = this.duration();
      untracked(() => this.run(target, fmt, ms));
    });
  }

  private run(target: number | null, fmt: (n: number) => string, ms: number) {
    cancelAnimationFrame(this.raf);
    if (target === null) {
      this.el.textContent = '—';
      return;
    }
    if (this.done || reducedMotion()) {
      this.el.textContent = fmt(target);
      this.done = true;
      return;
    }
    const start = performance.now();
    const tick = (now: number) => {
      const p = Math.min(1, (now - start) / ms);
      const eased = 1 - Math.pow(1 - p, 3);
      this.el.textContent = fmt(p >= 1 ? target : target * eased);
      if (p < 1) this.raf = requestAnimationFrame(tick);
      else this.done = true;
    };
    this.raf = requestAnimationFrame(tick);
  }

  ngOnDestroy() {
    cancelAnimationFrame(this.raf);
  }
}
