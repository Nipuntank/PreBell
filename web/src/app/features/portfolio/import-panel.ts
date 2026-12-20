import { Component, computed, inject, input, OnDestroy, OnInit, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { RouterLink } from '@angular/router';
import { ButtonModule } from 'primeng/button';
import { InputText } from 'primeng/inputtext';
import { InrPipe, NumPipe } from '../../shared/format.pipes';
import { PortfolioService } from './portfolio.service';
import { apiError } from '../../core/api.service';
import { NotifyService } from '../../core/notify.service';
import { AppField } from '../../shared/field';
import { AppSelect } from '../../shared/select';
import { ImportJob, PreviewRow, SecurityPick } from './portfolio.types';
import { SecuritySearch } from './security-search';
import { CardHeader } from '../../shared/card-header';
import { ActionBar } from '../../shared/action-bar';

const SOURCES = [
  { value: 'cas_pdf', label: 'CAS PDF (NSDL / CDSL / CAMS / KFintech)', accept: '.pdf' },
  { value: 'csv_groww', label: 'Groww holdings statement — stocks or mutual funds (xlsx)', accept: '.csv,.xlsx,.xls' },
  { value: 'csv_zerodha', label: 'Zerodha holdings (Kite / Console)', accept: '.csv,.xlsx,.xls' },
  { value: 'csv_upstox', label: 'Upstox holdings', accept: '.csv,.xlsx,.xls' },
  { value: 'csv_angel', label: 'Angel One holdings', accept: '.csv,.xlsx,.xls' },
];

const STATUS_CLS: Record<string, string> = {
  new: 'bg-secondary-soft text-secondary font-semibold', changed: 'bg-warn-bg text-warn-text font-semibold', duplicate: 'bg-surface-muted text-text-muted', unmatched: 'bg-loss-soft text-loss font-semibold',
  review: 'bg-warn-bg text-warn-text font-semibold', picked: 'bg-secondary-soft text-secondary font-semibold',
};

const OPTION_LABEL: Record<string, string> = { growth: 'Growth', idcw: 'IDCW', idcw_reinvest: 'IDCW reinvest', bonus: 'Bonus' };

@Component({
  selector: 'p2-import-panel',
  imports: [FormsModule, ButtonModule, InputText, InrPipe, NumPipe, RouterLink, AppField, AppSelect, CardHeader, ActionBar, SecuritySearch],
  template: `
    @if (!job()) {
      <div class="card p-4 text-sm">
        <app-card-header class="mb-4" icon="pi pi-upload" level="div">Upload a statement</app-card-header>
        <div class="grid md:grid-cols-2 xl:grid-cols-3 gap-x-4 gap-y-3">
          <app-field label="What are you uploading?" class="md:col-span-2 xl:col-span-1"><app-select [options]="sources" [(ngModel)]="source" ariaLabel="Statement type" /></app-field>
          @if (source === 'cas_pdf') {
            <app-field label="PDF password" hint="Usually your PAN; used once, never stored"><input pInputText type="password" autocomplete="off" [(ngModel)]="password" /></app-field>
          } @else {
            <app-field label="Account name" hint="Add to an account you have, or create a new one">
              <app-select [options]="accountChoices()" [(ngModel)]="accountChoice" ariaLabel="Account name" /></app-field>
            @if (accountChoice === NEW_ACCOUNT) {
              <app-field label="New account name" hint='e.g. "Zerodha – Mom"'><input pInputText [(ngModel)]="accountLabel" maxlength="80" placeholder="Account name" /></app-field>
            }
          }
          <app-field label="File" [hint]="file ? '' : 'PDF, CSV or Excel'">
            <input type="file" [accept]="accept()" (change)="onFile($event)" class="text-sm text-text h-9 file:mr-3 file:h-9 file:px-3 file:rounded-control file:border file:border-border file:bg-surface-muted file:text-text file:font-semibold file:cursor-pointer" /></app-field>
        </div>
        <details class="mt-3 text-xs text-text-muted">
          <summary class="cursor-pointer">Which files work, and where do I get them?</summary>
          <ul class="list-disc ml-5 mt-1 space-y-1">
            <li><b>Groww stocks</b> holdings statement (.xlsx) and <b>Groww mutual funds</b> holdings statement (.xlsx): Groww → Reports → Holdings statement → Download. Choose "Groww holdings statement" for either; the app tells them apart.
              Groww's MF file has no ISINs, so funds are matched to the AMFI list by name, plan (Direct/Regular) and option (Growth/IDCW) — check any row marked "review" and pick the fund.</li>
            <li><b>CAS PDF</b>: download your Consolidated Account Statement from CAMS/KFintech (mailbackservices — all mutual funds; "detailed" includes transactions for XIRR) or NSDL/CDSL (demat + MFs). A screenshot or other PDF won't work.</li>
            <li><b>Zerodha</b> holdings CSV/Excel: Console → Portfolio → Holdings → Download, or Kite → Holdings → Download.</li>
            <li><b>Upstox / Angel One</b> holdings: Reports → Holdings statement → Download (CSV or Excel).</li>
          </ul>
        </details>
        <app-action-bar class="mt-3" [flush]="true" primaryType="button" primaryLabel="Upload & preview" primaryIcon="pi pi-upload"
                        [busy]="busy()" [disabled]="!file" (primary)="upload()" ariaLabel="Upload actions">
          <span slot="status" class="text-xs">Nothing is saved until you confirm the preview. The file is deleted after import.</span>
        </app-action-bar>
      </div>
      @for (r of pending(); track r.id) {
        <div class="mt-3 flex flex-wrap items-center justify-between gap-2 card rounded-control px-3 py-2 text-sm">
          <span class="min-w-0 truncate"><i class="pi pi-hourglass text-xs text-warn-text mr-1.5" aria-hidden="true"></i>{{ r.fileName || (r.accountLabel ? r.accountLabel + ' sync' : r.source) }}
            <span class="text-xs text-text-muted">· waiting for your review</span></span>
          <button type="button" class="link text-xs" (click)="open(r.id)">Review</button>
        </div>
      }
      <p class="mt-3 text-xs text-text-muted"><a routerLink="/activity" [queryParams]="{ entity: 'import' }" class="link">See import history in Activity log →</a></p>
    } @else {
      @let j = job()!;
      <div class="card p-4 text-sm">
        <div class="flex flex-wrap justify-between gap-2 mb-2">
          <div class="font-semibold">{{ j.fileName || 'Broker sync' }} <span class="text-xs text-text-muted">· {{ j.source }}</span></div>
          <span class="text-xs font-semibold px-2 py-0.5 rounded bg-surface-muted text-text-muted">{{ j.status.replace('_', ' ') }}</span>
        </div>
        @if (j.status === 'uploaded' || j.status === 'parsing') {
          <div class="text-text-muted"><i class="pi pi-spin pi-spinner mr-2"></i>Reading your file…</div>
        }
        @if (j.status === 'failed') {
          <div class="p-3 rounded-control bg-loss-soft text-loss border border-loss/30"><i class="pi pi-exclamation-triangle mr-1.5"></i>{{ j.error }}</div>
          <p-button class="mt-3 inline-block" label="Try another file" size="small" (onClick)="reset()" />
        }
        @if (j.status === 'committed') {
          <div class="p-3 rounded-control bg-surface-muted border border-border text-text">
            <i class="pi pi-check-circle text-gain mr-1.5"></i>Imported. {{ s('holdingsAdded') }} holding(s) added, {{ s('holdingsUpdated') }} updated, {{ s('holdingsRemoved') }} removed,
            {{ s('txnsAdded') }} transaction(s) added; {{ s('duplicates') }} duplicate(s) and {{ s('unmatched') }} unmatched skipped.
            @if (s('needsReview')) { {{ s('needsReview') }} fund(s) skipped because no fund was picked. }
          </div>
          @for (k of skippedList(); track k.rowId) { <div class="text-xs text-warn-text mt-1">Skipped {{ k.name }}: {{ k.reason }}</div> }
          <div class="mt-3 flex gap-2"><a routerLink="/portfolio" class="link">View portfolio</a><button type="button" class="text-text-muted underline" (click)="reset()">Import another</button></div>
        }
        @if (j.status === 'cancelled') { <div class="text-text-muted">Cancelled. <button type="button" class="underline" (click)="reset()">Start again</button></div> }

        @if (j.status === 'preview_ready' && j.preview; as p) {
          <div class="flex flex-wrap gap-2 text-xs mb-2">
            @for (c of countKeys; track c) { @if (p.counts[c]) { <span class="px-2 py-0.5 rounded" [class]="statusCls[c] || 'bg-surface-muted text-text-muted'">{{ p.counts[c] }} {{ c }}</span> } }
            @if (p.statementDate) { <span class="text-text-muted">Statement as of {{ p.statementDate }}</span> }
          </div>
          @for (w of p.warnings; track $index) { <div class="text-xs text-warn-text mb-1"><i class="pi pi-exclamation-triangle mr-1"></i>{{ w }}</div> }
          <div class="text-xs text-text-muted mb-2">Accounts:
            @for (a of p.accounts; track a.key) { <span class="mr-2">{{ a.label }}{{ a.existingAccountId ? '' : ' (new)' }}</span> }
          </div>
          <div class="overflow-x-auto -mx-4">
            <table class="w-full text-sm min-w-[44rem]">
              <thead class="text-xs text-text-muted bg-surface-muted"><tr class="border-b border-divider">
                <th class="p-2 w-8"></th><th class="text-left p-2">Security</th><th class="text-right p-2">Qty</th>
                <th class="text-right p-2">Avg cost</th><th class="text-right p-2">Now in app</th><th class="text-left p-2">Status</th></tr></thead>
              <tbody>
                @for (r of p.rows; track r.rowId) {
                  <tr class="border-b border-divider align-top" [class.opacity-50]="(r.status === 'duplicate' || r.status === 'unmatched') && picks[r.rowId] == null">
                    <td class="p-2">@if (actionable(r)) { <input type="checkbox" [checked]="!skip.has(r.rowId)" (change)="toggle(r.rowId)" /> }</td>
                    <td class="p-2"><div class="font-semibold">{{ r.symbol || r.name }}</div>
                      <div class="text-xs text-text-muted">{{ r.symbol ? r.name + ' · ' : '' }}{{ r.isin }} · {{ accountName(r.accountKey) }}</div>
                      @if (r.note && picks[r.rowId] == null) { <div class="text-xs text-warn-text">{{ r.note }}</div> }
                      @if (r.assetType === 'mf' && !r.instrumentId && (r.candidates?.length || r.status === 'unmatched')) {
                        <div class="mt-1 max-w-[30rem]">
                          @if (r.candidates?.length) {
                            <app-select size="small" [options]="fundOpts[r.rowId] || []" [filter]="true" placeholder="Pick the fund…" ariaLabel="Matching fund"
                                        [ngModel]="picks[r.rowId] ?? r.schemeCode" (ngModelChange)="pickFund(r, $event)" />
                          } @else {
                            <p2-security-search type="mf" placeholder="Search the fund by name" (picked)="pickSearch(r, $event)" />
                          }
                          @if (r.schemeName && picks[r.rowId] == null) {
                            <div class="text-xs text-text-muted mt-0.5">Matched by name: {{ r.schemeName }}@if (r.matchScore) { · {{ pct(r.matchScore) }} }</div>
                          }
                        </div>
                      }</td>
                    <td class="p-2 text-right price">{{ r.qty | num }}@if (r.mode === 'txns') {<div class="text-xs text-text-muted">{{ r.txns.length }} txns ({{ r.newTxns || 0 }} new)</div>}</td>
                    <td class="p-2 text-right">
                      @if (r.mode === 'holding' && actionable(r)) {
                        <input pInputText inputmode="decimal" class="w-28 text-right" [placeholder]="r.price || ''" [ngModel]="overrides[r.rowId] ?? r.avgCost ?? ''" (ngModelChange)="overrides[r.rowId] = $event" />
                        @if (r.costUnknown) { <div class="text-xs text-warn-text">cost not in file — defaults to statement price</div> }
                      } @else { <span class="price">{{ r.avgCost | inr }}</span> }
                    </td>
                    <td class="p-2 text-right price text-xs">@if (r.existing) { {{ r.existing.qty | num }} @ {{ r.existing.avgCost | inr }} } @else { — }</td>
                    <td class="p-2"><span class="text-xs px-2 py-0.5 rounded" [class]="statusCls[statusOf(r)]">{{ statusOf(r) }}</span></td>
                  </tr>
                }
              </tbody>
            </table>
          </div>
          @if (p.missing?.length) {
            <label class="flex items-start gap-2 text-xs mt-3 text-text">
              <input type="checkbox" [(ngModel)]="removeMissing" class="mt-0.5" />
              <span>Remove {{ p.missing!.length }} holding(s) no longer in this file: {{ missingNames(p) }}</span>
            </label>
          }
          @if (error()) { <div class="p-2 mt-3 rounded-control bg-loss-soft text-loss border border-loss/30 text-xs"><i class="pi pi-exclamation-triangle mr-1"></i>{{ error() }}</div> }
          @let sel = selection(p.rows);
          <app-action-bar class="mt-3" [flush]="true" primaryType="button" primaryLabel="Confirm import" [busy]="busy()" [disabled]="!sel.n && !removeMissing"
                          secondaryLabel="Cancel" (secondary)="cancel()" (primary)="commit()" ariaLabel="Import actions">
            <span slot="status"><span class="price font-semibold text-text">{{ sel.n }}</span> of <span class="price">{{ sel.m }}</span> rows selected · <span class="price">{{ sel.added }}</span> new · <span class="price">{{ sel.updated }}</span> updates</span>
          </app-action-bar>
        }
      </div>
    }
  `,
})
export class ImportPanel implements OnInit, OnDestroy {
  private svc = inject(PortfolioService);
  private notify = inject(NotifyService);
  importId = input<string | null>(null);
  sources = SOURCES;
  statusCls = STATUS_CLS;
  countKeys = ['new', 'changed', 'duplicate', 'review', 'unmatched', 'missing'];
  source = 'cas_pdf';
  password = '';
  /** Account picker: '' = named from the file (e.g. "Groww"), an existing account's label, or NEW_ACCOUNT. */
  readonly NEW_ACCOUNT = '__new__';
  accountChoice = '';
  accountLabel = '';
  private accounts = signal<{ label: string; provider: string; kind: string }[]>([]);
  accountChoices = computed(() => [
    { label: 'Default — named from the file', value: '' },
    ...this.accounts().map((a) => ({ label: `${a.label} · ${a.provider} ${a.kind.replace('_', ' ')}`, value: a.label })),
    { label: '+ New account…', value: this.NEW_ACCOUNT },
  ]);
  file: File | null = null;
  job = signal<ImportJob | null>(null);
  /** Imports parsed but not yet confirmed or cancelled (the history itself lives in the Activity log). */
  pending = signal<ImportJob[]>([]);
  busy = signal(false);
  error = signal('');
  skip = new Set<string>();
  overrides: Record<string, string | undefined> = {};
  /** rowId → scheme code the user picked for a fund matched by name (sent as `schemes` at commit). */
  picks: Record<string, number | undefined> = {};
  /** rowId → fund picker options, built once per loaded preview. */
  fundOpts: Record<string, { label: string; value: number }[]> = {};
  removeMissing = false;
  private timer: ReturnType<typeof setTimeout> | null = null;

  ngOnInit() {
    const id = this.importId();
    if (id) this.open(+id);
    this.loadPending();
    this.svc.accounts().subscribe({ next: (a) => this.accounts.set(a), error: () => this.accounts.set([]) });
  }

  private loadPending() {
    this.svc.imports().subscribe((r) => this.pending.set(r.filter((j) => j.status === 'preview_ready').slice(0, 5)));
  }

  ngOnDestroy() {
    if (this.timer) clearTimeout(this.timer);
  }

  accept() { return SOURCES.find((s) => s.value === this.source)?.accept ?? ''; }

  onFile(ev: Event) { this.file = (ev.target as HTMLInputElement).files?.[0] ?? null; }

  upload() {
    if (!this.file) return;
    const fd = new FormData();
    fd.append('source', this.source);
    fd.append('file', this.file);
    if (this.source === 'cas_pdf' && this.password) fd.append('password', this.password);
    const label = this.accountChoice === this.NEW_ACCOUNT ? this.accountLabel.trim() : this.accountChoice;
    if (this.source !== 'cas_pdf' && label) fd.append('accountLabel', label);
    this.busy.set(true);
    this.svc.upload(fd).subscribe({
      next: (r) => { this.password = ''; this.busy.set(false); this.open(r.id); },
      error: (e) => { this.busy.set(false); this.error.set(apiError(e)); this.notify.error(e, 'Upload failed'); },
    });
  }

  open(id: number) {
    this.skip.clear();
    this.overrides = {};
    this.picks = {};
    this.svc.importJob(id).subscribe({
      next: (j) => {
        this.fundOpts = fundOptions(j.preview?.rows ?? []);
        this.job.set(j);
        if (j.status === 'uploaded' || j.status === 'parsing') this.timer = setTimeout(() => this.open(id), 1500);
      },
      error: (e) => this.error.set(apiError(e)),
    });
  }

  /** new / changed rows, and fund rows the user picked a scheme for (review or unmatched). */
  actionable(r: PreviewRow) {
    return r.status === 'new' || r.status === 'changed' || ((r.status === 'review' || r.status === 'unmatched') && this.picks[r.rowId] != null);
  }
  statusOf(r: PreviewRow): string { return (r.status === 'review' || r.status === 'unmatched') && this.picks[r.rowId] != null ? 'picked' : r.status; }
  pickFund(r: PreviewRow, code: unknown) {
    const n = code == null || code === '' ? null : Number(code);
    if (n == null || (n === r.schemeCode && r.status !== 'review')) delete this.picks[r.rowId];
    else this.picks[r.rowId] = n;
  }
  pickSearch(r: PreviewRow, v: SecurityPick | null) {
    if (v && v.type === 'scheme') this.picks[r.rowId] = v.id;
    else delete this.picks[r.rowId];
  }
  pct(x: number) { return Math.round(x * 100) + '% match'; }
  toggle(id: string) { if (this.skip.has(id)) this.skip.delete(id); else this.skip.add(id); }
  /** Footer summary: selected actionable rows out of all actionable ones, split into new / changed. */
  selection(rows: PreviewRow[]) {
    let m = 0, added = 0, updated = 0;
    for (const r of rows) {
      if (!this.actionable(r)) continue;
      m++;
      if (this.skip.has(r.rowId)) continue;
      if (r.status === 'changed') updated++; else added++;
    }
    return { n: added + updated, m, added, updated };
  }
  accountName(key: string) { return this.job()?.preview?.accounts.find((a) => a.key === key)?.label ?? key; }
  missingNames(p: { missing?: { name: string }[] }) { return (p.missing ?? []).map((m) => m.name).join(', '); }
  s(k: string) { return (this.job()?.summary?.[k] as number) ?? 0; }
  skippedList() { return (this.job()?.summary?.['skipped'] as { rowId: string; name: string; reason: string }[]) ?? []; }

  commit() {
    const j = this.job()!;
    const ov: Record<string, string> = {};
    for (const [k, v] of Object.entries(this.overrides)) if (v !== undefined && String(v).trim() !== '') ov[k] = String(v).trim();
    this.busy.set(true);
    const schemes: Record<string, number> = {};
    for (const [k, v] of Object.entries(this.picks)) if (v != null) schemes[k] = v;
    this.svc.commitImport(j.id, { overrides: ov, skipRows: [...this.skip], removeMissing: this.removeMissing, schemes }).subscribe({
      next: (r) => {
        this.busy.set(false);
        const sm = (r?.summary ?? {}) as Record<string, number>;
        this.notify.success(`Imported: ${sm['holdingsAdded'] ?? 0} added, ${sm['holdingsUpdated'] ?? 0} updated, ${sm['txnsAdded'] ?? 0} transaction(s)`);
        this.open(j.id);
      },
      error: (e) => { this.busy.set(false); this.error.set(apiError(e)); },
    });
  }

  cancel() {
    const j = this.job()!;
    this.svc.cancelImport(j.id).subscribe({ next: () => { this.notify.info('Import cancelled — nothing was saved'); this.reset(); }, error: (e) => this.error.set(apiError(e)) });
  }

  reset() {
    this.job.set(null);
    this.file = null;
    this.error.set('');
    this.loadPending();
  }
}

/** Fund picker options per row: the parser's top candidates, labelled with plan, option, NAV and match. */
export function fundOptions(rows: PreviewRow[]): Record<string, { label: string; value: number }[]> {
  const out: Record<string, { label: string; value: number }[]> = {};
  for (const r of rows) {
    if (!r.candidates?.length) continue;
    out[r.rowId] = r.candidates.map((c) => ({
      value: c.schemeCode,
      label: [c.name, [c.plan && c.plan[0].toUpperCase() + c.plan.slice(1), c.optionType && (OPTION_LABEL[c.optionType] ?? c.optionType)].filter(Boolean).join(' '),
        c.nav ? `NAV ₹${(+c.nav).toFixed(2)}` : '', `${Math.round(c.score * 100)}%`].filter(Boolean).join(' · '),
    }));
  }
  return out;
}
