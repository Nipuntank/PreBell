/**
 * Structured view of an AI stock report (the agent writes Markdown: "# Title", then "### 1. Snapshot" … "### 11. Verdict").
 * Instead of one long wall of text it shows:
 *  - a Verdict hero first (signal pill, score bar, factor-score bars, confidence, the one-paragraph view),
 *  - the Snapshot as stat tiles (value big, "(close, 30 Nov 2026)" as a small note),
 *  - every other section as its own card with an icon; "**Label:** value" bullets become label/value rows
 *    (two columns on wide screens), Bull / Bear as a green and a red card, Red flags in the warning tone,
 *  - the "Not investment advice…" line is dropped (the page prints its own disclaimer).
 * Anything it doesn't recognise (paragraphs, tables, plain bullets) still renders through the Markdown renderer,
 * and a report with no "##"/"###" sections falls back to plain Markdown.
 */
import { NgTemplateOutlet } from '@angular/common';
import { Component, computed, input } from '@angular/core';
import { renderInline, renderMarkdown } from '../../shared/markdown.pipe';
import { signalLabel, signalTone } from '../../shared/tone';

export interface ReportKV { label: string; value: string; note: string | null; long: boolean }
export type ReportBlock = { kind: 'kv'; items: ReportKV[] } | { kind: 'md'; html: string };
export type SectionKind = 'snapshot' | 'verdict' | 'bullbear' | 'redflags' | 'generic';
export interface ReportSection { num: number | null; title: string; kind: SectionKind; icon: string; blocks: ReportBlock[]; kvs: ReportKV[] }
export interface ParsedReport { title: string | null; intro: string; sections: ReportSection[]; footnote: string | null }

const KV_RE = /^\*\*(.+?):?\*\*:?\s*(.*)$/;
const BULLET_RE = /^\s*[-*•]\s+(.*)$/;
const NOTE_RE = /^(.*?\S)\s*\(([^()]+)\)\s*\.?$/;
const FOOTNOTE_RE = /^(\*?not investment advice|\*?disclaimer)/i;

function sectionKind(title: string): SectionKind {
  const t = title.toLowerCase();
  if (/snapshot|at a glance/.test(t)) return 'snapshot';
  if (/verdict|conclusion|bottom line/.test(t)) return 'verdict';
  if (/bull/.test(t) && /bear/.test(t)) return 'bullbear';
  if (/red flag|risk/.test(t)) return 'redflags';
  return 'generic';
}

const ICONS: [RegExp, string][] = [
  [/snapshot|glance/, 'pi pi-bolt'], [/business|company|about/, 'pi pi-building'], [/financ|result|earning/, 'pi pi-wallet'],
  [/valuation|value/, 'pi pi-calculator'], [/technical|chart|trend/, 'pi pi-chart-line'], [/owner|sharehold|promoter/, 'pi pi-users'],
  [/red flag|risk/, 'pi pi-exclamation-triangle'], [/news|filing|event/, 'pi pi-megaphone'], [/bull|bear/, 'pi pi-arrows-v'],
  [/portfolio|fit/, 'pi pi-briefcase'], [/verdict|conclusion/, 'pi pi-flag'],
];
function sectionIcon(title: string): string {
  const t = title.toLowerCase();
  return ICONS.find(([re]) => re.test(t))?.[1] ?? 'pi pi-file';
}

function kv(label: string, raw: string, splitNote: boolean): ReportKV {
  const m = splitNote ? NOTE_RE.exec(raw) : null;
  const value = m ? m[1] : raw;
  return { label: label.trim(), value: renderInline(value), note: m ? m[2] : null, long: raw.length > 120 };
}

/** Markdown report → title, intro, sections (with label/value rows pulled out) and footnote. */
export function parseReport(md: string | null | undefined): ParsedReport {
  const lines = (md ?? '').replace(/\r\n?/g, '\n').split('\n');
  const out: ParsedReport = { title: null, intro: '', sections: [], footnote: null };
  let introLines: string[] = [];
  let cur: { head: ReportSection; lines: string[] } | null = null;
  const all: { head: ReportSection; lines: string[] }[] = [];

  for (const line of lines) {
    const h1 = /^#\s+(.*)$/.exec(line);
    if (h1 && !out.title && !all.length) { out.title = h1[1].trim(); continue; }
    const h = /^#{2,4}\s+(.*)$/.exec(line);
    if (h) {
      const m = /^(\d+)[.)]\s*(.*)$/.exec(h[1].trim());
      const title = (m ? m[2] : h[1]).replace(/\*\*/g, '').trim();
      cur = { head: { num: m ? +m[1] : null, title, kind: sectionKind(title), icon: sectionIcon(title), blocks: [], kvs: [] }, lines: [] };
      all.push(cur);
      continue;
    }
    if (FOOTNOTE_RE.test(line.trim())) { out.footnote = line.trim().replace(/^\*|\*$/g, ''); continue; }
    (cur ? cur.lines : introLines).push(line);
  }
  out.intro = renderMarkdown(introLines.join('\n').trim());

  for (const { head, lines: body } of all) {
    const splitNote = head.kind === 'snapshot';
    let md: string[] = [];
    const flushMd = () => {
      const html = renderMarkdown(md.join('\n').trim());
      if (html) head.blocks.push({ kind: 'md', html });
      md = [];
    };
    for (const line of body) {
      const b = BULLET_RE.exec(line);
      const m = b ? KV_RE.exec(b[1].trim()) : null;
      if (m && m[2]) {
        flushMd();
        const item = kv(m[1], m[2], splitNote);
        head.kvs.push(item);
        const last = head.blocks[head.blocks.length - 1];
        if (last?.kind === 'kv') last.items.push(item); else head.blocks.push({ kind: 'kv', items: [item] });
      } else {
        md.push(line);
      }
    }
    flushMd();
    out.sections.push(head);
  }
  return out;
}

export interface Verdict { signal: string | null; score: number | null; factors: { label: string; value: number }[]; confidence: string | null; view: string | null; rest: ReportKV[] }

const strip = (html: string) => html.replace(/<[^>]+>/g, '').replace(/&amp;/g, '&');

/** Signal / score / factor scores / confidence / view out of the Verdict section's rows. */
export function readVerdict(s: ReportSection | undefined, fallbackSignal: string | null): Verdict | null {
  if (!s) return null;
  const v: Verdict = { signal: fallbackSignal, score: null, factors: [], confidence: null, view: null, rest: [] };
  for (const item of s.kvs) {
    const text = strip(item.value);
    const score = /score[^\d]*([\d.]+)\s*\/\s*100/i.exec(text);
    if (score && v.score === null) v.score = +score[1];
    const l = item.label.toLowerCase();
    if (/^signal|^rating|^recommendation/.test(l)) {
      if (!v.signal) v.signal = /^([A-Za-z]+)/.exec(text)?.[1]?.toLowerCase() ?? null;
    } else if (/factor/.test(l)) {
      for (const part of text.split('|')) {
        const f = /^\s*(.+?):\s*([\d.]+)/.exec(part);
        if (f) v.factors.push({ label: f[1].trim(), value: +f[2] });
      }
    } else if (/confidence/.test(l)) {
      v.confidence = text;
    } else if (/^view|summary|take|stance/.test(l)) {
      v.view = item.value;
    } else {
      v.rest.push(item);
    }
  }
  return v;
}

/** 0–100 score → bar colour (≥60 good, ≥40 middling, else weak). */
export function scoreTone(x: number): 'gain' | 'warn' | 'loss' {
  return x >= 60 ? 'gain' : x >= 40 ? 'warn' : 'loss';
}

@Component({
  selector: 'app-report-view',
  styles: `
    :host { display: block; }
    .rp-eyebrow { font-size: 0.6875rem; font-weight: 700; letter-spacing: 0.08em; text-transform: uppercase; color: var(--text-muted); }
    .rp-bar { height: 0.375rem; border-radius: 999px; background: var(--surface-muted); overflow: hidden; }
    .rp-bar > span { display: block; height: 100%; border-radius: inherit; }
    .rp-gain { background: var(--gain); } .rp-warn { background: var(--warn-text); } .rp-loss { background: var(--loss); }
    .rp-num { display: inline-flex; align-items: center; justify-content: center; width: 1.75rem; height: 1.75rem; flex-shrink: 0;
      border-radius: 0.5rem; background: var(--accent-soft); color: var(--accent-text); font-size: 0.875rem; }
    .rp-kv { display: grid; gap: 0.75rem 2rem; }
    @media (min-width: 768px) { .rp-kv-2 { grid-template-columns: repeat(2, minmax(0, 1fr)); } .rp-kv-2 .rp-long { grid-column: 1 / -1; } }
    .rp-kv dt { font-size: 0.75rem; color: var(--text-muted); margin-bottom: 0.125rem; }
    .rp-kv dd { font-size: 0.875rem; color: var(--text); line-height: 1.55; }
    .rp-kv > div { padding-left: 0.75rem; border-left: 2px solid var(--border); }
    .rp-md { font-size: 0.875rem; line-height: 1.65; color: var(--text); }
    .rp-md :first-child { margin-top: 0; } .rp-md :last-child { margin-bottom: 0; }
    .rp-case { border-left-width: 3px; }
    .rp-flag { border-color: var(--warn-border); background: color-mix(in srgb, var(--warn-bg) 55%, var(--surface)); }
  `,
  template: `
    @if (parsed().sections.length) {
      <div class="flex flex-col gap-4">
        <!-- Verdict first -->
        @if (verdict(); as v) {
          <section class="card p-4 md:p-5 fade-up" aria-labelledby="rp-verdict">
            <div class="flex flex-col lg:flex-row gap-5 lg:gap-8">
              <div class="lg:w-72 shrink-0">
                <h2 id="rp-verdict" class="rp-eyebrow mb-2">Verdict</h2>
                <div class="flex items-center gap-3 flex-wrap">
                  @if (v.signal) { <span class="px-3 py-1 rounded-full border text-lg font-bold" [class]="tone(v.signal)">{{ label(v.signal) }}</span> }
                  @if (v.confidence) { <span class="tag">Confidence: {{ v.confidence }}</span> }
                </div>
                @if (v.score !== null) {
                  <div class="mt-4">
                    <div class="flex items-baseline justify-between text-sm"><span class="text-text-muted">Score</span>
                      <span class="price"><span class="text-xl font-bold text-text">{{ v.score }}</span><span class="text-text-muted"> / 100</span></span></div>
                    <div class="rp-bar mt-1.5"><span [class]="'rp-' + scoreTone(v.score)" [style.width.%]="v.score"></span></div>
                  </div>
                }
              </div>
              <div class="flex-1 min-w-0 flex flex-col gap-4">
                @if (v.view) { <p class="text-sm leading-relaxed text-text" [innerHTML]="v.view"></p> }
                @if (v.factors.length) {
                  <div class="grid grid-cols-2 xl:grid-cols-4 gap-x-5 gap-y-3">
                    @for (f of v.factors; track f.label) {
                      <div>
                        <div class="flex items-baseline justify-between text-xs"><span class="text-text-muted truncate">{{ f.label }}</span><span class="price font-semibold">{{ f.value }}</span></div>
                        <div class="rp-bar mt-1"><span [class]="'rp-' + scoreTone(f.value)" [style.width.%]="f.value"></span></div>
                      </div>
                    }
                  </div>
                }
                @if (v.rest.length) { <ng-container *ngTemplateOutlet="kvList; context: { $implicit: v.rest }" /> }
              </div>
            </div>
          </section>
        }

        @for (s of parsed().sections; track $index) {
          @switch (s.kind) {
            @case ('verdict') {}
            @case ('snapshot') {
              <section class="fade-up" [attr.aria-label]="s.title">
                <div class="grid grid-cols-2 lg:grid-cols-4 gap-3">
                  @for (k of s.kvs; track $index) {
                    <div class="card p-3.5 md:p-4 min-w-0">
                      <div class="text-xs text-text-muted truncate">{{ k.label }}</div>
                      <div class="price text-base md:text-lg font-bold text-text mt-1 break-words" [innerHTML]="k.value"></div>
                      @if (k.note) { <div class="text-xs text-text-faint mt-0.5 truncate" [title]="k.note">{{ k.note }}</div> }
                    </div>
                  }
                </div>
                @for (b of s.blocks; track $index) { @if (b.kind === 'md') { <div class="rp-md card p-4 mt-3" [innerHTML]="b.html"></div> } }
              </section>
            }
            @case ('bullbear') {
              @if (bullBear(s); as bb) {
                <section class="grid md:grid-cols-2 gap-4 fade-up" [attr.aria-label]="s.title">
                  <div class="card rp-case p-4 md:p-5" style="border-left-color: var(--gain)">
                    <h2 class="flex items-center gap-2 font-semibold text-gain mb-2"><i class="pi pi-arrow-up-right" aria-hidden="true"></i>{{ bb.bull.label }}</h2>
                    <p class="rp-md" [innerHTML]="bb.bull.value"></p>
                  </div>
                  <div class="card rp-case p-4 md:p-5" style="border-left-color: var(--loss)">
                    <h2 class="flex items-center gap-2 font-semibold text-loss mb-2"><i class="pi pi-arrow-down-right" aria-hidden="true"></i>{{ bb.bear.label }}</h2>
                    <p class="rp-md" [innerHTML]="bb.bear.value"></p>
                  </div>
                </section>
              } @else { <ng-container *ngTemplateOutlet="generic; context: { $implicit: s }" /> }
            }
            @default { <ng-container *ngTemplateOutlet="generic; context: { $implicit: s }" /> }
          }
        }

      </div>
    } @else {
      <div class="card p-5 md:p-6"><article class="rp-md" [innerHTML]="fallback()"></article></div>
    }

    <ng-template #generic let-s>
      <section class="card p-4 md:p-5 fade-up" [class.rp-flag]="s.kind === 'redflags'" [attr.aria-label]="s.title">
        <h2 class="flex items-center gap-2.5 text-base font-semibold text-text mb-3">
          <span class="rp-num" [class.text-warn-text]="s.kind === 'redflags'" aria-hidden="true"><i [class]="s.icon"></i></span>{{ s.title }}
        </h2>
        <div class="flex flex-col gap-3">
          @for (b of s.blocks; track $index) {
            @if (b.kind === 'kv') { <ng-container *ngTemplateOutlet="kvList; context: { $implicit: b.items }" /> }
            @else { <div class="rp-md" [innerHTML]="b.html"></div> }
          }
        </div>
      </section>
    </ng-template>

    <ng-template #kvList let-items>
      <dl class="rp-kv" [class.rp-kv-2]="items.length >= 3">
        @for (k of items; track $index) {
          <div [class.rp-long]="k.long"><dt>{{ k.label }}</dt><dd [innerHTML]="k.value + (k.note ? ' (' + k.note + ')' : '')"></dd></div>
        }
      </dl>
    </ng-template>
  `,
  imports: [NgTemplateOutlet],
})
export class ReportView {
  /** Report Markdown (already privacy-masked by the page). */
  md = input<string | null | undefined>('');
  /** The report's stored signal (wins over the one parsed from the text). */
  signal = input<string | null>(null);

  parsed = computed(() => parseReport(this.md()));
  verdict = computed(() => readVerdict(this.parsed().sections.find((s) => s.kind === 'verdict'), this.signal()));
  fallback = computed(() => renderMarkdown(this.md()));

  tone = signalTone;
  label = signalLabel;
  scoreTone = scoreTone;

  bullBear(s: ReportSection): { bull: ReportKV; bear: ReportKV } | null {
    const bull = s.kvs.find((k) => /bull/i.test(k.label));
    const bear = s.kvs.find((k) => /bear/i.test(k.label));
    return bull && bear ? { bull, bear } : null;
  }
}
