import { Component, input } from '@angular/core';
import { MenuItem } from 'primeng/api';

/**
 * One row of a Groww-style popup menu (Holdings / Mutual funds scope, sort and "⋮" menus): icon, label, then a count
 * (`state.count`) and / or a check (`state.active`, bold when true) on the right. Use inside a p-menu item template:
 *   <ng-template #item let-item><a [p2MenuRow]="item"></a></ng-template>
 * The host is an <a data-pc-section="itemlink"> so the menu's Enter / Space handling (it clicks the item's link) works.
 */
@Component({
  selector: 'a[p2MenuRow]',
  host: {
    tabindex: '-1',
    'data-pc-section': 'itemlink',
    class: 'flex items-center gap-2.5 px-3 py-2 text-sm cursor-pointer',
    '[class.font-semibold]': 'item().state?.["active"]',
  },
  template: `
    @let it = item();
    @if (it.icon) { <i [class]="it.icon" class="text-[0.85rem] w-4 text-center text-text-muted" aria-hidden="true"></i> }
    <span class="flex-1">{{ it.label }}</span>
    @if (it.state?.['count'] != null) { <span class="price text-xs text-text-muted">{{ it.state?.['count'] }}</span> }
    @if (it.state?.['active'] != null) { <i class="pi pi-check text-xs w-3 text-accent-text" [class.invisible]="!it.state?.['active']" aria-hidden="true"></i> }
  `,
})
export class MenuRow {
  item = input.required<MenuItem>({ alias: 'p2MenuRow' });
}
