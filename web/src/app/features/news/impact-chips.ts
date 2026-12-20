import { Component, input } from '@angular/core';
import { RouterLink } from '@angular/router';
import { directionArrow, directionTone, TONE_PILL } from '../../shared/tone';
import { adviceToneOf, HORIZON_LABEL, NewsAdvice, P4ImpactChip, SIZE_LABEL } from './news.types';

/** Impact chips: direction · size · horizon · confidence · this user's "What to do" (held / starred stocks), one row per analysed company. Links to the detail. */
@Component({
  selector: 'app-impact-chips',
  imports: [RouterLink],
  template: `
    @for (c of impacts(); track c.id) {
      <a [routerLink]="['/news/impact', c.id]" class="inline-flex flex-wrap items-center gap-1 mr-2 mt-1 text-xs no-underline">
        @if (showSymbol()) { <span class="font-semibold text-text">{{ c.symbol }}</span> }
        <span class="px-2 py-0.5 rounded-full border" [class]="tone(c.direction)">{{ arrow(c.direction) }} {{ c.direction }}</span>
        <span class="px-2 py-0.5 rounded-full border border-border bg-surface">{{ size[c.size] }}</span>
        <span class="px-2 py-0.5 rounded-full border border-border bg-surface">{{ horizon[c.horizon] }}</span>
        <span class="px-2 py-0.5 rounded-full border border-border bg-surface" [class.text-text-faint]="c.score ? c.score < 40 : c.confidence === 'low'"
              [attr.title]="c.score ? 'PreBell confidence score (AI said ' + c.confidence + ')' : null">conf. {{ c.score ? c.score + '/100' : c.confidence }}</span>
        @if (c.advice; as a) {
          <span class="px-2 py-0.5 rounded-full border font-semibold" [class]="adviceTone(a.action)" [attr.title]="adviceTitle(a)">👉 {{ a.action }}</span>
        }
      </a>
    }
  `,
})
export class ImpactChips {
  impacts = input.required<P4ImpactChip[]>();
  showSymbol = input(true);
  size = SIZE_LABEL;
  horizon = HORIZON_LABEL;
  tone = directionTone;
  arrow = directionArrow;

  /** Pill classes for an advice action (gain / loss / warn). */
  adviceTone(action: string): string {
    return TONE_PILL[adviceToneOf(action)];
  }

  /** Hover text: the reason, then the buy verdict (PreBell's rule-based suggestion, not advice). */
  adviceTitle(a: NewsAdvice): string {
    const q = a.held ? 'Good time to buy more?' : 'Good time to buy?';
    return `What to do: ${a.action} — ${a.reason}\n${q} ${a.buy} — ${a.buyReason}\nNot investment advice — PreBell's rule-based suggestion.`;
  }
}
