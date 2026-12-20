import { inject, Injectable } from '@angular/core';
import { Observable } from 'rxjs';
import { ApiService } from '../../core/api.service';
import { ReviewResponse, StarRef } from './review-list.types';

/** API calls for the review list: the list itself and starred items (star / edit target + note / unstar). */
@Injectable({ providedIn: 'root' })
export class ReviewListService {
  private api = inject(ApiService);

  review(): Observable<ReviewResponse> { return this.api.get('/api/review'); }
  addStar(body: Record<string, unknown>): Observable<StarRef> { return this.api.post('/api/stars', body); }
  updateStar(id: number, body: { targetPrice: string | null; note: string | null }): Observable<StarRef> {
    return this.api.patch(`/api/stars/${id}`, body);
  }
  removeStar(id: number) { return this.api.delete(`/api/stars/${id}`); }
}
