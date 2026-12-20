import { inject, Injectable } from '@angular/core';
import { Observable } from 'rxjs';
import { ApiService } from '../../core/api.service';
import { NewsPicksResponse, P4ImpactDetail, P4Page, P4Scorecard, P4Sources } from './news.types';

/** API calls for the news module: feed, per-instrument news, sources, impact detail, scorecard, news picks. */
@Injectable({ providedIn: 'root' })
export class NewsService {
  private api = inject(ApiService);

  feed(params: Record<string, string>): Observable<P4Page> { return this.api.get('/api/news', params); }
  instrument(symbol: string, params: Record<string, string | number>): Observable<P4Page> {
    return this.api.get(`/api/news/instrument/${encodeURIComponent(symbol)}`, params);
  }
  sources(): Observable<P4Sources> { return this.api.get('/api/news/sources'); }
  impact(id: string | null): Observable<P4ImpactDetail> { return this.api.get(`/api/news/impact/${id}`); }
  scorecard(days: number): Observable<P4Scorecard> { return this.api.get('/api/news/scorecard', { days }); }
  picks(days: number): Observable<NewsPicksResponse> { return this.api.get('/api/news/picks', { days }); }
}
