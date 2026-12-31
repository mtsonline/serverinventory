// Start page: what the person chose to begin with, or the overview with its tiles.
import { h } from '../dom.js?v=0.28.1';
import { get } from '../api.js?v=0.28.1';
import { t } from '../i18n.js?v=0.28.1';
import { state, APP_VERSION } from '../state.js?v=0.28.1';
import { page, onLogin } from '../ui.js?v=0.28.1';
import { adminPages } from '../admin/index.js?v=0.28.1';
import { searchForm } from '../lists/search.js?v=0.28.1';
import { VIEW, EDIT, canSomewhere } from '../inventory/common.js?v=0.28.1';
import { inventoryPages } from '../inventory/index.js?v=0.28.1';
import { seesWarnings } from '../warn/common.js?v=0.28.1';
import { findView, seesKind } from '../layout/common.js?v=0.28.1';
import { board } from '../layout/tiles.js?v=0.28.1';

/** Address of the page that comes first; empty for the overview, also when the page is gone or the right for it. */
export async function startHref() {
  const [what, name] = (state.layout?.start || '').split(':');
  if (what === 'page' && inventoryPages().includes(name)) return `#/${name}`;
  const v = what === 'view' ? await findView(name) : null;
  return v && seesKind(v.kind) ? `#/view/${name}` : '';
}

export async function homeView() {
  if (!state.me) return onLogin.view();
  const start = await startHref();
  if (start) { location.replace(start); return; }
  return overviewView();
}

export async function overviewView() {
  if (!state.me) return onLogin.view();
  const sees = canSomewhere(VIEW);
  if (sees || seesWarnings()) {
    if (sees && !(await get('/hosts?limit=25')).total) return page(t('overview.title'), searchForm(), h('p', {}, t(canSomewhere(EDIT) ? 'host.none_edit' : 'host.none')), h('p', {}, h('a', { class: 'btn primary', href: '#/hosts' }, t('home.to_hosts'))));
    const b = board();
    page(t('overview.title'), sees ? searchForm() : null, b.count ? b.el : h('p', { class: 'muted' }, t('tile.no_tiles')), h('p', { class: 'no-print' }, h('a', { class: 'btn', href: '#/setup' }, t('layout.setup'))));
    b.load(); // not waited for: whoever goes on to another page meanwhile keeps that one
    return;
  }
  const b = state.site.brand || {};
  const links = [['#/profile', 'nav.profile', 'home.profile'], ...(adminPages().length ? [['#/admin', 'nav.admin', 'home.admin']] : []), ['#/help', 'nav.help', 'home.help']];
  page(t('overview.title'),
    h('div', { class: 'home-empty' },
      h('img', { class: 'empty-logo', src: b.logo ? `logo.png?v=${b.logo}` : `icons/logo.svg?v=${APP_VERSION}`, alt: '', width: '200', height: '200' }),
      h('p', {}, t('home.empty'))),
    h('ul', { class: 'cards' }, links.map(([href, title, text]) => h('li', {}, h('a', { href }, t(title)), h('p', { class: 'muted' }, t(text))))));
}
