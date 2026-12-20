/** Gold & silver shapes. */
import { Num } from '../../shared/api-types';

export interface MetalView {
  metal: string; label: string; unit: string; rate: Num; date: string; session: string;
  prevRate: Num; prevDate: string | null; change: Num; changePct: Num; am: Num; pm: Num;
}
