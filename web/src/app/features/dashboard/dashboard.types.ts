/** Dashboard API shape. */
import { FiiDii, IndexView, MarketStatus, Mover, Sector } from '../market/market.types';
import { MetalView } from '../metals/metals.types';
import { Num } from '../../shared/api-types';

export interface Dashboard {
  indices: IndexView[];
  marketStatus: MarketStatus;
  metals: MetalView[];
  tradeDate: string | null;
  gainers: Mover[]; losers: Mover[]; highs52w: Mover[]; lows52w: Mover[];
  breadth: { highs: number; lows: number; advances: number; declines: number; unchanged: number } | null;
  sectors: Sector[];
  moversUniverse: string;
  fiiDii: { latest: FiiDii | null; series: FiiDii[] };
  global: { symbol: string; label: string; close: Num; changePct: Num; date: string }[];
}
