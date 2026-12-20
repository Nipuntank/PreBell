import { Component, signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { AppPaginator } from './paginator';

@Component({
  imports: [AppPaginator],
  template: `<app-paginator [page]="page()" [total]="total()" [pages]="pages()" [hasNext]="hasNext()" [shown]="shown()" (pageChange)="page.set($event); emitted.push($event)" />`,
})
class Host {
  page = signal(1);
  total = signal<number | null>(95);
  pages = signal<number | null>(null);
  hasNext = signal(false);
  shown = signal<number | null>(null);
  emitted: number[] = [];
}

function setup() {
  TestBed.configureTestingModule({ imports: [Host] });
  const f = TestBed.createComponent(Host);
  f.detectChanges();
  const el = f.nativeElement as HTMLElement;
  const btn = (label: string) => el.querySelector<HTMLButtonElement>(`button[aria-label="${label}"]`);
  const numbers = () => [...el.querySelectorAll('li.hidden')].map((li) => li.textContent!.trim());
  return { f, el, host: f.componentInstance, btn, numbers };
}

describe('AppPaginator', () => {
  it('renders numbered pages, range text and aria-current for a known total', () => {
    const { el, btn, numbers } = setup();
    expect(el.querySelector('nav')!.getAttribute('aria-label')).toBe('Pagination');
    expect(numbers()).toEqual(['1', '2', '3', '4', '5']);
    expect(el.querySelector('[aria-current="page"]')!.textContent!.trim()).toBe('1');
    expect(el.textContent).toContain('1–20');
    expect(el.textContent).toContain('of 95');
    expect(btn('Previous page')!.disabled).toBeTrue();
    expect(btn('Next page')!.disabled).toBeFalse();
  });

  it('emits pageChange on Next / numbered clicks and disables Next on the last page', () => {
    const { f, el, host, btn } = setup();
    btn('Next page')!.click();
    f.detectChanges();
    expect(host.emitted).toEqual([2]);
    expect(el.textContent).toContain('21–40');
    btn('Page 5')!.click();
    f.detectChanges();
    expect(host.emitted).toEqual([2, 5]);
    expect(el.textContent).toContain('81–95');
    expect(btn('Next page')!.disabled).toBeTrue();
  });

  it('cursor mode: known pages + Next while there is more', () => {
    const { f, el, host, btn, numbers } = setup();
    host.total.set(null);
    host.pages.set(2);
    host.page.set(2);
    host.hasNext.set(true);
    host.shown.set(20);
    f.detectChanges();
    expect(numbers()).toEqual(['1', '2']);
    expect(el.textContent).not.toContain(' of ');
    expect(btn('Next page')!.disabled).toBeFalse();
    host.hasNext.set(false);
    f.detectChanges();
    expect(btn('Next page')!.disabled).toBeTrue();
  });

  it('hides itself when everything fits on one page', () => {
    const { f, el, host } = setup();
    host.total.set(12);
    f.detectChanges();
    expect(el.querySelector('nav')).toBeNull();
    expect(el.querySelector('app-paginator')!.classList).toContain('hidden');
  });
});
