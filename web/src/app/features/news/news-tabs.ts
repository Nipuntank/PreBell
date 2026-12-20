import { TabItem } from '../../shared/tabs';

export type NewsTab = 'all' | 'mine' | 'filings' | 'picks' | 'scorecard';

/**
 * News section tabs (News page + Impact scorecard): All · My stocks · Filings · News picks · Impact scorecard.
 * Old URLs keep working: ?filter=holdings|starred → My stocks, ?filter=all|filings, ?tab=picks, /news/scorecard.
 */
export function newsTabs(symbol: string | null = null): TabItem[] {
  const q = (extra: Record<string, string>) => ({ ...extra, ...(symbol ? { symbol } : {}) });
  return [
    { key: 'all', label: 'All', icon: 'pi pi-list', link: '/news', queryParams: q({ filter: 'all' }) },
    { key: 'mine', label: 'My stocks', icon: 'pi pi-briefcase', link: '/news', queryParams: q({ filter: 'mine' }) },
    { key: 'filings', label: 'Filings', icon: 'pi pi-file', link: '/news', queryParams: q({ filter: 'filings' }) },
    { key: 'picks', label: 'News picks', icon: 'pi pi-bolt', link: '/news', queryParams: { tab: 'picks' } },
    { key: 'scorecard', label: 'Impact scorecard', icon: 'pi pi-check-circle', link: '/news/scorecard' },
  ];
}
