import { NgTemplateOutlet } from '@angular/common';
import {
  Component, computed, contentChild, DestroyRef, Directive, effect, inject, input, model, signal, TemplateRef, untracked,
} from '@angular/core';

/** Wraps any index into 0…n-1 (so -1 → last, n → 0). 0 when the list is empty. */
export function wrapIndex(i: number, n: number): number {
  return n > 0 ? ((Math.trunc(i) % n) + n) % n : 0;
}

/** Why autoplay is held. Any one of them pauses; the clock resumes when none is left. */
export type PauseReason = 'hover' | 'focus' | 'hidden' | 'touch';

/** Autoplay should run only when it is on, there is more than one slide and nothing holds it. */
export function autoplayRuns(autoplay: boolean, count: number, held: ReadonlySet<PauseReason>): boolean {
  return autoplay && count > 1 && held.size === 0;
}

/**
 * Pausable one-shot timer for autoplay: `resume()` continues from where `pause()` stopped,
 * `reset()` starts the next slide from zero. `fire` runs once per completed interval.
 */
export class AutoplayClock {
  private elapsed = 0;
  private since = 0;
  private timer: ReturnType<typeof setTimeout> | null = null;

  constructor(
    private readonly fire: () => void,
    public interval = 6000,
    private readonly now: () => number = () => Date.now(),
  ) {}

  get running(): boolean { return this.timer !== null; }

  resume(): void {
    if (this.timer !== null) return;
    this.since = this.now();
    this.timer = setTimeout(() => {
      this.timer = null;
      this.elapsed = 0;
      this.fire();
    }, Math.max(0, this.interval - this.elapsed));
  }

  pause(): void {
    if (this.timer === null) return;
    clearTimeout(this.timer);
    this.timer = null;
    this.elapsed = Math.min(this.interval, this.elapsed + (this.now() - this.since));
  }

  reset(): void {
    if (this.timer !== null) clearTimeout(this.timer);
    this.timer = null;
    this.elapsed = 0;
  }
}

export interface CarouselSlideContext<T> {
  $implicit: T;
  index: number;
  count: number;
  active: boolean;
}

/**
 * Slide template for `<app-carousel>`. `[appCarouselSlideOf]` is optional and only types `let-item`.
 *   <ng-template appCarouselSlide [appCarouselSlideOf]="stories()" let-s let-i="index"> … </ng-template>
 */
@Directive({ selector: 'ng-template[appCarouselSlide]' })
export class CarouselSlide<T> {
  readonly tpl = inject<TemplateRef<CarouselSlideContext<T>>>(TemplateRef);
  appCarouselSlideOf = input<readonly T[] | null | undefined>(undefined);
  static ngTemplateContextGuard<T>(_dir: CarouselSlide<T>, ctx: unknown): ctx is CarouselSlideContext<T> {
    return true;
  }
}

const SWIPE_PX = 40;
let nextId = 0;

/**
 * Generic carousel: one slide at a time, stacked in a single grid cell so the height is the tallest slide's
 * (no layout jump between slides). Autoplay with a thin progress bar; pauses on hover, focus, touch, a hidden tab
 * and the pause button. Prev/Next, dots (counter on phones), swipe, ←/→ when focus is inside.
 * prefers-reduced-motion: autoplay starts off and slides switch instantly.
 *
 *   <app-carousel [items]="stories()" [(index)]="i" [interval]="6000" ariaLabel="Top stories" [itemKey]="key">
 *     <div carouselHead>…title, links…</div>
 *     <ng-template appCarouselSlide [appCarouselSlideOf]="stories()" let-s> … </ng-template>
 *   </app-carousel>
 */
@Component({
  selector: 'app-carousel',
  imports: [NgTemplateOutlet],
  host: {
    class: 'block min-w-0',
    role: 'region',
    'aria-roledescription': 'carousel',
    '[attr.aria-label]': 'ariaLabel()',
    '(mouseenter)': 'hold("hover")',
    '(mouseleave)': 'release("hover")',
    '(focusin)': 'onFocusIn($event)',
    '(focusout)': 'onFocusOut($event)',
    '(keydown)': 'onKey($event)',
  },
  template: `
    <div class="cr-bar">
      <div class="cr-head"><ng-content select="[carouselHead]" /></div>
      @if (count() > 1) {
        <div class="cr-controls">
          <span class="cr-count price sm:hidden" aria-hidden="true">{{ current() + 1 }} / {{ count() }}</span>
          <div class="cr-dots" role="group" aria-label="Choose slide">
            @for (it of items(); track key(it, $index); let i = $index) {
              <button type="button" class="cr-dot" [class.on]="i === current()" [attr.aria-label]="'Show slide ' + (i + 1) + ' of ' + count()"
                      [attr.aria-current]="i === current() ? 'true' : null" (click)="goTo(i)"></button>
            }
          </div>
          <button type="button" class="icon-btn cr-btn" (click)="toggleAutoplay()"
                  [attr.aria-label]="playing() ? 'Pause automatic slide show' : 'Start automatic slide show'">
            <i class="pi" [class.pi-pause]="playing()" [class.pi-play]="!playing()" aria-hidden="true"></i></button>
          <button type="button" class="icon-btn cr-btn" aria-label="Previous slide" [attr.aria-controls]="uid" (click)="prev()"><i class="pi pi-chevron-left" aria-hidden="true"></i></button>
          <button type="button" class="icon-btn cr-btn" aria-label="Next slide" [attr.aria-controls]="uid" (click)="next()"><i class="pi pi-chevron-right" aria-hidden="true"></i></button>
        </div>
      }
    </div>

    <div class="cr-stack" [class.cr-back]="dir() < 0" [attr.id]="uid" [attr.aria-live]="running() ? 'off' : 'polite'"
         (touchstart)="onTouchStart($event)" (touchend)="onTouchEnd($event)" (touchcancel)="release('touch')">
      @if (slide(); as tpl) {
        @for (it of items(); track key(it, $index); let i = $index) {
          <div class="cr-slide" [class.on]="i === current()" role="group" aria-roledescription="slide"
               [attr.aria-label]="(i + 1) + ' of ' + count()" [attr.aria-hidden]="i === current() ? null : 'true'"
               [attr.inert]="i === current() ? null : ''">
            <ng-container *ngTemplateOutlet="tpl.tpl; context: { $implicit: it, index: i, count: count(), active: i === current() }" />
          </div>
        }
      }
    </div>

    @if (count() > 1) {
      <!-- The track keeps its space when paused, so pausing never changes the height. -->
      <div class="cr-track" aria-hidden="true">
        @if (playing()) {
          <span class="cr-progress" [class.alt]="tick() % 2 === 1" [style.animation-duration.ms]="interval()" [class.paused]="!running()"></span>
        }
      </div>
    }
  `,
  styles: [`
    .cr-bar { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: .375rem .75rem; margin-bottom: .5rem; }
    .cr-head { min-width: 0; flex: 1 1 auto; }
    .cr-controls { display: flex; align-items: center; gap: .25rem; margin-left: auto; }
    .cr-count { font-size: .75rem; color: var(--text-muted); margin-right: .25rem; }
    .cr-dots { display: none; align-items: center; margin-right: .25rem; }
    @media (min-width: 640px) { .cr-dots { display: flex; } }
    .cr-dot { width: 18px; height: 24px; display: grid; place-items: center; border-radius: 9999px; }
    .cr-dot::before {
      content: ''; width: 6px; height: 6px; border-radius: 9999px; background: var(--border);
      transition: width var(--dur) var(--ease-out), background-color var(--dur);
    }
    .cr-dot:hover::before { background: var(--text-faint); }
    .cr-dot.on::before { width: 14px; background: var(--accent); }
    .cr-btn { width: 28px; height: 28px; }
    .cr-btn .pi { font-size: .75rem; }

    .cr-stack { display: grid; position: relative; touch-action: pan-y; }
    .cr-slide {
      grid-area: 1 / 1; min-width: 0; opacity: 0; visibility: hidden;
      transition: opacity var(--dur-slow) var(--ease-out), visibility 0s linear var(--dur-slow);
    }
    .cr-slide.on {
      opacity: 1; visibility: visible; z-index: 1;
      transition: opacity var(--dur-slow) var(--ease-out), visibility 0s;
      animation: cr-in-next var(--dur-slow) var(--ease-out);
    }
    .cr-back .cr-slide.on { animation-name: cr-in-prev; }
    @keyframes cr-in-next { from { transform: translateX(24px); } to { transform: none; } }
    @keyframes cr-in-prev { from { transform: translateX(-24px); } to { transform: none; } }

    .cr-track { height: 2px; margin-top: .5rem; border-radius: 9999px; background: var(--surface-muted); overflow: hidden; }
    .cr-progress {
      display: block; height: 100%; background: var(--accent); transform-origin: left center;
      animation-name: cr-progress-a; animation-timing-function: linear; animation-fill-mode: both;
    }
    /* Swapping between two identical keyframes restarts the bar for each slide without re-creating the element. */
    .cr-progress.alt { animation-name: cr-progress-b; }
    .cr-progress.paused { animation-play-state: paused; }
    @keyframes cr-progress-a { from { transform: scaleX(0); } to { transform: scaleX(1); } }
    @keyframes cr-progress-b { from { transform: scaleX(0); } to { transform: scaleX(1); } }

    @media (prefers-reduced-motion: reduce) {
      .cr-slide, .cr-slide.on { transition: none; animation: none; }
    }
  `],
})
export class Carousel<T> {
  items = input.required<readonly T[]>();
  /** Current slide (two-way: `[(index)]`, or `(indexChange)` alone). */
  index = model(0);
  /** Milliseconds per slide. */
  interval = input(6000);
  /** Start playing on load. Ignored (off) under prefers-reduced-motion until the user presses play. */
  autoplay = input(true);
  ariaLabel = input('Carousel');
  /** Stable key per item, so a refresh keeps the slide on screen in place. Defaults to the position. */
  itemKey = input<((item: T, index: number) => unknown) | null>(null);

  protected readonly slide = contentChild(CarouselSlide);
  protected readonly uid = `carousel${++nextId}`;
  protected readonly count = computed(() => this.items().length);
  readonly current = computed(() => wrapIndex(this.index(), this.count()));
  /** +1 forward, -1 back: picks the slide-in direction. */
  protected readonly dir = signal(1);
  /** Bumped when a slide starts (or autoplay is toggled), so the progress bar restarts. */
  protected readonly tick = signal(0);

  private readonly reduced = signal(false);
  private readonly userPlay = signal<boolean | null>(null);
  private readonly held = signal<ReadonlySet<PauseReason>>(new Set());
  /** Autoplay is on (it may be held by hover/focus/hidden tab). */
  readonly playing = computed(() => this.userPlay() ?? (this.autoplay() && !this.reduced()));
  /** The clock is actually ticking. */
  readonly running = computed(() => autoplayRuns(this.playing(), this.count(), this.held()));

  private readonly clock = new AutoplayClock(() => this.step(1));
  private touchX = 0;
  private touchY = 0;
  private lastIdx = -1;
  private lastPlaying: boolean | null = null;

  constructor() {
    const destroy = inject(DestroyRef);
    if (typeof window !== 'undefined' && window.matchMedia) {
      const mq = window.matchMedia('(prefers-reduced-motion: reduce)');
      this.reduced.set(mq.matches);
      const onMq = () => this.reduced.set(mq.matches);
      mq.addEventListener?.('change', onMq);
      destroy.onDestroy(() => mq.removeEventListener?.('change', onMq));
    }
    if (typeof document !== 'undefined') {
      const onVis = () => (document.hidden ? this.hold('hidden') : this.release('hidden'));
      onVis();
      document.addEventListener('visibilitychange', onVis);
      destroy.onDestroy(() => document.removeEventListener('visibilitychange', onVis));
    }
    effect(() => {
      const run = this.running();
      const i = this.current();
      const on = this.playing();
      this.clock.interval = this.interval();
      untracked(() => {
        // A new slide, or autoplay switched on/off: the next slide gets a full interval (and a fresh progress bar).
        if (i !== this.lastIdx || on !== this.lastPlaying) {
          this.lastIdx = i;
          this.lastPlaying = on;
          this.clock.reset();
          this.tick.update((t) => t + 1);
        }
        if (run) this.clock.resume();
        else this.clock.pause();
      });
    });
    destroy.onDestroy(() => this.clock.reset());
  }

  protected key(it: T, i: number): unknown {
    const f = this.itemKey();
    return f ? f(it, i) : i;
  }

  next(): void { this.step(1); }
  prev(): void { this.step(-1); }

  goTo(i: number): void {
    const to = wrapIndex(i, this.count());
    if (to === this.current()) return;
    this.dir.set(to > this.current() ? 1 : -1);
    this.index.set(to);
  }

  toggleAutoplay(): void {
    this.userPlay.set(!this.playing());
  }

  hold(r: PauseReason): void {
    if (this.held().has(r)) return;
    this.held.update((s) => new Set(s).add(r));
  }

  release(r: PauseReason): void {
    if (!this.held().has(r)) return;
    this.held.update((s) => { const n = new Set(s); n.delete(r); return n; });
  }

  private step(d: 1 | -1): void {
    if (this.count() < 2) return;
    this.dir.set(d);
    this.index.set(wrapIndex(this.current() + d, this.count()));
  }

  /** Keyboard focus pauses; a mouse click on a control (no :focus-visible) does not. */
  protected onFocusIn(e: FocusEvent): void {
    const el = e.target as Element | null;
    if (el?.matches?.(':focus-visible')) this.hold('focus');
  }

  protected onFocusOut(e: FocusEvent): void {
    const host = e.currentTarget as HTMLElement | null;
    const to = e.relatedTarget as Node | null;
    if (!host || !to || !host.contains(to)) this.release('focus');
  }

  protected onKey(e: KeyboardEvent): void {
    if (e.altKey || e.ctrlKey || e.metaKey) return;
    if (e.key === 'ArrowRight') { this.next(); e.preventDefault(); }
    else if (e.key === 'ArrowLeft') { this.prev(); e.preventDefault(); }
  }

  protected onTouchStart(e: TouchEvent): void {
    const t = e.touches[0];
    if (!t) return;
    this.touchX = t.clientX;
    this.touchY = t.clientY;
    this.hold('touch');
  }

  protected onTouchEnd(e: TouchEvent): void {
    const t = e.changedTouches[0];
    this.release('touch');
    if (!t) return;
    const dx = t.clientX - this.touchX;
    const dy = t.clientY - this.touchY;
    if (Math.abs(dx) >= SWIPE_PX && Math.abs(dx) > Math.abs(dy)) this.step(dx < 0 ? 1 : -1);
  }
}
