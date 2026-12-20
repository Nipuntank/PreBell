import { Component, ElementRef, HostListener, inject, signal } from '@angular/core';
import { Router } from '@angular/router';
import { debounceTime, distinctUntilChanged, of, Subject, switchMap, catchError } from 'rxjs';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { ApiService } from '../../core/api.service';
import { SearchResult } from './market.types';

/**
 * Global search (stocks, ETFs, indices, mutual funds). Picking a result opens /company/:symbol or /fund/:code.
 * Shown at the top of the content area of every Phase 1 page.
 */
@Component({
  selector: 'app-global-search',
  template: `
    <div class="relative w-full md:max-w-md">
      <i class="pi pi-search absolute left-3 top-1/2 -translate-y-1/2 text-text-faint text-sm"></i>
      <input
        type="search"
        class="w-full pl-9 pr-3 h-10 rounded-control border border-control bg-surface text-sm text-text shadow-card placeholder:text-text-faint hover:border-text-faint focus:border-accent"
        placeholder="Search stocks, ETFs, indices, mutual funds"
        aria-label="Search"
        [value]="text()"
        (input)="onInput($any($event.target).value)"
        (keydown.arrowdown)="move(1, $event)"
        (keydown.arrowup)="move(-1, $event)"
        (keydown.enter)="pickActive()"
        (keydown.escape)="open.set(false)"
        (focus)="open.set(results().length > 0)"
      />
      @if (open()) {
        <ul class="pop-in-top absolute z-40 mt-1 w-full glass border border-border rounded-card shadow-lg max-h-96 overflow-auto text-sm py-1">
          @for (r of results(); track $index; let i = $index) {
            <li>
              <button type="button" class="w-full text-left px-3 py-2 flex items-start gap-3 hover:bg-surface-hover"
                      [class.bg-surface-muted]="i === active()" (mousedown)="pick(r)">
                <span class="shrink-0 mt-0.5 text-[10px] uppercase tracking-wide px-1.5 py-0.5 rounded bg-secondary-soft text-secondary font-semibold w-12 text-center">{{ r.type }}</span>
                <span class="min-w-0">
                  <span class="block truncate font-semibold">{{ r.symbol ?? r.name }}</span>
                  <span class="block truncate text-xs text-text-muted">{{ r.symbol ? r.name : r.detail }}</span>
                </span>
              </button>
            </li>
          } @empty {
            <li class="px-3 py-2 text-text-muted">{{ loading() ? 'Searching…' : 'No matches' }}</li>
          }
        </ul>
      }
    </div>
  `,
})
export class GlobalSearch {
  private api = inject(ApiService);
  private router = inject(Router);
  private el = inject(ElementRef);
  text = signal('');
  results = signal<SearchResult[]>([]);
  open = signal(false);
  loading = signal(false);
  active = signal(-1);
  private q$ = new Subject<string>();

  constructor() {
    this.q$
      .pipe(
        debounceTime(200),
        distinctUntilChanged(),
        switchMap((q) => {
          if (q.trim().length < 1) return of({ results: [] as SearchResult[] });
          this.loading.set(true);
          return this.api.get<{ results: SearchResult[] }>('/api/instruments/search', { q, limit: 8 })
            .pipe(catchError(() => of({ results: [] as SearchResult[] })));
        }),
        takeUntilDestroyed(),
      )
      .subscribe((r) => {
        this.loading.set(false);
        this.results.set(r.results ?? []);
        this.active.set(-1);
        this.open.set(this.text().trim().length > 0);
      });
  }

  onInput(v: string) {
    this.text.set(v);
    this.q$.next(v);
  }

  move(d: number, e: Event) {
    e.preventDefault();
    const n = this.results().length;
    if (!n) return;
    this.open.set(true);
    this.active.set((this.active() + d + n) % n);
  }

  pickActive() {
    const r = this.results()[this.active() >= 0 ? this.active() : 0];
    if (r) this.pick(r);
  }

  pick(r: SearchResult) {
    this.open.set(false);
    this.text.set('');
    this.results.set([]);
    if (r.type === 'mf' && r.schemeCode) this.router.navigate(['/fund', r.schemeCode]);
    else if (r.symbol) this.router.navigate(['/company', r.symbol]);
  }

  @HostListener('document:click', ['$event'])
  onDoc(e: Event) {
    if (!this.el.nativeElement.contains(e.target)) this.open.set(false);
  }
}
