import { Component, computed, DestroyRef, inject, signal } from '@angular/core';
import { NgTemplateOutlet } from '@angular/common';
import { NavigationEnd, Router, RouterLink, RouterLinkActive, RouterOutlet } from '@angular/router';
import { filter } from 'rxjs';
import { buildNav, groupOfUrl, NavData, NavEntry, NavGroupKey } from '../core/nav';
import { AuthService } from '../core/auth.service';
import { NotifyService } from '../core/notify.service';
import { GlobalSearch } from '../features/market/global-search';
import { ThemeSwitch } from '../shared/theme-toggle';
import { BrandLogo } from '../shared/brand-logo';

@Component({
  selector: 'app-shell',
  imports: [NgTemplateOutlet, RouterOutlet, RouterLink, RouterLinkActive, GlobalSearch, ThemeSwitch, BrandLogo],
  template: `
    <div class="hairline-top" aria-hidden="true"></div>
    <div class="min-h-screen md:flex">
      <!-- mobile top bar -->
      <header class="md:hidden flex items-center justify-between gap-2 px-4 h-14 glass border-b border-divider sticky top-0 z-20">
        <button type="button" aria-label="Menu" (click)="open.set(!open()); reopenActive()" class="p-2 -ml-2 rounded-control text-text-muted hover:text-text"><i class="pi pi-bars"></i></button>
        <a routerLink="/" aria-label="PreBell home" class="rounded-control"><app-brand-logo variant="mark" size="sm" /></a>
        <app-theme-switch />
      </header>

      <aside class="bg-sidebar border-r border-border w-64 md:w-60 shrink-0 flex flex-col h-dvh
                    fixed inset-y-0 left-0 z-30 transition-transform md:sticky md:top-0 md:translate-x-0"
             [class.-translate-x-full]="!open()" (mouseenter)="reopenActive()" (focusin)="reopenActive()">
        <div class="h-14 shrink-0 hidden md:flex items-center px-4">
          <a routerLink="/" aria-label="PreBell home" class="rounded-control"><app-brand-logo variant="mark" size="md" /></a>
        </div>
        <nav class="flex-1 min-h-0 overflow-y-auto p-2">
          <div class="flex flex-col gap-0.5">
            @for (e of nav(); track e.key) {
              @if (e.kind === 'link') {
                <ng-container *ngTemplateOutlet="navLink; context: { $implicit: e.link, sub: false }" />
              } @else {
                @let isOpen = openGroup() === e.key;
                <button type="button" class="nav-item nav-group w-full flex items-center gap-3 px-3 py-2 rounded-control text-sm text-left"
                        [class.text-accent-text]="activeGroup() === e.key" [class.font-semibold]="activeGroup() === e.key"
                        [class.text-text-muted]="activeGroup() !== e.key"
                        [attr.aria-expanded]="isOpen" [attr.aria-controls]="'nav-' + e.key" (click)="toggle(e.key)">
                  <i [class]="e.icon"></i><span class="flex-1 min-w-0 truncate">{{ e.label }}</span>
                  @if (activeGroup() === e.key && !isOpen) { <span class="w-1.5 h-1.5 rounded-full bg-accent" aria-hidden="true"></span> }
                  <i class="pi pi-chevron-down nav-chev text-[0.65rem]" [class.nav-chev-open]="isOpen" aria-hidden="true"></i>
                </button>
                <div class="nav-sub" [class.nav-sub-open]="isOpen" [id]="'nav-' + e.key" [attr.inert]="isOpen ? null : ''">
                  <div class="min-h-0 overflow-hidden flex flex-col gap-0.5">
                    @for (l of e.links; track l.path) {
                      <ng-container *ngTemplateOutlet="navLink; context: { $implicit: l, sub: true }" />
                    }
                  </div>
                </div>
              }
            }
          </div>
          <ng-template #navLink let-item let-sub="sub">
            <a [routerLink]="item.path" routerLinkActive="nav-active" #rla="routerLinkActive" (click)="open.set(false)"
               [class.text-selected-text]="rla.isActive" [class.font-semibold]="rla.isActive" [class.text-text-muted]="!rla.isActive"
               [class.pl-9]="sub" [class.pl-3]="!sub"
               class="nav-item relative flex items-center gap-3 pr-3 py-2 rounded-control text-sm hover:text-text">
              <i [class]="item.icon" [class.text-xs]="sub"></i>{{ item.label }}
            </a>
          </ng-template>
        </nav>

        <!-- account: pinned to the bottom; click to open the menu -->
        <div class="relative shrink-0 border-t border-divider p-2">
          @if (menu()) {
            <div class="fixed inset-0 z-40" (click)="menu.set(false)"></div>
            <div class="pop-in absolute bottom-full left-2 right-2 mb-2 z-50 glass border border-border rounded-card shadow-lg py-1 text-sm"
                 role="menu">
              <div class="px-3 py-2 border-b border-divider">
                <div class="font-semibold text-text truncate">{{ name() || 'Account' }}</div>
                <div class="text-xs text-text-muted truncate">{{ email() }}</div>
              </div>
              <a routerLink="/settings" (click)="menu.set(false); open.set(false)" role="menuitem"
                 class="nav-item flex items-center gap-3 px-3 py-2 text-text hover:bg-surface-hover"><i class="pi pi-cog text-text-muted"></i>Settings</a>
              <a routerLink="/configuration" (click)="menu.set(false); open.set(false)" role="menuitem"
                 class="nav-item flex items-center gap-3 px-3 py-2 text-text hover:bg-surface-hover"><i class="pi pi-sliders-v text-text-muted"></i>Configuration</a>
              <button type="button" (click)="signOut()" role="menuitem"
                      class="nav-item w-full flex items-center gap-3 px-3 py-2 border-t border-divider text-loss hover:bg-loss-soft"><i class="pi pi-sign-out"></i>Sign out</button>
            </div>
          }
          <button type="button" (click)="menu.set(!menu())" [attr.aria-expanded]="menu()" aria-haspopup="menu"
                  class="w-full flex items-center gap-3 px-2 py-2 rounded-control hover:bg-surface-hover text-left">
            <span class="w-8 h-8 shrink-0 rounded-full bg-accent text-on-accent flex items-center justify-center">
              <i class="pi pi-user text-sm"></i>
            </span>
            <span class="min-w-0 flex-1">
              <span class="block text-sm font-semibold text-text truncate">{{ name() || 'Account' }}</span>
              <span class="block text-xs text-text-muted truncate">{{ email() }}</span>
            </span>
            <i class="pi pi-ellipsis-v text-text-faint text-xs"></i>
          </button>
        </div>
      </aside>
      @if (open()) { <div class="md:hidden fixed inset-0 bg-black/30 z-20" (click)="open.set(false)"></div> }

      <main class="vt-page flex-1 min-w-0 p-4 md:p-6" (click)="openGroup.set(null)">
        <div class="mb-4 flex items-center gap-3">
          <div class="flex-1 min-w-0"><app-global-search /></div>
          <div class="hidden md:flex shrink-0"><app-theme-switch /></div>
        </div>
        <router-outlet />
      </main>
    </div>
  `,
})
export class Shell {
  private auth = inject(AuthService);
  private router = inject(Router);
  private notify = inject(NotifyService);
  open = signal(false);
  menu = signal(false);
  email = computed(() => this.auth.user()?.email ?? '');
  name = computed(() => this.auth.profile()?.displayName || this.auth.user()?.displayName || '');

  /** Sidebar: top-level links + collapsible groups, from the routes' `data.nav`. */
  nav = computed<NavEntry[]>(() => {
    const shell = this.router.config.find((r) => r.component === Shell);
    return buildNav((shell?.children ?? [])
      .filter((r) => r.data?.['nav'] && r.path)
      .map((r) => ({ path: '/' + r.path, ...(r.data!['nav'] as NavData) })));
  });
  private url = signal(this.router.url);
  /** Group holding the current page (its header is highlighted, and it opens again on return). */
  activeGroup = computed(() => groupOfUrl(this.nav(), this.url()));
  /** The one open group (accordion). Clicking the page closes it; coming back to the sidebar reopens the current page's group. */
  openGroup = signal<NavGroupKey | null>(null);

  constructor() {
    this.openGroup.set(groupOfUrl(this.nav(), this.router.url));
    const sub = this.router.events
      .pipe(filter((e) => e instanceof NavigationEnd))
      .subscribe((e) => this.url.set(e.urlAfterRedirects));
    inject(DestroyRef).onDestroy(() => sub.unsubscribe());
  }

  toggle(key: NavGroupKey) { this.openGroup.set(this.openGroup() === key ? null : key); }
  /** Pointer / focus back in the sidebar with every group closed → open the current page's group. */
  reopenActive() { if (this.openGroup() === null) this.openGroup.set(this.activeGroup()); }

  async signOut() {
    this.menu.set(false);
    await this.auth.logout();
    this.notify.success('Signed out. See you at the next bell.');
  }
}
