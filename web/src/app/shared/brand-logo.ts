import { Component, computed, input } from '@angular/core';

export type BrandLogoVariant = 'wordmark' | 'mark' | 'icon';
export type BrandLogoSize = 'sm' | 'md' | 'lg';
export type BrandLogoTone = 'auto' | 'on-accent';

/** Rendered px per size: app-icon image, "PreBell" text (mark), wordmark font-size (everything in it is em-based). */
const ICON_PX: Record<BrandLogoSize, number> = { sm: 28, md: 32, lg: 40 };
const MARK_TEXT_PX: Record<BrandLogoSize, number> = { sm: 16, md: 18, lg: 24 };
const WORDMARK_PX: Record<BrandLogoSize, number> = { sm: 22, md: 28, lg: 34 };
const ICON_ONLY_PX: Record<BrandLogoSize, number> = { sm: 28, md: 40, lg: 96 };

/**
 * PreBell brand.
 * - `wordmark`: rising bars | "PreBell" + "ANALYZE • TRACK • INVEST" (login / signup / forgot card). Drawn in code, so it
 *   is crisp and follows the theme: "Pre" uses `--text` (dark in light theme, cream in dark), "Bell" an accent gradient.
 * - `mark`: app icon (P + candles tile, public/brand/) + "PreBell" text (shell sidebar / top bar, auth brand panel).
 * - `icon`: the app icon only; `lg` shows the full tile with the name, smaller sizes the P + candles mark.
 * `tone="on-accent"` draws the text in currentColor, for the accent `.mesh` panels.
 */
@Component({
  selector: 'app-brand-logo',
  host: { class: 'inline-flex shrink-0' },
  template: `
    @switch (variant()) {
      @case ('wordmark') {
        <div class="wm" [style.font-size.px]="wordmarkPx()" [class.wm-on-accent]="tone() === 'on-accent'"
             role="img" [attr.aria-label]="tagline() ? 'PreBell: Analyze, Track, Invest' : 'PreBell'">
          <div class="wm-row" aria-hidden="true">
            <svg class="wm-bars" viewBox="0 0 30 32" focusable="false">
              <rect class="b1" x="0" y="15" width="7" height="17" rx="2" />
              <rect class="b2" x="11.5" y="7.5" width="7" height="24.5" rx="2" />
              <rect class="b3" x="23" y="0" width="7" height="32" rx="2" />
            </svg>
            <span class="wm-div"></span>
            <span class="wm-text"><span class="pre">Pre</span><span class="bell">Bell</span></span>
          </div>
          @if (tagline()) {
            <div class="wm-tag" aria-hidden="true">ANALYZE<span class="dot">•</span>TRACK<span class="dot">•</span>INVEST</div>
          }
        </div>
      }
      @case ('mark') {
        <span class="inline-flex items-center gap-2.5 font-bold tracking-tight leading-none" [class.wm-on-accent]="tone() === 'on-accent'"
              [style.font-size.px]="markTextPx()">
          <img src="brand/prebell-mark-128.png" alt="" [width]="iconPx()" [height]="iconPx()" class="logo-img shrink-0" />
          <span><span class="pre">Pre</span><span class="bell">Bell</span></span>
        </span>
      }
      @default {
        <img [src]="iconOnlyPx() >= 64 ? 'brand/prebell-icon-256.png' : 'brand/prebell-mark-128.png'" alt="PreBell"
             [width]="iconOnlyPx()" [height]="iconOnlyPx()" class="logo-img" />
      }
    }
  `,
  styles: `
    .logo-img { border-radius: 23%; display: block; }
    .pre { color: var(--text); }
    .bell {
      background: linear-gradient(180deg, var(--accent), var(--accent-hover));
      -webkit-background-clip: text; background-clip: text; color: transparent;
    }
    /* Dark theme: --accent-hover is the lighter orange, so flip the gradient (light top, deeper bottom). */
    :host-context([data-theme="dark"]) .bell { background-image: linear-gradient(180deg, var(--accent-hover), var(--accent)); }
    .wm-on-accent .pre, .wm-on-accent .bell { color: currentColor; background: none; }

    .wm { display: inline-flex; flex-direction: column; align-items: center; line-height: 1; }
    .wm-row { display: inline-flex; align-items: baseline; }
    .wm-bars { width: 0.68em; height: 0.72em; display: block; overflow: visible; }
    .b1 { fill: color-mix(in srgb, var(--accent) 45%, var(--bg)); }
    .b2 { fill: color-mix(in srgb, var(--accent) 72%, var(--bg)); }
    .b3 { fill: var(--accent); }
    .wm-div { align-self: center; width: 1.5px; height: 0.9em; margin: 0 0.34em 0 0.3em; border-radius: 1px;
              background: color-mix(in srgb, var(--text-faint) 70%, transparent); }
    .wm-text { font-weight: 800; letter-spacing: -0.02em; }
    .wm-tag { margin-top: 0.42em; font-size: 0.3em; font-weight: 600; letter-spacing: 0.34em; margin-right: -0.34em;
              color: var(--text-muted); white-space: nowrap; }
    .wm-tag .dot { color: var(--accent); margin: 0 0.45em; }
    .wm-on-accent .b1, .wm-on-accent .b2, .wm-on-accent .b3 { fill: currentColor; }
    .wm-on-accent .b1 { opacity: 0.45; }
    .wm-on-accent .b2 { opacity: 0.72; }
    .wm-on-accent .wm-div { background: currentColor; opacity: 0.5; }
    .wm-on-accent .wm-tag, .wm-on-accent .wm-tag .dot { color: currentColor; }
  `,
})
export class BrandLogo {
  variant = input<BrandLogoVariant>('mark');
  size = input<BrandLogoSize>('md');
  tone = input<BrandLogoTone>('auto');
  /** Wordmark only: show the "ANALYZE • TRACK • INVEST" catch line under the name. */
  tagline = input(true);

  protected readonly iconPx = computed(() => ICON_PX[this.size()]);
  protected readonly markTextPx = computed(() => MARK_TEXT_PX[this.size()]);
  protected readonly wordmarkPx = computed(() => WORDMARK_PX[this.size()]);
  protected readonly iconOnlyPx = computed(() => ICON_ONLY_PX[this.size()]);
}
