import { DatePipe } from '@angular/common';
import { Component, computed, input } from '@angular/core';
import { MarketStatus } from './market.types';

@Component({
  selector: 'app-status-pill',
  imports: [DatePipe],
  template: `
    @if (s(); as st) {
      <div class="flex flex-wrap items-center gap-2 text-sm">
        <span class="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full text-xs font-semibold" [class]="cls()">
          <span class="w-2 h-2 rounded-full bg-current" [class.animate-pulse]="st.state === 'open'"></span>{{ st.label }}
        </span>
        @if (st.state !== 'open') {
          <span class="text-text-muted">Next open {{ st.nextOpen | date: 'EEE d MMM, h:mm a' : '+0530' }}</span>
        }
        @if (st.nextHoliday; as h) {
          <span class="text-text-muted">· Next holiday {{ h.description }}, {{ h.date | date: 'd MMM' }} ({{ h.daysAway }}d)</span>
        }
      </div>
    }
  `,
})
export class StatusPill {
  s = input<MarketStatus | null | undefined>(null);
  cls = computed(() => {
    switch (this.s()?.state) {
      case 'open': return 'bg-secondary-soft text-secondary';
      case 'pre_open': return 'bg-warn-bg text-warn-text border border-warn-border';
      case 'holiday': return 'bg-accent-soft text-accent-text';
      default: return 'bg-surface-muted text-text-muted border border-border';
    }
  });
}
