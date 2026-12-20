import { hasTxns, holdingLink, parseAmount } from './holding-actions';
import {
  HOLDINGS_METRIC_KEY, HOLDINGS_METRICS, HoldingsMetric, holdingKind, holdingsCsv, loadHoldingsMetric, metricLabel,
  nextMetric, portfolioWeights, saveHoldingsMetric, sortRows, stockHoldings, stockScopeOpts,
} from './holdings';
import { Holding } from './portfolio.types';

function h(p: Partial<Holding> & Pick<Holding, 'id' | 'name'>): Holding {
  return {
    accountId: 1, accountLabel: 'Main', accountProvider: 'groww', assetType: 'stock', assetClass: 'equity',
    instrumentId: null, schemeCode: null, symbol: null, isin: null, sector: null, mcapBucket: null,
    qty: '1', avgCost: '0', ltp: null, priceAsOf: null, priceSource: 'close', invested: '0', value: '0', pnl: '0', pnlPct: null,
    dayChange: null, dayChangePct: null, priceMissing: false, weight: '0', realisedPnl: '0', entryMode: 'import',
    asOf: '2026-12-01', txnCount: 0, xirr: null, equityTaxed: true,
    ...p,
  } as Holding;
}

describe('holdings helpers', () => {
  const rows = [
    h({ id: 1, name: 'Bravo', value: '200', invested: '100', pnl: '100', pnlPct: '100', dayChangePct: '-1' }),
    h({ id: 2, name: 'alpha', value: '50', invested: '300', pnl: '-250', pnlPct: '-83.33', dayChangePct: null }),
    h({ id: 3, name: 'Charlie', value: '200', invested: '150', pnl: '50', pnlPct: '33.33', dayChangePct: '2' }),
  ];

  it('sorts numbers high to low, ties and missing values by name', () => {
    expect(sortRows(rows, 'value').map((r) => r.id)).toEqual([1, 3, 2]);
    expect(sortRows(rows, 'invested').map((r) => r.id)).toEqual([2, 3, 1]);
    expect(sortRows(rows, 'pnl').map((r) => r.id)).toEqual([1, 3, 2]);
    expect(sortRows(rows, 'dayPct').map((r) => r.id)).toEqual([3, 1, 2]); // missing 1D % last
    expect(sortRows(rows, 'name').map((r) => r.id)).toEqual([2, 1, 3]);
    expect(rows.map((r) => r.id)).toEqual([1, 2, 3]); // copy, input untouched
  });

  it('buckets asset types for the filter chips', () => {
    expect(holdingKind({ assetType: 'mf' })).toBe('mf');
    expect(holdingKind({ assetType: 'etf' })).toBe('etf');
    expect(holdingKind({ assetType: 'stock' })).toBe('stock');
    expect(holdingKind({ assetType: 'sgb' })).toBe('stock');
  });

  it('Stocks page keeps everything but mutual funds; scope menu only when shares and ETFs are both held', () => {
    const mixed = [
      h({ id: 1, name: 'Infy' }), h({ id: 2, name: 'Gold bond', assetType: 'sgb' }), h({ id: 3, name: 'Nifty BeES', assetType: 'etf' }),
      h({ id: 4, name: 'Flexi cap fund', assetType: 'mf' }), h({ id: 5, name: 'Embassy REIT', assetType: 'reit' }),
    ];
    expect(stockHoldings(mixed).map((r) => r.id)).toEqual([1, 2, 3, 5]);
    expect(stockScopeOpts(mixed)).toEqual([
      { value: '', label: 'All stocks', title: 'Stocks', count: 4 },
      { value: 'stock', label: 'Shares', title: 'Shares', count: 3 },
      { value: 'etf', label: 'ETFs', title: 'ETFs', count: 1 },
    ]);
    expect(stockScopeOpts(mixed.filter((r) => r.assetType !== 'etf'))).toEqual([{ value: '', label: 'All stocks', title: 'Stocks', count: 3 }]);
    expect(stockScopeOpts([mixed[3]])).toEqual([{ value: '', label: 'All stocks', title: 'Stocks', count: 0 }]);
  });

  it('weighs each holding against the whole portfolio value (sums to 100)', () => {
    const w = portfolioWeights(rows); // values 200 + 50 + 200 = 450
    expect(w.get(1)).toBeCloseTo(44.44, 2);
    expect(w.get(2)).toBeCloseTo(11.11, 2);
    expect([...w.values()].reduce((a, b) => a + b, 0)).toBeCloseTo(100, 6);
    expect(portfolioWeights([h({ id: 9, name: 'Zero', value: '0' }), h({ id: 8, name: 'Gone', value: null as never })]).get(9)).toBe(0);
    expect(portfolioWeights([]).size).toBe(0);
  });


  it('parses typed amounts and tells transaction-based holdings apart', () => {
    expect(parseAmount(' 1,250.50 ')).toBe(1250.5);
    expect(parseAmount('12')).toBe(12);
    expect(parseAmount('-3')).toBeNull();
    expect(parseAmount('1e3')).toBeNull();
    expect(parseAmount('')).toBeNull();
    expect(hasTxns({ txnCount: 0 })).toBeFalse();
    expect(hasTxns({ txnCount: 2 })).toBeTrue();
  });

  it('cycles the card metric Returns (%) → Returns (₹) → Current value → Current (Invested) → 1D change (%) → Market price → back', () => {
    expect(HOLDINGS_METRICS.map((m) => m.label)).toEqual(['Returns (%)', 'Returns (₹)', 'Current value', 'Current (Invested)', '1D change (%)', 'Market price']);
    const seen: HoldingsMetric[] = ['pnlPct'];
    for (let i = 0; i < 6; i++) seen.push(nextMetric(seen[seen.length - 1]));
    expect(seen).toEqual(['pnlPct', 'pnl', 'value', 'invested', 'dayPct', 'ltp', 'pnlPct']);
    expect(nextMetric('bogus' as never)).toBe('pnlPct');
    expect(metricLabel('dayPct')).toBe('1D change (%)');
  });

  it('keeps the metric choice in storage, Current value by default', () => {
    const data = new Map<string, string>();
    const store = { getItem: (k: string) => data.get(k) ?? null, setItem: (k: string, v: string) => void data.set(k, v) };
    expect(loadHoldingsMetric(store)).toBe('value');
    saveHoldingsMetric('dayPct', store);
    expect(data.get(HOLDINGS_METRIC_KEY)).toBe('dayPct');
    expect(loadHoldingsMetric(store)).toBe('dayPct');
    data.set(HOLDINGS_METRIC_KEY, 'nope');
    expect(loadHoldingsMetric(store)).toBe('value');
    expect(loadHoldingsMetric(null)).toBe('value');
    const blocked = { getItem: () => { throw new Error('blocked'); }, setItem: () => { throw new Error('blocked'); } };
    expect(loadHoldingsMetric(blocked)).toBe('value');
    expect(() => saveHoldingsMetric('ltp', blocked)).not.toThrow();
  });

  it('exports the holdings as CSV with real values, quoting and formula-safe text', () => {
    const list = [
      h({ id: 1, name: 'Avalon Technologies', symbol: 'AVALON', qty: '50', avgCost: '700.5', ltp: '812.3', invested: '35025', value: '40615',
        pnl: '5590', pnlPct: '15.96', dayChangePct: '-1.2' }),
      h({ id: 2, name: 'Fund, "Growth" Plan', assetType: 'mf', schemeCode: 120503, isin: 'INF000', qty: '10.123', avgCost: '10', ltp: null,
        invested: '101.23', value: '101.23', pnl: '0', pnlPct: null, dayChangePct: null }),
      h({ id: 3, name: '=HYPERLINK("x")', symbol: 'EVIL', value: '0' }),
    ];
    const csv = holdingsCsv(list, new Map([[1, 99.75], [2, 0.25]]));
    const lines = csv.split('\r\n');
    expect(lines.length).toBe(5); // header + 3 rows + trailing ''
    expect(lines[4]).toBe('');
    expect(lines[0]).toBe('Name,Symbol,Quantity,Avg cost,LTP,Invested,Current value,Returns (INR),Returns (%),1D (%),Weight (%)');
    expect(lines[1]).toBe('Avalon Technologies,AVALON,50,700.5,812.3,35025,40615,5590,15.96,-1.2,99.75');
    expect(lines[2]).toBe('"Fund, ""Growth"" Plan",INF000,10.123,10,,101.23,101.23,0,,,0.25');
    expect(lines[3]).toBe(`"'=HYPERLINK(""x"")",EVIL,1,0,,0,0,0,,,0.00`);
    expect(holdingsCsv([], new Map())).toBe(lines[0] + '\r\n');
  });

  it('opens a holding on its stock / fund page, else on its detail page', () => {
    expect(holdingLink(h({ id: 7, name: 'Avalon', symbol: 'AVALON' }))).toEqual(['/company', 'AVALON']);
    expect(holdingLink(h({ id: 8, name: 'Nifty BeES', assetType: 'etf', symbol: 'NIFTYBEES' }))).toEqual(['/company', 'NIFTYBEES']);
    expect(holdingLink(h({ id: 9, name: 'Parag Parikh', assetType: 'mf', schemeCode: 122639 }))).toEqual(['/fund', 122639]);
    expect(holdingLink(h({ id: 10, name: 'Unmatched fund', assetType: 'mf', schemeCode: null }))).toEqual(['/holdings', 10]);
    expect(holdingLink(h({ id: 11, name: 'Manual gold', symbol: null }))).toEqual(['/holdings', 11]);
    const x = h({ id: 12, name: 'Same', symbol: 'SAME' });
    expect(holdingLink(x)).toBe(holdingLink(x)); // cached per row object
  });
});
