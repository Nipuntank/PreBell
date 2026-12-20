import type { Holding, HoldingsResp } from '../portfolio/portfolio.types';
import { buildPosition, matchesInstrument } from './position';

function h(p: Partial<Holding>): Holding {
  return {
    id: 1, accountId: 1, accountLabel: 'Zerodha', accountProvider: 'zerodha', assetType: 'stock', assetClass: 'equity',
    instrumentId: 1914, schemeCode: null, symbol: 'RELIANCE', name: 'Reliance', isin: null, sector: null, mcapBucket: null,
    qty: '0', avgCost: '0', ltp: '1383.4', priceAsOf: null, priceSource: 'close', invested: '0', value: '0', pnl: '0',
    pnlPct: null, dayChange: null, dayChangePct: null, priceMissing: false, weight: '0', realisedPnl: '0', entryMode: 'quick',
    asOf: '2026-12-03', txnCount: 0, xirr: null, equityTaxed: true, ...p,
  };
}
const resp = (holdings: Holding[], total: number): HoldingsResp => ({
  holdings,
  totals: { invested: '0', value: String(total), pnl: '0', pnlPct: null, dayChange: '0', dayChangePct: null, realisedPnl: '0', unrealisedPnl: '0' },
});
const noPage = { price: null, chgAbs: null, chgPct: null };

describe('company position maths', () => {
  it('sums quantities across accounts and weights the average cost', () => {
    const r = resp([
      h({ id: 10, accountLabel: 'Zerodha', qty: '100', avgCost: '150', invested: '15000', value: '20000' }),
      h({ id: 11, accountLabel: 'Groww', qty: '200', avgCost: '177', invested: '35400', value: '40000' }),
      h({ id: 12, symbol: 'TCS', instrumentId: 2347, qty: '10', avgCost: '3000', invested: '30000', value: '40000' }),
    ], 100000);
    const p = buildPosition(r, 1914, 'RELIANCE', { price: 200, chgAbs: 2, chgPct: 1 })!;
    expect(p.qty).toBe(300);
    expect(p.avgCost).toBeCloseTo(168, 6); // (100×150 + 200×177) / 300
    expect(p.invested).toBe(50400);
    expect(p.value).toBe(60000);
    expect(p.pnl).toBe(9600);
    expect(p.pnlPct!).toBeCloseTo(19.0476, 3);
    expect(p.dayPnl).toBe(600);
    expect(p.dayPnlPct).toBe(1);
    // total 100000 = 60000 (this, re-priced at 200) + 40000 (TCS)
    expect(p.sharePct!).toBeCloseTo(60, 6);
    expect(p.lines.map((l) => [l.holdingId, l.qty])).toEqual([[11, 200], [10, 100]]);
  });

  it('re-prices the share of the portfolio with the page price', () => {
    const r = resp([h({ qty: '10', avgCost: '100', invested: '1000', value: '1000' }), h({ id: 2, instrumentId: 5, symbol: 'X', value: '3000', qty: '1' })], 4000);
    const p = buildPosition(r, 1914, 'RELIANCE', { price: 200, chgAbs: null, chgPct: null })!;
    expect(p.value).toBe(2000);
    expect(p.sharePct!).toBeCloseTo(40, 6); // 2000 / (4000 − 1000 + 2000)
  });

  it("falls back to the holdings' own value and day change without a page price", () => {
    const r = resp([h({ qty: '20', avgCost: '1258.95', invested: '25179', value: '27668', dayChange: '16' })], 378471.76);
    const p = buildPosition(r, 1914, 'RELIANCE', noPage)!;
    expect(p.value).toBe(27668);
    expect(p.pnl).toBe(2489);
    expect(p.pnlPct!).toBeCloseTo(9.885, 2);
    expect(p.dayPnl).toBe(16);
    expect(p.dayPnlPct!).toBeCloseTo((16 / 27652) * 100, 6);
    expect(p.sharePct!).toBeCloseTo(7.31, 2);
    expect(p.price).toBe(1383.4);
  });

  it('is null when nothing is held (qty 0, other stocks, funds)', () => {
    const r = resp([h({ qty: '0' }), h({ instrumentId: 9, symbol: 'TCS', qty: '5' }), h({ assetType: 'mf', instrumentId: null, symbol: null, qty: '5' })], 10);
    expect(buildPosition(r, 1914, 'RELIANCE', noPage)).toBeNull();
  });

  it('matches by instrument id, else by symbol', () => {
    expect(matchesInstrument({ assetType: 'stock', instrumentId: 1914, symbol: 'OLD' }, 1914, 'RELIANCE')).toBeTrue();
    expect(matchesInstrument({ assetType: 'stock', instrumentId: 7, symbol: 'RELIANCE' }, 1914, 'RELIANCE')).toBeFalse();
    expect(matchesInstrument({ assetType: 'stock', instrumentId: null, symbol: 'reliance' }, 1914, 'RELIANCE')).toBeTrue();
    expect(matchesInstrument({ assetType: 'mf', instrumentId: 1914, symbol: 'RELIANCE' }, 1914, 'RELIANCE')).toBeFalse();
  });
});
