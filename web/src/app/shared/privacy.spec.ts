import { Component } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { isToggleShortcut, PRIVACY_KEY, PrivacyService } from '../core/privacy.service';
import { InrPipe, NumPipe, PctPipe } from './format.pipes';
import { MASK_MONEY, MASK_QTY, MASK_RETURN_PCT, MaskPipe, maskProse, maskReport, maskValue, PrivacyToggle } from './privacy';

describe('maskValue / maskProse / maskReport', () => {
  it('passes values through while shown', () => {
    expect(maskValue('₹1,23,456', false)).toBe('₹1,23,456');
    expect(maskValue('12', false, 'qty')).toBe('12');
  });

  it('masks money and quantities while hidden, keeps missing values', () => {
    expect(maskValue('₹1,23,456', true)).toBe(MASK_MONEY);
    expect(maskValue('12.5', true, 'qty')).toBe(MASK_QTY);
    expect(maskValue('Connected', true, 'text')).toBe('••••');
    expect(maskValue('—', true)).toBe('—');
    expect(maskValue(null, true)).toBe('');
  });

  it('return % follows MASK_RETURN_PCT (visible by default, Groww-style)', () => {
    expect(maskValue('+12.34%', true, 'pct')).toBe(MASK_RETURN_PCT ? '••%' : '+12.34%');
  });

  it('prose: masks ₹ amounts and share counts, keeps words and per-share figures', () => {
    expect(maskProse('Holdings ₹4,56,789 (+₹1,234, +0.50% this week).')).toBe(`Holdings ${MASK_MONEY} (+${MASK_MONEY}, +0.50% this week).`);
    expect(maskProse('Dividend ₹12.50/share (≈ ₹250 for you)')).toBe(`Dividend ₹12.50/share (≈ ${MASK_MONEY} for you)`);
    expect(maskProse('on your 20 shares, Rs. 5 lakh')).toBe(`on your ${MASK_QTY} shares, ${MASK_MONEY}`);
    expect(maskProse('Ends at ₹1,234.')).toBe(`Ends at ${MASK_MONEY}.`);
  });

  it('report: masks only sections under a personal heading', () => {
    const md = '# X\nPrice ₹2,450\n## 10. Fit with my portfolio\nYou hold 20 shares worth ₹49,000\n### Detail\n₹10\n## 11. Verdict\nBuy below ₹2,400';
    const out = maskReport(md).split('\n');
    expect(out[1]).toBe('Price ₹2,450');
    expect(out[3]).toBe(`You hold ${MASK_QTY} shares worth ${MASK_MONEY}`);
    expect(out[5]).toBe(MASK_MONEY);
    expect(out[7]).toBe('Buy below ₹2,400');
  });
});

describe('isToggleShortcut', () => {
  const ev = (o: Partial<KeyboardEvent> & { target?: unknown }) =>
    ({ key: 'H', shiftKey: true, ctrlKey: false, metaKey: false, altKey: false, repeat: false, target: document.body, ...o }) as KeyboardEvent;
  it('Shift+H outside fields only', () => {
    expect(isToggleShortcut(ev({}))).toBeTrue();
    expect(isToggleShortcut(ev({ shiftKey: false, key: 'h' }))).toBeFalse();
    expect(isToggleShortcut(ev({ ctrlKey: true }))).toBeFalse();
    expect(isToggleShortcut(ev({ target: document.createElement('input') }))).toBeFalse();
  });
});

@Component({
  imports: [InrPipe, NumPipe, PctPipe, MaskPipe, PrivacyToggle],
  template: `<app-privacy-toggle /><span id="v">{{ 123456 | inr:0 | mask }}</span><span id="q">{{ 20 | num | mask:'qty' }}</span><span id="p">{{ 12.5 | pct | mask:'pct' }}</span>`,
})
class Host {}

describe('PrivacyService + mask pipe + toggle', () => {
  beforeEach(() => localStorage.removeItem(PRIVACY_KEY));
  afterEach(() => {
    localStorage.removeItem(PRIVACY_KEY);
    document.documentElement.classList.remove('values-hidden', 'privacy-anim');
  });

  it('defaults to shown, toggles instantly and persists', () => {
    TestBed.configureTestingModule({ imports: [Host] });
    const f = TestBed.createComponent(Host);
    f.detectChanges();
    const el = f.nativeElement as HTMLElement;
    const text = (id: string) => el.querySelector('#' + id)!.textContent;
    const btn = el.querySelector('button')!;
    const svc = TestBed.inject(PrivacyService);

    expect(svc.hidden()).toBeFalse();
    expect(text('v')).toBe('₹1,23,456');
    expect(text('q')).toBe('20');
    expect(btn.getAttribute('aria-pressed')).toBe('false');
    expect(btn.getAttribute('aria-label')).toBe('Hide values');

    btn.click();
    f.detectChanges();
    expect(svc.hidden()).toBeTrue();
    expect(text('v')).toBe(MASK_MONEY);
    expect(text('q')).toBe(MASK_QTY);
    expect(text('p')).toBe(MASK_RETURN_PCT ? '••%' : '+12.50%');
    expect(btn.getAttribute('aria-pressed')).toBe('true');
    expect(btn.getAttribute('aria-label')).toBe('Show values');
    expect(btn.querySelector('i')!.classList).toContain('pi-eye-slash');
    expect(localStorage.getItem(PRIVACY_KEY)).toBe('1');
    expect(document.documentElement.classList).toContain('values-hidden');

    svc.toggle();
    f.detectChanges();
    expect(text('v')).toBe('₹1,23,456');
    expect(localStorage.getItem(PRIVACY_KEY)).toBe('0');
    expect(document.documentElement.classList).not.toContain('values-hidden');
  });

  it('reads the saved choice on start', () => {
    localStorage.setItem(PRIVACY_KEY, '1');
    TestBed.configureTestingModule({});
    expect(TestBed.inject(PrivacyService).hidden()).toBeTrue();
  });
});
