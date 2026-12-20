import { inject, Injectable } from '@angular/core';
import { Observable } from 'rxjs';
import { ApiService } from '../../core/api.service';
import { ReportSummary, WeeklyItem, WeeklyListItem } from './reports.types';

/** API calls for the reports module ("Should I invest?" reports + the weekly report). */
@Injectable({ providedIn: 'root' })
export class ReportsService {
  private api = inject(ApiService);

  list(): Observable<{ reports: ReportSummary[] }> { return this.api.get('/api/reports'); }
  get(id: string | null): Observable<{ report: ReportSummary }> { return this.api.get(`/api/reports/${id}`); }
  create(symbol: string): Observable<{ report: ReportSummary }> { return this.api.post('/api/reports', { symbol }); }

  weeklyList(): Observable<{ reports: WeeklyListItem[] }> { return this.api.get('/api/weekly-reports'); }
  weekly(date: string): Observable<{ date: string; items: WeeklyItem[] }> { return this.api.get(`/api/weekly-reports/${date}`); }
  generateWeekly(): Observable<{ date: string }> { return this.api.post('/api/weekly-reports/generate', {}); }
}
