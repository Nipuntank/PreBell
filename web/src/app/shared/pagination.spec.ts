import { firstValueFrom, Observable, of } from 'rxjs';
import { CursorPage, CursorPager, loadCursorPage, pageCount, pageSlice, pageWindow, parsePage, rangeLabel } from './pagination';

/** Fake cursor API over `n` items: cursor = index of the first item of the page, 20 per page. */
function fakeApi(n: number, size = 20) {
  const calls: (string | null)[] = [];
  const fetch = (cursor: string | null): Observable<CursorPage<number>> => {
    calls.push(cursor);
    const start = cursor === null ? 0 : Number(cursor);
    const items = Array.from({ length: Math.max(0, Math.min(size, n - start)) }, (_, i) => start + i);
    // Like the Go handler: a cursor whenever the page is full (even if nothing follows).
    return of({ items, nextCursor: items.length === size ? String(start + size) : null });
  };
  return { fetch, calls };
}

describe('pagination helpers', () => {
  it('parsePage accepts positive integers only', () => {
    expect(parsePage('3')).toBe(3);
    expect(parsePage(null)).toBe(1);
    expect(parsePage('0')).toBe(1);
    expect(parsePage('-2')).toBe(1);
    expect(parsePage('2.5')).toBe(1);
    expect(parsePage('abc')).toBe(1);
  });

  it('pageCount and pageSlice', () => {
    expect(pageCount(0)).toBe(1);
    expect(pageCount(20)).toBe(1);
    expect(pageCount(21)).toBe(2);
    expect(pageCount(45, 10)).toBe(5);
    const xs = Array.from({ length: 45 }, (_, i) => i);
    expect(pageSlice(xs, 1)).toEqual(xs.slice(0, 20));
    expect(pageSlice(xs, 3)).toEqual([40, 41, 42, 43, 44]);
    expect(pageSlice(xs, 9)).toEqual([]);
  });

  it('pageWindow shows first, last, neighbours and gaps', () => {
    expect(pageWindow(1, 1)).toEqual([1]);
    expect(pageWindow(2, 4)).toEqual([1, 2, 3, 4]);
    expect(pageWindow(5, 20)).toEqual([1, '…', 4, 5, 6, '…', 20]);
    expect(pageWindow(1, 20)).toEqual([1, 2, '…', 20]);
    expect(pageWindow(20, 20)).toEqual([1, '…', 19, 20]);
    // a gap that would hide one page shows the page
    expect(pageWindow(4, 7)).toEqual([1, 2, 3, 4, 5, 6, 7]);
    expect(pageWindow(3, 8)).toEqual([1, 2, 3, 4, '…', 8]);
  });

  it('rangeLabel', () => {
    expect(rangeLabel(1, 20, 20)).toBe('1–20');
    expect(rangeLabel(2, 20, 20)).toBe('21–40');
    expect(rangeLabel(3, 20, 1)).toBe('41');
    expect(rangeLabel(2, 20, 0)).toBe('');
  });
});

describe('CursorPager', () => {
  it('remembers cursors per page and never invents a total', () => {
    const p = new CursorPager();
    expect(p.canOpen(1)).toBeTrue();
    expect(p.canOpen(2)).toBeFalse();
    expect(p.known()).toBe(0);

    p.record(1, 'c2');
    expect(p.known()).toBe(1);
    expect(p.cursorFor(2)).toBe('c2');
    expect(p.hasNext(1)).toBeTrue();
    expect(p.canOpen(3)).toBeFalse();

    p.record(2, 'c3');
    p.record(3, null); // last page
    expect(p.known()).toBe(3);
    expect(p.hasNext(3)).toBeFalse();
    expect(p.hasNext(1)).toBeTrue();
    expect(p.cursorFor(3)).toBe('c3');
    expect(p.canOpen(4)).toBeFalse();
  });

  it('walkStart is the highest directly reachable page', () => {
    const p = new CursorPager();
    expect(p.walkStart(5)).toBe(1);
    p.record(1, 'c2');
    p.record(2, 'c3');
    expect(p.walkStart(5)).toBe(3);
    expect(p.walkStart(2)).toBe(2);
  });

  it('dropAfter forgets an empty page past the end', () => {
    const p = new CursorPager();
    p.record(1, 'c2');
    p.record(2, 'c3');
    p.dropAfter(2);
    expect(p.hasNext(2)).toBeFalse();
    expect(p.canOpen(3)).toBeFalse();
    expect(p.known()).toBe(2);
  });

  it('reset clears everything', () => {
    const p = new CursorPager();
    p.record(1, 'c2');
    p.reset();
    expect(p.known()).toBe(0);
    expect(p.canOpen(2)).toBeFalse();
  });
});

describe('loadCursorPage', () => {
  it('loads page 1 without a cursor and page 2 with page 1’s nextCursor', async () => {
    const api = fakeApi(55);
    const pager = new CursorPager();
    const r1 = await firstValueFrom(loadCursorPage(pager, 1, api.fetch));
    expect(r1).toEqual({ page: 1, response: jasmine.objectContaining({ nextCursor: '20' }) });
    const r2 = await firstValueFrom(loadCursorPage(pager, 2, api.fetch));
    expect('page' in r2 && r2.response.items[0]).toBe(20);
    expect(api.calls).toEqual([null, '20']);
    // back to page 1: one request, no walking
    await firstValueFrom(loadCursorPage(pager, 1, api.fetch));
    expect(api.calls).toEqual([null, '20', null]);
  });

  it('walks forward for a deep link and records each cursor', async () => {
    const api = fakeApi(100);
    const pager = new CursorPager();
    const r = await firstValueFrom(loadCursorPage(pager, 4, api.fetch));
    expect('page' in r && r.response.items[0]).toBe(60);
    expect(api.calls).toEqual([null, '20', '40', '60']);
    expect(pager.known()).toBe(4);
    // page 3 is now direct
    await firstValueFrom(loadCursorPage(pager, 3, api.fetch));
    expect(api.calls[api.calls.length - 1]).toBe('40');
  });

  it('redirects to page 1 when the deep-linked page does not exist', async () => {
    const api = fakeApi(30);
    const r = await firstValueFrom(loadCursorPage(new CursorPager(), 5, api.fetch));
    expect(r).toEqual({ redirect: 1 });
  });

  it('redirects to the page before when the next page comes back empty', async () => {
    const api = fakeApi(40); // two full pages; page 2 still returns a cursor
    const pager = new CursorPager();
    await firstValueFrom(loadCursorPage(pager, 1, api.fetch));
    await firstValueFrom(loadCursorPage(pager, 2, api.fetch));
    expect(pager.hasNext(2)).toBeTrue();
    const r = await firstValueFrom(loadCursorPage(pager, 3, api.fetch));
    expect(r).toEqual({ redirect: 2 });
    expect(pager.hasNext(2)).toBeFalse();
  });

  it('gives up past the walk cap', async () => {
    const api = fakeApi(10_000);
    const r = await firstValueFrom(loadCursorPage(new CursorPager(), 50, api.fetch, 20));
    expect(r).toEqual({ redirect: 1 });
    expect(api.calls.length).toBe(0);
  });
});
