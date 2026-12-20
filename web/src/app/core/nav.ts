/** Route `data.nav` drives the sidebar. Lower order = higher in the menu; `group` puts the link in a collapsible section. */
export type NavGroupKey = 'portfolio' | 'analysis' | 'research' | 'more';

export interface NavData {
  label: string;
  icon: string; // primeicons class, e.g. 'pi pi-home'
  order: number;
  group?: NavGroupKey;
}

/** Sidebar sections (a group sits at the order of its first link). */
export const NAV_GROUPS: Record<NavGroupKey, { label: string; icon: string }> = {
  portfolio: { label: 'Portfolio', icon: 'pi pi-briefcase' },
  analysis: { label: 'Analysis', icon: 'pi pi-chart-bar' },
  research: { label: 'Markets & research', icon: 'pi pi-globe' },
  more: { label: 'More', icon: 'pi pi-ellipsis-h' },
};

export interface NavLink extends NavData { path: string }
export type NavEntry =
  | { kind: 'link'; key: string; link: NavLink }
  | { kind: 'group'; key: NavGroupKey; label: string; icon: string; links: NavLink[] };

/** Links → top-level links and groups, in menu order. */
export function buildNav(links: NavLink[]): NavEntry[] {
  const sorted = [...links].sort((a, b) => a.order - b.order);
  const out: NavEntry[] = [];
  const groups = new Map<NavGroupKey, NavLink[]>();
  for (const l of sorted) {
    if (!l.group) { out.push({ kind: 'link', key: l.path, link: l }); continue; }
    let g = groups.get(l.group);
    if (!g) {
      g = [];
      groups.set(l.group, g);
      out.push({ kind: 'group', key: l.group, ...NAV_GROUPS[l.group], links: g });
    }
    g.push(l);
  }
  return out;
}

/** The group holding the page at `url` (longest matching link path), or null. */
export function groupOfUrl(entries: NavEntry[], url: string): NavGroupKey | null {
  const path = url.split(/[?#]/)[0];
  let best: { len: number; key: NavGroupKey | null } = { len: 0, key: null };
  for (const e of entries) {
    const links = e.kind === 'link' ? [e.link] : e.links;
    for (const l of links) {
      if ((path === l.path || path.startsWith(l.path + '/')) && l.path.length > best.len) {
        best = { len: l.path.length, key: e.kind === 'group' ? e.key : null };
      }
    }
  }
  return best.key;
}
