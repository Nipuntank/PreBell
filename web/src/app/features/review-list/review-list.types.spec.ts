import { dedupeReview, inScope, isHeld, ReviewItem, reviewTags } from './review-list.types';

function item(p: Partial<ReviewItem>): ReviewItem {
  return {
    key: 'i1', instrumentId: 1, schemeCode: null, symbol: 'RELIANCE', name: 'Reliance', type: 'stock', sector: null,
    starId: null, starred: false, held: false, holdingQty: null, holdingValue: null, price: 1383.4, priceDate: null,
    priceSource: 'eod', changePct: null, targetPrice: null, toTargetPct: null, note: null, signal: null, news: null, track: null, ...p,
  };
}

describe('review list tags', () => {
  it('held-only stock is "In portfolio" and NOT bookmarked', () => {
    const t = reviewTags(item({ held: true, holdingQty: 300 }));
    expect(t.map((x) => x.label)).toEqual(['In portfolio']);
  });

  it('starred-only stock is "Bookmarked" only', () => {
    const t = reviewTags(item({ starred: true, starId: 7 }));
    expect(t.map((x) => x.label)).toEqual(['Bookmarked']);
  });

  it('held and starred shows both tags once', () => {
    const t = reviewTags(item({ held: true, holdingQty: '10', starred: true, starId: 7 }));
    expect(t.map((x) => x.key)).toEqual(['held', 'starred']);
  });

  it('a zero quantity is not "In portfolio"', () => {
    expect(isHeld(item({ held: true, holdingQty: 0 }))).toBeFalse();
    expect(reviewTags(item({ held: true, holdingQty: '0' }))).toEqual([]);
  });

  it('tabs: In portfolio / Bookmarked filter on the right flags', () => {
    const rows = [
      item({ key: 'i1', instrumentId: 1, held: true, holdingQty: 300 }),
      item({ key: 'i2', instrumentId: 2, symbol: 'TCS', starred: true, starId: 9 }),
      item({ key: 'i3', instrumentId: 3, symbol: 'INFY', held: true, holdingQty: 5, starred: true, starId: 10 }),
    ];
    expect(inScope(rows, 'all').length).toBe(3);
    expect(inScope(rows, 'held').map((r) => r.symbol)).toEqual(['RELIANCE', 'INFY']);
    expect(inScope(rows, 'starred').map((r) => r.symbol)).toEqual(['TCS', 'INFY']);
  });

  it('dedupes one security listed twice into one row with both tags', () => {
    const rows = dedupeReview([
      item({ key: 'i1', held: true, holdingQty: 300 }),
      item({ key: 'i1', starred: true, starId: 4, note: 'watch' }),
    ]);
    expect(rows.length).toBe(1);
    expect(reviewTags(rows[0]).map((x) => x.key)).toEqual(['held', 'starred']);
    expect(rows[0].note).toBe('watch');
    expect(rows[0].holdingQty).toBe(300);
  });
});
