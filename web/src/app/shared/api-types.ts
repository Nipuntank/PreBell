import { toNum } from './format';

/** Wire shapes used by more than one module (Go decimals may arrive as strings). */
export type Num = string | number | null;

export interface PricePoint { time: string; open?: number; high?: number; low?: number; close: number; volume?: number }

/** Number or null (see `toNum` in shared/format.ts). */
export function n(v: Num | undefined): number | null {
  return toNum(v);
}
