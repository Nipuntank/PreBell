import { Component, input } from '@angular/core';
import { BrandLogo } from '../../shared/brand-logo';
import { ThemeSwitch } from '../../shared/theme-toggle';

/**
 * Split-screen shell every sign-in page uses ("Sunrise" design): a warm sunrise panel (md+) on the left with the logo,
 * a big quote and a layered sun-and-hills illustration; the form card on the right (unchanged). On mobile: a compact
 * sunrise header above the card. Colours come from the --sr-* variables below (light + dark).
 * The card opens with the PreBell wordmark + "ANALYZE • TRACK • INVEST" catch line (all sizes, both themes).
 */
@Component({
  selector: 'app-auth-card',
  styles: `
    :host {
      --sr-page: #FFF8F1; --sr-panel: #FFF1E4; --sr-c1: #FFE3C7; --sr-c2: #FFD0A3; --sr-c3: #FFB877;
      --sr-h1: #F29A55; --sr-h2: #E07F3A; --sr-text: #2B1B12; --sr-muted: #5C463A; --sr-quote: #C9591A;
    }
    :host-context([data-theme='dark']) {
      --sr-page: var(--bg); --sr-panel: #1C140E; --sr-c1: #26190F; --sr-c2: #331F10; --sr-c3: #4A2A12;
      --sr-h1: #7A3D16; --sr-h2: #A04E1A; --sr-text: #F6EEE6; --sr-muted: #C9BAAC; --sr-quote: #F28C38;
    }
    .sr-page { background: var(--sr-page); }
    .sr-panel { background: var(--sr-panel); color: var(--sr-text); }
    .sr-art { position: absolute; left: 0; bottom: 0; width: 100%; height: 400px; }
    header.sr-panel .sr-art { display: none; }
    .sr-c1 { fill: var(--sr-c1); } .sr-c2 { fill: var(--sr-c2); } .sr-c3 { fill: var(--sr-c3); }
    .sr-h1 { fill: var(--sr-h1); } .sr-h2 { fill: var(--sr-h2); }
    .sr-quote { fill: var(--sr-quote); }
    .sr-headline { font-size: clamp(2rem, 3.6vw, 3.25rem); line-height: 1.15; font-weight: 800; letter-spacing: -0.02em; max-width: 600px; color: var(--sr-text); }
    .sr-caption { font-size: 1.125rem; color: var(--sr-muted); }
  `,
  imports: [ThemeSwitch, BrandLogo],
  template: `
    <div class="sr-page min-h-dvh md:grid md:grid-cols-[minmax(0,560fr)_minmax(0,520fr)]">
      <!-- Sunrise panel (md+) -->
      <aside class="sr-panel hidden md:block relative overflow-hidden">
        <svg class="sr-art" viewBox="0 0 720 460" preserveAspectRatio="xMidYMax slice" aria-hidden="true">
          <circle cx="360" cy="440" r="390" class="sr-c1" /><circle cx="360" cy="440" r="285" class="sr-c2" /><circle cx="360" cy="440" r="180" class="sr-c3" />
          <path d="M0 400L90 365L170 388L270 320L350 352L450 270L550 305L640 215L720 235V460H0Z" class="sr-h1" />
          <path d="M0 430L140 405L260 425L400 380L520 400L720 340V460H0Z" class="sr-h2" />
        </svg>
        <div class="relative flex flex-col gap-12 lg:gap-[72px] px-[8%] py-12 lg:py-14">
          <div class="fade-up"><app-brand-logo variant="mark" size="lg" /></div>
          <figure class="m-0 flex flex-col gap-5 fade-up" style="--i: 1">
            <svg width="52" height="40" viewBox="0 0 52 40" class="sr-quote" aria-hidden="true"><path d="M0 40V24C0 11 7 3 20 0v8c-7 2-10 6-10 12h10v20zM30 40V24C30 11 37 3 50 0v8c-7 2-10 6-10 12h10v20z" /></svg>
            <blockquote class="sr-headline m-0">The best trade of the day starts before the bell.</blockquote>
            <figcaption class="sr-caption">Prepare early. Act calmly. Know the market before it opens.</figcaption>
          </figure>
        </div>
      </aside>

      <!-- Form side -->
      <main class="min-h-dvh md:min-h-0 flex flex-col">
        <!-- Compact brand header (mobile) -->
        <header class="sr-panel md:hidden relative overflow-hidden px-5 py-4 flex items-center justify-between gap-3">
          <div class="relative flex items-center gap-3 min-w-0">
            <app-brand-logo variant="icon" size="sm" />
            <p class="sr-caption text-xs! font-semibold">Know the market before it opens</p>
          </div>
          <app-theme-switch />
        </header>
        <div class="hidden md:flex justify-end p-4"><app-theme-switch /></div>

        <div class="flex-1 flex items-center justify-center px-4 py-8 md:py-4">
          <div class="w-full max-w-sm card p-6 sm:p-8 fade-up">
            <div class="flex justify-center pb-5 mb-5 border-b border-divider">
              <app-brand-logo variant="wordmark" size="lg" />
            </div>
            <h1 class="text-2xl font-bold tracking-tight text-text">{{ heading() }}</h1>
            @if (subtitle()) { <p class="text-sm text-text-muted mt-1 mb-6">{{ subtitle() }}</p> }
            <ng-content />
          </div>
        </div>
      </main>
    </div>
  `,
})
export class AuthCard {
  heading = input('Welcome');
  subtitle = input('');
}
