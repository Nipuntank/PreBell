import { HttpClient, HttpParams } from '@angular/common/http';
import { inject, Injectable } from '@angular/core';
import { Observable } from 'rxjs';
import { environment } from '../../environments/environment';

/** Thin wrapper over the Go API. Paths start with /api/... */
@Injectable({ providedIn: 'root' })
export class ApiService {
  private http = inject(HttpClient);
  private base = environment.apiBase;

  get<T>(path: string, params?: Record<string, string | number | boolean>): Observable<T> {
    return this.http.get<T>(this.base + path, { params: params ? new HttpParams({ fromObject: params }) : undefined });
  }
  post<T>(path: string, body: unknown): Observable<T> {
    return this.http.post<T>(this.base + path, body);
  }
  put<T>(path: string, body: unknown): Observable<T> {
    return this.http.put<T>(this.base + path, body);
  }
  patch<T>(path: string, body: unknown): Observable<T> {
    return this.http.patch<T>(this.base + path, body);
  }
  delete<T>(path: string): Observable<T> {
    return this.http.delete<T>(this.base + path);
  }
  upload<T>(path: string, form: FormData): Observable<T> {
    return this.http.post<T>(this.base + path, form);
  }
}

/**
 * Extracts the API's {error} message from an HttpErrorResponse.
 * With a `fallback`, that text is used when the API sent no message (instead of the raw HTTP status line).
 *   error: (e) => this.error.set(apiError(e, 'Could not load news'))
 */
export function apiError(e: unknown, fallback?: string): string {
  const err = e as { error?: { error?: unknown }; message?: string } | null | undefined;
  const msg = err?.error?.error;
  if (typeof msg === 'string' && msg) return msg;
  return fallback ?? err?.message ?? 'Something went wrong';
}
