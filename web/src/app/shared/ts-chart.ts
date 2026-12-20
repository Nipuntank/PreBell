import { AfterViewInit, Component, ElementRef, effect, inject, input, OnDestroy, viewChild } from '@angular/core';
import {
  AreaSeries,
  ColorType,
  createChart,
  HistogramSeries,
  IChartApi,
  ISeriesApi,
  LineSeries,
  SeriesType,
  Time,
} from 'lightweight-charts';
import { ThemeService } from '../core/theme.service';
import { lwcOptions, readChartTheme, resolveColor, withAlpha } from '../../styles/theme/chart-theme';

export interface TsPoint {
  time: string; // YYYY-MM-DD
  value: number;
  color?: string; // hex, '--token' or 'var(--token)'
}
export interface TsSeries {
  name: string;
  type: 'area' | 'line' | 'histogram';
  /** Hex, or a design token: '--secondary' / 'var(--gain)' (resolved at render, follows the theme). */
  color: string;
  data: TsPoint[];
}

const inr = new Intl.NumberFormat('en-IN', { maximumFractionDigits: 2 });

/** Small wrapper over lightweight-charts for daily time series (area / line / histogram). Themed from the tokens. */
@Component({
  selector: 'app-ts-chart',
  template: `<div #host class="w-full" [style.height.px]="height()"></div>`,
})
export class TsChart implements AfterViewInit, OnDestroy {
  series = input.required<TsSeries[]>();
  height = input(280);
  private host = viewChild.required<ElementRef<HTMLDivElement>>('host');
  private chart?: IChartApi;
  private live: ISeriesApi<SeriesType>[] = [];
  private theme = inject(ThemeService);

  constructor() {
    // Re-render on data or theme change (colours are read from CSS variables).
    effect(() => {
      const s = this.series();
      this.theme.resolved();
      if (this.chart) {
        this.chart.applyOptions(lwcOptions());
        this.render(s);
      }
    });
  }

  ngAfterViewInit() {
    const base = lwcOptions();
    this.chart = createChart(this.host().nativeElement, {
      ...base,
      autoSize: true,
      layout: { ...base.layout, background: { type: ColorType.Solid, color: 'transparent' } },
      rightPriceScale: { borderVisible: false },
      timeScale: { borderVisible: false },
      localization: { priceFormatter: (p: number) => inr.format(p) },
      handleScroll: false,
      handleScale: false,
    });
    this.render(this.series());
  }

  private render(series: TsSeries[]) {
    const chart = this.chart!;
    for (const s of this.live) chart.removeSeries(s);
    this.live = [];
    const fallback = readChartTheme().secondary;
    for (const s of series) {
      const color = resolveColor(s.color) || fallback;
      let api: ISeriesApi<SeriesType>;
      if (s.type === 'area') {
        api = chart.addSeries(AreaSeries, {
          lineColor: color, topColor: withAlpha(color, 0.22), bottomColor: withAlpha(color, 0.02), lineWidth: 2, title: '',
        });
      } else if (s.type === 'histogram') {
        api = chart.addSeries(HistogramSeries, { color });
      } else {
        api = chart.addSeries(LineSeries, { color, lineWidth: 2 });
      }
      api.setData(s.data.map((p) => ({ time: p.time as Time, value: p.value, ...(p.color ? { color: resolveColor(p.color) } : {}) })));
      this.live.push(api);
    }
    chart.timeScale().fitContent();
  }

  ngOnDestroy() {
    this.chart?.remove();
  }
}
