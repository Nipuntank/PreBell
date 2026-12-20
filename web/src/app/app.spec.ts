import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';
import { ConfirmationService, MessageService } from 'primeng/api';
import { App } from './app';

describe('App', () => {
  it('creates', async () => {
    await TestBed.configureTestingModule({ imports: [App], providers: [provideRouter([]), MessageService, ConfirmationService] }).compileComponents();
    expect(TestBed.createComponent(App).componentInstance).toBeTruthy();
  });
});
