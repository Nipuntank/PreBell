import { Pipe, PipeTransform } from '@angular/core';
import { fmtChange, fmtInr, fmtNum, fmtPct, NumLike, timeAgo } from './format';

/** ₹1,23,456.78 (Indian grouping). `| inr:0` for no decimals. Accepts number or numeric string. */
@Pipe({ name: 'inr' })
export class InrPipe implements PipeTransform {
  transform(v: NumLike, decimals: 0 | 2 = 2): string {
    return fmtInr(v, decimals);
  }
}

/** +1.23% / -0.45%. `| pct:false` drops the '+'. */
@Pipe({ name: 'pct' })
export class PctPipe implements PipeTransform {
  transform(v: NumLike, signed = true): string {
    return fmtPct(v, signed);
  }
}

/** 1,23,456.78 */
@Pipe({ name: 'num' })
export class NumPipe implements PipeTransform {
  transform(v: NumLike): string {
    return fmtNum(v);
  }
}

/** ▲ +1.23% / ▼ -0.45% (`| change:1` for one decimal). Colour it with `[class]="tone(v)"` (changeClass). */
@Pipe({ name: 'change' })
export class ChangePipe implements PipeTransform {
  transform(v: NumLike, digits = 2): string {
    return fmtChange(v, digits);
  }
}

/** "5 min ago", "3 h ago", "2 d ago", else "4 Dec". */
@Pipe({ name: 'ago' })
export class AgoPipe implements PipeTransform {
  transform(iso: string | null | undefined): string {
    return timeAgo(iso);
  }
}
