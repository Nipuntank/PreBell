import { Component, signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { AutoplayClock, autoplayRuns, Carousel, CarouselSlide, PauseReason, wrapIndex } from './carousel';

describe('carousel index logic', () => {
  it('wrapIndex wraps both ways and handles empty lists', () => {
    expect(wrapIndex(0, 10)).toBe(0);
    expect(wrapIndex(10, 10)).toBe(0);
    expect(wrapIndex(11, 10)).toBe(1);
    expect(wrapIndex(-1, 10)).toBe(9);
    expect(wrapIndex(-11, 10)).toBe(9);
    expect(wrapIndex(3, 0)).toBe(0);
  });

  it('autoplay runs only when on, with 2+ slides and nothing holding it', () => {
    const none = new Set<PauseReason>();
    expect(autoplayRuns(true, 10, none)).toBeTrue();
    expect(autoplayRuns(false, 10, none)).toBeFalse();
    expect(autoplayRuns(true, 1, none)).toBeFalse();
    expect(autoplayRuns(true, 10, new Set<PauseReason>(['hover']))).toBeFalse();
    expect(autoplayRuns(true, 10, new Set<PauseReason>(['hidden', 'focus']))).toBeFalse();
  });
});

describe('AutoplayClock', () => {
  beforeEach(() => { jasmine.clock().install(); jasmine.clock().mockDate(new Date(2026, 11, 4)); });
  afterEach(() => jasmine.clock().uninstall());

  it('fires after the interval and resumes from where it paused', () => {
    const fire = jasmine.createSpy('fire');
    const c = new AutoplayClock(fire, 6000);
    c.resume();
    jasmine.clock().tick(4000);
    c.pause();
    jasmine.clock().tick(60_000); // paused: nothing happens
    expect(fire).not.toHaveBeenCalled();
    c.resume();
    jasmine.clock().tick(1999);
    expect(fire).not.toHaveBeenCalled();
    jasmine.clock().tick(1);
    expect(fire).toHaveBeenCalledTimes(1);
    expect(c.running).toBeFalse();
  });

  it('reset starts the next interval from zero', () => {
    const fire = jasmine.createSpy('fire');
    const c = new AutoplayClock(fire, 6000);
    c.resume();
    jasmine.clock().tick(5000);
    c.reset();
    c.resume();
    jasmine.clock().tick(5999);
    expect(fire).not.toHaveBeenCalled();
    jasmine.clock().tick(1);
    expect(fire).toHaveBeenCalledTimes(1);
  });
});

@Component({
  imports: [Carousel, CarouselSlide],
  template: `
    <app-carousel [items]="items" [(index)]="i" [interval]="1000" ariaLabel="Test">
      <ng-template appCarouselSlide [appCarouselSlideOf]="items" let-it><p class="s">{{ it }}</p></ng-template>
    </app-carousel>
  `,
})
class Host {
  items = ['a', 'b', 'c'];
  i = signal(0);
}

describe('Carousel component', () => {
  beforeEach(() => { jasmine.clock().install(); jasmine.clock().mockDate(new Date(2026, 11, 4)); });
  afterEach(() => jasmine.clock().uninstall());

  function setup() {
    const f = TestBed.createComponent(Host);
    f.detectChanges();
    const car = f.debugElement.children[0].componentInstance as Carousel<string>;
    return { f, car, host: f.componentInstance, el: f.nativeElement as HTMLElement };
  }

  it('labels slides "n of N", wraps with next/prev and auto-advances', () => {
    const { f, car, host, el } = setup();
    const slides = el.querySelectorAll('[aria-roledescription="slide"]');
    expect(slides.length).toBe(3);
    expect(slides[2].getAttribute('aria-label')).toBe('3 of 3');
    expect(el.querySelector('app-carousel')!.getAttribute('aria-roledescription')).toBe('carousel');

    car.prev();
    f.detectChanges();
    expect(host.i()).toBe(2);
    car.next();
    f.detectChanges();
    expect(host.i()).toBe(0);

    if (!car.playing()) return; // reduced motion on this machine: no autoplay
    jasmine.clock().tick(1000);
    f.detectChanges();
    expect(host.i()).toBe(1);
  });

  it('pauses while hovered and continues after', () => {
    const { f, car, host } = setup();
    if (!car.playing()) return;
    jasmine.clock().tick(600);
    car.hold('hover');
    f.detectChanges();
    expect(car.running()).toBeFalse();
    jasmine.clock().tick(5000);
    f.detectChanges();
    expect(host.i()).toBe(0);
    car.release('hover');
    f.detectChanges();
    jasmine.clock().tick(399);
    f.detectChanges();
    expect(host.i()).toBe(0);
    jasmine.clock().tick(1);
    f.detectChanges();
    expect(host.i()).toBe(1);
  });

  it('the pause button stops autoplay', () => {
    const { f, car, host } = setup();
    const before = car.playing();
    car.toggleAutoplay();
    f.detectChanges();
    expect(car.playing()).toBe(!before);
    if (car.playing()) return;
    jasmine.clock().tick(10_000);
    f.detectChanges();
    expect(host.i()).toBe(0);
  });
});
