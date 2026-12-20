import { inject, Injectable } from '@angular/core';
import { Observable } from 'rxjs';
import { ApiService } from '../../core/api.service';
import { AuditPage } from './audit.types';

/** Activity log API: GET /api/audit (cursor paged, newest first, only the signed-in user's rows). */
@Injectable({ providedIn: 'root' })
export class AuditService {
  private api = inject(ApiService);

  list(params: Record<string, string>): Observable<AuditPage> { return this.api.get('/api/audit', params); }
}
