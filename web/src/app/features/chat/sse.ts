/**
 * Minimal Server-Sent Events parser for fetch() + ReadableStream (EventSource cannot POST).
 * Feed it decoded text chunks in any split; it returns the complete events found so far and keeps
 * the unfinished tail for the next call. Pure — no DOM, unit-testable.
 */
export interface SseEvent {
  event: string; // 'message' when the server sent no `event:` line
  data: string; // multiple data: lines joined with \n
  id?: string;
}

export class SseParser {
  private buf = '';

  /** Add a chunk; returns every event completed by it. */
  push(chunk: string): SseEvent[] {
    this.buf += chunk.replace(/\r\n?/g, '\n');
    const out: SseEvent[] = [];
    let idx: number;
    while ((idx = this.buf.indexOf('\n\n')) >= 0) {
      const block = this.buf.slice(0, idx);
      this.buf = this.buf.slice(idx + 2);
      const ev = parseBlock(block);
      if (ev) out.push(ev);
    }
    return out;
  }

  /** Call at end of stream: returns a final event if the server didn't end with a blank line. */
  flush(): SseEvent[] {
    const rest = this.buf.trim() ? parseBlock(this.buf) : null;
    this.buf = '';
    return rest ? [rest] : [];
  }
}

function parseBlock(block: string): SseEvent | null {
  let event = 'message';
  let id: string | undefined;
  const data: string[] = [];
  for (const line of block.split('\n')) {
    if (!line || line.startsWith(':')) continue; // comment / keep-alive
    const c = line.indexOf(':');
    const field = c < 0 ? line : line.slice(0, c);
    let value = c < 0 ? '' : line.slice(c + 1);
    if (value.startsWith(' ')) value = value.slice(1);
    if (field === 'event') event = value;
    else if (field === 'data') data.push(value);
    else if (field === 'id') id = value;
  }
  if (!data.length && event === 'message') return null;
  return { event, data: data.join('\n'), id };
}

/** Convenience: parse a whole SSE text at once (tests, non-streaming fallbacks). */
export function parseSse(text: string): SseEvent[] {
  const p = new SseParser();
  return [...p.push(text), ...p.flush()];
}
