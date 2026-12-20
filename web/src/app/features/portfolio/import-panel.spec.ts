import { fundOptions } from './import-panel';
import { PreviewRow } from './portfolio.types';

function row(p: Partial<PreviewRow> & Pick<PreviewRow, 'rowId'>): PreviewRow {
  return {
    accountKey: 'groww:mf', assetType: 'mf', isin: null, symbol: null, name: 'X', instrumentId: null, schemeCode: null,
    qty: '1', avgCost: null, costTotal: null, price: null, value: null, txns: [], txnsComplete: false, status: 'review', mode: 'holding',
    ...p,
  } as PreviewRow;
}

describe('import panel fund picker', () => {
  it('labels each candidate with plan, option, NAV and match', () => {
    const opts = fundOptions([
      row({ rowId: 'r1', candidates: [
        { schemeCode: 145551, name: 'Motilal Oswal Nasdaq 100 Fund of Fund', amc: null, category: null, plan: 'regular', optionType: null, nav: '62.6352', score: 0.92 },
        { schemeCode: 118989, name: 'HDFC Mid Cap Fund', amc: null, category: null, plan: 'direct', optionType: 'idcw_reinvest', nav: null, score: 1 },
      ] }),
      row({ rowId: 'r2', status: 'unmatched' }),
    ]);
    expect(Object.keys(opts)).toEqual(['r1']);
    expect(opts['r1'].map((o) => o.value)).toEqual([145551, 118989]);
    expect(opts['r1'][0].label).toBe('Motilal Oswal Nasdaq 100 Fund of Fund · Regular · NAV ₹62.64 · 92%');
    expect(opts['r1'][1].label).toBe('HDFC Mid Cap Fund · Direct IDCW reinvest · 100%');
  });
});
