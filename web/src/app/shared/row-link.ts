import { Directive, ElementRef, inject, input } from '@angular/core';
import { Router, UrlTree } from '@angular/router';

/** Router link for an instrument: funds → /fund/:code, everything else (stock, ETF, index…) → /company/:symbol. */
export function instrumentLink(x: { symbol?: string | null; schemeCode?: number | string | null; type?: string | null; kind?: string | null }): unknown[] | null {
  if (x.schemeCode && (x.type === 'mf' || x.kind === 'mf' || !x.symbol)) return ['/fund', x.schemeCode];
  return x.symbol ? ['/company', x.symbol] : null;
}

const INTERACTIVE = 'a[href],button,input,select,textarea,label,summary,details,[role=button],[role=menuitem],[role=switch],[role=checkbox],[data-row-ignore]';

/**
 * Makes a whole row / card clickable: `<tr [appRowLink]="['/company', s.symbol]">…<a [routerLink]="…">SYM</a>…</tr>`.
 * Keep a real <a routerLink> inside the row: it is what keyboard (Tab + Enter) and screen readers use.
 * A click anywhere else on the row navigates the same way; clicks on nested links, buttons and inputs (star,
 * delete, expand) are left to them, as is a click that ends a text selection. Ctrl/⌘/middle click open a new tab.
 * Styling: `.row-link` (pointer + muted surface on hover / focus-within), see styles/theme/base.css.
 */
@Directive({
  selector: '[appRowLink]',
  host: {
    '[class.row-link]': '!!appRowLink()',
    '(click)': 'onClick($event)',
    '(auxclick)': 'onClick($event)',
  },
})
export class RowLink {
  appRowLink = input<string | readonly unknown[] | null | undefined>(null);
  rowQueryParams = input<Record<string, string | number | null> | null>(null);

  private router = inject(Router);
  private host = inject<ElementRef<HTMLElement>>(ElementRef);

  onClick(e: MouseEvent): void {
    const link = this.appRowLink();
    if (!link || e.defaultPrevented) return;
    if (e.type === 'auxclick' && e.button !== 1) return;
    const target = e.target as HTMLElement | null;
    const hit = target?.closest(INTERACTIVE);
    if (hit && hit !== this.host.nativeElement && this.host.nativeElement.contains(hit)) return;
    if ((window.getSelection()?.toString() ?? '').trim()) return;
    const tree: UrlTree = typeof link === 'string'
      ? this.router.parseUrl(link)
      : this.router.createUrlTree(link as unknown[], { queryParams: this.rowQueryParams() ?? undefined });
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.button === 1) {
      window.open(this.router.serializeUrl(tree), '_blank', 'noopener');
      return;
    }
    this.router.navigateByUrl(tree);
  }
}
