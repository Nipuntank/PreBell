import { signTight } from '../portfolio/holdings-summary';
import { Holding, MFInfo } from '../portfolio/portfolio.types';
import {
  bucketOpts, filterFunds, fundBucket, fundTotals, loadFundSort, matchesFund, MF_SORT_KEY, saveFundSort, sortFunds,
} from './fund-filters';

function f(p: Partial<Holding> & Pick<Holding, 'id' | 'name'>, mf: Partial<MFInfo> = {}): Holding {
  return {
    accountId: 1, accountLabel: 'CAMS', accountProvider: 'cams', assetType: 'mf', assetClass: 'equity',
    instrumentId: null, schemeCode: 100, symbol: null, isin: null, sector: null, mcapBucket: null,
    qty: '1', avgCost: '0', ltp: null, priceAsOf: null, priceSource: 'nav', invested: '0', value: '0', pnl: '0', pnlPct: null,
    dayChange: null, dayChangePct: null, priceMissing: false, weight: '0', realisedPnl: '0', entryMode: 'import',
    asOf: '2026-12-01', txnCount: 0, xirr: null, equityTaxed: true,
    mf: { amc: 'Acme AMC', category: 'Equity Scheme - Large Cap Fund', plan: 'direct', optionType: 'growth', expenseRatio: null, navDate: null, ...mf },
    ...p,
  } as Holding;
}

describe('mutual fund filters', () => {
  const funds = [
    f({ id: 1, name: 'Acme Bluechip', value: '300', invested: '200', pnl: '100', pnlPct: '50', dayChange: '3', xirr: 0.12 }),
    f({ id: 2, name: 'Zen Liquid', assetClass: 'debt', accountId: 2, accountLabel: 'Kfin', value: '100', invested: '100', pnl: '0', pnlPct: '0', dayChange: '0.02', xirr: 0.07 },
      { amc: 'Zen MF', category: 'Debt Scheme - Liquid Fund' }),
    f({ id: 3, name: 'balanced plus', assetClass: 'hybrid', value: '50', invested: '80', pnl: '-30', pnlPct: '-37.5', xirr: null },
      { category: 'Hybrid Scheme - Balanced Advantage' }),
  ];

  it('buckets by the API asset class, else by the AMFI category text', () => {
    expect(fundBucket(funds[0])).toBe('equity');
    expect(fundBucket(funds[1])).toBe('debt');
    expect(fundBucket({ assetClass: 'gold', mf: undefined })).toBe('gold');
    expect(fundBucket({ assetClass: 'silver', mf: undefined })).toBe('gold');
    expect(fundBucket({ assetClass: '', mf: { category: 'Other Scheme - Silver ETF FoF' } as MFInfo })).toBe('gold');
    expect(fundBucket({ assetClass: 'other', mf: { category: 'Other Scheme - FoF Overseas' } as MFInfo })).toBe('other');
    expect(fundBucket({ assetClass: '', mf: { category: 'Equity Scheme - ELSS' } as MFInfo })).toBe('equity');
    expect(fundBucket({ assetClass: '', mf: { category: 'Debt Scheme - Gilt Fund' } as MFInfo })).toBe('debt');
    expect(fundBucket({ assetClass: '', mf: { category: 'Solution Oriented Scheme - Retirement Fund' } as MFInfo })).toBe('hybrid');
    expect(fundBucket({ assetClass: '', mf: { category: null } as MFInfo })).toBe('other');
  });

  it('lists All funds + only the buckets that have funds, in menu order, with counts', () => {
    expect(bucketOpts(funds)).toEqual([
      { value: '', label: 'All funds', count: 3 },
      { value: 'equity', label: 'Equity', count: 1 },
      { value: 'debt', label: 'Debt', count: 1 },
      { value: 'hybrid', label: 'Hybrid', count: 1 },
    ]);
    expect(bucketOpts([])).toEqual([{ value: '', label: 'All funds', count: 0 }]);
  });

  it('searches name, AMC and category; filters by account and bucket together', () => {
    expect(matchesFund(funds[1], 'zen mf')).toBeTrue();
    expect(matchesFund(funds[1], 'LIQUID')).toBeTrue();
    expect(matchesFund(funds[2], 'balanced adv')).toBeTrue();
    expect(matchesFund(funds[0], 'gilt')).toBeFalse();
    expect(matchesFund(funds[0], '  ')).toBeTrue();
    expect(filterFunds(funds, { account: '', bucket: '', q: '' }).map((h) => h.id)).toEqual([1, 2, 3]);
    expect(filterFunds(funds, { account: 1, bucket: '', q: '' }).map((h) => h.id)).toEqual([1, 3]);
    expect(filterFunds(funds, { account: 1, bucket: 'hybrid', q: '' }).map((h) => h.id)).toEqual([3]);
    expect(filterFunds(funds, { account: '', bucket: '', q: 'scheme' }).map((h) => h.id)).toEqual([1, 2, 3]);
    expect(filterFunds(funds, { account: 2, bucket: 'equity', q: '' })).toEqual([]);
  });

  it('sorts like Holdings, plus XIRR high → low with missing XIRR last', () => {
    expect(sortFunds(funds, 'value').map((h) => h.id)).toEqual([1, 2, 3]);
    expect(sortFunds(funds, 'invested').map((h) => h.id)).toEqual([1, 2, 3]);
    expect(sortFunds(funds, 'pnlPct').map((h) => h.id)).toEqual([1, 2, 3]);
    expect(sortFunds(funds, 'xirr').map((h) => h.id)).toEqual([1, 2, 3]);
    expect(sortFunds([funds[2], funds[1], funds[0]], 'xirr').map((h) => h.id)).toEqual([1, 2, 3]);
    expect(sortFunds(funds, 'name').map((h) => h.id)).toEqual([1, 3, 2]);
  });

  it('totals the shown funds; 1D is null (shown as "—") when no fund has a NAV day change', () => {
    const t = fundTotals(funds);
    expect(t).toEqual(jasmine.objectContaining({ count: 3, value: 450, invested: 380, pnl: 70, dayChange: 3.02 }));
    expect(t.pnlPct).toBeCloseTo(18.42, 2);
    const none = fundTotals([funds[2]]);
    expect(none.dayChange).toBeNull();
    expect(none.dayChangePct).toBeNull();
    expect(none.value).toBe(50);
    expect(fundTotals([]).dayChange).toBeNull();
  });

  it('keeps the sort in storage, Current value by default', () => {
    const data = new Map<string, string>();
    const store = { getItem: (k: string) => data.get(k) ?? null, setItem: (k: string, v: string) => void data.set(k, v) };
    expect(loadFundSort(store)).toBe('value');
    saveFundSort('xirr', store);
    expect(data.get(MF_SORT_KEY)).toBe('xirr');
    expect(loadFundSort(store)).toBe('xirr');
    data.set(MF_SORT_KEY, 'bogus');
    expect(loadFundSort(store)).toBe('value');
    expect(loadFundSort(null)).toBe('value');
  });

  it('signs summary amounts tight (+₹…, −₹…, nothing for zero / missing)', () => {
    expect(signTight(5)).toBe('+');
    expect(signTight('-2')).toBe('−');
    expect(signTight(0)).toBe('');
    expect(signTight(null)).toBe('');
  });
});
