import { DatePipe, DecimalPipe } from '@angular/common';
import { Component, computed, inject, OnDestroy, OnInit, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { RouterLink } from '@angular/router';
import { ButtonModule } from 'primeng/button';
import { ToggleSwitch } from 'primeng/toggleswitch';
import { ApiService } from '../../core/api.service';
import { ConfirmService } from '../../core/confirm.service';
import { NotifyService } from '../../core/notify.service';
import { CardHeader } from '../../shared/card-header';
import { PageHeader } from '../../shared/page-header';
import { Skeleton } from '../../shared/skeleton';
import { LinkCode } from '../settings/settings.types';
import { AiConfig, ConfigurationResponse, EnvVar, IntegrationStatus, ProviderId } from './configuration.types';

const STATUS: Record<IntegrationStatus, { label: string; cls: string; icon: string }> = {
  connected: { label: 'Connected', cls: 'chip-star', icon: 'pi pi-check' },
  not_connected: { label: 'Not connected', cls: 'bg-surface-muted text-text-muted', icon: 'pi pi-minus-circle' },
  not_configured: { label: 'Not configured', cls: 'bg-surface-muted text-text-muted', icon: 'pi pi-circle' },
  warning: { label: 'Needs attention', cls: 'bg-warn-bg text-warn-text border-warn-border', icon: 'pi pi-exclamation-triangle' },
  error: { label: 'Error', cls: 'bg-loss-soft text-loss', icon: 'pi pi-times-circle' },
};

/**
 * Configuration: every integration in one place — Telegram (bot, webhook, your chat link, delivery on/off),
 * AI provider (Gemini / Claude, models, today's usage and caps; switchable at runtime), Angel One live prices
 * and email. Keys stay in api/.env on the server: this page only shows whether each one is set.
 * Personal preferences (quiet hours, thresholds, appearance…) are on Settings.
 */
@Component({
  selector: 'app-configuration',
  imports: [DatePipe, DecimalPipe, FormsModule, RouterLink, ButtonModule, ToggleSwitch, PageHeader, CardHeader, Skeleton],
  template: `
    <app-page-header title="Configuration" subtitle="Integrations: Telegram, AI provider, live market data and email">
      <div class="flex flex-wrap gap-2">
        <a routerLink="/settings" class="btn btn-quiet btn-sm"><i class="pi pi-cog text-xs"></i>Settings</a>
        <button type="button" class="btn btn-quiet btn-sm" [disabled]="loading()" (click)="load(true)">
          <i class="pi pi-refresh text-xs" [class.pi-spin]="loading()"></i>Re-check
        </button>
      </div>
    </app-page-header>

    @if (loadError()) { <div class="banner-error mb-4" role="alert"><i class="pi pi-exclamation-triangle"></i><span>{{ loadError() }}</span>
      <button type="button" class="link ml-auto text-xs" (click)="load()">Retry</button></div> }

    @if (c(); as c) {
      <div class="grid gap-4 xl:grid-cols-2 items-start stagger">
        <!-- ===== Telegram ===== -->
        <section class="card p-5 min-w-0" aria-labelledby="cf-telegram">
          <app-card-header class="mb-1" icon="pi pi-telegram" headingId="cf-telegram">
            Telegram
            <span actions class="chip" [class]="chip(tgStatus()).cls"><i class="text-[10px]" [class]="chip(tgStatus()).icon"></i>{{ tgLabel() }}</span>
          </app-card-header>
          <p class="text-xs text-text-muted mb-4">Alerts, the morning brief and evening wrap on your phone; ask the agent questions in the bot.</p>

          @if (!c.telegram.configured) {
            <p class="banner-warn mb-4"><i class="pi pi-exclamation-triangle mr-1"></i>
              The Telegram bot is not set up on the server yet (<code>TELEGRAM_BOT_TOKEN</code> in <code>api/.env</code>). You can create a code now;
              alerts stay queued and go out once the bot is configured.</p>
          } @else if (c.telegram.live?.bot?.error) {
            <div class="banner-error mb-4" role="alert"><i class="pi pi-times-circle"></i><span>{{ c.telegram.live?.bot?.error }}</span></div>
          }

          <dl class="flex flex-col divide-y divide-divider border-y border-divider text-sm">
            <div class="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 py-2.5">
              <dt class="text-text-muted">Bot</dt>
              <dd class="min-w-0 ml-auto text-right">
                @if (c.telegram.botUsername) {
                  <a [href]="'https://t.me/' + c.telegram.botUsername" target="_blank" rel="noopener" class="link">&#64;{{ c.telegram.botUsername }}</a>
                  @if (c.telegram.live?.bot?.ok) { <span class="text-xs text-text-muted"> · token works</span> }
                } @else if (c.telegram.configured) { <span class="text-text-muted">Token set (no username)</span> }
                @else { <span class="text-text-muted">Not set</span> }
              </dd>
            </div>
            <div class="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 py-2.5">
              <dt class="text-text-muted">Two-way chat (webhook)
                <span class="block text-xs text-text-faint">Lets the bot answer your messages</span></dt>
              <dd class="min-w-0 ml-auto text-right">
                @switch (webhookState()) {
                  @case ('ok') { <span class="chip chip-star"><i class="pi pi-check text-[10px]"></i>Reachable</span> }
                  @case ('down') { <span class="chip bg-loss-soft text-loss"><i class="pi pi-times-circle text-[10px]"></i>Not reachable</span> }
                  @case ('unset') { <span class="chip bg-warn-bg text-warn-text border-warn-border">Not registered</span> }
                  @case ('nosecret') { <span class="chip bg-surface-muted text-text-muted">Off</span> }
                  @default { <span class="text-text-muted">—</span> }
                }
                @if (c.telegram.live?.webhook?.host; as h) { <span class="block text-[11px] text-text-faint break-all mt-0.5">{{ h }}</span> }
              </dd>
            </div>
            @if (c.telegram.live?.webhook; as wh) {
              @if (wh.pendingUpdates > 0 || (wh.lastError && recentError(wh.lastErrorAt))) {
                <div class="py-2.5 text-xs text-warn-text">
                  <i class="pi pi-exclamation-triangle mr-1"></i>
                  @if (wh.pendingUpdates > 0) { {{ wh.pendingUpdates }} message(s) waiting at Telegram. }
                  @if (wh.lastError) { Last delivery error{{ wh.lastErrorAt ? ' at ' + (wh.lastErrorAt | date: 'd MMM, h:mm a') : '' }}: {{ wh.lastError }} }
                </div>
              }
            }
            <div class="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 py-2.5">
              <dt class="text-text-muted">Admin alerts chat
                <span class="block text-xs text-text-faint">Where job failures are reported</span></dt>
              <dd class="ml-auto text-right">
                @if (!c.telegram.adminChatSet) { <span class="text-text-muted">Not set</span> }
                @else if (c.telegram.adminIsYou) { <span>Your chat</span> }
                @else { <span>Set</span> }
              </dd>
            </div>
          </dl>

          <!-- Your chat: connect / connected -->
          <div class="mt-4">
            <div class="text-sm font-semibold mb-2">Your chat</div>
            @if (c.telegram.linked) {
              <p class="text-sm text-text-muted mb-3">
                Connected @if (c.telegram.linkedAt) { on {{ c.telegram.linkedAt | date: 'd MMM y, h:mm a' }} }.
                Alerts and briefs arrive in your Telegram chat.</p>
              <label class="flex items-center justify-between gap-3 text-sm py-2.5 border-y border-divider cursor-pointer">
                <span class="min-w-0">Send alerts and briefs to Telegram
                  <span class="block text-xs text-text-muted">Off keeps everything on the website only. Quiet hours and caps are in Settings.</span></span>
                <p-toggleswitch class="shrink-0" [ngModel]="c.telegram.delivery" [disabled]="busy()" (ngModelChange)="setDelivery($event)" ariaLabel="Send alerts and briefs to Telegram" />
              </label>
              <div class="flex flex-wrap gap-2 mt-3">
                <p-button label="Send test message" icon="pi pi-send" severity="secondary" [outlined]="true" size="small"
                          [disabled]="busy() || !c.telegram.configured" (onClick)="test()" />
                <p-button label="Disconnect" icon="pi pi-link" severity="danger" [outlined]="true" size="small"
                          [disabled]="busy()" (onClick)="disconnect()" />
              </div>
            } @else {
              @if (code(); as k) {
                <div class="border border-secondary/30 bg-secondary-soft rounded-control p-3 text-sm">
                  @if (k.deepLink) {
                    <a [href]="k.deepLink" target="_blank" rel="noopener" class="btn btn-sm">
                      <i class="pi pi-telegram"></i> Open Telegram and tap Start</a>
                    <p class="mt-2 text-text-muted">Or send this to <b>&#64;{{ k.botUsername }}</b>:</p>
                  } @else {
                    <p class="text-text-muted">Send this to the bot in Telegram:</p>
                  }
                  <div class="flex items-center gap-2 mt-1 min-w-0">
                    <code class="min-w-0 px-2 py-1 bg-surface border border-border rounded-control font-mono break-all">{{ k.command }}</code>
                    <button type="button" class="icon-btn shrink-0" (click)="copy(k.command)" aria-label="Copy command" title="Copy"><i class="pi pi-copy"></i></button>
                  </div>
                  <p class="mt-2 text-xs text-text-muted">
                    @if (secondsLeft() > 0) { Code works once and expires in <span class="price">{{ mmss() }}</span>. }
                    @else { This code has expired. <button type="button" class="link" (click)="newCode()">Get a new one</button> }
                  </p>
                  <button type="button" class="mt-2 link text-xs" (click)="load()">I've tapped Start — refresh</button>
                </div>
              } @else {
                <p class="text-sm text-text-muted mb-3">Not connected. Link your Telegram chat with a one-time code.</p>
                <p-button label="Connect Telegram" icon="pi pi-link" size="small" [disabled]="busy()" (onClick)="newCode()" />
              }
            }
          </div>
          <details class="mt-4 text-xs text-text-muted">
            <summary class="cursor-pointer select-none font-semibold">Server setup (api/.env)</summary>
            <ul class="mt-2 flex flex-col gap-1">
              @for (v of c.telegram.env; track v.name) { <li class="flex items-center justify-between gap-2"><code>{{ v.name }}</code><span [class]="setCls(v)">{{ v.set ? 'Set' : 'Not set' }}</span></li> }
            </ul>
            <p class="mt-2">Restart the API after changing <code>api/.env</code>. <code>make telegram-setup</code> registers the webhook.</p>
          </details>
        </section>

        <!-- ===== AI provider ===== -->
        <section class="card p-5 min-w-0" aria-labelledby="cf-ai">
          <app-card-header class="mb-1" icon="pi pi-sparkles" headingId="cf-ai">
            AI provider
            <span actions class="chip" [class]="chip(aiStatus()).cls"><i class="text-[10px]" [class]="chip(aiStatus()).icon"></i>{{ aiLabel() }}</span>
          </app-card-header>
          <p class="text-xs text-text-muted mb-4">Chat, news impact, signal explanations, reports and the pre-market outlook. Applies to everyone on this server.</p>

          @if (!c.ai.active) {
            <p class="banner-warn mb-4"><i class="pi pi-exclamation-triangle mr-1"></i>
              No AI key is set, so AI features are off. Add <code>GEMINI_API_KEY</code> (free tier) or <code>ANTHROPIC_API_KEY</code> to <code>api/.env</code> and restart the API.</p>
          }
          @if (c.ai.overrideIgnored) {
            <p class="banner-warn mb-4"><i class="pi pi-exclamation-triangle mr-1"></i>
              {{ providerLabel(c.ai.override) }} was chosen here but its key is no longer set, so the server is following <code>api/.env</code>.</p>
          }

          <div class="grid gap-2 sm:grid-cols-2" role="radiogroup" aria-label="Active AI provider">
            @for (p of c.ai.providers; track p.id) {
              <button type="button" role="radio" [attr.aria-checked]="p.active" [disabled]="!p.keySet || busy() || !c.canConfigure || p.active"
                      (click)="choose(p.id)"
                      class="text-left rounded-control border p-3 transition-colors min-w-0 disabled:cursor-default"
                      [class]="p.active ? 'border-accent bg-accent-soft' : 'border-border bg-surface hover:bg-surface-hover'"
                      [class.opacity-70]="!p.keySet">
                <span class="flex items-center justify-between gap-2">
                  <span class="font-semibold text-text">{{ p.label }} <span class="text-xs font-normal text-text-muted">· {{ p.vendor }}</span></span>
                  @if (p.active) { <span class="chip chip-held"><i class="pi pi-check text-[10px]"></i>Active</span> }
                  @else if (p.keySet) { <span class="chip bg-surface-muted text-text-muted">Key set</span> }
                  @else { <span class="chip bg-surface-muted text-text-faint">No key</span> }
                </span>
                <span class="block mt-2 text-xs text-text-muted">Chat model <code class="text-text break-all">{{ p.chatModel }}</code></span>
                <span class="block text-xs text-text-muted">Fast model <code class="text-text break-all">{{ p.fastModel }}</code></span>
                @if (p.quotaExhausted.length) { <span class="block mt-1 text-xs text-loss">Daily free quota used up: {{ p.quotaExhausted.join(', ') }}</span> }
                <span class="block mt-1.5 text-[11px] text-text-faint">{{ p.keySet ? p.note : 'Set ' + p.keyVar + ' in api/.env to use it.' }}</span>
              </button>
            }
          </div>
          <div class="mt-2 flex flex-wrap items-center justify-between gap-2 text-xs text-text-muted">
            <span>{{ sourceText(c.ai) }}</span>
            @if (c.ai.override && c.canConfigure) {
              <button type="button" class="link" [disabled]="busy()" (click)="choose('auto')">Follow api/.env instead</button>
            }
          </div>
          @if (!c.canConfigure) { <p class="mt-2 text-xs text-text-muted"><i class="pi pi-lock text-[10px] mr-1"></i>Only the server's configuration admins can switch the provider.</p> }

          @if (c.ai.usage; as u) {
            <div class="mt-5 pt-4 border-t border-divider">
              <div class="flex flex-wrap items-baseline justify-between gap-2 mb-2">
                <span class="text-sm font-semibold">Today's usage</span>
                <span class="text-xs text-text-muted"><span class="price">{{ u.calls }}</span> calls
                  @if (u.costUsd > 0) { · est. <span class="price">\${{ u.costUsd | number: '1.2-2' }}</span> } @else if (c.ai.active === 'gemini') { · free tier }</span>
              </div>
              @for (cap of u.caps; track cap.group) {
                <div class="mb-2.5">
                  <div class="flex justify-between gap-2 text-xs"><span class="text-text-muted">{{ cap.label }}</span>
                    <span class="price" [class.text-loss]="cap.used >= cap.cap">{{ cap.used }} / {{ cap.cap }}</span></div>
                  <div class="h-1.5 rounded-full bg-surface-muted mt-1" role="progressbar" [attr.aria-label]="cap.label" [attr.aria-valuenow]="cap.used" aria-valuemin="0" [attr.aria-valuemax]="cap.cap">
                    <div class="h-1.5 rounded-full" [class]="cap.used >= cap.cap ? 'bg-loss' : 'bg-accent'" [style.width.%]="pct(cap.used, cap.cap)"></div></div>
                </div>
              }
              <div class="mb-3">
                <div class="flex justify-between gap-2 text-xs"><span class="text-text-muted">Your chat web searches</span>
                  <span class="price">{{ u.searches.used }} / {{ u.searches.cap }}</span></div>
                <div class="h-1.5 rounded-full bg-surface-muted mt-1"><div class="h-1.5 rounded-full bg-secondary/70" [style.width.%]="pct(u.searches.used, u.searches.cap)"></div></div>
              </div>
              @if (u.byPurpose.length) {
                <ul class="flex flex-wrap gap-1.5">
                  @for (b of u.byPurpose; track b.purpose) { <li class="chip bg-surface-muted text-text-muted">{{ b.label }} <span class="price text-text">{{ b.calls }}</span></li> }
                </ul>
              } @else { <p class="text-xs text-text-muted">No AI calls yet today.</p> }
              @if (c.ai.active === 'gemini') { <p class="mt-2 text-[11px] text-text-faint">Gemini: at most {{ c.ai.geminiRpm }} requests a minute per model; caps reset at midnight IST.</p> }
            </div>
          }
        </section>

        <!-- ===== Live market data ===== -->
        <section class="card p-5 min-w-0" aria-labelledby="cf-market">
          <app-card-header class="mb-1" icon="pi pi-chart-line" headingId="cf-market">
            Live market data
            <span actions class="chip" [class]="chip(marketStatus()).cls"><i class="text-[10px]" [class]="chip(marketStatus()).icon"></i>{{ chip(marketStatus()).label }}</span>
          </app-card-header>
          <p class="text-xs text-text-muted mb-3">Angel One SmartAPI: live prices every few minutes in market hours, used by alerts and the dashboard.</p>
          @if (!c.market.configured) {
            <p class="text-sm mb-3">
              @if (c.market.partial) { Some Angel One keys are missing, so live prices are off. }
              @else { Not set up. }
              Without it, prices are the <b>last close</b> (end-of-day data), and intraday price alerts wait for the next close.</p>
          } @else {
            <p class="text-sm mb-3">Live prices are on.
              @if (c.market.lastQuoteAt) { Last live quote {{ c.market.lastQuoteAt | date: 'd MMM, h:mm a' }}. }</p>
          }
          @if (c.market.lastRun; as run) {
            <p class="text-xs text-text-muted mb-3">Last price job: <span class="capitalize">{{ run.status }}</span>, {{ run.at | date: 'd MMM, h:mm a' }}
              @if (run.error && c.market.configured) { <span class="block text-loss mt-0.5">{{ run.error }}</span> }</p>
          }
          <ul class="flex flex-col gap-1 text-xs border-t border-divider pt-3">
            @for (v of c.market.env; track v.name) { <li class="flex items-center justify-between gap-2"><code>{{ v.name }}</code><span [class]="setCls(v)">{{ v.set ? 'Set' : 'Not set' }}</span></li> }
          </ul>
          <p class="mt-2 text-[11px] text-text-faint">Set these in <code>api/.env</code> and restart the API. Broker logins for importing holdings are on
            <a routerLink="/accounts" class="link">Accounts &amp; brokers</a>.</p>
        </section>

        <!-- ===== Email ===== -->
        <section class="card p-5 min-w-0" aria-labelledby="cf-email">
          <app-card-header class="mb-1" icon="pi pi-envelope" headingId="cf-email">
            Email
            <span actions class="chip" [class]="chip(emailStatus()).cls"><i class="text-[10px]" [class]="chip(emailStatus()).icon"></i>{{ emailLabel() }}</span>
          </app-card-header>
          <p class="text-xs text-text-muted mb-3">Sign-up and password-reset codes.</p>
          <p class="text-sm mb-3">
            @if (c.email.mode === 'smtp') { Sent through your SMTP server. }
            @else if (c.email.local) { Local development: codes go to Mailpit (not real inboxes). Set <code>SMTP_HOST</code> to send real email. }
            @else { No SMTP server set, so codes cannot be emailed. Set <code>SMTP_HOST</code>. }
          </p>
          <p class="text-xs text-text-muted mb-3">From: <span class="text-text break-all">{{ c.email.from }}</span></p>
          <ul class="flex flex-col gap-1 text-xs border-t border-divider pt-3">
            @for (v of c.email.env; track v.name) { <li class="flex items-center justify-between gap-2"><code>{{ v.name }}</code><span [class]="setCls(v)">{{ v.set ? 'Set' : 'Not set' }}</span></li> }
          </ul>
        </section>
      </div>
      <p class="mt-4 text-xs text-text-faint"><i class="pi pi-shield text-[10px] mr-1"></i>API keys and tokens stay on the server in <code>api/.env</code>; this page only shows whether each one is set.</p>
    } @else if (!loadError()) {
      <app-skeleton variant="cards" [count]="4" />
    }
  `,
})
export class Configuration implements OnInit, OnDestroy {
  private api = inject(ApiService);
  private notify = inject(NotifyService);
  private confirm = inject(ConfirmService);

  c = signal<ConfigurationResponse | null>(null);
  loadError = signal('');
  loading = signal(false);
  busy = signal(false);
  code = signal<LinkCode | null>(null);
  private now = signal(Date.now());
  private timer?: ReturnType<typeof setInterval>;

  secondsLeft = computed(() => {
    const k = this.code();
    return k ? Math.max(0, Math.floor((new Date(k.expiresAt).getTime() - this.now()) / 1000)) : 0;
  });
  mmss = computed(() => {
    const t = this.secondsLeft();
    return `${Math.floor(t / 60)}:${String(t % 60).padStart(2, '0')}`;
  });

  webhookState = computed<'ok' | 'down' | 'unset' | 'nosecret' | ''>(() => {
    const t = this.c()?.telegram;
    if (!t?.configured) return '';
    if (!t.webhookSecretSet) return 'nosecret';
    const wh = t.live?.webhook;
    if (!wh) return '';
    if (!wh.set) return 'unset';
    return wh.reachable === false ? 'down' : 'ok';
  });

  tgStatus = computed<IntegrationStatus>(() => {
    const t = this.c()?.telegram;
    if (!t) return 'not_configured';
    if (!t.configured) return t.linked ? 'warning' : 'not_configured';
    if (t.live?.bot && !t.live.bot.ok) return 'error';
    if (!t.linked) return 'not_connected';
    const wh = this.webhookState();
    return wh === 'down' || wh === 'unset' || !t.delivery ? 'warning' : 'connected';
  });
  tgLabel = computed(() => {
    const t = this.c()?.telegram;
    const s = this.tgStatus();
    if (s === 'warning' && t?.linked && !t.delivery) return 'Connected · delivery off';
    if (s === 'warning' && t?.linked && t.configured) return 'Connected · replies off';
    if (s === 'warning' && !t?.configured) return 'Bot not set up';
    return STATUS[s].label;
  });

  aiStatus = computed<IntegrationStatus>(() => {
    const ai = this.c()?.ai;
    if (!ai?.active) return 'not_configured';
    const p = ai.providers.find((x) => x.id === ai.active);
    return p?.quotaExhausted.length ? 'warning' : 'connected';
  });
  aiLabel = computed(() => {
    const ai = this.c()?.ai;
    if (this.aiStatus() === 'warning') return 'Quota used up';
    return ai?.active ? `${this.providerLabel(ai.active)} active` : STATUS.not_configured.label;
  });

  marketStatus = computed<IntegrationStatus>(() => {
    const m = this.c()?.market;
    if (!m) return 'not_configured';
    if (m.partial) return 'warning';
    if (!m.configured) return 'not_configured';
    return m.lastRun?.status === 'failed' ? 'error' : 'connected';
  });

  emailStatus = computed<IntegrationStatus>(() => {
    const e = this.c()?.email;
    if (!e) return 'not_configured';
    if (e.mode === 'smtp') return 'connected';
    return e.local ? 'warning' : 'error';
  });
  emailLabel = computed(() => {
    const s = this.emailStatus();
    return s === 'warning' ? 'Local (Mailpit)' : s === 'error' ? 'Not configured' : 'SMTP';
  });

  ngOnInit() {
    this.load();
    this.timer = setInterval(() => {
      this.now.set(Date.now());
      // while a code is open, notice the link as soon as the user taps Start
      if (this.code() && this.secondsLeft() > 0 && this.now() % 5000 < 1000) this.refreshLink();
    }, 1000);
  }
  ngOnDestroy() {
    clearInterval(this.timer);
  }

  load(refresh = false) {
    this.loading.set(true);
    this.api.get<ConfigurationResponse>('/api/configuration', refresh ? { refresh: 1 } : undefined).subscribe({
      next: (r) => {
        this.c.set(r);
        this.loadError.set('');
        this.loading.set(false);
        if (r.telegram.linked) this.code.set(null);
        if (refresh) this.notify.success('Integration status checked again.');
      },
      error: () => { this.loadError.set('Could not load the integration status.'); this.loading.set(false); },
    });
  }

  chip(s: IntegrationStatus) { return STATUS[s]; }
  setCls(v: EnvVar) { return v.set ? 'chip chip-star' : 'chip bg-surface-muted text-text-muted'; }
  pct(used: number, cap: number) { return cap > 0 ? Math.min(100, (used / cap) * 100) : 0; }
  recentError(at?: string) { return !!at && Date.now() - new Date(at).getTime() < 6 * 3600 * 1000; }
  providerLabel(p: string) { return p === 'claude' ? 'Claude' : p === 'gemini' ? 'Gemini' : 'None'; }

  sourceText(ai: AiConfig): string {
    if (!ai.active) return 'No provider is active.';
    switch (ai.source) {
      case 'page': return `Chosen on this page${ai.envChoice && ai.envChoice !== ai.active ? ` (api/.env says ${this.providerLabel(ai.envChoice)})` : ''}.`;
      case 'env': return 'Following AI_PROVIDER in api/.env.';
      default: return 'Picked automatically from the keys that are set (Claude first).';
    }
  }

  async choose(p: ProviderId | 'auto') {
    const cur = this.c()?.ai;
    const name = p === 'auto' ? 'the api/.env setting' : this.providerLabel(p);
    const message = p === 'auto'
      ? 'The server goes back to AI_PROVIDER in api/.env (or whichever key is set). Applies to every user and every AI job from the next call.'
      : `Chat, news impact, signal explanations, reports and the pre-market outlook will use ${name} from the next call, for every user on this server.` +
        (p === 'claude' ? ' Claude is billed per token.' : ' Gemini runs on the free tier with daily caps.');
    const ok = await this.confirm.ask({ header: `Switch AI to ${name}?`, message, acceptLabel: 'Switch', danger: false, icon: 'pi pi-sparkles' });
    if (!ok || !cur) return;
    this.busy.set(true);
    this.api.put<AiConfig>('/api/configuration/ai-provider', { provider: p }).subscribe({
      next: (ai) => {
        const c = this.c();
        if (c) this.c.set({ ...c, ai });
        this.busy.set(false);
        this.notify.success(ai.active ? `AI now runs on ${this.providerLabel(ai.active)}.` : 'AI provider cleared.');
      },
      error: (e) => { this.notify.error(e, 'Could not switch the AI provider'); this.busy.set(false); },
    });
  }

  setDelivery(on: boolean) {
    this.busy.set(true);
    this.api.put('/api/notifications/settings', { channel: { enabled: on } }).subscribe({
      next: () => {
        const c = this.c();
        if (c) this.c.set({ ...c, telegram: { ...c.telegram, delivery: on } });
        this.busy.set(false);
        this.notify.success(on ? 'Telegram delivery on. Alerts and briefs will arrive in Telegram.' : 'Telegram delivery off. Alerts wait on the website.');
      },
      error: (e) => { this.notify.error(e, 'Could not change Telegram delivery'); this.busy.set(false); this.load(); },
    });
  }

  private refreshLink() {
    this.api.get<{ linked: boolean }>('/api/telegram/status').subscribe({
      next: (t) => {
        if (t.linked) {
          this.notify.success('Telegram connected. Alerts and briefs will arrive there.');
          this.load();
        }
      },
    });
  }

  newCode() {
    this.busy.set(true);
    this.api.post<LinkCode>('/api/telegram/link-code', {}).subscribe({
      next: (k) => { this.code.set(k); this.busy.set(false); this.notify.info('Connection code created. Send it to the bot within its time limit.'); },
      error: (e) => { this.notify.error(e, 'Could not create a code'); this.busy.set(false); },
    });
  }

  async disconnect() {
    const ok = await this.confirm.ask({ header: 'Disconnect Telegram?', message: 'You will stop getting alerts and briefs in Telegram. You can connect again any time.', acceptLabel: 'Disconnect' });
    if (!ok) return;
    this.busy.set(true);
    this.api.delete('/api/telegram/link').subscribe({
      next: () => { this.busy.set(false); this.notify.success('Telegram disconnected.'); this.load(); },
      error: (e) => { this.notify.error(e, 'Could not disconnect Telegram'); this.busy.set(false); },
    });
  }

  test() {
    this.busy.set(true);
    this.api.post('/api/notifications/test', {}).subscribe({
      next: () => { this.notify.success('Test message sent. Check Telegram.'); this.busy.set(false); },
      error: (e) => { this.notify.error(e, 'Test message failed'); this.busy.set(false); },
    });
  }

  copy(text: string) {
    navigator.clipboard?.writeText(text).then(
      () => this.notify.success('Command copied. Paste it in the bot chat.'),
      () => this.notify.warn('Could not copy. Select the command and copy it by hand.'),
    );
  }
}
