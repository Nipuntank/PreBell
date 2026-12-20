/**
 * Tiny, safe Markdown → HTML renderer for agent answers and reports.
 * Every piece of source text is HTML-escaped BEFORE any markup is added, so the result is safe to bind
 * with [innerHTML]. Supports: headings, paragraphs, **bold**, *italic*, `code`, fenced code, bullet and
 * numbered lists, links (http/https only, rel=noopener), simple pipe tables, horizontal rules.
 */
import { Pipe, PipeTransform } from '@angular/core';

function esc(s: string): string {
  return s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;').replace(/'/g, '&#39;');
}

/** Inline markup on ALREADY-ESCAPED text. */
function inline(escaped: string): string {
  const codes: string[] = [];
  let s = escaped.replace(/`([^`]+)`/g, (_m, c: string) => {
    codes.push(`<code class="px-1 rounded bg-surface-muted text-[0.9em]">${c}</code>`);
    return `\u0000${codes.length - 1}\u0000`;
  });
  // [text](url) — url was escaped too; only allow http(s)
  s = s.replace(/\[([^\]]+)\]\((https?:\/\/[^\s)]+)\)/g, (_m, t: string, u: string) =>
    `<a href="${u}" target="_blank" rel="noopener noreferrer" class="underline text-accent-text">${t}</a>`);
  // bare URLs not already inside an href
  s = s.replace(/(^|[\s(])(https?:\/\/[^\s<)]+)/g, (_m, pre: string, u: string) =>
    `${pre}<a href="${u}" target="_blank" rel="noopener noreferrer" class="underline text-accent-text break-all">${u}</a>`);
  s = s.replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>');
  s = s.replace(/(^|[^*])\*([^*\s][^*]*)\*/g, '$1<em>$2</em>');
  s = s.replace(/\u0000(\d+)\u0000/g, (_m, i: string) => codes[Number(i)]);
  return s;
}

/** One line of inline Markdown (bold, italic, code, links) → safe HTML; the text is escaped first. */
export function renderInline(src: string | null | undefined): string {
  return src ? inline(esc(src)) : '';
}

function isTableSep(line: string): boolean {
  return /^\s*\|?\s*:?-{2,}:?\s*(\|\s*:?-{2,}:?\s*)*\|?\s*$/.test(line);
}
function cells(line: string): string[] {
  let t = line.trim();
  if (t.startsWith('|')) t = t.slice(1);
  if (t.endsWith('|')) t = t.slice(0, -1);
  return t.split('|').map((c) => c.trim());
}

export function renderMarkdown(src: string | null | undefined): string {
  if (!src) return '';
  const lines = src.replace(/\r\n?/g, '\n').split('\n');
  const out: string[] = [];
  let para: string[] = [];
  let list: { kind: 'ul' | 'ol'; items: string[] } | null = null;

  const flushPara = () => {
    if (para.length) out.push(`<p class="my-2">${inline(esc(para.join(' ')))}</p>`);
    para = [];
  };
  const flushList = () => {
    if (list) {
      const cls = list.kind === 'ul' ? 'list-disc' : 'list-decimal';
      out.push(`<${list.kind} class="${cls} pl-5 my-2">${list.items.map((i) => `<li>${inline(esc(i))}</li>`).join('')}</${list.kind}>`);
    }
    list = null;
  };

  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    if (/^```/.test(line.trim())) {
      flushPara(); flushList();
      const code: string[] = [];
      i++;
      while (i < lines.length && !/^```/.test(lines[i].trim())) code.push(lines[i++]);
      out.push(`<pre class="my-2 p-2 rounded bg-surface-muted overflow-x-auto text-xs"><code>${esc(code.join('\n'))}</code></pre>`);
      continue;
    }
    if (!line.trim()) { flushPara(); flushList(); continue; }
    const h = /^(#{1,6})\s+(.*)$/.exec(line);
    if (h) {
      flushPara(); flushList();
      const lvl = Math.min(h[1].length + 1, 6);
      const size = lvl <= 2 ? 'text-lg' : lvl === 3 ? 'text-base' : 'text-sm';
      out.push(`<h${lvl} class="${size} font-semibold mt-3 mb-1">${inline(esc(h[2]))}</h${lvl}>`);
      continue;
    }
    if (/^\s*(-{3,}|\*{3,})\s*$/.test(line)) { flushPara(); flushList(); out.push('<hr class="my-3 border-border" />'); continue; }
    if (line.includes('|') && i + 1 < lines.length && isTableSep(lines[i + 1])) {
      flushPara(); flushList();
      const head = cells(line);
      i += 2;
      const rows: string[][] = [];
      while (i < lines.length && lines[i].includes('|') && lines[i].trim()) rows.push(cells(lines[i++]));
      i--;
      out.push(
        `<div class="overflow-x-auto my-2"><table class="text-xs border-collapse"><thead><tr>${head
          .map((c) => `<th class="border border-border px-2 py-1 text-left bg-surface-muted">${inline(esc(c))}</th>`)
          .join('')}</tr></thead><tbody>${rows
          .map((r) => `<tr>${r.map((c) => `<td class="border border-border px-2 py-1">${inline(esc(c))}</td>`).join('')}</tr>`)
          .join('')}</tbody></table></div>`,
      );
      continue;
    }
    const ul = /^\s*[-*•]\s+(.*)$/.exec(line);
    const ol = /^\s*\d+[.)]\s+(.*)$/.exec(line);
    if (ul || ol) {
      flushPara();
      const kind = ul ? 'ul' : 'ol';
      if (!list || list.kind !== kind) { flushList(); list = { kind, items: [] }; }
      list.items.push((ul ?? ol)![1]);
      continue;
    }
    if (list && /^\s{2,}\S/.test(line)) { list.items[list.items.length - 1] += ' ' + line.trim(); continue; }
    flushList();
    para.push(line.trim());
  }
  flushPara(); flushList();
  return out.join('');
}

@Pipe({ name: 'markdown' })
export class MarkdownPipe implements PipeTransform {
  transform(v: string | null | undefined): string {
    return renderMarkdown(v);
  }
}
