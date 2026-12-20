import { DatePipe, NgTemplateOutlet } from '@angular/common';
import { Component, computed, inject, OnInit, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { Router, RouterLink } from '@angular/router';
import { InrPipe, PctPipe } from '../../shared/format.pipes';
import { PageHeader } from '../../shared/page-header';
import { Skeleton } from '../../shared/skeleton';
import { RowLink } from '../../shared/row-link';
import { n } from '../../shared/api-types';
import { ReportsService } from '../reports/reports.service';
import { dedupeReview, inScope, isHeld, ReviewItem, ReviewScope, reviewTags } from './review-list.types';
import { ConfirmService } from '../../core/confirm.service';
import { NotifyService } from '../../core/notify.service';
import { EmptyState } from '../../shared/empty-state';
import { AppField } from '../../shared/field';
import { FormDialog } from '../../shared/form-dialog';
import { AppSelect } from '../../shared/select';
import { AppTabs, TabItem } from '../../shared/tabs';
import { InputText } from 'primeng/inputtext';
import { ReviewListService } from './review-list.service';
import { signalTone } from '../../shared/tone';
import { SIGNAL_ORDER, TrackSummary } from '../signals/signals.types';
import { ErrorBanner } from '../../shared/error-banner';
import { CardHeader } from '../../shared/card-header';
import { changeClass } from '../../shared/format';
import { apiError } from '../../core/api.service';

type SortKey = 'signal' | 'score' | 'change' | 'name';

/**
 * Review list (Phase 5; takes over Phase 1's starred page): starred + held stocks with daily signal,
 * buy zone, factor score, latest news impact and track record. Keeps Phase 1's edit target/note + remove.
 */
@Component({
  selector: 'app-review-list',
  imports: [DatePipe, NgTemplateOutlet, FormsModule, RouterLink, InrPipe, PctPipe, PageHeader, Skeleton, RowLink, AppTabs, AppSelect, AppField, FormDialog, EmptyState, InputText, ErrorBanner, CardHeader],
  template: `
    <app-page-header title="Review list" subtitle="Stocks and funds you hold (In portfolio) and the ones you bookmarked, with today's signal. Bookmark more from search above.">
      @if (asOf()) { <span class="text-xs text-text-muted">Signals as of {{ asOf() | date: 'd MMM y' }}</span> }
    </app-page-header>
    <app-error-banner class="mb-3" [message]="error()" />

    <app-tabs #tabs [items]="tabItems()" [active]="fScope()" (activeChange)="fScope.set($any($event))" ariaLabel="Review list scope" />

    <!-- filters -->
    <div class="grid grid-cols-1 sm:grid-cols-3 xl:grid-cols-[repeat(3,minmax(0,16rem))_1fr] gap-x-3 gap-y-2 items-center mt-4 mb-3 text-sm">
      <app-select [options]="signalOpts" [(ngModel)]="fSignal" (ngModelChange)="bump()" ariaLabel="Signal" />
      <app-select [options]="sectorOpts()" [(ngModel)]="fSector" (ngModelChange)="bump()" ariaLabel="Sector" />
      <app-select [options]="sortOpts" [(ngModel)]="sortKey" (ngModelChange)="bump()" ariaLabel="Sort" />
      <span class="text-xs text-text-muted xl:text-right"><span class="price">{{ rows().length }}</span> of <span class="price">{{ scoped().length }}</span> shown</span>
    </div>

    <!-- phone: cards -->
    <div class="md:hidden flex flex-col gap-3 stagger">
      @for (s of rows(); track s.key) {
        <div class="card p-3" [appRowLink]="editing() === s.key ? null : link(s)">
          <div class="flex justify-between gap-3">
            <a [routerLink]="link(s)" class="min-w-0">
              <div class="font-semibold truncate">{{ s.symbol ?? s.name }}
</div>
              <div class="flex flex-wrap gap-1 mt-1">@for (t of tags(s); track t.key) { <span [class]="t.cls" [title]="t.title"><i [class]="t.icon + ' text-[10px]'"></i>{{ t.label }}</span> }</div>
              <div class="text-xs text-text-muted truncate">{{ s.symbol ? s.name : 'Mutual fund' }}</div>
            </a>
            <div class="text-right price">
              <div>{{ s.price | inr }}</div>
              <div class="text-xs" [class]="gl(s.changePct)">{{ s.changePct | pct }}</div>
            </div>
          </div>
          <div class="flex flex-wrap items-center gap-2 mt-2 text-xs">
            @if (pill(s); as p) { <span class="pill" [class]="tone(p)">{{ p }}</span> }
            @if (s.signal?.score !== null && s.signal?.score !== undefined) { <span class="text-text-muted">Score {{ round(s.signal!.score) }}</span> }
            @if (s.signal?.buyZoneLow) {
              <span class="text-text-muted">Zone {{ s.signal!.buyZoneLow | inr: 0 }}–{{ s.signal!.buyZoneHigh | inr: 0 }}</span>
              @if (s.signal!.inBuyZone) { <span class="tag">● in zone</span> }
            }
          </div>
          @if (s.news) { <div class="text-xs mt-1 text-text truncate">📰 {{ s.news.title }}</div> }
          <div class="text-xs text-text-muted mt-1">Target {{ s.targetPrice | inr }} @if (s.toTargetPct !== null) { ({{ s.toTargetPct | pct }}) }</div>
          @if (s.note) { <div class="text-xs mt-1">{{ s.note }}</div> }
          <div class="flex flex-wrap gap-3 mt-2 text-xs">
            <button type="button" class="link" (click)="toggle(s)">{{ open() === s.key ? 'Hide' : 'Why' }}</button>
            @if (s.starId) {
              <button type="button" class="link" (click)="edit(s)">Edit note</button>
              <button type="button" class="text-text-muted hover:text-loss" (click)="remove(s)"><i class="pi pi-bookmark text-[11px]"></i> Remove bookmark</button>
            } @else {
              <button type="button" class="link" (click)="bookmark(s)"><i class="pi pi-bookmark text-[11px]"></i> Bookmark</button>
            }
          </div>
          @if (open() === s.key) { <div class="mt-2 border-t border-divider pt-2 cursor-auto" data-row-ignore><ng-container *ngTemplateOutlet="detail; context: { $implicit: s }" /></div> }
        </div>
      } @empty { @if (loading()) { <app-skeleton variant="cards" [count]="3" /> } @else { <div class="card"><ng-container *ngTemplateOutlet="empty" /></div> } }
    </div>

    <!-- md+: table -->
    <div class="card hidden md:block overflow-x-auto fade-up">
      <table class="w-full text-sm">
        <thead class="text-xs text-text-muted text-left">
          <tr class="border-b border-divider">
            <th class="p-3">Name</th><th class="p-3 text-right">Price</th><th class="p-3 text-right">Day</th>
            <th class="p-3 text-right">Score</th><th class="p-3">Signal</th><th class="p-3 text-right">Buy zone</th>
            <th class="p-3">Latest news</th><th class="p-3 text-right">Target</th><th class="p-3">Note</th>
            <th class="p-3 text-right" title="Paper result after past signals for this stock">Track</th><th class="p-3"></th>
          </tr>
        </thead>
        <tbody>
          @for (s of rows(); track s.key) {
            <tr class="border-b border-divider align-top" [appRowLink]="editing() === s.key ? null : link(s)">
              <td class="p-3 max-w-64">
                <a [routerLink]="link(s)" class="font-semibold hover:underline">{{ s.symbol ?? s.name }}</a>
                <div class="flex flex-wrap gap-1 my-1">@for (t of tags(s); track t.key) { <span [class]="t.cls" [title]="t.title"><i [class]="t.icon + ' text-[10px]'"></i>{{ t.label }}</span> }</div>
                <div class="text-xs text-text-muted truncate">{{ s.symbol ? s.name : 'Mutual fund' }}@if (s.sector) { · {{ s.sector }} }</div>
              </td>
              <td class="p-3 text-right price whitespace-nowrap">{{ s.price | inr }}
                <div class="text-[11px] text-text-faint">{{ s.priceSource === 'live' ? 'live' : (s.priceDate | date: 'd MMM') }}</div></td>
              <td class="p-3 text-right price" [class]="gl(s.changePct)">{{ s.changePct | pct }}</td>
              <td class="p-3 text-right price">{{ s.signal?.score !== null && s.signal?.score !== undefined ? round(s.signal!.score) : '—' }}</td>
              <td class="p-3 whitespace-nowrap">
                @if (pill(s); as p) {
                  <button type="button" class="pill" [class]="tone(p)" (click)="toggle(s)" [attr.aria-expanded]="open() === s.key">{{ p }}</button>
                  @if (s.signal?.changed && s.signal?.prevSignal) { <div class="text-[11px] text-text-muted mt-1">was {{ cap(s.signal!.prevSignal!) }}</div> }
                } @else { <span class="text-text-faint text-xs">{{ s.type === 'mf' ? 'n/a for funds' : 'no signal yet' }}</span> }
              </td>
              <td class="p-3 text-right price whitespace-nowrap">
                @if (s.signal?.buyZoneLow) {
                  {{ s.signal!.buyZoneLow | inr: 0 }}–{{ s.signal!.buyZoneHigh | inr: 0 }}
                  @if (s.signal!.inBuyZone) { <div class="mt-0.5"><span class="tag">● in zone</span></div> }
                } @else { — }
              </td>
              <td class="p-3 max-w-60">
                @if (s.news) {
                  @if (s.news.url) { <a [href]="s.news.url" target="_blank" rel="noopener noreferrer" class="text-xs hover:underline line-clamp-2">{{ s.news.title }}</a> }
                  @else { <span class="text-xs line-clamp-2">{{ s.news.title }}</span> }
                  <div class="text-[11px] text-text-muted">
                    {{ s.news.publishedAt | date: 'd MMM' }}
                    @if (s.news.direction) { · <span [class.text-gain]="s.news.direction === 'positive'" [class.text-loss]="s.news.direction === 'negative'">{{ s.news.direction === 'positive' ? '▲ ' : s.news.direction === 'negative' ? '▼ ' : '' }}{{ s.news.direction }}</span> }
                    @if (s.news.size) { · {{ s.news.size }} }
                  </div>
                } @else { <span class="text-xs text-text-faint">—</span> }
              </td>
              <td class="p-3 text-right price whitespace-nowrap">{{ s.targetPrice | inr }}
                @if (s.toTargetPct !== null) { <div class="text-[11px] text-text-muted">{{ s.toTargetPct | pct }}</div> }</td>
              <td class="p-3 text-text max-w-48">{{ s.note }}</td>
              <td class="p-3 text-right price text-xs whitespace-nowrap">
                @if (s.track && s.track.n > 0) { {{ s.track.avg3m | pct }} <div class="text-[11px] text-text-muted">3m avg · {{ s.track.n }} sig.</div> } @else { — }
              </td>
              <td class="p-3 text-right whitespace-nowrap">
                <button type="button" class="text-text-muted hover:text-text mr-3" aria-label="Details" (click)="toggle(s)"><i class="pi" [class.pi-chevron-down]="open() !== s.key" [class.pi-chevron-up]="open() === s.key"></i></button>
                @if (s.starId) {
                  <button type="button" class="icon-btn" [attr.aria-label]="'Edit target and note for ' + (s.symbol ?? s.name)" title="Edit target / note" (click)="edit(s)"><i class="pi pi-pencil"></i></button>
                  <button type="button" class="icon-btn danger" [attr.aria-label]="'Remove bookmark ' + (s.symbol ?? s.name)" title="Remove bookmark" (click)="remove(s)"><i class="pi pi-bookmark-fill"></i></button>
                } @else {
                  <button type="button" class="icon-btn" [attr.aria-label]="'Bookmark ' + (s.symbol ?? s.name)" title="Bookmark" (click)="bookmark(s)"><i class="pi pi-bookmark"></i></button>
                }
              </td>
            </tr>
            @if (open() === s.key) {
              <tr class="border-b border-divider bg-surface-muted/60"><td colspan="11" class="p-3">
                <ng-container *ngTemplateOutlet="detail; context: { $implicit: s }" />
              </td></tr>
            }
          } @empty {
            <tr><td colspan="11" class="p-4 text-text-muted">@if (loading()) { <app-skeleton [count]="5" /> } @else { <ng-container *ngTemplateOutlet="empty" /> }</td></tr>
          }
        </tbody>
      </table>
    </div>

    <ng-template #detail let-s>
      @if (s.signal; as g) {
        <div class="grid md:grid-cols-3 gap-4 text-sm">
          <div>
            <div class="text-xs text-text-muted mb-1">Why {{ g.label }} ({{ g.date | date: 'd MMM y' }})</div>
            <ul class="list-disc pl-5 space-y-0.5">@for (l of g.lines; track $index) { <li>{{ l }}</li> }</ul>
            @if (g.mainRisk) { <div class="mt-2"><span class="text-xs text-text-muted">Main risk:</span> {{ g.mainRisk }}</div> }
            @if (s.held) { <div class="mt-2 text-xs text-text-muted">As a holding: <strong>{{ g.holdingLabel }}</strong></div> }
          </div>
          <div>
            <div class="text-xs text-text-muted mb-1">Factor scores (0–100)</div>
            <table class="text-xs w-full max-w-64">
              @for (f of factorRows(g); track f[0]) {
                <tr><td class="py-0.5 pr-2 text-text-muted">{{ f[0] }}</td><td class="py-0.5 text-right price">{{ f[1] }}</td></tr>
              }
            </table>
            @if (g.redFlags.length) {
              <div class="text-xs text-text-muted mt-2 mb-1">Red flags @if (g.forcedAvoid) { <span class="text-loss">(forced Avoid)</span> }</div>
              <ul class="text-xs space-y-0.5">@for (r of g.redFlags; track r.code) { <li [class.text-loss]="r.severe">⚑ {{ r.text }}</li> }</ul>
            }
            @if (g.dataGaps.length) { <div class="text-[11px] text-text-faint mt-2">Missing: {{ g.dataGaps.join(', ') }}</div> }
          </div>
          <div>
            <div class="text-xs text-text-muted mb-1">AI explanation</div>
            <p class="text-sm">{{ g.explanation || 'AI explanation not available yet.' }}</p>
            <div class="flex flex-wrap gap-2 mt-3">
              <button type="button" class="btn btn-sm" [disabled]="busy() === s.key || !s.symbol" (click)="fullAnalysis(s)">
                @if (busy() === s.key) { <i class="pi pi-spin pi-spinner text-xs"></i> Starting… } @else { <i class="pi pi-file text-xs"></i> Full analysis }</button>
              <button type="button" class="btn btn-quiet btn-sm" (click)="ask(s)"><i class="pi pi-sparkles text-xs"></i> Ask AI</button>
            </div>
          </div>
        </div>
      } @else {
        <p class="text-sm text-text-muted">No signal for this {{ s.type === 'mf' ? 'fund (signals cover stocks and ETFs)' : 'stock yet — signals are computed nightly after market close' }}.</p>
        @if (s.symbol) { <button type="button" class="mt-2 btn btn-quiet btn-sm" (click)="ask(s)"><i class="pi pi-sparkles text-xs"></i> Ask AI</button> }
      }
    </ng-template>

    <app-form-dialog [(visible)]="editOpen" title="Bookmark target & note" icon="pi pi-bookmark" [subtitle]="editRow()?.symbol ?? editRow()?.name ?? ''"
                     saveLabel="Save" width="32rem" [busy]="saving()" [error]="dlgError()" (save)="save()" (closed)="editing.set(null)">
      <div class="grid grid-cols-1 sm:grid-cols-[minmax(0,12rem)_minmax(0,1fr)] gap-x-4 gap-y-3">
        <app-field label="Target price (₹)" hint="Alerts you when it is reached" [error]="eTarget !== '' && !validTarget() ? 'Enter a price above 0' : ''">
          <input pInputText inputmode="decimal" class="price text-right" [(ngModel)]="eTarget" /></app-field>
        <app-field label="Note"><input pInputText [(ngModel)]="eNote" maxlength="1000" placeholder="Why you are watching it" /></app-field>
      </div>
    </app-form-dialog>

    <ng-template #empty>
      @if (!items().length) {
        <app-empty-state icon="pi pi-list-check" title="Your review list is empty"
          text="Stocks you hold appear here automatically, tagged In portfolio. Bookmark any other stock or fund from search (or its page) to track its signal.">
          <a routerLink="/add-portfolio" class="btn"><i class="pi pi-plus text-xs"></i>Add a holding</a>
        </app-empty-state>
      } @else if (fScope() === 'starred' && !scoped().length) {
        <app-empty-state icon="pi pi-bookmark" title="No bookmarks yet"
          text="Bookmark a stock or fund to follow its signal without holding it. Search above, open it and press Bookmark, or use the bookmark button on a row in the In portfolio tab." >
          <button type="button" class="btn btn-quiet" (click)="fScope.set('all')"><i class="pi pi-list text-xs"></i>Show everything</button>
        </app-empty-state>
      } @else if (fScope() === 'held' && !scoped().length) {
        <app-empty-state icon="pi pi-wallet" title="Nothing in your portfolio"
          text="Add the stocks and funds you own; they show up here with a hold/review signal.">
          <a routerLink="/add-portfolio" class="btn"><i class="pi pi-plus text-xs"></i>Add portfolio</a>
        </app-empty-state>
      } @else {
        <app-empty-state icon="pi pi-filter-slash" title="Nothing matches these filters">
          <button type="button" class="btn btn-quiet" (click)="clearFilters()"><i class="pi pi-times text-xs"></i>Clear filters</button>
        </app-empty-state>
      }
    </ng-template>

    <!-- track record -->
    @if (track(); as t) {
      <section class="card mt-6 p-4 fade-up">
        <div class="flex flex-wrap justify-between gap-2 mb-2">
          <app-card-header icon="pi pi-chart-line">Signal track record</app-card-header>
          <span class="text-xs text-text-muted">@if (t.from) { {{ t.from | date: 'd MMM y' }} – {{ t.to | date: 'd MMM y' }} · } Paper results, not advice.</span>
        </div>
        @if (t.bySignal.length) {
          <div class="overflow-x-auto">
            <table class="w-full text-xs">
              <thead class="text-text-muted text-left"><tr class="border-b border-divider">
                <th class="py-1 pr-3">Signal</th><th class="py-1 pr-3 text-right">Signals</th><th class="py-1 pr-3 text-right">1m avg</th>
                <th class="py-1 pr-3 text-right">3m avg</th><th class="py-1 pr-3 text-right">6m avg</th><th class="py-1 pr-3 text-right">12m avg</th>
                <th class="py-1 pr-3 text-right">3m vs Nifty</th><th class="py-1 text-right">3m hit rate</th></tr></thead>
              <tbody>
                @for (r of t.bySignal; track r.signal) {
                  <tr class="border-b border-divider">
                    <td class="py-1 pr-3"><span class="pill" [class]="tone(r.signal)">{{ cap(r.signal) }}</span></td>
                    <td class="py-1 pr-3 text-right price">{{ r.n }}</td>
                    <td class="py-1 pr-3 text-right price" [class]="gl(r.avg1m)">{{ r.avg1m | pct }}</td>
                    <td class="py-1 pr-3 text-right price" [class]="gl(r.avg3m)">{{ r.avg3m | pct }}</td>
                    <td class="py-1 pr-3 text-right price" [class]="gl(r.avg6m)">{{ r.avg6m | pct }}</td>
                    <td class="py-1 pr-3 text-right price" [class]="gl(r.avg12m)">{{ r.avg12m | pct }}</td>
                    <td class="py-1 pr-3 text-right price" [class]="gl(r.excess3m)">{{ r.excess3m | pct }}</td>
                    <td class="py-1 text-right price">{{ r.hit3m === null ? '—' : round(r.hit3m) + '%' }}</td>
                  </tr>
                }
              </tbody>
            </table>
          </div>
        } @else { <p class="text-xs text-text-muted">No completed signal windows yet.</p> }
        @if (t.note) { <p class="text-[11px] text-text-muted mt-2">{{ t.note }}</p> }
      </section>
    }
  `,
  styles: [`
    .pill { border-width: 1px; line-height: 18px; white-space: nowrap; }
  `],
})
export class ReviewList implements OnInit {
  private svc = inject(ReviewListService);
  private reports = inject(ReportsService);
  private router = inject(Router);

  items = signal<ReviewItem[]>([]);
  track = signal<TrackSummary | null>(null);
  asOf = signal<string | null>(null);
  loading = signal(true);
  error = signal<string | null>(null);
  editing = signal<string | null>(null);
  open = signal<string | null>(null);
  busy = signal<string | null>(null);
  private tick = signal(0); // re-run the computed after ngModel filter changes

  readonly signalCodes = ['buy', 'accumulate', 'hold', 'wait', 'avoid'];
  fScope = signal<ReviewScope>('all');
  fSignal = '';
  fSector = '';
  sortKey: SortKey = 'signal';
  eTarget: string | number | null = '';
  eNote = '';
  editOpen = false;
  saving = signal(false);
  dlgError = signal('');
  private notify = inject(NotifyService);
  private confirm = inject(ConfirmService);
  tags = reviewTags;

  readonly signalOpts = [{ label: 'All signals', value: '' }, ...this.signalCodes.map((s) => ({ label: s.charAt(0).toUpperCase() + s.slice(1), value: s })), { label: 'No signal', value: 'none' }];
  readonly sortOpts = [{ label: 'Sort: signal', value: 'signal' }, { label: 'Sort: score', value: 'score' }, { label: 'Sort: day change', value: 'change' }, { label: 'Sort: name', value: 'name' }];
  sectors = computed(() => [...new Set(this.items().map((i) => i.sector).filter((s): s is string => !!s))].sort());
  sectorOpts = computed(() => [{ label: 'All sectors', value: '' }, ...this.sectors().map((s) => ({ label: s, value: s }))]);
  tabItems = computed<TabItem[]>(() => {
    const l = this.items();
    return [
      { key: 'all', label: 'All', icon: 'pi pi-list', badge: l.length },
      { key: 'held', label: 'In portfolio', icon: 'pi pi-wallet', badge: inScope(l, 'held').length },
      { key: 'starred', label: 'Bookmarked', icon: 'pi pi-bookmark', badge: inScope(l, 'starred').length },
    ];
  });
  scoped = computed(() => inScope(this.items(), this.fScope()));

  rows = computed(() => {
    this.tick();
    let l = this.scoped();
    if (this.fSignal === 'none') l = l.filter((i) => !i.signal);
    else if (this.fSignal) l = l.filter((i) => i.signal?.signal === this.fSignal);
    if (this.fSector) l = l.filter((i) => i.sector === this.fSector);
    const score = (i: ReviewItem) => n(i.signal?.score ?? null) ?? -1;
    const by: Record<SortKey, (a: ReviewItem, b: ReviewItem) => number> = {
      signal: (a, b) => (SIGNAL_ORDER[a.signal?.signal ?? ''] ?? 9) - (SIGNAL_ORDER[b.signal?.signal ?? ''] ?? 9) || score(b) - score(a),
      score: (a, b) => score(b) - score(a),
      change: (a, b) => (n(b.changePct) ?? -999) - (n(a.changePct) ?? -999),
      name: (a, b) => (a.symbol ?? a.name).localeCompare(b.symbol ?? b.name),
    };
    return [...l].sort(by[this.sortKey]);
  });

  ngOnInit() { this.load(); }

  load() {
    this.svc.review().subscribe({
      next: (r) => {
        this.items.set(dedupeReview(r.items ?? []));
        this.track.set(r.trackRecord ?? null);
        this.asOf.set(r.asOf ?? null);
        this.loading.set(false);
      },
      error: () => { this.error.set('Could not load the review list.'); this.loading.set(false); },
    });
  }

  bump() { this.tick.update((x) => x + 1); }
  link(s: ReviewItem) { return s.schemeCode ? ['/fund', s.schemeCode] : ['/company', s.symbol]; }
  gl = (v: unknown) => changeClass(v as string);
  round = (v: unknown) => { const x = n(v as string); return x === null ? '—' : Math.round(x); };
  cap = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);
  tone = (s: string) => signalTone(s);

  /** Starred-only rows show the signal; held rows show the holding label (Hold / Review / Consider exit). */
  pill(s: ReviewItem): string | null {
    if (!s.signal) return null;
    return s.held && !s.starred ? s.signal.holdingLabel : s.signal.label;
  }

  factorRows(g: NonNullable<ReviewItem['signal']>): [string, string | number][] {
    const f = g.factors ?? {};
    const sc = g.scores ?? {};
    return [
      ['Overall', this.round(g.score)],
      ['Fundamentals', this.round(f.fundamentals)],
      ['Valuation', this.round(f.valuation)],
      ['Technicals', this.round(f.technicals)],
      ['News', this.round(f.news)],
      ['Performance', this.round(f.performance)],
      ['Quality / Value', `${this.round(sc.quality)} / ${this.round(sc.value)}`],
      ['Growth / Momentum', `${this.round(sc.growth)} / ${this.round(sc.momentum)}`],
    ];
  }

  toggle(s: ReviewItem) { this.open.set(this.open() === s.key ? null : s.key); }

  editRow = computed(() => { const k = this.editing(); return k === null ? null : (this.items().find((s) => s.key === k) ?? null); });
  validTarget() { const v = String(this.eTarget ?? '').trim(); return v === '' || (Number.isFinite(Number(v)) && Number(v) > 0); }

  edit(s: ReviewItem) {
    this.eTarget = s.targetPrice === null ? '' : String(s.targetPrice);
    this.eNote = s.note ?? '';
    this.dlgError.set('');
    this.editing.set(s.key);
    this.editOpen = true;
  }

  save() {
    const s = this.editRow();
    if (!s?.starId || !this.validTarget()) return;
    const v = String(this.eTarget ?? '').trim();
    this.saving.set(true);
    this.svc.updateStar(s.starId, { targetPrice: v === '' ? null : v, note: this.eNote.trim() || null }).subscribe({
      next: () => { this.saving.set(false); this.editOpen = false; this.notify.success(`${s.symbol ?? s.name}: target and note saved`); this.load(); },
      error: (e) => { this.saving.set(false); this.dlgError.set(apiError(e, 'Could not save.')); },
    });
  }

  bookmark(s: ReviewItem) {
    const body = s.schemeCode ? { schemeCode: s.schemeCode } : { symbol: s.symbol };
    this.svc.addStar(body).subscribe({
      next: () => { this.notify.success(`${s.symbol ?? s.name} bookmarked`); this.load(); },
      error: (e) => this.notify.error(e, 'Could not bookmark'),
    });
  }

  async remove(s: ReviewItem) {
    if (!s.starId) return;
    const name = s.symbol ?? s.name;
    const ok = await this.confirm.ask({
      header: 'Remove bookmark',
      message: isHeld(s)
        ? `Remove the bookmark on ${name}? It stays on the list as In portfolio because you hold it; its target and note are deleted.`
        : `Remove ${name} from your review list? Its target price and note are deleted.`,
      acceptLabel: 'Remove',
    });
    if (!ok) return;
    this.svc.removeStar(s.starId).subscribe({
      next: () => {
        this.notify.success(`Bookmark on ${name} removed`);
        this.items.update((l) =>
          l.flatMap((x) => (x.key !== s.key ? [x] : isHeld(x) ? [{ ...x, starred: false, starId: null, targetPrice: null, toTargetPct: null, note: null }] : [])));
      },
      error: (e) => this.notify.error(e, 'Could not remove the bookmark'),
    });
  }

  clearFilters() { this.fSignal = ''; this.fSector = ''; this.bump(); }

  fullAnalysis(s: ReviewItem) {
    if (!s.symbol) return;
    this.busy.set(s.key);
    this.reports.create(s.symbol).subscribe({
      next: (r) => { this.busy.set(null); this.router.navigate(['/reports', r.report.id]); },
      error: (e) => { this.busy.set(null); this.error.set(apiError(e, 'Could not start the report.')); },
    });
  }

  ask(s: ReviewItem) {
    const name = s.symbol ?? s.name;
    this.router.navigate(['/chat'], { queryParams: { q: `Should I invest in ${name}? Give me the signal, buy zone and main risks.` } });
  }
}
