/** API shapes for /api/portfolio/*. Decimals arrive as strings (exact); format with the shared pipes. */
export type Dec = string;

export interface Totals {
  invested: Dec;
  value: Dec;
  pnl: Dec;
  pnlPct: Dec | null;
  dayChange: Dec;
  dayChangePct: Dec | null;
  realisedPnl: Dec;
  unrealisedPnl: Dec;
}

export interface MFInfo {
  amc: string | null;
  category: string | null;
  plan: string | null;
  optionType: string | null;
  expenseRatio: Dec | null;
  navDate: string | null;
}

export interface Holding {
  id: number;
  accountId: number;
  accountLabel: string;
  accountProvider: string;
  assetType: string; // stock | etf | sgb | reit | invit | mf
  assetClass: string;
  instrumentId: number | null;
  schemeCode: number | null;
  symbol: string | null;
  name: string;
  isin: string | null;
  sector: string | null;
  mcapBucket: string | null;
  qty: Dec;
  avgCost: Dec;
  ltp: Dec | null;
  priceAsOf: string | null;
  priceSource: string;
  invested: Dec;
  value: Dec;
  pnl: Dec;
  pnlPct: Dec | null;
  dayChange: Dec | null;
  dayChangePct: Dec | null;
  priceMissing: boolean;
  weight: Dec;
  realisedPnl: Dec;
  entryMode: string;
  asOf: string;
  txnCount: number;
  xirr: number | null;
  xirrHint?: string;
  equityTaxed: boolean;
  mf?: MFInfo;
}

export interface HoldingsResp {
  holdings: Holding[];
  totals: Totals;
}

export interface Slice {
  key: string;
  label: string;
  value: Dec;
  pct: Dec;
}

export interface Overview {
  asOf: string;
  totals: Totals;
  byType: Record<string, Totals>;
  xirr: number | null;
  xirrCoveragePct: Dec;
  xirrNote?: string;
  allocation: Record<'assetClass' | 'sector' | 'mcap' | 'holding', Slice[]>;
  benchmark: {
    index: string;
    since: string;
    invested: Dec;
    portfolioValue: Dec;
    portfolioXirr: number | null;
    indexValue: Dec;
    indexXirr: number | null;
  } | null;
  counts: Record<string, number>;
  movers: Holding[];
}

export interface Txn {
  id: number;
  accountId: number;
  instrumentId: number | null;
  schemeCode: number | null;
  txnDate: string;
  kind: string;
  qty: Dec;
  price: Dec | null;
  charges: Dec;
  amount: Dec | null;
  source: string;
  note: string | null;
  accountLabel?: string;
  symbol?: string;
  name?: string;
}

export interface Lot {
  buyDate: string;
  buyTxnId: number | null;
  qty: Dec;
  costPerUnit: Dec;
  cost: Dec;
  value: Dec | null;
  pnl: Dec | null;
  holdingDays: number;
  term: 'short' | 'long' | 'slab';
  longTermFrom: string | null;
  bonus: boolean;
}

export interface HoldingDetail {
  holding: Holding | null;
  raw: { id: number; accountId: number; qty: Dec; avgCost: Dec; entryMode: string; realisedPnl: Dec; instrumentId: number | null; schemeCode: number | null };
  lots: Lot[];
  txns: Txn[];
  xirrHint: string;
}

export interface Account {
  id: number;
  kind: string;
  provider: string;
  label: string;
  externalRefMasked: string | null;
  holdingCount: number;
  txnCount: number;
}

export interface InstrumentHit {
  id: number;
  isin: string | null;
  nseSymbol: string | null;
  name: string;
  kind: string;
  sector: string | null;
}

export interface SchemeHit {
  schemeCode: number;
  isinGrowth: string | null;
  name: string;
  amc: string | null;
  category: string | null;
  plan: string | null;
  optionType: string | null;
  latestNav: Dec | null;
  latestNavDate: string | null;
}

/** One typeahead pick: a stock/ETF or a mutual fund. */
export interface SecurityPick {
  type: 'instrument' | 'scheme';
  id: number;
  label: string;
  sub: string;
}

export interface Asset {
  id: number;
  kind: string;
  label: string;
  qty: Dec | null;
  purity: string | null;
  enteredValue: Dec | null;
  asOf: string;
  meta: Record<string, unknown>;
  value: Dec;
  invested: Dec;
  pnl: Dec;
  pnlPct: Dec | null;
  method: string;
  ratePerGram?: Dec;
  assetClass: string;
}

export interface PreviewRow {
  rowId: string;
  accountKey: string;
  assetType: string;
  isin: string | null;
  symbol: string | null;
  name: string;
  instrumentId: number | null;
  schemeCode: number | null;
  qty: Dec;
  avgCost: Dec | null;
  costTotal: Dec | null;
  price: Dec | null;
  value: Dec | null;
  txns: unknown[];
  txnsComplete: boolean;
  /** Funds named without ISIN (Groww MF statement): the statement's AMC / sub-category, the scheme the
   *  name matched (score 0–1) and the top candidates for the fund picker. */
  amc?: string | null;
  category?: string | null;
  schemeName?: string | null;
  matchScore?: number | null;
  candidates?: SchemeCandidate[];
  picked?: boolean;
  status: 'new' | 'changed' | 'duplicate' | 'review' | 'unmatched';
  mode: 'txns' | 'holding';
  newTxns?: number;
  costUnknown?: boolean;
  existing?: { holdingId: number; qty: Dec; avgCost: Dec; entryMode: string; txnCount: number };
  note?: string;
}

export interface SchemeCandidate {
  schemeCode: number;
  name: string;
  amc: string | null;
  category: string | null;
  plan: string | null;
  optionType: string | null;
  nav: Dec | null;
  score: number;
}

export interface Preview {
  source: string;
  fileType: string;
  statementDate: string | null;
  accounts: { key: string; kind: string; provider: string; label: string; externalRefMasked: string | null; existingAccountId?: number }[];
  rows: PreviewRow[];
  warnings: string[];
  counts: Record<string, number>;
  missing?: { holdingId: number; accountKey: string; name: string; qty: Dec }[];
}

export interface ImportJob {
  id: number;
  source: string;
  status: 'uploaded' | 'parsing' | 'preview_ready' | 'committed' | 'failed' | 'cancelled';
  fileName: string | null;
  accountLabel: string | null;
  error: string | null;
  summary: Record<string, unknown> | null;
  preview: Preview | null;
  createdAt: string;
}

export interface BrokerState {
  broker: string;
  name: string;
  configured: boolean;
  encryptionReady: boolean;
  status: string;
  message?: string;
  tokenExpiresAt: string | null;
  lastSyncAt: string | null;
  lastError: string | null;
}

export const ASSET_KINDS: { value: string; label: string }[] = [
  { value: 'physical_gold', label: 'Physical gold' },
  { value: 'physical_silver', label: 'Physical silver' },
  { value: 'sgb', label: 'Sovereign Gold Bond' },
  { value: 'fd', label: 'Fixed deposit' },
  { value: 'ppf', label: 'PPF' },
  { value: 'epf', label: 'EPF' },
  { value: 'nps', label: 'NPS' },
  { value: 'property', label: 'Property' },
  { value: 'cash', label: 'Cash' },
  { value: 'other', label: 'Other' },
];

export const TXN_KINDS = ['buy', 'sell', 'sip', 'redeem', 'dividend', 'switch_in', 'switch_out', 'bonus'];

export function xirrPct(x: number | null | undefined): number | null {
  return x === null || x === undefined ? null : Math.round(x * 10000) / 100;
}

export function today(): string {
  const d = new Date();
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
}

/** "Delete 'Manual' and its 1 holding?" — says exactly what goes. Used by Accounts and the portfolio overview. */
export function deleteAccountMessage(a: Pick<Account, 'label' | 'holdingCount' | 'txnCount'>): string {
  const parts: string[] = [];
  if (a.holdingCount) parts.push(`${a.holdingCount} holding${a.holdingCount === 1 ? '' : 's'}`);
  if (a.txnCount) parts.push(`${a.txnCount} transaction${a.txnCount === 1 ? '' : 's'}`);
  const what = parts.length ? ` and its ${parts.join(' and ')}` : '';
  return `Delete '${a.label}'${what}? Tax lots in it are removed too. This cannot be undone.`;
}
