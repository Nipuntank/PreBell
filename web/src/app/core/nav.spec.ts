import { buildNav, groupOfUrl, NavLink } from './nav';

const L = (path: string, order: number, group?: NavLink['group']): NavLink => ({ path, label: path, icon: 'pi', order, group });

describe('sidebar nav', () => {
  const nav = buildNav([L('/settings', 69, 'more'), L('/dashboard', 10), L('/holdings', 21, 'portfolio'), L('/portfolio', 20, 'portfolio'), L('/analysis', 30, 'analysis')]);

  it('groups links in menu order, a group at its first link', () => {
    expect(nav.map((e) => e.key)).toEqual(['/dashboard', 'portfolio', 'analysis', 'more']);
    const p = nav[1];
    expect(p.kind === 'group' ? p.links.map((l) => l.path) : []).toEqual(['/portfolio', '/holdings']);
  });

  it('finds the group of the current page', () => {
    expect(groupOfUrl(nav, '/holdings?page=2')).toBe('portfolio');
    expect(groupOfUrl(nav, '/portfolio/accounts/3')).toBe('portfolio');
    expect(groupOfUrl(nav, '/dashboard')).toBeNull();
    expect(groupOfUrl(nav, '/company/INFY')).toBeNull();
  });
});
