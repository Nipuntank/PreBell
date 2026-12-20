import { fmtNum, fmtRupees } from '../../shared/format';

/** One Activity log entry (GET /api/audit). `changes` = only the changed fields: {field: [before, after]}. */
export interface AuditItem {
  id: number;
  at: string;
  entity: string;
  entityId: string | null;
  action: AuditAction;
  /** web | telegram | broker_sync | import | job; null when the writer did not say (usually the web app). */
  source: string | null;
  summary: string;
  changes: Record<string, [unknown, unknown]>;
  /** DB transaction that wrote it: bulk changes (an import commit, an account delete) share one. */
  txId: number | null;
}

export interface AuditPage { items: AuditItem[]; nextCursor: string | null }

export type AuditAction = 'create' | 'update' | 'delete';

/** Filter values, as in the URL (?entity=&action=&from=&to=&q=). '' = not set. */
export interface AuditFilter { entity: string; action: string; from: string; to: string; q: string }

export const EMPTY_FILTER: AuditFilter = { entity: '', action: '', from: '', to: '', q: '' };

/** audit_log.entity values with their label (singular, plural) and icon. */
export const ENTITIES: { value: string; label: string; plural: string; icon: string }[] = [
  { value: 'holding', label: 'Holding', plural: 'holdings', icon: 'pi pi-list' },
  { value: 'transaction', label: 'Transaction', plural: 'transactions', icon: 'pi pi-arrow-right-arrow-left' },
  { value: 'account', label: 'Account', plural: 'accounts', icon: 'pi pi-building-columns' },
  { value: 'asset', label: 'Other asset', plural: 'other assets', icon: 'pi pi-box' },
  { value: 'import', label: 'Import', plural: 'imports', icon: 'pi pi-upload' },
  { value: 'broker_connection', label: 'Broker', plural: 'broker connections', icon: 'pi pi-link' },
  { value: 'review_item', label: 'Review list', plural: 'review list items', icon: 'pi pi-list-check' },
  { value: 'alert_rule', label: 'Alert rule', plural: 'alert rules', icon: 'pi pi-bell' },
  { value: 'notification_settings', label: 'Notifications', plural: 'notification settings', icon: 'pi pi-send' },
  { value: 'telegram_link', label: 'Telegram', plural: 'Telegram links', icon: 'pi pi-telegram' },
  { value: 'ai_prefs', label: 'AI preferences', plural: 'AI preferences', icon: 'pi pi-sparkles' },
  { value: 'profile', label: 'Profile', plural: 'profile changes', icon: 'pi pi-user' },
  { value: 'target_allocation', label: 'Target allocation', plural: 'target allocations', icon: 'pi pi-sliders-h' },
  { value: 'saved_screen', label: 'Saved screen', plural: 'saved screens', icon: 'pi pi-filter' },
  { value: 'report', label: 'Report', plural: 'reports', icon: 'pi pi-file' },
];

export const ACTIONS: { value: AuditAction; label: string; icon: string }[] = [
  { value: 'create', label: 'Created', icon: 'pi pi-plus' },
  { value: 'update', label: 'Updated', icon: 'pi pi-pencil' },
  { value: 'delete', label: 'Deleted', icon: 'pi pi-trash' },
];

export const SOURCES: Record<string, { label: string; icon: string }> = {
  web: { label: 'Web', icon: 'pi pi-desktop' },
  telegram: { label: 'Telegram', icon: 'pi pi-telegram' },
  broker_sync: { label: 'Broker sync', icon: 'pi pi-sync' },
  import: { label: 'Import', icon: 'pi pi-upload' },
  job: { label: 'Scheduled job', icon: 'pi pi-clock' },
};

export function entityMeta(e: string): { label: string; plural: string; icon: string } {
  return ENTITIES.find((x) => x.value === e) ?? { label: humanize(e), plural: humanize(e).toLowerCase() + 's', icon: 'pi pi-circle' };
}

export function actionMeta(a: string): { label: string; icon: string } {
  return ACTIONS.find((x) => x.value === a) ?? { label: humanize(a), icon: 'pi pi-circle' };
}

// ---------- day grouping ----------

const WD = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'];
const MON = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

/** Local calendar day "2026-12-04" of a date. */
export function dayKey(d: Date): string {
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
}

/** "Today" / "Yesterday" / "Wed, 2 Dec" (+ year when it is not this year). */
export function dayLabel(d: Date, now: Date): string {
  const k = dayKey(d);
  if (k === dayKey(now)) return 'Today';
  const y = new Date(now.getFullYear(), now.getMonth(), now.getDate() - 1);
  if (k === dayKey(y)) return 'Yesterday';
  return `${WD[d.getDay()]}, ${d.getDate()} ${MON[d.getMonth()]}${d.getFullYear() === now.getFullYear() ? '' : ' ' + d.getFullYear()}`;
}

/** Entries written by one DB transaction (an import commit, an account delete and its cascade), or a single entry. */
export interface AuditBatch {
  key: string;
  /** The entry that names the batch: the import / account / broker row when there is one, else the first. */
  lead: AuditItem;
  /** Every entry of the batch, lead included (length 1 = not a batch). */
  items: AuditItem[];
  /** "12 transactions, 3 holdings" for the entries other than the lead. */
  rest: string;
}

export interface AuditDay { key: string; label: string; count: number; batches: AuditBatch[] }

const LEAD_ORDER = ['import', 'account', 'broker_connection'];

/**
 * Groups a newest-first list by local day, and inside a day folds runs of `minBatch`+ entries that share a
 * transaction id into one batch. Order is kept (days and entries stay newest first).
 */
export function groupActivity(items: readonly AuditItem[], now: Date, minBatch = 3): AuditDay[] {
  const days: AuditDay[] = [];
  let i = 0;
  while (i < items.length) {
    const it = items[i];
    const d = new Date(it.at);
    const k = dayKey(d);
    let day = days[days.length - 1];
    if (!day || day.key !== k) {
      day = { key: k, label: dayLabel(d, now), count: 0, batches: [] };
      days.push(day);
    }
    let j = i + 1;
    if (it.txId !== null) {
      while (j < items.length && items[j].txId === it.txId && dayKey(new Date(items[j].at)) === k) j++;
    }
    const run = items.slice(i, j);
    if (run.length >= minBatch) {
      day.batches.push(makeBatch(run));
    } else {
      for (const x of run) day.batches.push({ key: String(x.id), lead: x, items: [x], rest: '' });
    }
    day.count += run.length;
    i = j;
  }
  return days;
}

function makeBatch(run: AuditItem[]): AuditBatch {
  let lead = run[0];
  for (const e of LEAD_ORDER) {
    const f = run.find((x) => x.entity === e);
    if (f) { lead = f; break; }
  }
  const counts = new Map<string, number>();
  for (const x of run) if (x !== lead) counts.set(x.entity, (counts.get(x.entity) ?? 0) + 1);
  const rest = [...counts.entries()]
    .sort((a, b) => b[1] - a[1])
    .map(([e, n]) => `${n} ${n === 1 ? entityMeta(e).label.toLowerCase() : entityMeta(e).plural}`)
    .join(', ');
  return { key: `tx${run[0].txId}-${run[0].id}`, lead, items: run, rest };
}

// ---------- diff formatting ----------

const FIELD_LABELS: Record<string, string> = {
  qty: 'Quantity', avg_cost: 'Avg cost', stock: 'Stock', fund: 'Fund', account: 'Account', realised_pnl: 'Realised P&L',
  entry_mode: 'Entry mode', txn_date: 'Date', kind: 'Type', price: 'Price', charges: 'Charges', amount: 'Amount',
  target_pct: 'Target %', target_price: 'Target price', invested: 'Invested', value: 'Value', label: 'Name',
  external_ref_masked: 'Account no.', file_name: 'File', account_label: 'Account name', telegram: 'Telegram',
  quiet_from: 'Quiet from', quiet_to: 'Quiet to', daily_cap: 'Daily cap', muted_until: 'Muted until',
  critical_in_quiet: 'Critical alerts in quiet hours', morning_brief: 'Morning brief', evening_brief: 'Evening brief',
  premarket: 'Pre-market outlook', news_picks: 'News picks', alerts_enabled: 'Alerts', risk_level: 'Risk level',
  display_name: 'Display name', as_of: 'As of',
};
const FIELD_FIRST = ['stock', 'fund', 'account', 'kind', 'label', 'name', 'status', 'qty', 'avg_cost', 'price', 'amount'];
const MONEY = /(^|[_.])(avg_cost|price|amount|charges|invested|value|target_price|cost_per_unit|realised_pnl)$/;
const QTY = /(^|[_.])(qty|units)$/;

/** "avg_cost" → "Avg cost", "params.price" → "Params · price". */
export function fieldLabel(k: string): string {
  if (FIELD_LABELS[k]) return FIELD_LABELS[k];
  return k.split('.').map((p, i) => (i === 0 ? humanize(p) : p.replace(/_/g, ' '))).join(' · ');
}

/** One value of a diff cell: ₹ amounts, Indian grouping, dates as "2 Dec 2026", On/Off, — for empty. */
export function fmtValue(k: string, v: unknown): string {
  if (v === null || v === undefined || v === '') return '—';
  if (typeof v === 'boolean') return v ? 'On' : 'Off';
  if (typeof v === 'number' || (typeof v === 'string' && MONEY.test(k) && v.trim() !== '' && Number.isFinite(Number(v)))) {
    if (MONEY.test(k)) return fmtRupees(v as number | string, 4);
    if (k === 'target_pct') return `${fmtNum(v as number, 2)}%`;
    return fmtNum(v as number, QTY.test(k) ? 6 : 4);
  }
  if (typeof v === 'string') {
    if (/^\d{4}-\d{2}-\d{2}$/.test(v)) {
      const [y, m, d] = v.split('-').map(Number);
      return `${d} ${MON[m - 1]} ${y}`;
    }
    if (/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}/.test(v)) {
      const d = new Date(v);
      if (!isNaN(+d)) return `${d.getDate()} ${MON[d.getMonth()]} ${d.getFullYear()}, ${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
    }
    return /^[a-z]+(_[a-z]+)+$/.test(v) ? v.replace(/_/g, ' ') : v; // enum values: physical_gold → physical gold
  }
  return JSON.stringify(v);
}

/** `mask` = how "hide my values" masks the cell (shared/privacy.ts): money / qty fields of the user's own data. */
export interface DiffRow { field: string; before: string; after: string; mask?: 'money' | 'qty' }

/** Rows for the expandable table: key fields first (stock, account, qty…), then A–Z. */
export function diffRows(changes: Record<string, [unknown, unknown]> | null | undefined): DiffRow[] {
  if (!changes) return [];
  const keys = Object.keys(changes).sort((a, b) => {
    const ia = FIELD_FIRST.indexOf(a), ib = FIELD_FIRST.indexOf(b);
    if (ia !== -1 || ib !== -1) return (ia === -1 ? 99 : ia) - (ib === -1 ? 99 : ib);
    return a.localeCompare(b);
  });
  return keys.map((k) => {
    const pair = Array.isArray(changes[k]) ? changes[k] : [null, changes[k]];
    const row: DiffRow = { field: fieldLabel(k), before: fmtValue(k, pair[0]), after: fmtValue(k, pair[1]) };
    if (MONEY.test(k)) row.mask = 'money';
    else if (QTY.test(k)) row.mask = 'qty';
    return row;
  });
}

function humanize(s: string): string {
  const t = s.replace(/_/g, ' ').trim();
  return t ? t[0].toUpperCase() + t.slice(1) : t;
}

/** API query params for a filter (+ cursor). */
export function auditParams(f: AuditFilter, limit: number, before: string | null): Record<string, string> {
  const p: Record<string, string> = { limit: String(limit) };
  for (const k of ['entity', 'action', 'from', 'to', 'q'] as const) if (f[k].trim()) p[k] = f[k].trim();
  if (before) p['before'] = before;
  return p;
}

export function filterActive(f: AuditFilter): boolean {
  return !!(f.entity || f.action || f.from || f.to || f.q.trim());
}
