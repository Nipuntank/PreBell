import {
  fmtDay, groupByAccount, kindLabel, matchesHolding, providerLabel, sectorSlices, sortHoldings, summarizeHoldings, withAccountWeights,
} from './account-summary';
import { Holding } from './portfolio.types';

/** Minimal holding row as /api/portfolio/holdings sends it (decimals as strings). */
function h(p: Partial<Holding> & Pick<Holding, 'id' | 'invested' | 'value'>): Holding {
  return {
    accountId: 1, accountLabel: 'Main', accountProvider: 'groww', assetType: 'stock', assetClass: 'equity',
    instrumentId: null, schemeCode: null, symbol: null, name: 'X', isin: null, sector: null, mcapBucket: null,
    qty: '1', avgCost: '0', ltp: null, priceAsOf: null, priceSource: 'close', pnl: '0', pnlPct: null,
    dayChange: null, dayChangePct: null, priceMissing: false, weight: '0', realisedPnl: '0', entryMode: 'import',
    asOf: '2026-12-01', txnCount: 0, xirr: null, equityTaxed: true,
    ...p,
  } as Holding;
}

const rows: Holding[] = [
  h({ id: 1, symbol: 'TCS', name: 'Tata Consultancy', sector: 'Information Technology', invested: '30000', value: '33000.10',
    pnl: '3000.1', pnlPct: '10', dayChange: '-500.05', dayChangePct: '-1.49', priceAsOf: '2026-11-30T00:00:00Z', asOf: '2026-12-03' }),
  h({ id: 2, symbol: 'HDFCBANK', name: 'HDFC Bank', sector: 'Financial Services', invested: '20000', value: '18000',
    pnl: '-2000', pnlPct: '-10', dayChange: '250.55', dayChangePct: '1.41', priceAsOf: '2026-11-29T00:00:00Z' }),
  // No price yet: valued at cost, no day change.
  h({ id: 3, symbol: 'NEWCO', name: 'New Co', invested: '5000', value: '5000', priceMissing: true, asOf: '2026-12-02' }),
  h({ id: 4, assetType: 'mf', schemeCode: 1, name: 'Parag Parikh Flexi Cap', invested: '40000', value: '43999.9',
    pnl: '3999.9', pnlPct: '10', dayChange: '199.5', dayChangePct: '0.46', priceAsOf: '2026-12-01', mf: { amc: 'PPFAS', category: 'Flexi Cap' } as Holding['mf'] }),
  h({ id: 5, accountId: 2, symbol: 'INFY', invested: '1000', value: '1100', dayChange: '10' }),
];

describe('account summary', () => {
  const acct1 = groupByAccount(rows).get(1)!;

  it('groups holdings by account, keeping order', () => {
    const g = groupByAccount(rows);
    expect([...g.keys()]).toEqual([1, 2]);
    expect(g.get(1)!.map((x) => x.id)).toEqual([1, 2, 3, 4]);
    expect(g.get(2)!.map((x) => x.id)).toEqual([5]);
  });

  it('sums value, invested, P&L and day P&L like the API (paise, 2 dp %)', () => {
    const s = summarizeHoldings(acct1);
    expect(s.value).toBe(100000);          // 33000.10 + 18000 + 5000 + 43999.9
    expect(s.invested).toBe(95000);
    expect(s.pnl).toBe(5000);
    expect(s.pnlPct).toBe(5.26);           // 5000 / 95000
    expect(s.dayChange).toBe(-50);         // -500.05 + 250.55 + 0 (missing) + 199.5
    expect(s.dayChangePct).toBe(-0.05);    // -50 / (100000 + 50)
    expect(s.count).toBe(4);
    expect(s.stocks).toBe(3);
    expect(s.funds).toBe(1);
    expect(s.priceAsOf).toBe('2026-12-01'); // latest priced row; the unpriced one is ignored
    expect(s.asOf).toBe('2026-12-03');
  });

  it('empty account: zeros and no percentages', () => {
    const s = summarizeHoldings([]);
    expect([s.value, s.invested, s.pnl, s.dayChange, s.count]).toEqual([0, 0, 0, 0, 0]);
    expect(s.pnlPct).toBeNull();
    expect(s.dayChangePct).toBeNull();
    expect(s.priceAsOf).toBeNull();
  });

  it('weights are shares of the account value and add up to 100', () => {
    const w = withAccountWeights(acct1);
    expect(w.map((x) => x.acctWeight)).toEqual([33, 18, 5, 44]);
    expect(w.reduce((t, x) => t + x.acctWeight, 0)).toBeCloseTo(100, 6);
    expect(w[0].n.value).toBe(33000.1);
    expect(withAccountWeights([h({ id: 9, invested: '0', value: '0' })])[0].acctWeight).toBe(0);
  });

  it('sorts by value desc, name asc, and keeps missing day % last when descending', () => {
    const w = withAccountWeights(acct1);
    expect(sortHoldings(w, { key: 'value', dir: -1 }).map((x) => x.id)).toEqual([4, 1, 2, 3]);
    expect(sortHoldings(w, { key: 'name', dir: 1 }).map((x) => x.id)).toEqual([2, 3, 4, 1]);
    expect(sortHoldings(w, { key: 'dayPct', dir: -1 }).map((x) => x.id)).toEqual([2, 4, 1, 3]);
  });

  it('search matches symbol, name, sector and AMC', () => {
    expect(acct1.filter((x) => matchesHolding(x, 'tcs')).map((x) => x.id)).toEqual([1]);
    expect(acct1.filter((x) => matchesHolding(x, 'financial')).map((x) => x.id)).toEqual([2]);
    expect(acct1.filter((x) => matchesHolding(x, 'ppfas')).map((x) => x.id)).toEqual([4]);
    expect(acct1.filter((x) => matchesHolding(x, '  ')).length).toBe(4);
  });

  it('sector mix: funds in one slice, missing sector = Unknown, tail folded into Other', () => {
    expect(sectorSlices(acct1)).toEqual([
      { label: 'Mutual funds', value: 43999.9, pct: 44 },
      { label: 'Information Technology', value: 33000.1, pct: 33 },
      { label: 'Financial Services', value: 18000, pct: 18 },
      { label: 'Unknown', value: 5000, pct: 5 },
    ]);
    expect(sectorSlices(acct1, 2).map((x) => x.label)).toEqual(['Mutual funds', 'Information Technology', 'Other']);
    expect(sectorSlices([])).toEqual([]);
  });

  it('labels', () => {
    expect(providerLabel('groww')).toBe('Groww');
    expect(providerLabel('cams')).toBe('CAMS');
    expect(providerLabel('angel')).toBe('Angel One');
    expect(kindLabel('demat')).toBe('Demat');
    expect(kindLabel('mf_folio')).toBe('MF folio');
    expect(fmtDay('2026-11-30T00:00:00Z')).toBe('30 Nov 2026');
    expect(fmtDay(null)).toBe('—');
  });
});
