import { inject, Injectable } from '@angular/core';
import { Observable } from 'rxjs';
import { ApiService } from '../../core/api.service';
import {
  Account, Asset, BrokerState, HoldingDetail, HoldingsResp, ImportJob, InstrumentHit, Overview, SchemeHit, Txn,
} from './portfolio.types';

const P = '/api/portfolio';

/** Typed calls to the Phase 2 portfolio API (via the shared ApiService). */
@Injectable({ providedIn: 'root' })
export class PortfolioService {
  private api = inject(ApiService);

  overview(): Observable<Overview> { return this.api.get(`${P}/overview`); }
  holdings(type?: 'stock' | 'mf'): Observable<HoldingsResp> { return this.api.get(`${P}/holdings`, type ? { type } : undefined); }
  mutualFunds(): Observable<HoldingsResp> { return this.api.get(`${P}/mf`); }
  holding(id: number): Observable<HoldingDetail> { return this.api.get(`${P}/holdings/${id}`); }
  updateHolding(id: number, body: { qty: string; avgCost: string }) { return this.api.put(`${P}/holdings/${id}`, body); }
  deleteHolding(id: number) { return this.api.delete<{ deleted: boolean; txnsDeleted: number }>(`${P}/holdings/${id}`); }
  quick(body: Record<string, unknown>) { return this.api.post(`${P}/holdings/quick`, body); }
  /** Phase 6: convert a quick-entry holding to dated buys (quantities must add up to the holding's). */
  addBuyDates(id: number, buys: { date: string; qty: string; price: string; charges?: string }[]) {
    return this.api.post<{ holding: unknown; txns: unknown[] }>(`${P}/holdings/${id}/add-buy-dates`, { buys });
  }

  lookup(q: string, type?: 'stock' | 'mf'): Observable<{ instruments: InstrumentHit[]; schemes: SchemeHit[] }> {
    return this.api.get(`${P}/lookup`, type ? { q, type } : { q });
  }

  txns(params: Record<string, string | number> = {}): Observable<Txn[]> { return this.api.get(`${P}/txns`, params); }
  addTxn(body: Record<string, unknown>) { return this.api.post(`${P}/txns`, body); }
  updateTxn(id: number, body: Record<string, unknown>) { return this.api.put(`${P}/txns/${id}`, body); }
  deleteTxn(id: number) { return this.api.delete(`${P}/txns/${id}`); }
  sip(body: Record<string, unknown>) { return this.api.post<Record<string, unknown>>(`${P}/mf/sip`, body); }

  accounts(): Observable<Account[]> { return this.api.get(`${P}/accounts`); }
  createAccount(body: Record<string, unknown>) { return this.api.post<Account>(`${P}/accounts`, body); }
  updateAccount(id: number, body: Record<string, unknown>) { return this.api.put<Account>(`${P}/accounts/${id}`, body); }
  deleteAccount(id: number) {
    return this.api.delete<{ deleted: boolean; label: string; holdingsDeleted: number; txnsDeleted: number }>(`${P}/accounts/${id}`);
  }

  assets(): Observable<{ assets: Asset[]; metalRatesPerGram: Record<string, string>; metalRateDates: Record<string, string> }> {
    return this.api.get(`${P}/assets`);
  }
  createAsset(body: Record<string, unknown>) { return this.api.post<Asset>(`${P}/assets`, body); }
  updateAsset(id: number, body: Record<string, unknown>) { return this.api.put<Asset>(`${P}/assets/${id}`, body); }
  deleteAsset(id: number) { return this.api.delete(`${P}/assets/${id}`); }

  upload(form: FormData) { return this.api.upload<{ id: number; status: string }>(`${P}/imports`, form); }
  imports(): Observable<ImportJob[]> { return this.api.get(`${P}/imports`); }
  importJob(id: number): Observable<ImportJob> { return this.api.get(`${P}/imports/${id}`); }
  /** schemes: rowId → AMFI scheme code picked for a fund the statement names without an ISIN. */
  commitImport(id: number, body: { overrides: Record<string, string>; skipRows: string[]; removeMissing: boolean; schemes?: Record<string, number> }) {
    return this.api.post<{ summary: Record<string, unknown> }>(`${P}/imports/${id}/commit`, body);
  }
  cancelImport(id: number) { return this.api.post(`${P}/imports/${id}/cancel`, {}); }

  brokers(): Observable<BrokerState[]> { return this.api.get(`${P}/brokers`); }
  brokerConnect(b: string) { return this.api.post<{ authUrl: string; state: string }>(`${P}/brokers/${b}/connect`, {}); }
  brokerCallback(b: string, body: Record<string, string>) { return this.api.post(`${P}/brokers/${b}/callback`, body); }
  brokerSync(b: string) { return this.api.post<{ importId: number; rows: number }>(`${P}/brokers/${b}/sync`, {}); }
  brokerDisconnect(b: string) { return this.api.delete(`${P}/brokers/${b}`); }
}
