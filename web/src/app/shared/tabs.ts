import {
  afterNextRender, Component, computed, DestroyRef, effect, ElementRef, inject, Injector, input, model, signal, viewChild,
} from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { NavigationEnd, Router, RouterLink } from '@angular/router';
import { filter } from 'rxjs';

/** One tab. Give `link` (+ optional `queryParams`) for route mode; otherwise it is a key tab driven by [(active)]. */
export interface TabItem {
  key: string;
  label: string;
  icon?: string;
  badge?: number | string | null;
  link?: string | readonly unknown[];
  queryParams?: Record<string, string | number | boolean | null>;
  disabled?: boolean;
}

let nextId = 0;

/**
 * Tab bar (navigation, not value toggles — those stay `.seg`). Full-width bar with a bottom border,
 * icon + label per tab, a 2px accent underline that slides to the active tab, optional count badges,
 * arrows/Home/End keys, tablist/tab roles, horizontal scroll with fading edges on narrow screens.
 *
 * Key mode:   <app-tabs [items]="tabs" [(active)]="tab" ariaLabel="Analysis" #t />
 *             <app-tab-panel [for]="t"> …content… </app-tab-panel>
 * Route mode: items with `link` (and optional `queryParams`); the active tab follows the URL unless [active] is set.
 */
@Component({
  selector: 'app-tabs',
  imports: [RouterLink],
  host: { class: 'block min-w-0' },
  template: `
    <div class="tabs-wrap" [class.fade-l]="fadeL()" [class.fade-r]="fadeR()">
      <div #bar class="tabs-bar" role="tablist" [attr.aria-label]="ariaLabel()" (scroll)="edges()" (keydown)="onKey($event)">
        @for (t of items(); track t.key) {
          @if (t.link && !t.disabled) {
            <a class="tab" role="tab" [id]="tabId(t.key)" [routerLink]="t.link" [queryParams]="t.queryParams ?? null"
               [class.on]="isOn(t)" [attr.aria-selected]="isOn(t)" [attr.tabindex]="isOn(t) ? 0 : -1"
               [attr.aria-controls]="panelId" (click)="pick(t)">
              @if (t.icon) { <i [class]="t.icon" aria-hidden="true"></i> }<span>{{ t.label }}</span>
              @if (t.badge !== undefined && t.badge !== null && t.badge !== '') { <span class="tab-badge price">{{ t.badge }}</span> }
            </a>
          } @else {
            <button type="button" class="tab" role="tab" [id]="tabId(t.key)" [disabled]="t.disabled"
                    [class.on]="isOn(t)" [attr.aria-selected]="isOn(t)" [attr.tabindex]="isOn(t) ? 0 : -1"
                    [attr.aria-controls]="panelId" (click)="pick(t)">
              @if (t.icon) { <i [class]="t.icon" aria-hidden="true"></i> }<span>{{ t.label }}</span>
              @if (t.badge !== undefined && t.badge !== null && t.badge !== '') { <span class="tab-badge price">{{ t.badge }}</span> }
            </button>
          }
        }
        <span class="tabs-ink" aria-hidden="true" [class.ready]="ink().w > 0"
              [style.width.px]="ink().w" [style.transform]="'translateX(' + ink().x + 'px)'"></span>
      </div>
    </div>
  `,
})
export class AppTabs {
  items = input.required<readonly TabItem[]>();
  /** Active key (two-way). In route mode leave it empty to follow the URL. */
  active = model('');
  ariaLabel = input<string | undefined>(undefined);

  private router = inject(Router);
  private injector = inject(Injector);
  private bar = viewChild.required<ElementRef<HTMLElement>>('bar');
  private url = signal(this.router.url);
  private readonly uid = `tabs${++nextId}`;
  readonly panelId = `${this.uid}-panel`;
  protected ink = signal({ x: 0, w: 0 });
  protected fadeL = signal(false);
  protected fadeR = signal(false);

  /** Key of the active tab (explicit [active] wins; route mode falls back to the URL). */
  readonly activeKey = computed(() => {
    const a = this.active();
    if (a) return a;
    this.url();
    return this.items().find((t) => t.link && this.routeActive(t))?.key ?? '';
  });
  readonly activeTabId = computed(() => this.tabId(this.activeKey()));

  constructor() {
    this.router.events.pipe(filter((e) => e instanceof NavigationEnd), takeUntilDestroyed()).subscribe(() => this.url.set(this.router.url));
    effect(() => {
      this.activeKey();
      this.items();
      afterNextRender(() => this.measure(true), { injector: this.injector });
    });
    const ro = new ResizeObserver(() => this.measure(false));
    afterNextRender(() => ro.observe(this.bar().nativeElement), { injector: this.injector });
    inject(DestroyRef).onDestroy(() => ro.disconnect());
  }

  tabId(key: string) { return `${this.uid}-tab-${key}`; }
  protected isOn(t: TabItem) { return t.key === this.activeKey(); }

  protected pick(t: TabItem) {
    if (t.disabled) return;
    this.active.set(t.link && !this.active() ? '' : t.key);
  }

  private routeActive(t: TabItem): boolean {
    const tree = this.router.createUrlTree(Array.isArray(t.link) ? (t.link as unknown[]) : [t.link], { queryParams: t.queryParams ?? undefined });
    return this.router.isActive(tree, { paths: 'exact', queryParams: t.queryParams ? 'subset' : 'ignored', fragment: 'ignored', matrixParams: 'ignored' });
  }

  protected edges() {
    const b = this.bar().nativeElement;
    this.fadeL.set(b.scrollLeft > 2);
    this.fadeR.set(b.scrollLeft + b.clientWidth < b.scrollWidth - 2);
  }

  private measure(scroll: boolean) {
    const b = this.bar()?.nativeElement;
    if (!b) return;
    const el = b.querySelector<HTMLElement>('.tab.on');
    this.ink.set(el ? { x: el.offsetLeft, w: el.offsetWidth } : { x: 0, w: 0 });
    if (scroll && el && (el.offsetLeft < b.scrollLeft || el.offsetLeft + el.offsetWidth > b.scrollLeft + b.clientWidth)) {
      el.scrollIntoView({ block: 'nearest', inline: 'nearest' });
    }
    this.edges();
  }

  protected onKey(e: KeyboardEvent) {
    const tabs = Array.from(this.bar().nativeElement.querySelectorAll<HTMLElement>('.tab:not([disabled])'));
    const i = tabs.indexOf(document.activeElement as HTMLElement);
    if (i < 0) return;
    const to = e.key === 'ArrowRight' ? (i + 1) % tabs.length : e.key === 'ArrowLeft' ? (i - 1 + tabs.length) % tabs.length
      : e.key === 'Home' ? 0 : e.key === 'End' ? tabs.length - 1 : -1;
    if (to < 0) return;
    e.preventDefault();
    tabs[to].focus();
    tabs[to].click(); // automatic activation
  }
}

/** Panel under <app-tabs>: role=tabpanel, labelled by the active tab; a full-width card unless [card]="false". */
@Component({
  selector: 'app-tab-panel',
  host: {
    role: 'tabpanel',
    class: 'block min-w-0 mt-4',
    '[class]': "card() ? 'card p-4 md:p-5' : ''",
    '[attr.id]': 'for().panelId',
    '[attr.aria-labelledby]': 'for().activeTabId()',
    tabindex: '0',
  },
  template: `<ng-content />`,
})
export class AppTabPanel {
  for = input.required<AppTabs>();
  card = input(true);
}
