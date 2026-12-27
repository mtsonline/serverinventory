// Start page.
import { h } from '../dom.js?v=0.1.0';
import { t } from '../i18n.js?v=0.1.0';
import { state, APP_VERSION } from '../state.js?v=0.1.0';
import { page, onLogin } from '../ui.js?v=0.1.0';
import { adminPages } from '../admin/index.js?v=0.1.0';

/** What this version can do; the inventory itself comes with the next versions. */
export function homeView() {
  if (!state.me) return onLogin.view();
  const b = state.site.brand || {};
  const links = [['#/profile', 'nav.profile', 'home.profile'], ...(adminPages().length ? [['#/admin', 'nav.admin', 'home.admin']] : []), ['#/help', 'nav.help', 'home.help']];
  page(t('overview.title'),
    h('div', { class: 'home-empty' },
      h('img', { class: 'empty-logo', src: b.logo ? `logo.png?v=${b.logo}` : `icons/logo.svg?v=${APP_VERSION}`, alt: '', width: '200', height: '200' }),
      h('p', {}, t('home.empty'))),
    h('ul', { class: 'cards' }, links.map(([href, title, text]) => h('li', {}, h('a', { href }, t(title)), h('p', { class: 'muted' }, t(text))))));
}
