import { Component, inject, input, output, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { AutoComplete } from 'primeng/autocomplete';
import { PortfolioService } from './portfolio.service';
import { SecurityPick } from './portfolio.types';

/** Typeahead over NSE stocks/ETFs and AMFI schemes (GET /api/portfolio/lookup). */
@Component({
  selector: 'p2-security-search',
  imports: [AutoComplete, FormsModule],
  template: `
    <p-autocomplete [(ngModel)]="text" [suggestions]="hits()" (completeMethod)="search($event.query)"
      (onSelect)="pick($event.value)" (onClear)="picked.emit(null)" optionLabel="label" [delay]="250" [minLength]="2"
      [placeholder]="placeholder()" [fluid]="true" [forceSelection]="true" appendTo="body" inputId="p2-sec-{{ type() || 'any' }}">
      <ng-template #item let-s>
        <div class="flex flex-col">
          <span class="text-sm">{{ s.label }}</span>
          <span class="text-xs text-text-muted">{{ s.sub }}</span>
        </div>
      </ng-template>
    </p-autocomplete>
  `,
})
export class SecuritySearch {
  private svc = inject(PortfolioService);
  type = input<'stock' | 'mf' | undefined>(undefined);
  placeholder = input('Search by name, symbol or ISIN');
  picked = output<SecurityPick | null>();
  text: SecurityPick | string | null = null;
  hits = signal<SecurityPick[]>([]);

  search(q: string) {
    this.svc.lookup(q, this.type()).subscribe({
      next: (r) => {
        const out: SecurityPick[] = [];
        for (const i of r.instruments) {
          out.push({ type: 'instrument', id: i.id, label: `${i.nseSymbol ?? ''} — ${i.name}`, sub: [i.kind.toUpperCase(), i.isin, i.sector].filter(Boolean).join(' · ') });
        }
        for (const s of r.schemes) {
          out.push({ type: 'scheme', id: s.schemeCode, label: s.name, sub: [s.plan, s.optionType, s.category, s.latestNav ? `NAV ₹${s.latestNav}` : ''].filter(Boolean).join(' · ') });
        }
        this.hits.set(out);
      },
      error: () => this.hits.set([]),
    });
  }

  pick(v: SecurityPick) {
    this.picked.emit(v);
  }

  reset() {
    this.text = null;
  }
}
