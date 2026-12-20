/** Market data shapes: search, market status, indices, movers, sectors, FII/DII. */
import { Num } from '../../shared/api-types';
import { StarRef } from '../review-list/review-list.types';

export interface SearchResult {
  type: string; // stock | etf | index | sgb | reit | invit | mf
  id?: number;
  symbol?: string;
  schemeCode?: number;
  name: string;
  detail?: string;
  nav?: Num;
}

export interface MarketStatus {
  state: 'open' | 'pre_open' | 'closed' | 'holiday' | 'weekend';
  label: string;
  now: string;
  tradingDay: boolean;
  holidayName?: string;
  closesAt?: string;
  nextOpen: string;
  nextHoliday?: { date: string; description: string; daysAway: number };
}

export interface IndexView {
  code: string; symbol: string; name: string; value: Num; change: Num; changePct: Num; asOf: string | null;
  source: 'live' | 'eod' | 'none';
}

export interface Mover { symbol: string; name: string; close: Num; changePct: Num; high52w?: Num; low52w?: Num }

export interface Sector { sector: string; stocks: number; avgChangePct: Num; advances: number; declines: number }

export interface FiiDii {
  tradeDate: string; fiiBuy: Num; fiiSell: Num; fiiNet: Num; diiBuy: Num; diiSell: Num; diiNet: Num;
}

/** GET /api/instruments/{symbol} (company page header + overview). */
export interface InstrumentDetail {
  instrument: {
    id: number; symbol: string; name: string; kind: string; isin: string | null; series: string | null;
    sector: string | null; industry: string | null; mcapBucket: string | null; isNifty500: boolean; indexCode: string | null;
  };
  stats?: {
    tradeDate: string; close: Num; prevClose: Num; changePct: Num; volume: number | null; deliveryPct: Num;
    high52w: Num; low52w: Num; high52wDate: string | null; low52wDate: string | null; avgVolume20d: number | null;
    return1m: Num; return1y: Num;
  };
  indexStats?: { high52w: number | null; low52w: number | null; return1m: number | null; return1y: number | null; lastClose: number | null; prevClose: number | null };
  lastBar?: { time: string; open?: number; high?: number; low?: number; close: number; volume?: number };
  quote?: { ltp: Num; changePct: Num; changeAbs: Num; quotedAt: string; dayHigh: Num; dayLow: Num };
  star?: StarRef;
}

/** GET /api/instruments/{symbol}/fundamentals (api/internal/httpapi/phase8_company.go). Amounts in ₹ crore. */
export interface Fundamentals {
  annual: {
    fiscalYear: number; revenue: number | null; ebitda: number | null; pat: number | null; eps: number | null;
    totalDebt: number | null; equity: number | null; cfo: number | null; sharesOut: number | null; publishedOn: string | null;
  }[];
  quarterly: { quarterEnd: string; revenue: number | null; pat: number | null; eps: number | null }[];
  shareholding: {
    quarterEnd: string; promoterPct: number | null; pledgedPct: number | null; fiiPct: number | null; diiPct: number | null;
    mfPct: number | null; publicPct: number | null;
  }[];
  corporateActions: {
    kind: string; exDate: string; recordDate: string | null; ratioFrom: number | null; ratioTo: number | null;
    amountPerShare: number | null; description: string | null; upcoming: boolean;
  }[];
  valuation: {
    valDate: string; price: number | null; mcapCr: number | null; pe: number | null; pb: number | null; evEbitda: number | null;
    pe5yMedian: number | null; pb5yMedian: number | null; sectorPeMedian: number | null; sectorPbMedian: number | null;
    fairLow: number | null; fairMid: number | null; fairHigh: number | null;
  } | null;
  dividendsTtm: number | null;
  dividendYield: number | null;
  latestReport: { id: number; title: string | null; signal: string | null; status: string; createdAt: string } | null;
}

/** GET /api/funds/{code}/holdings (latest monthly disclosure). */
export interface FundHoldings {
  asOfMonth: string | null;
  positions: { name: string; symbol: string | null; isin: string | null; weightPct: number; assetType: string; sector: string | null; marketValueCr: number | null }[];
  sectors: { key: string; weightPct: number }[];
  assets: { key: string; weightPct: number }[];
  source: string | null;
}
