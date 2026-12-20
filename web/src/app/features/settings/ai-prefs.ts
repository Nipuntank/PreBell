import { Component, inject, OnInit, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { ToggleSwitch } from 'primeng/toggleswitch';
import { ApiService } from '../../core/api.service';
import { NotifyService } from '../../core/notify.service';
import { Skeleton } from '../../shared/skeleton';
import { CardHeader } from '../../shared/card-header';

interface AiPrefs { premarket: boolean; newsPicks: boolean }

/** Settings card (Phase 7): Telegram delivery of the pre-market outlook and market-wide news picks. Saves on toggle. */
@Component({
  selector: 'app-ai-prefs',
  imports: [FormsModule, ToggleSwitch, Skeleton, CardHeader],
  template: `
    <section class="card p-5" aria-labelledby="st-ai">
      <app-card-header class="mb-1" icon="pi pi-sparkles" headingId="st-ai">AI preferences</app-card-header>
      <p class="text-xs text-text-muted mb-2">AI ideas sent to Telegram. Saved as soon as you switch them.</p>
      @if (p(); as p) {
        <div class="flex flex-col divide-y divide-divider text-sm">
          <label class="flex items-start justify-between gap-3 py-2.5">
            <span class="min-w-0">Pre-market outlook, 8:45 am (trading days)
              <span class="block text-xs text-text-muted">Mood, key drivers, Nifty levels, stocks to watch and a note on your portfolio. <code>/premarket</code> in the bot.</span></span>
            <p-toggleswitch class="shrink-0" [ngModel]="p.premarket" [disabled]="busy()" (ngModelChange)="set('premarket', $event)" ariaLabel="Pre-market outlook" />
          </label>
          <label class="flex items-start justify-between gap-3 py-2.5">
            <span class="min-w-0">News picks (at most 5 a day)
              <span class="block text-xs text-text-muted">Material news on any liquid listed stock. Stocks you hold or starred get the regular news alert instead.</span></span>
            <p-toggleswitch class="shrink-0" [ngModel]="p.newsPicks" [disabled]="busy()" (ngModelChange)="set('newsPicks', $event)" ariaLabel="News picks" />
          </label>
        </div>
        <p class="text-xs text-text-muted mt-2 italic">Ideas to check, not advice. Signals are not yet validated.</p>
      } @else if (error()) { <div class="banner-error" role="alert"><i class="pi pi-exclamation-triangle"></i><span>{{ error() }}</span></div> }
      @else { <app-skeleton [count]="3" /> }
    </section>
  `,
})
export class AiPrefsCard implements OnInit {
  private api = inject(ApiService);
  private notify = inject(NotifyService);
  p = signal<AiPrefs | null>(null);
  error = signal<string | null>(null);
  busy = signal(false);

  ngOnInit() {
    this.api.get<AiPrefs>('/api/notifications/ai-prefs').subscribe({
      next: (r) => this.p.set(r),
      error: () => this.error.set('Could not load these settings.'),
    });
  }

  set(key: keyof AiPrefs, value: boolean) {
    this.busy.set(true);
    this.api.put<AiPrefs>('/api/notifications/ai-prefs', { [key]: value }).subscribe({
      next: (r) => {
        this.p.set(r);
        this.busy.set(false);
        const what = key === 'premarket' ? 'Pre-market outlook' : 'News picks';
        this.notify.success(`${what} on Telegram turned ${value ? 'on' : 'off'}.`);
      },
      error: (e) => { this.busy.set(false); this.notify.error(e, 'Could not save AI preferences'); this.ngOnInit(); },
    });
  }
}
