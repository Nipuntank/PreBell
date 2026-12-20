import { adviceToneOf } from './news.types';

describe('adviceToneOf', () => {
  it('colours actions and buy verdicts like the Telegram card', () => {
    expect(adviceToneOf('ADD ON DIPS')).toBe('gain');
    expect(adviceToneOf('CONSIDER BUYING')).toBe('gain');
    expect(adviceToneOf('Yes, looks attractive')).toBe('gain');
    expect(adviceToneOf('REVIEW / REDUCE')).toBe('loss');
    expect(adviceToneOf('AVOID FOR NOW')).toBe('loss');
    expect(adviceToneOf('Not now')).toBe('loss');
    expect(adviceToneOf('HOLD')).toBe('warn');
    expect(adviceToneOf('WAIT & WATCH')).toBe('warn');
    expect(adviceToneOf('BOOK PARTIAL PROFIT')).toBe('warn');
    expect(adviceToneOf(null)).toBe('warn');
  });
});
