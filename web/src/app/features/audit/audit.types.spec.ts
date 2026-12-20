import { auditParams, AuditItem, dayLabel, diffRows, EMPTY_FILTER, fieldLabel, filterActive, fmtValue, groupActivity } from './audit.types';

const item = (id: number, at: Date, over: Partial<AuditItem> = {}): AuditItem => ({
  id, at: at.toISOString(), entity: 'holding', entityId: String(id), action: 'update', source: null,
  summary: `#${id}`, changes: {}, txId: id * 1000, ...over,
});

describe('activity log day labels', () => {
  const now = new Date(2026, 11, 4, 15, 30); // Fri 4 Dec 2026, local time

  it('says Today, Yesterday, then weekday + date (year only when it differs)', () => {
    expect(dayLabel(new Date(2026, 11, 4, 0, 1), now)).toBe('Today');
    expect(dayLabel(new Date(2026, 11, 3, 23, 59), now)).toBe('Yesterday');
    expect(dayLabel(new Date(2026, 11, 2, 9, 0), now)).toBe('Wed, 2 Dec');
    expect(dayLabel(new Date(2025, 11, 31, 9, 0), now)).toBe('Wed, 31 Dec 2025');
    // across a month boundary
    expect(dayLabel(new Date(2026, 10, 30, 12), new Date(2026, 11, 1, 8))).toBe('Yesterday');
  });
});

describe('groupActivity', () => {
  const now = new Date(2026, 11, 4, 15, 30);

  it('groups a newest-first list by local day and keeps the order', () => {
    const days = groupActivity([
      item(5, new Date(2026, 11, 4, 14, 0)),
      item(4, new Date(2026, 11, 4, 9, 0)),
      item(3, new Date(2026, 11, 3, 20, 0)),
      item(2, new Date(2026, 11, 2, 10, 0)),
    ], now);
    expect(days.map((d) => d.label)).toEqual(['Today', 'Yesterday', 'Wed, 2 Dec']);
    expect(days.map((d) => d.count)).toEqual([2, 1, 1]);
    expect(days[0].batches.map((b) => b.lead.id)).toEqual([5, 4]);
    expect(days[0].batches.every((b) => b.items.length === 1)).toBeTrue();
  });

  it('folds 3+ entries of one transaction into a batch led by the import / account row', () => {
    const t = new Date(2026, 11, 4, 11, 0);
    const days = groupActivity([
      item(14, t, { txId: 7, entity: 'import', action: 'update', summary: 'Import committed: z.csv' }),
      item(13, t, { txId: 7, entity: 'holding', action: 'create' }),
      item(12, t, { txId: 7, entity: 'holding', action: 'create' }),
      item(11, t, { txId: 7, entity: 'transaction', action: 'create' }),
      item(10, t, { txId: 7, entity: 'account', action: 'create' }),
      item(9, t, { txId: 8 }),
      item(8, t, { txId: 8 }), // only 2 in transaction 8: not a batch
    ], now);
    const b = days[0].batches;
    expect(b.length).toBe(3);
    expect(b[0].lead.entity).toBe('import');
    expect(b[0].items.length).toBe(5);
    expect(b[0].rest).toBe('2 holdings, 1 transaction, 1 account');
    expect(b[1].items.length).toBe(1);
    expect(b[2].items.length).toBe(1);
    expect(days[0].count).toBe(7);
  });

  it('prefers the account row when an account delete cascades', () => {
    const t = new Date(2026, 11, 4, 11, 0);
    const days = groupActivity([
      item(3, t, { txId: 9, entity: 'holding', action: 'delete' }),
      item(2, t, { txId: 9, entity: 'transaction', action: 'delete' }),
      item(1, t, { txId: 9, entity: 'account', action: 'delete', summary: "Deleted account 'Zerodha'" }),
    ], now);
    expect(days[0].batches.length).toBe(1);
    expect(days[0].batches[0].lead.summary).toBe("Deleted account 'Zerodha'");
  });

  it('never batches rows without a transaction id (backfilled import history)', () => {
    const t = new Date(2026, 11, 1, 11, 0);
    const days = groupActivity([item(3, t, { txId: null }), item(2, t, { txId: null }), item(1, t, { txId: null })], now);
    expect(days[0].batches.length).toBe(3);
  });

  it('handles an empty list', () => {
    expect(groupActivity([], now)).toEqual([]);
  });
});

describe('diff formatting', () => {
  it('formats money, quantities, dates, booleans and empty values', () => {
    expect(fmtValue('avg_cost', 2450.5)).toBe('₹2,450.5');
    expect(fmtValue('price', '123456.75')).toBe('₹1,23,456.75');
    expect(fmtValue('qty', 1234567)).toBe('12,34,567');
    expect(fmtValue('target_pct', 60)).toBe('60%');
    expect(fmtValue('txn_date', '2026-12-02')).toBe('2 Dec 2026');
    expect(fmtValue('enabled', true)).toBe('On');
    expect(fmtValue('enabled', false)).toBe('Off');
    expect(fmtValue('qty', null)).toBe('—');
    expect(fmtValue('kind', 'physical_gold')).toBe('physical gold');
    expect(fmtValue('label', "Mom's FD")).toBe("Mom's FD");
    expect(fmtValue('routing', { a: 1 })).toBe('{"a":1}');
  });

  it('labels fields', () => {
    expect(fieldLabel('avg_cost')).toBe('Avg cost');
    expect(fieldLabel('realised_pnl')).toBe('Realised P&L');
    expect(fieldLabel('params.price_above')).toBe('Params · price above');
    expect(fieldLabel('some_new_col')).toBe('Some new col');
  });

  it('puts the key fields first, then A–Z', () => {
    const rows = diffRows({ realised_pnl: [0, 10], qty: [300, 250], stock: ['RELIANCE', 'RELIANCE'], entry_mode: ['quick', 'detailed'] });
    expect(rows.map((r) => r.field)).toEqual(['Stock', 'Quantity', 'Entry mode', 'Realised P&L']);
    expect(rows[1]).toEqual({ field: 'Quantity', before: '300', after: '250', mask: 'qty' });
    expect(rows[0].mask).toBeUndefined();
    expect(rows[3].mask).toBe('money');
    expect(diffRows(null)).toEqual([]);
  });
});

describe('filters', () => {
  it('only sends what is set, plus the cursor', () => {
    expect(auditParams(EMPTY_FILTER, 50, null)).toEqual({ limit: '50' });
    expect(auditParams({ ...EMPTY_FILTER, entity: 'import', q: ' rel ' }, 50, '123')).toEqual({ limit: '50', entity: 'import', q: 'rel', before: '123' });
    expect(filterActive(EMPTY_FILTER)).toBeFalse();
    expect(filterActive({ ...EMPTY_FILTER, q: '  ' })).toBeFalse();
    expect(filterActive({ ...EMPTY_FILTER, action: 'delete' })).toBeTrue();
  });
});
