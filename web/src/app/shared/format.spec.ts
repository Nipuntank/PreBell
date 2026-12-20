import { changeArrow, changeClass, fmtChange, fmtCrore, fmtFixed, fmtInr, fmtNum, fmtPct, fmtRupees, fmtSigned, plusSign, timeAgo, toNum } from './format';
import { directionArrow, directionTone, signalLabel, signalTone, TONE_PILL } from './tone';

describe('format helpers', () => {
  it('toNum parses numbers and numeric strings', () => {
    expect(toNum('12.5')).toBe(12.5);
    expect(toNum(3)).toBe(3);
    expect(toNum('')).toBeNull();
    expect(toNum('x')).toBeNull();
    expect(toNum(null)).toBeNull();
    expect(toNum(Infinity)).toBeNull();
  });

  it('money and numbers use Indian grouping', () => {
    expect(fmtInr(123456.7)).toBe('₹1,23,456.70');
    expect(fmtInr('123456.7', 0)).toBe('₹1,23,457');
    expect(fmtInr(null)).toBe('—');
    expect(fmtRupees(1234.5)).toBe('₹1,234.5');
    expect(fmtRupees(12.34567, 4)).toBe('₹12.3457');
    expect(fmtNum(1234567.891)).toBe('12,34,567.89');
    expect(fmtNum(1234.6, 0)).toBe('1,235');
    expect(fmtSigned(1500)).toBe('+1,500');
    expect(fmtSigned(-2.5)).toBe('-2.5');
    expect(fmtSigned(undefined)).toBe('—');
  });

  it('percentages and changes', () => {
    expect(fmtPct(1.234)).toBe('+1.23%');
    expect(fmtPct(-0.5)).toBe('-0.50%');
    expect(fmtPct(2, false, 1)).toBe('2.0%');
    expect(fmtPct('')).toBe('—');
    expect(fmtChange(1.234)).toBe('▲ +1.23%');
    expect(fmtChange(-4.56, 1)).toBe('▼ -4.6%');
    expect(fmtChange(0)).toBe('0.00%');
    expect(fmtChange(null)).toBe('—');
    expect(fmtFixed(3.14159)).toBe('3.1');
    expect(fmtFixed(null)).toBe('—');
  });

  it('crore', () => {
    expect(fmtCrore(479315)).toBe('₹4.79 lakh cr');
    expect(fmtCrore(12345)).toBe('₹12,345 cr');
    expect(fmtCrore(null)).toBe('—');
  });

  it('sign, arrow and gain/loss class', () => {
    expect(plusSign(1)).toBe('+');
    expect(plusSign(0)).toBe('');
    expect(plusSign('-1')).toBe('');
    expect(changeArrow(2)).toBe('▲');
    expect(changeArrow('-2')).toBe('▼');
    expect(changeArrow(0)).toBe('');
    expect(changeClass(0.1)).toBe('text-gain');
    expect(changeClass(-0.1)).toBe('text-loss');
    expect(changeClass(null)).toBe('');
  });

  it('timeAgo', () => {
    const now = Date.parse('2026-12-04T12:00:00Z');
    expect(timeAgo('2026-12-04T11:59:30Z', now)).toBe('just now');
    expect(timeAgo('2026-12-04T11:55:00Z', now)).toBe('5 min ago');
    expect(timeAgo('2026-12-04T09:00:00Z', now)).toBe('3 h ago');
    expect(timeAgo('2026-12-02T12:00:00Z', now)).toBe('2 d ago');
    expect(timeAgo('2026-11-01T12:00:00Z', now)).toBe('1 Nov');
    expect(timeAgo(null, now)).toBe('');
    expect(timeAgo('garbage', now)).toBe('');
  });
});

describe('tone helpers', () => {
  it('directions', () => {
    expect(directionTone('positive')).toBe(TONE_PILL.gain);
    expect(directionTone('negative')).toBe(TONE_PILL.loss);
    expect(directionTone('mixed')).toBe(TONE_PILL.warn);
    expect(directionTone('neutral')).toBe(TONE_PILL.neutral);
    expect(directionArrow('positive')).toBe('▲');
    expect(directionArrow('mixed')).toBe('◆');
  });

  it('signals', () => {
    expect(signalTone('buy')).toBe(TONE_PILL.gain);
    expect(signalTone('Accumulate')).toBe(TONE_PILL.gain);
    expect(signalTone('hold')).toBe(TONE_PILL.warn);
    expect(signalTone('Review')).toBe(TONE_PILL.warn);
    expect(signalTone('Consider exit')).toBe(TONE_PILL.loss);
    expect(signalTone(null)).toBe(TONE_PILL.muted);
    expect(signalLabel('buy')).toBe('Buy');
    expect(signalLabel(null)).toBe('—');
  });
});
