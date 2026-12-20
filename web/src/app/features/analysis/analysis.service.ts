import { inject, Injectable } from '@angular/core';
import { Observable } from 'rxjs';
import { ApiService } from '../../core/api.service';
import {
  AnalysisOverview, CostResult, DividendResult, Exposure, FieldsResp, OverlapMatrix, Prefs, RebalanceResp, RiskResp,
  SavedScreen, ScreenFilter, ScreenRow, SIPRow, Target, Warning,
} from './analysis.types';

/** API calls for the analysis module (analysis overview, rebalance, screener). */

@Injectable({ providedIn: 'root' })
export class AnalysisService {
  private api = inject(ApiService);

  overview(): Observable<AnalysisOverview> { return this.api.get('/api/analysis/overview'); }
  exposure(): Observable<{ exposure: Exposure; funds: { schemeCode: number; name: string; value: number; lines: number; portfolioAsOf: string }[] }> {
    return this.api.get('/api/analysis/exposure');
  }
  overlap(): Observable<{ overlap: OverlapMatrix; warnAbovePct: number }> { return this.api.get('/api/analysis/overlap'); }
  risk(window: string): Observable<RiskResp> { return this.api.get('/api/analysis/risk', { window }); }
  warnings(): Observable<{ warnings: Warning[]; prefs: Prefs }> { return this.api.get('/api/analysis/warnings'); }
  cost(): Observable<CostResult> { return this.api.get('/api/analysis/cost'); }
  sips(): Observable<{ sips: SIPRow[]; graceDays: number }> { return this.api.get('/api/analysis/sips'); }
  dividends(): Observable<DividendResult> { return this.api.get('/api/analysis/dividends'); }
  settings(): Observable<{ prefs: Prefs; defaults: Prefs }> { return this.api.get('/api/analysis/settings'); }
  saveSettings(p: Prefs): Observable<{ prefs: Prefs }> { return this.api.put('/api/analysis/settings', p); }
  backfill(): Observable<{ written: number }> { return this.api.post('/api/analysis/snapshots/backfill?window=3y', {}); }

  rebalance(newMoney = 0): Observable<RebalanceResp> {
    return this.api.get('/api/analysis/rebalance', newMoney > 0 ? { newMoney } : undefined);
  }
  saveTargets(targets: Target[]): Observable<RebalanceResp> { return this.api.put('/api/analysis/rebalance/targets', { targets }); }

  fields(): Observable<FieldsResp> { return this.api.get('/api/screener/fields'); }
  run(body: { filters: ScreenFilter[]; universe: string; sort: string; limit: number }): Observable<{ rows: ScreenRow[]; total: number; disclaimer: string }> {
    return this.api.post('/api/screener/run', body);
  }
  saved(): Observable<{ screens: SavedScreen[] }> { return this.api.get('/api/screener/saved'); }
  createSaved(b: Partial<SavedScreen>): Observable<SavedScreen> { return this.api.post('/api/screener/saved', b); }
  updateSaved(id: number, b: Partial<SavedScreen>): Observable<SavedScreen> { return this.api.put(`/api/screener/saved/${id}`, b); }
  deleteSaved(id: number) { return this.api.delete(`/api/screener/saved/${id}`); }
}
