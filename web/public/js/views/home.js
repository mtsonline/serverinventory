// Start page: figures of the inventory, each a link to what it counts.
import { h } from '../dom.js?v=0.4.0';
import { get } from '../api.js?v=0.4.0';
import { t } from '../i18n.js?v=0.4.0';
import { state, APP_VERSION } from '../state.js?v=0.4.0';
import { page, onLogin } from '../ui.js?v=0.4.0';
import { adminPages } from '../admin/index.js?v=0.4.0';
import { mayTrust, mayScan } from '../connect/common.js?v=0.4.0';
import { VIEW, EDIT, canSomewhere, hostsHref } from '../inventory/common.js?v=0.4.0';

/** A figure; warn: it is something to take care of (sign and text, not only colour). */
const tile = (href, label, n, warn) => h('li', { class: warn && n ? 'tile warn' : 'tile' }, h('a', { href }, label), h('p', { class: 'figure' }, warn && n ? h('span', { 'aria-hidden': 'true' }, '⚠ ') : null, String(n)),
  warn ? h('p', { class: 'muted' }, t(n ? 'home.todo' : 'home.fine')) : null);

async function figures() {
  const total = async (filter) => (await get(`/hosts?${new URLSearchParams({ limit: '25', ...filter })}`)).total;
  const [all, trouble, keys, found, nobody, alone, networks, lists] = await Promise.all([total({}), total({ state: 'trouble' }), mayTrust() ? get('/host-keys').then(k => k.total) : null, mayScan() ? get('/found').then(f => f.total) : null, total({ contact: 'none' }), total({ network: 'none' }), get('/networks'), get('/lists')]);
  if (!all) return [h('p', {}, t(canSomewhere(EDIT) ? 'host.none_edit' : 'host.none')), h('p', {}, h('a', { class: 'btn primary', href: '#/hosts' }, t('home.to_hosts')))];
  return h('ul', { class: 'cards tiles' }, tile('#/hosts', t('nav.hosts'), all), tile(hostsHref({ state: 'trouble' }), t('home.trouble'), trouble, true),
    keys === null ? null : tile('#/hostkeys', t('home.keys'), keys, true),
    found === null ? null : tile('#/found', t('home.found'), found, true),
    tile(hostsHref({ contact: 'none' }), t('home.nobody'), nobody, true),
    networks.length ? tile(hostsHref({ network: 'none' }), t('home.no_network'), alone, true) : null,
    tile('#/networks', t('nav.networks'), networks.length), tile('#/lists', t('nav.lists'), lists.length));
}

export async function homeView() {
  if (!state.me) return onLogin.view();
  if (canSomewhere(VIEW)) return page(t('overview.title'), await figures());
  const b = state.site.brand || {};
  const links = [['#/profile', 'nav.profile', 'home.profile'], ...(adminPages().length ? [['#/admin', 'nav.admin', 'home.admin']] : []), ['#/help', 'nav.help', 'home.help']];
  page(t('overview.title'),
    h('div', { class: 'home-empty' },
      h('img', { class: 'empty-logo', src: b.logo ? `logo.png?v=${b.logo}` : `icons/logo.svg?v=${APP_VERSION}`, alt: '', width: '200', height: '200' }),
      h('p', {}, t('home.empty'))),
    h('ul', { class: 'cards' }, links.map(([href, title, text]) => h('li', {}, h('a', { href }, t(title)), h('p', { class: 'muted' }, t(text))))));
}
