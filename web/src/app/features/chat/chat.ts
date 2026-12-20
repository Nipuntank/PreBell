import { DatePipe } from '@angular/common';
import { AfterViewChecked, Component, ElementRef, inject, OnDestroy, OnInit, signal, viewChild } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, Router } from '@angular/router';
import { environment } from '../../../environments/environment';
import { ApiService } from '../../core/api.service';
import { AuthService } from '../../core/auth.service';
import { ConfirmService } from '../../core/confirm.service';
import { NotifyService } from '../../core/notify.service';
import { PageHeader } from '../../shared/page-header';
import { AiStatus, ChatMessage, ChatSession, ChatSource, ChatTool } from './chat.types';
import { MarkdownPipe } from '../../shared/markdown.pipe';
import { SseParser } from './sse';

/** AI chat: sessions on the left, streamed answers (SSE over fetch) with tool indicators and sources. */
@Component({
  selector: 'app-chat',
  imports: [DatePipe, FormsModule, MarkdownPipe, PageHeader],
  template: `
    <app-page-header title="AI chat" subtitle="Ask about stocks, your portfolio, funds or the market">
      @if (status(); as st) {
        @if (!st.configured) { <span class="banner-warn text-xs"><i class="pi pi-exclamation-triangle mr-1"></i>AI not configured yet — answers will say so.</span> }
        @else if (st.searchCap) { <span class="text-xs text-text-muted">Web searches today: <span class="price">{{ st.searchesToday ?? 0 }} / {{ st.searchCap }}</span></span> }
      }
      <button type="button" class="btn" (click)="newChat()"><i class="pi pi-plus"></i>New chat</button>
    </app-page-header>

    <div class="flex flex-col md:flex-row gap-4 md:h-[calc(100vh-10rem)]">
      <!-- sessions -->
      <aside class="card md:w-64 xl:w-72 2xl:w-80 shrink-0 md:overflow-y-auto max-h-48 md:max-h-none overflow-y-auto fade-up flex flex-col">
        <div class="px-3 py-2.5 border-b border-divider card-title text-sm"><span class="chip-icon"><i class="pi pi-comments"></i></span>Chats
          <span class="price text-xs text-text-muted font-normal ml-auto">{{ sessions().length || '' }}</span></div>
        <div class="p-2 flex flex-col gap-0.5">
        @for (s of sessions(); track s.id) {
          <div class="group flex items-center gap-1 rounded-control px-2 py-1.5 text-sm cursor-pointer hover:bg-surface-hover" [class.bg-accent-soft]="s.id === sessionId()" [class.text-accent-text]="s.id === sessionId()" [class.font-semibold]="s.id === sessionId()" (click)="openSession(s.id)">
            <div class="min-w-0 flex-1">
              <div class="truncate">{{ s.title || 'Untitled chat' }}</div>
              <div class="text-[11px] text-text-muted">{{ s.updatedAt | date: 'd MMM, HH:mm' }}@if (s.channel === 'telegram') { · Telegram }</div>
            </div>
            <button type="button" class="icon-btn danger !w-7 !h-7 md:opacity-0 group-hover:opacity-100 focus:opacity-100" [attr.aria-label]="'Delete chat ' + (s.title || 'Untitled chat')" title="Delete chat" (click)="deleteSession(s, $event)"><i class="pi pi-trash text-xs"></i></button>
          </div>
        } @empty { <p class="text-xs text-text-muted p-2">No chats yet — ask something to start one.</p> }
        </div>
      </aside>

      <!-- conversation -->
      <section class="card flex-1 min-w-0 flex flex-col min-h-[60vh] md:min-h-0 fade-up" style="--i: 1">
        <div #scroller class="flex-1 overflow-y-auto p-3 md:p-5">
          <div class="flex flex-col gap-4 w-full max-w-5xl mx-auto min-h-full">
          @for (m of messages(); track $index) {
            @if (m.role === 'user') {
              <div class="fade-up self-end max-w-[85%] rounded-card rounded-br-sm bg-accent text-on-accent px-3 py-2 text-sm whitespace-pre-wrap">{{ m.text }}</div>
            } @else {
              <div class="fade-up self-start max-w-full md:max-w-[90%] text-sm">
                @if (m.tools.length) {
                  <div class="flex flex-wrap gap-1.5 mb-2">
                    @for (t of m.tools; track $index) {
                      <span class="inline-flex items-center gap-1 text-[11px] px-2 py-0.5 rounded-full border"
                        [class]="t.status === 'error' ? 'border-loss/30 text-loss bg-loss-soft' : 'border-border text-text-muted bg-surface-muted'" [title]="t.summary ?? ''">
                        @if (t.status === 'start') { <i class="pi pi-spin pi-spinner text-[10px]"></i> }
                        @else if (t.status === 'error') { <i class="pi pi-times text-[10px]"></i> }
                        @else { <i class="pi pi-check text-[10px] text-secondary"></i> }
                        {{ t.label || t.name }}
                      </span>
                    }
                  </div>
                }
                @if (m.text) { <div class="md leading-relaxed" [innerHTML]="m.text | markdown"></div> }
                @else if (m.streaming) { <div class="text-text-faint text-xs"><i class="pi pi-spin pi-spinner"></i> Thinking…</div> }
                @if (m.error) { <div class="text-xs text-loss mt-1"><i class="pi pi-exclamation-circle mr-1"></i>{{ m.error }}</div> }
                @if (m.sources.length) {
                  <div class="mt-2 text-xs text-text-muted">
                    <div class="font-semibold text-text-muted mb-0.5">Sources</div>
                    <ol class="list-decimal pl-5 space-y-0.5">
                      @for (s of m.sources; track s.url) {
                        <li><a [href]="s.url" target="_blank" rel="noopener noreferrer" class="link font-normal break-all">{{ s.title || s.url }}</a></li>
                      }
                    </ol>
                  </div>
                }
              </div>
            }
          } @empty {
            <div class="m-auto text-center text-sm text-text-muted max-w-md fade-up">
              <span class="chip-icon !w-10 !h-10 !text-base mb-3"><i class="pi pi-sparkles"></i></span>
              <p class="mb-3">Ask about any stock, your portfolio, funds, gold or the market. Numbers come from our database with dates.</p>
              <div class="flex flex-wrap justify-center gap-2">
                @for (q of examples; track q) {
                  <button type="button" class="text-xs px-2.5 py-1 rounded-full border border-border bg-surface hover:bg-accent-soft hover:text-accent-text hover:border-accent/40" (click)="send(q)">{{ q }}</button>
                }
              </div>
            </div>
          }
          </div>
        </div>
        <form class="border-t border-divider p-3 flex gap-2 items-end" (ngSubmit)="send()">
          <textarea name="q" [(ngModel)]="draft" rows="2" maxlength="4000" placeholder="Ask anything… (Enter to send, Shift+Enter for a new line)"
            class="input flex-1 resize-none" aria-label="Message" (keydown.enter)="onEnter($event)"></textarea>
          @if (sending()) {
            <button type="button" class="btn btn-quiet" (click)="stop()"><i class="pi pi-stop-circle text-xs"></i> Stop</button>
          } @else {
            <button type="submit" class="btn" [disabled]="!draft.trim()"><i class="pi pi-send text-xs"></i> Send</button>
          }
        </form>
      </section>
    </div>
  `,
  styles: [`:host ::ng-deep .md p:first-child { margin-top: 0; } :host ::ng-deep .md p:last-child { margin-bottom: 0; }`],
})
export class Chat implements OnInit, OnDestroy, AfterViewChecked {
  private api = inject(ApiService);
  private auth = inject(AuthService);
  private route = inject(ActivatedRoute);
  private router = inject(Router);
  private confirm = inject(ConfirmService);
  private notify = inject(NotifyService);
  private scroller = viewChild<ElementRef<HTMLElement>>('scroller');

  status = signal<AiStatus | null>(null);
  sessions = signal<ChatSession[]>([]);
  sessionId = signal<number | null>(null);
  messages = signal<ChatMessage[]>([]);
  sending = signal(false);
  draft = '';
  private abort: AbortController | null = null;
  private stick = true;

  readonly examples = [
    'Why is my portfolio up or down today?',
    'Should I invest in INFY?',
    "What's the signal on my starred stocks?",
    'How are gold and silver doing this month?',
  ];

  ngOnInit() {
    this.api.get<AiStatus>('/api/ai/status').subscribe({ next: (s) => this.status.set(s), error: () => undefined });
    this.loadSessions();
    const qp = this.route.snapshot.queryParamMap;
    const sid = Number(qp.get('session'));
    if (sid) this.openSession(sid);
    const q = qp.get('q');
    if (q) {
      // drop ?q= so a reload doesn't resend it
      this.router.navigate([], { relativeTo: this.route, queryParams: { q: null }, queryParamsHandling: 'merge', replaceUrl: true });
      this.send(q);
    }
  }

  ngOnDestroy() { this.abort?.abort(); }

  ngAfterViewChecked() {
    const el = this.scroller()?.nativeElement;
    if (el && this.stick) el.scrollTop = el.scrollHeight;
  }

  loadSessions() {
    this.api.get<{ sessions: ChatSession[] }>('/api/chat/sessions').subscribe({
      next: (r) => this.sessions.set(r.sessions ?? []),
      error: () => undefined,
    });
  }

  openSession(id: number) {
    if (this.sending()) this.stop();
    this.sessionId.set(id);
    this.stick = true;
    this.api.get<{ messages: ChatMessage[] }>(`/api/chat/sessions/${id}`).subscribe({
      next: (r) => this.messages.set((r.messages ?? []).map((m) => ({ ...m, tools: (m.tools ?? []).map((t) => ({ ...t, status: 'done' as const })), sources: m.sources ?? [] }))),
      error: () => this.messages.set([{ role: 'assistant', text: '', tools: [], sources: [], error: 'Could not load this chat.' }]),
    });
  }

  newChat() {
    if (this.sending()) this.stop();
    this.sessionId.set(null);
    this.messages.set([]);
  }

  async deleteSession(s: ChatSession, ev: Event) {
    ev.stopPropagation();
    const title = s.title || 'Untitled chat';
    const ok = await this.confirm.ask({ header: 'Delete chat', message: `Delete the chat "${title}" and all its messages? This cannot be undone.` });
    if (!ok) return;
    this.api.delete(`/api/chat/sessions/${s.id}`).subscribe({
      next: () => {
        this.sessions.update((l) => l.filter((x) => x.id !== s.id));
        if (this.sessionId() === s.id) this.newChat();
        this.notify.success(`Chat "${title}" deleted`);
      },
      error: (e) => this.notify.error(e, 'Could not delete the chat'),
    });
  }

  onEnter(ev: Event) {
    const k = ev as KeyboardEvent;
    if (k.shiftKey || k.isComposing) return;
    k.preventDefault();
    this.send();
  }

  stop() {
    this.abort?.abort();
    this.abort = null;
  }

  async send(text?: string) {
    const q = (text ?? this.draft).trim();
    if (!q || this.sending()) return;
    this.draft = '';
    this.stick = true;
    const answer: ChatMessage = { role: 'assistant', text: '', tools: [], sources: [], streaming: true };
    this.messages.update((l) => [...l, { role: 'user', text: q, tools: [], sources: [] }, answer]);
    this.sending.set(true);
    this.abort = new AbortController();

    const update = (f: (m: ChatMessage) => void) => {
      this.messages.update((l) => {
        const copy = [...l];
        const last = { ...copy[copy.length - 1], tools: [...copy[copy.length - 1].tools] };
        f(last);
        copy[copy.length - 1] = last;
        return copy;
      });
    };

    try {
      const body: Record<string, unknown> = { message: q };
      if (this.sessionId()) body['sessionId'] = this.sessionId();
      const res = await fetch(environment.apiBase + '/api/chat', {
        method: 'POST',
        credentials: 'include',
        headers: { 'Content-Type': 'application/json', Accept: 'text/event-stream' },
        body: JSON.stringify(body),
        signal: this.abort.signal,
      });
      if (res.status === 401) { this.auth.handleUnauthorized(); throw new Error('Session expired — please sign in again.'); }
      if (!res.ok || !res.body) {
        let msg = `Chat failed (${res.status}).`;
        try { msg = (await res.json())?.error ?? msg; } catch { /* not json */ }
        throw new Error(msg);
      }
      const reader = res.body.getReader();
      const dec = new TextDecoder();
      const parser = new SseParser();
      for (;;) {
        const { value, done } = await reader.read();
        const evs = done ? [...parser.push(dec.decode()), ...parser.flush()] : parser.push(dec.decode(value, { stream: true }));
        for (const ev of evs) this.handle(ev.event, ev.data, update);
        if (done) break;
      }
    } catch (e) {
      const aborted = e instanceof DOMException && e.name === 'AbortError';
      update((m) => (m.error = aborted ? 'Stopped.' : (e as Error)?.message || 'Chat failed.'));
    } finally {
      update((m) => {
        m.streaming = false;
        m.tools = m.tools.map((t) => (t.status === 'start' ? { ...t, status: 'done' } : t));
      });
      this.sending.set(false);
      this.abort = null;
      this.loadSessions();
    }
  }

  private handle(event: string, data: string, update: (f: (m: ChatMessage) => void) => void) {
    let d: Record<string, unknown> = {};
    try { d = data ? JSON.parse(data) : {}; } catch { return; }
    switch (event) {
      case 'session':
        if (typeof d['sessionId'] === 'number') this.sessionId.set(d['sessionId'] as number);
        break;
      case 'tool': {
        const t = d as unknown as ChatTool;
        update((m) => {
          const i = t.id ? m.tools.findIndex((x) => x.id === t.id) : -1;
          if (i >= 0) m.tools[i] = { ...m.tools[i], ...t };
          else m.tools.push(t);
        });
        break;
      }
      case 'delta':
        update((m) => (m.text += String(d['text'] ?? '')));
        break;
      case 'sources':
        update((m) => (m.sources = mergeSources(m.sources, (d['sources'] as ChatSource[]) ?? [])));
        break;
      case 'done':
        update((m) => {
          if (typeof d['text'] === 'string' && d['text']) m.text = d['text'] as string;
          if (Array.isArray(d['sources'])) m.sources = mergeSources(m.sources, d['sources'] as ChatSource[]);
          if (typeof d['messageId'] === 'number') m.id = d['messageId'] as number;
        });
        if (typeof d['sessionId'] === 'number') this.sessionId.set(d['sessionId'] as number);
        break;
      case 'error':
        update((m) => (m.error = String(d['message'] ?? 'Something went wrong.')));
        break;
    }
  }
}

function mergeSources(a: ChatSource[], b: ChatSource[]): ChatSource[] {
  const seen = new Set(a.map((s) => s.url));
  return [...a, ...b.filter((s) => s?.url && !seen.has(s.url) && seen.add(s.url))];
}
