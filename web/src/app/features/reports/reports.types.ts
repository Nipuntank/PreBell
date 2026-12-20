/** Research reports and weekly report shapes. */
import { Num } from '../../shared/api-types';

export interface ReportSummary {
  id: number; symbol: string; name: string; status: 'queued' | 'running' | 'done' | 'failed'; title: string | null;
  signal: string | null; createdAt: string; finishedAt: string | null; error: string | null; costUsd: Num;
  contentMd?: string;
}

export interface WeeklyListItem { date: string; sections: number; headline: string }
export interface WeeklyItem {
  section: string; priority: number; shared: boolean;
  content: { producer?: string; title?: string; text?: string; lines?: string[]; data?: Record<string, unknown>; [k: string]: unknown };
}

/** Tabs shared by /reports and /weekly-report (route mode). */
export const REPORT_TABS = [
  { key: 'stock', label: 'Stock reports', icon: 'pi pi-file', link: '/reports' },
  { key: 'weekly', label: 'Weekly report', icon: 'pi pi-calendar', link: '/weekly-report' },
] as const;
