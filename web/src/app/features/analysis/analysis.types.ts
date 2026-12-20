/** Deep-analysis shapes: exposure, overlap, risk, cost, SIPs, dividends, rebalance, screener. */

export interface Bucket { key: string; label: string; value: number; pct: number }
export interface ExposureRow {
  key: string; name: string; symbol?: string; instrumentId?: number; sector: string; mcap: string;
  direct: number; viaFunds: number; total: number; pct: number; sources: { name: string; value: number }[];
}
export interface Exposure {
  total: number; equityTotal: number; fundValue: number; lookedThrough: number; coveragePct: number;
  stocks: ExposureRow[]; sectors: Bucket[]; mcap: Bucket[]; assetTypes: Bucket[]; missingFunds: string[];
}
export interface Warning { kind: string; severity: 'high' | 'medium' | 'info'; title: string; detail: string; pct: number; limit: number }
export interface Drawdown { maxPct: number; peakDate: string; troughDate: string; recovered: boolean }
export interface RiskMetrics {
  from: string; to: string; days: number; volatilityPct: number | null; beta: number | null; betaDays: number;
  maxDrawdown: Drawdown; sharpe: number | null; riskFreePct: number; returnPct: number | null; cagrPct: number | null;
  benchVolatilityPct: number | null; benchReturnPct: number | null; benchMaxDrawdownPct: number | null; note?: string;
}
export interface Prefs { stockMaxPct: number; sectorMaxPct: number; fundOverlapPct: number; riskFreePct: number; driftPct: number }
export interface CommonStock { key: string; name: string; weightA: number; weightB: number; min: number }
export interface OverlapPair { schemeA: number; schemeB: number; overlapPct: number; commonCount: number; top: CommonStock[] }
export interface OverlapFund { schemeCode: number; name: string; value: number; hasData: boolean; asOf?: string }
export interface OverlapMatrix { funds: OverlapFund[]; matrix: (number | null)[][]; pairs: OverlapPair[] }

export interface AnalysisOverview {
  asOf: string;
  exposure: {
    total: number; equityTotal: number; coveragePct: number; fundValue: number; topStocks: ExposureRow[];
    sectors: Bucket[]; mcap: Bucket[]; assetTypes: Bucket[]; missingFunds: string[]; stockCount: number;
  };
  overlap: { funds: number; maxPair: OverlapPair | null };
  risk: RiskMetrics;
  warnings: Warning[];
  cost: { regularFunds: number; yearlyExtra: number; tenYearExtra: number };
  sips: { count: number; missed: number };
  dividends: { received: number; upcoming: number; recorded: number };
  prefs: Prefs;
}

export interface Scheme { schemeCode: number; name: string; amc: string; plan: string; option: string; ter: number | null; active: boolean }
export interface CostRow {
  schemeCode: number; name: string; value: number; regularTer: number | null; direct: Scheme | null;
  terGap: number | null; yearlyExtra: number | null; tenYearExtra: number | null; note?: string;
}
export interface CostResult {
  rows: CostRow[]; yearlyExtra: number; tenYearExtra: number; directCount: number; growthPct: number;
  funds: { schemeCode: number; name: string; plan: string; ter: number | null; value: number; yearlyCost: number | null }[];
}
export interface SIPRow {
  schemeCode: number; name: string; accountId: number; accountLabel: string; day: number; amount: number;
  first: string; last: string; expected: number; actual: number; missed: string[]; nextDue?: string;
  status: 'active' | 'missed_recent' | 'stopped'; totalInvested: number;
}
export interface DividendRow {
  instrumentId: number; symbol: string; name: string; exDate: string; perShare: number; qty: number; amount: number;
  upcoming: boolean; estimated: boolean;
}
export interface DividendResult { rows: DividendRow[]; received: number; upcoming: number; recordedTxns: number; from: string; note?: string }
export interface RiskResp {
  window: string; metrics: RiskMetrics; values: { date: string; value: number }[];
  growth: { date: string; value: number }[]; benchmark: { date: string; value: number }[];
}

export interface Target { bucket: string; targetPct: number }
export interface RebalanceRow {
  bucket: string; label: string; targetPct: number; actualPct: number; driftPct: number; actual: number;
  targetValue: number; action: 'add' | 'trim' | 'ok'; amount: number; addNew: number; outOfBand: boolean;
}
export interface RebalanceResp {
  targets: Target[]; bandPct: number; buckets: { key: string; label: string }[];
  result: { total: number; newMoney: number; rows: RebalanceRow[]; maxDrift: number; note?: string };
}

export interface ScreenFilter { field: string; op: string; value: unknown }
export interface ScreenField { key: string; label: string; kind: 'number' | 'text' | 'bool'; unit?: string; help?: string; options?: string[] }
export interface ScreenRow {
  instrumentId: number; symbol: string | null; name: string; sector: string; mcapBucket: string | null; isNifty500: boolean;
  price: number | null; changePct: number | null; return1m: number | null; return1y: number | null; high52w: number | null;
  offHighPct: number | null; mcapCr: number | null; pe: number | null; pb: number | null; roe: number | null; roce: number | null;
  de: number | null; score: number | null; signal: string | null;
}
export interface SavedScreen {
  id: number; name: string; filters: ScreenFilter[]; universe: string; sort: string; alertsEnabled: boolean;
  lastMatches: number; lastRunAt: string | null; createdAt: string;
}
export interface FieldsResp { fields: ScreenField[]; sectors: string[]; coverage: Record<string, number>; disclaimer: string; hasValuation: boolean }
