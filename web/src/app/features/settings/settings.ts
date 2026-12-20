import { DatePipe } from '@angular/common';
import { Component, computed, inject, OnDestroy, OnInit, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { RouterLink } from '@angular/router';
import { ButtonModule } from 'primeng/button';
import { DatePicker } from 'primeng/datepicker';
import { InputText } from 'primeng/inputtext';
import { ToggleSwitch } from 'primeng/toggleswitch';
import { ApiService } from '../../core/api.service';
import { AuthService } from '../../core/auth.service';
import { ConfirmService } from '../../core/confirm.service';
import { NotifyService } from '../../core/notify.service';
import { AppField } from '../../shared/field';
import { PageHeader } from '../../shared/page-header';
import { AppSelect } from '../../shared/select';
import { Skeleton } from '../../shared/skeleton';
import { ThemeToggle } from '../../shared/theme-toggle';
import { PrivacyService } from '../../core/privacy.service';
import { AiPrefsCard } from './ai-prefs';
import { ChannelSettings, LinkCode, SettingsResponse, Thresholds } from './settings.types';
import { CardHeader } from '../../shared/card-header';
import { ActionBar } from '../../shared/action-bar';

/** "22:30" ⇄ Date (today at that time) for the PrimeNG time picker. */
function hmToDate(hm: string | null | undefined): Date | null {
  const m = /^(\d{1,2}):(\d{2})/.exec(hm ?? '');
  if (!m) return null;
  const d = new Date();
  d.setHours(+m[1], +m[2], 0, 0);
  return d;
}
function dateToHm(d: Date | null): string {
  return d ? `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}` : '';
}

/**
 * Settings: Profile, Appearance, Telegram, Notifications & quiet hours (delivery, pause, briefs),
 * AI preferences, alert thresholds + routing, Danger zone. Every action reports back with a toast.
 */
@Component({
  selector: 'app-settings',
  imports: [DatePipe, FormsModule, RouterLink, ButtonModule, DatePicker, InputText, ToggleSwitch, PageHeader, AiPrefsCard, Skeleton,
    ThemeToggle, AppSelect, AppField, CardHeader, ActionBar],
  template: `
    <app-page-header title="Settings" subtitle="Your profile, appearance, Telegram, notifications and AI preferences">
      <a routerLink="/alerts" class="btn btn-quiet btn-sm"><i class="pi pi-bell text-xs"></i>Recent alerts</a>
    </app-page-header>

    @if (loadError()) { <div class="banner-error mb-4" role="alert"><i class="pi pi-exclamation-triangle"></i><span>{{ loadError() }}</span>
      <button type="button" class="link ml-auto text-xs" (click)="load()">Retry</button></div> }

    <div class="grid gap-4 xl:grid-cols-2 2xl:grid-cols-3 items-start stagger">
      <!-- Profile + Appearance (work even when the settings API is down) + Telegram -->
      <div class="flex flex-col gap-4 min-w-0">
        <section class="card p-5" aria-labelledby="st-profile">
          <app-card-header class="mb-4" icon="pi pi-user" headingId="st-profile">Profile</app-card-header>
          <div class="flex items-center gap-4">
            <span class="w-12 h-12 shrink-0 rounded-full bg-accent text-on-accent flex items-center justify-center text-lg font-bold" aria-hidden="true">{{ initial() }}</span>
            <div class="min-w-0">
              <div class="font-semibold truncate">{{ name() || 'Your account' }}</div>
              <div class="text-sm text-text-muted truncate">{{ email() }}</div>
            </div>
          </div>
          @if (auth.profile(); as pr) {
            <dl class="grid grid-cols-2 gap-3 mt-4 pt-4 border-t border-divider text-sm">
              <div><dt class="field-label">Time zone</dt><dd class="mt-0.5">{{ pr.timezone || '—' }}</dd></div>
              <div><dt class="field-label">Risk level</dt><dd class="mt-0.5 capitalize">{{ pr.riskLevel || '—' }}</dd></div>
            </dl>
          }
        </section>

        <section class="card p-5" aria-labelledby="st-appearance">
          <app-card-header class="mb-1" icon="pi pi-palette" headingId="st-appearance">Appearance</app-card-header>
          <p class="text-xs text-text-muted mb-3">Light, dark, or follow your device. Saved on this browser.</p>
          <app-theme-toggle />
          <label class="flex items-center justify-between gap-3 mt-4 pt-4 border-t border-divider text-sm cursor-pointer">
            <span class="min-w-0">Hide my values<span class="block text-xs text-text-muted">Mask your amounts and quantities on every page (the eye button, Shift+H). Prices and returns % stay visible.</span></span>
            <p-toggleswitch [ngModel]="privacy.hidden()" (ngModelChange)="privacy.set($event)" ariaLabel="Hide my values" />
          </label>
        </section>

      @if (s(); as s) {
        <!-- Telegram -->
        <section class="card p-5 min-w-0" aria-labelledby="st-telegram">
          <div class="flex flex-wrap items-center justify-between gap-2 mb-3">
            <app-card-header icon="pi pi-send" headingId="st-telegram">Telegram</app-card-header>
            @if (s.telegram.linked) { <span class="chip chip-star"><i class="pi pi-check text-[10px]"></i>Connected</span> }
            @else { <span class="chip bg-surface-muted text-text-muted">Not connected</span> }
          </div>
          @if (!s.telegram.configured) {
            <p class="banner-warn mb-3"><i class="pi pi-exclamation-triangle mr-1"></i>
              The Telegram bot is not set up on the server yet (<code>TELEGRAM_BOT_TOKEN</code>). You can create a code now;
              alerts stay queued and go out once the bot is configured.
            </p>
          }
          @if (s.telegram.linked) {
            <p class="text-sm text-text-muted mb-4">
              Connected @if (s.telegram.linkedAt) { on {{ s.telegram.linkedAt | date: 'd MMM y, h:mm a' }} }.
              Alerts and briefs arrive in your Telegram chat.</p>
            <p-button label="Send test message" icon="pi pi-send" severity="secondary" [outlined]="true" size="small"
                      [disabled]="busy() || !s.telegram.configured" (onClick)="test()" />
          } @else {
            <p class="text-sm text-text-muted mb-4">Get alerts, the morning brief and the evening wrap on your phone, and ask the agent questions.</p>
            @if (code(); as c) {
              <div class="border border-secondary/30 bg-secondary-soft rounded-control p-3 text-sm">
                @if (c.deepLink) {
                  <a [href]="c.deepLink" target="_blank" rel="noopener" class="btn btn-sm">
                    <i class="pi pi-telegram"></i> Open Telegram and tap Start</a>
                  <p class="mt-2 text-text-muted">Or send this to <b>&#64;{{ c.botUsername }}</b>:</p>
                } @else {
                  <p class="text-text-muted">Send this to the bot in Telegram:</p>
                }
                <div class="flex items-center gap-2 mt-1 min-w-0">
                  <code class="min-w-0 px-2 py-1 bg-surface border border-border rounded-control font-mono break-all">{{ c.command }}</code>
                  <button type="button" class="icon-btn shrink-0" (click)="copy(c.command)" aria-label="Copy command" title="Copy"><i class="pi pi-copy"></i></button>
                </div>
                <p class="mt-2 text-xs text-text-muted">
                  @if (secondsLeft() > 0) { Code works once and expires in <span class="price">{{ mmss() }}</span>. }
                  @else { This code has expired. <button type="button" class="link" (click)="newCode()">Get a new one</button> }
                </p>
                <button type="button" class="mt-2 link text-xs" (click)="load()">I've tapped Start — refresh</button>
              </div>
            } @else {
              <p-button label="Connect Telegram" icon="pi pi-link" size="small" [disabled]="busy()" (onClick)="newCode()" />
            }
          }
        </section>

      }
      </div>

      @if (s(); as s) {
        <!-- Notifications & quiet hours -->
        <section class="card p-5 min-w-0" aria-labelledby="st-notify">
          <app-card-header class="mb-4" icon="pi pi-clock" headingId="st-notify">Notifications &amp; quiet hours</app-card-header>
          <label class="flex items-center justify-between gap-3 text-sm mb-4">
            <span>Send alerts to Telegram instantly</span>
            <p-toggleswitch [(ngModel)]="ch.enabled" ariaLabel="Send alerts to Telegram instantly" />
          </label>
          <div class="grid grid-cols-1 sm:grid-cols-3 gap-x-4 gap-y-3">
            <app-field label="Quiet hours from">
              <p-datepicker [ngModel]="quietFrom()" (ngModelChange)="ch.quietFrom = toHm($event); quietFrom.set($event)" [timeOnly]="true" hourFormat="24"
                            [showIcon]="true" iconDisplay="input" [fluid]="true" appendTo="body" inputId="st-qf" ariaLabel="Quiet hours from" />
            </app-field>
            <app-field label="Until">
              <p-datepicker [ngModel]="quietTo()" (ngModelChange)="ch.quietTo = toHm($event); quietTo.set($event)" [timeOnly]="true" hourFormat="24"
                            [showIcon]="true" iconDisplay="input" [fluid]="true" appendTo="body" inputId="st-qt" ariaLabel="Quiet hours until" />
            </app-field>
            <app-field label="Daily cap" hint="Instant messages a day">
              <input pInputText type="number" min="0" max="200" inputmode="numeric" [(ngModel)]="ch.dailyCap" class="w-full price" aria-label="Daily cap" />
            </app-field>
          </div>
          <div class="mt-4 flex flex-col divide-y divide-divider border-y border-divider text-sm">
            <label class="flex items-center justify-between gap-3 py-2.5">
              <span>Critical alerts may break quiet hours<span class="block text-xs text-text-muted">≥5% move or a target hit</span></span>
              <p-toggleswitch [(ngModel)]="ch.criticalInQuiet" ariaLabel="Critical alerts may break quiet hours" />
            </label>
            <label class="flex items-center justify-between gap-3 py-2.5">
              <span>Morning brief<span class="block text-xs text-text-muted">8:30 am, trading days</span></span>
              <p-toggleswitch [(ngModel)]="ch.morningBrief" ariaLabel="Morning brief" />
            </label>
            <label class="flex items-center justify-between gap-3 py-2.5">
              <span>Evening wrap<span class="block text-xs text-text-muted">4:00 pm, trading days</span></span>
              <p-toggleswitch [(ngModel)]="ch.eveningBrief" ariaLabel="Evening wrap" />
            </label>
          </div>
          <p class="text-xs text-text-muted mt-2">Alerts over the cap go to the next brief. Critical alerts are not capped.</p>

          <div class="mt-4 flex flex-wrap items-center gap-2 text-sm">
            <span class="font-semibold mr-1">Pause alerts</span>
            @if (mutedUntil(); as mu) {
              <span class="chip bg-warn-bg text-warn-text border-warn-border">Paused until {{ mu | date: 'd MMM, h:mm a' }}</span>
              <p-button label="Resume" icon="pi pi-play" size="small" severity="secondary" [outlined]="true" [disabled]="busy()" (onClick)="mute(0)" />
            } @else {
              <div class="seg" role="group" aria-label="Pause alerts for">
                @for (o of muteOptions; track o.min) {
                  <button type="button" (click)="mute(o.min)" [disabled]="busy()">{{ o.label }}</button>
                }
              </div>
            }
          </div>
          <p class="text-xs text-text-muted mt-2">While paused, alerts go to your next brief instead. In the bot: <code>/mute 2h</code>, <code>/unmute</code>.</p>
          <app-action-bar class="mt-4" [flush]="true" primaryType="button" primaryLabel="Save notifications"
                          [busy]="busy() && saving() === 'channel'" [disabled]="busy()" (primary)="saveChannel()" ariaLabel="Notification actions" />
        </section>

        <!-- AI preferences + Danger zone: own grid items on xl (2 cols), one stacked column on 2xl (3 cols) -->
        <div class="contents 2xl:flex 2xl:flex-col 2xl:gap-4 2xl:min-w-0">
          <app-ai-prefs />
          <section class="card p-5 border-loss/30 max-xl:order-last" aria-labelledby="st-danger">
            <h2 id="st-danger" class="card-title mb-1"><span class="chip-icon !bg-loss-soft !text-loss"><i class="pi pi-exclamation-triangle"></i></span>Danger zone</h2>
            <p class="text-xs text-text-muted mb-3">These take effect right away.</p>
            <div class="flex flex-col divide-y divide-divider text-sm">
              <div class="flex flex-wrap items-center justify-between gap-3 py-2.5">
                <span class="min-w-0">Disconnect Telegram<span class="block text-xs text-text-muted">Stop alerts and briefs in your Telegram chat.</span></span>
                <p-button label="Disconnect" icon="pi pi-link" severity="danger" [outlined]="true" size="small"
                          [disabled]="busy() || !s.telegram.linked" (onClick)="disconnect()" />
              </div>
              <div class="flex flex-wrap items-center justify-between gap-3 py-2.5">
                <span class="min-w-0">Sign out<span class="block text-xs text-text-muted">End this session on this browser.</span></span>
                <p-button label="Sign out" icon="pi pi-sign-out" severity="danger" [outlined]="true" size="small" (onClick)="signOut()" />
              </div>
            </div>
          </section>
        </div>

        <!-- Alert thresholds + routing -->
        <section class="card p-5 min-w-0 xl:col-span-2 2xl:col-span-3" aria-labelledby="st-alerts">
          <div class="flex flex-wrap items-start justify-between gap-3 mb-3">
            <div class="min-w-0">
              <app-card-header icon="pi pi-sliders-h" headingId="st-alerts">Alert thresholds</app-card-header>
              <p class="text-xs text-text-muted mt-1">One alert per stock per threshold per day; a follow-up only when the move crosses the next threshold.
                Target prices per stock are on the <a routerLink="/alerts" class="link">Alerts</a> page.</p>
            </div>
          </div>
          <div class="overflow-x-auto -mx-1 px-1">
            <table class="w-full text-sm min-w-[36rem]">
              <thead class="text-xs text-text-muted text-left">
                <tr class="border-b border-divider"><th class="py-2 pr-3">Alert</th><th class="py-2 pr-3 w-16">On</th><th class="py-2 pr-3">Threshold</th><th class="py-2 w-44">Send</th></tr>
              </thead>
              <tbody class="divide-y divide-divider">
                @for (k of s.kinds; track k.kind) {
                  <tr>
                    <td class="py-2.5 pr-3">{{ k.label }}<div class="text-[11px] text-text-faint capitalize">{{ k.severity }}</div></td>
                    <td class="py-2.5 pr-3">
                      @if (k.kind in en) { <p-toggleswitch [(ngModel)]="en[k.kind]" [ariaLabel]="k.label + ' on'" /> }
                      @else { <span class="text-xs text-text-faint">—</span> }
                    </td>
                    <td class="py-2.5 pr-3">
                      <div class="flex flex-wrap items-center gap-x-2 gap-y-1 text-text-muted">
                      @switch (k.kind) {
                        @case ('price_move') {
                          <span class="inline-flex items-center gap-1">± <input type="number" step="0.5" min="0.1" max="50" [(ngModel)]="th.holdingNormalPct" class="input w-20 price" aria-label="Holding normal %" />% normal</span>
                          <span class="inline-flex items-center gap-1">± <input type="number" step="0.5" min="0.1" max="50" [(ngModel)]="th.holdingCriticalPct" class="input w-20 price" aria-label="Holding critical %" />% critical</span>
                        }
                        @case ('starred_move') { <span class="inline-flex items-center gap-1">± <input type="number" step="0.5" min="0.1" max="50" [(ngModel)]="th.starredPct" class="input w-20 price" aria-label="Starred %" />%</span> }
                        @case ('portfolio_move') { <span class="inline-flex items-center gap-1">± <input type="number" step="0.5" min="0.1" max="50" [(ngModel)]="th.portfolioPct" class="input w-20 price" aria-label="Portfolio %" />%</span> }
                        @case ('nav_drop') { <span class="inline-flex items-center gap-1">− <input type="number" step="0.5" min="0.1" max="50" [(ngModel)]="th.navDropPct" class="input w-20 price" aria-label="NAV drop %" />%</span> }
                        @case ('metal_move') { <span class="inline-flex items-center gap-1">± <input type="number" step="0.5" min="0.1" max="50" [(ngModel)]="th.metalPct" class="input w-20 price" aria-label="Gold/silver %" />%</span> }
                        @default { <span class="text-xs text-text-faint">—</span> }
                      }
                      </div>
                    </td>
                    <td class="py-2.5">
                      <app-select [options]="routeOptions" [(ngModel)]="route[k.kind]" [ariaLabel]="k.label + ' delivery'" />
                    </td>
                  </tr>
                }
              </tbody>
            </table>
          </div>
          <app-action-bar class="mt-3" [flush]="true" primaryType="button" primaryLabel="Save thresholds"
                          [busy]="busy() && saving() === 'alerts'" [disabled]="busy()" (primary)="saveAlerts()" ariaLabel="Threshold actions" />
        </section>
      } @else if (!loadError()) {
        <div class="xl:col-span-1 2xl:col-span-2"><app-skeleton variant="cards" [count]="2" /></div>
      }
    </div>
  `,
})
export class Settings implements OnInit, OnDestroy {
  readonly privacy = inject(PrivacyService);
  private api = inject(ApiService);
  private notify = inject(NotifyService);
  private confirm = inject(ConfirmService);
  protected auth = inject(AuthService);

  s = signal<SettingsResponse | null>(null);
  loadError = signal('');
  busy = signal(false);
  saving = signal<'' | 'channel' | 'alerts'>('');
  quietFrom = signal<Date | null>(null);
  quietTo = signal<Date | null>(null);
  readonly routeOptions = [{ label: 'Instantly', value: 'instant' }, { label: 'In the brief', value: 'brief' }, { label: 'Off', value: 'off' }];
  name = computed(() => this.auth.profile()?.displayName || this.auth.user()?.displayName || '');
  email = computed(() => this.auth.user()?.email ?? '');
  initial = computed(() => (this.name() || this.email() || '?').charAt(0).toUpperCase());
  toHm = dateToHm;
  code = signal<LinkCode | null>(null);
  private now = signal(Date.now());
  private timer?: ReturnType<typeof setInterval>;

  // editable copies
  ch: ChannelSettings = {} as ChannelSettings;
  th: Thresholds = {} as Thresholds;
  en: Record<string, boolean> = {};
  route: Record<string, string> = {};

  muteOptions = [{ label: '1 h', min: 60 }, { label: '2 h', min: 120 }, { label: '8 h', min: 480 }, { label: '1 day', min: 1440 }];

  mutedUntil = computed(() => {
    const mu = this.s()?.channel.mutedUntil;
    return mu && new Date(mu).getTime() > this.now() ? mu : null;
  });
  secondsLeft = computed(() => {
    const c = this.code();
    return c ? Math.max(0, Math.floor((new Date(c.expiresAt).getTime() - this.now()) / 1000)) : 0;
  });
  mmss = computed(() => {
    const t = this.secondsLeft();
    return `${Math.floor(t / 60)}:${String(t % 60).padStart(2, '0')}`;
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

  load() {
    this.api.get<SettingsResponse>('/api/notifications/settings').subscribe({
      next: (r) => this.apply(r),
      error: () => this.loadError.set('Could not load your notification settings.'),
    });
  }

  private apply(r: SettingsResponse) {
    this.s.set(r);
    this.loadError.set('');
    this.ch = { ...r.channel, routing: { ...r.channel.routing } };
    this.quietFrom.set(hmToDate(r.channel.quietFrom));
    this.quietTo.set(hmToDate(r.channel.quietTo));
    this.th = { ...r.thresholds };
    this.en = { ...r.enabled };
    this.route = {};
    for (const k of r.kinds) this.route[k.kind] = r.channel.routing[k.kind] ?? 'instant';
    if (r.telegram.linked) this.code.set(null);
  }

  private refreshLink() {
    this.api.get<SettingsResponse['telegram']>('/api/telegram/status').subscribe({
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
      next: (c) => { this.code.set(c); this.busy.set(false); this.notify.info('Connection code created. Send it to the bot within its time limit.'); },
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

  async signOut() {
    const ok = await this.confirm.ask({ header: 'Sign out?', message: 'You will need your email and password to sign in again.', acceptLabel: 'Sign out', danger: false });
    if (!ok) return;
    await this.auth.logout();
    this.notify.success('Signed out. See you at the next bell.');
  }

  test() {
    this.busy.set(true);
    this.api.post('/api/notifications/test', {}).subscribe({
      next: () => { this.notify.success('Test message sent. Check Telegram.'); this.busy.set(false); },
      error: (e) => { this.notify.error(e, 'Test message failed'); this.busy.set(false); },
    });
  }

  mute(minutes: number) {
    this.busy.set(true);
    this.api.post<{ mutedUntil: string | null }>('/api/notifications/mute', { minutes }).subscribe({
      next: (r) => {
        const cur = this.s();
        if (cur) this.s.set({ ...cur, channel: { ...cur.channel, mutedUntil: r.mutedUntil } });
        this.busy.set(false);
        if (minutes === 0 || !r.mutedUntil) this.notify.success('Alerts resumed.');
        else this.notify.success(`Alerts paused until ${new Date(r.mutedUntil).toLocaleString('en-IN', { day: 'numeric', month: 'short', hour: 'numeric', minute: '2-digit' })}.`);
      },
      error: (e) => { this.notify.error(e, 'Could not change the pause'); this.busy.set(false); },
    });
  }

  copy(text: string) {
    navigator.clipboard?.writeText(text).then(
      () => this.notify.success('Command copied. Paste it in the bot chat.'),
      () => this.notify.warn('Could not copy. Select the command and copy it by hand.'),
    );
  }

  private save(body: unknown, tag: 'channel' | 'alerts') {
    this.busy.set(true);
    this.saving.set(tag);
    this.api.put<SettingsResponse>('/api/notifications/settings', body).subscribe({
      next: (r) => {
        this.apply(r);
        this.busy.set(false);
        this.saving.set('');
        this.notify.success(tag === 'channel' ? 'Notification and quiet-hour settings saved.' : 'Alert thresholds saved.');
      },
      error: (e) => { this.notify.error(e, 'Could not save settings'); this.busy.set(false); this.saving.set(''); },
    });
  }

  saveChannel() {
    const c = this.ch;
    this.save({ channel: { enabled: c.enabled, quietFrom: c.quietFrom, quietTo: c.quietTo, dailyCap: Number(c.dailyCap),
      criticalInQuiet: c.criticalInQuiet, morningBrief: c.morningBrief, eveningBrief: c.eveningBrief } }, 'channel');
  }

  saveAlerts() {
    const routing: Record<string, string> = {};
    for (const [k, v] of Object.entries(this.route)) if (v !== 'instant') routing[k] = v;
    const t = this.th;
    this.save({
      thresholds: { holdingNormalPct: Number(t.holdingNormalPct), holdingCriticalPct: Number(t.holdingCriticalPct), starredPct: Number(t.starredPct),
        portfolioPct: Number(t.portfolioPct), navDropPct: Number(t.navDropPct), metalPct: Number(t.metalPct) },
      enabled: this.en,
      channel: { routing },
    }, 'alerts');
  }
}
