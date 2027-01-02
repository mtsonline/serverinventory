// Serverinventar – Oberfläche: Start, Menü und Seiten (Hash-Router). Die Seiten liegen in views/ und admin/.
import { h, announce, clearAnnouncement } from './dom.js?v=0.28.3';
import { get, post } from './api.js?v=0.28.3';
import { t, loadLang } from './i18n.js?v=0.28.3';
import { state, main, app, applyBrand, refreshMe, goto } from './state.js?v=0.28.3';
import { page, showError, leave, markDirty, onHashChange, typedMeanwhile, Left } from './ui.js?v=0.28.3';
import { applyView } from './appview.js?v=0.28.3';
import { install, installApp, update, applyUpdate, registerSW, setupOnline } from './pwa.js?v=0.28.3';
import * as notify from './notify.js?v=0.28.3';
import './fresh.js?v=0.28.3';
import { contactMailView } from './views/contactmail.js?v=0.28.3';
import { loginLink, confirmedView, offerPush } from './views/login.js?v=0.28.3';
import { homeView, overviewView } from './views/home.js?v=0.28.3';
import { profile } from './views/profile.js?v=0.28.3';
import { helpView, aboutView } from './views/help.js?v=0.28.3';
import { inventoryPages, inventoryRoutes } from './inventory/index.js?v=0.28.3';
import { refreshBell } from './warn/notices.js?v=0.28.3';
import { menuViews, refOf, viewName } from './layout/common.js?v=0.28.3';
import { layoutRoutes } from './layout/pages.js?v=0.28.3';
import { adminPages, adminView } from './admin/index.js?v=0.28.3';

// ------------------------------------------------------------ start

async function start() {
  const pref = (navigator.language || 'de').startsWith('de') ? 'de' : 'en';
  await loadLang(localStorage.getItem('si-lang') || pref);
  setupOnline();
  state.site = await get('/site');
  applyBrand();
  await refreshMe();
  setupMenu();
  // for app.css: window width without the scroll bar (tables wider than the content), height of the bars
  const root = document.documentElement;
  const measure = (el, name, size) => new ResizeObserver(() => root.style.setProperty(name, `${size(el)}px`)).observe(el);
  measure(root, '--vw', el => el.clientWidth);
  measure(document.querySelector('.topbar'), '--bar', el => el.offsetHeight);
  measure(document.getElementById('tabbar'), '--tabs', el => el.offsetHeight);
  // the skip link jumps to the content without changing the address (the address is the page)
  document.querySelector('.skip-link')?.addEventListener('click', (ev) => { ev.preventDefault(); main().focus(); main().scrollIntoView(); });
  window.addEventListener('hashchange', onHashChange);
  window.addEventListener('beforeunload', (ev) => { if (leave.dirty && leave.form?.isConnected) ev.preventDefault(); });
  document.addEventListener('input', (ev) => { if (leave.form && ev.target.closest?.('form') === leave.form) markDirty(); });
  registerSW();
  await route();
  offerPush(); // people who were already logged in get the one offer too
  // notifications switched on here are renewed by themselves (also when the app comes back)
  const heal = () => { if (state.me) notify.heal(state.me.email).catch(() => {}); };
  heal();
  document.addEventListener('visibilitychange', () => { if (!document.hidden) heal(); });
}

// ------------------------------------------------------------ menu

/** The main areas; in the app view they are in the bar at the bottom. */
const TAB_ICONS = { '#/': '⌂', '#/hosts': '🖥', '#/profile': '👤', '#/admin': '⚙' };

function renderChrome() {
  document.querySelector('.skip-link').textContent = t('skip');
  const nav = document.getElementById('nav');
  const links = [['#/', t(!state.me ? 'login.title' : state.layout?.start && state.layout.start !== 'home' ? 'nav.start' : 'nav.overview')]];
  const pages = state.me ? adminPages() : [];
  if (state.me) {
    const menu = state.layout?.pages; // what is left out of the menu is on the page of all views
    if (state.layout?.start && state.layout.start !== 'home') links.push(['#/overview', t('nav.overview')]);
    if (inventoryPages().length) links.push(['#/views', t('views.title')]);
    links.push(...inventoryPages().filter(id => !menu || menu.includes(id)).map(id => [`#/${id}`, t(`nav.${id}`)]));
    links.push(['#/profile', t('nav.profile')]);
    if (pages.length) links.push(['#/admin', t('nav.admin')]);
  }
  links.push(['#/help', t('nav.help')], ['#/about', t('nav.about')]);
  const tabs = state.me ? links.filter(([href]) => TAB_ICONS[href]) : [];
  const inBar = (href) => tabs.some(([x]) => x === href);
  // in the app view the main areas are in the bar at the bottom; the menu keeps the rest
  const ul = h('ul', {}, links.map(([href, text]) => (href === '#/admin' ? subMenu('admin', text, [['#/admin', t('admin.all')], ...pages.map(p => [`#/admin/${p.id}`, t(p.title)])])
    : href === '#/views' ? subMenu('views', text, [...menuViews().map(v => [`#/view/${refOf(v)}`, viewName(v)]), ['#/views', t('views.all')], ['#/setup', t('layout.setup')], ['#/reports', t('report.title')]])
    : h('li', { class: inBar(href) ? 'tab-dup' : null }, h('a', { href }, text)))));
  if (install.prompt) ul.append(h('li', {}, h('button', { class: 'linklike', onclick: installApp }, t('install.button'))));
  else if (install.ios) ul.append(h('li', {}, h('p', { class: 'help install-hint' }, t('install.ios'))));
  if (state.me) ul.append(h('li', {}, h('button', { class: 'linklike', onclick: logout }, t('nav.logout'))));
  nav.setAttribute('aria-label', t('nav.label'));
  nav.replaceChildren(ul);
  const bar = document.getElementById('tabbar');
  bar.setAttribute('aria-label', t('tabbar.label'));
  bar.replaceChildren(h('ul', {}, tabs.map(([href, text]) => h('li', {}, h('a', { href }, h('span', { class: 'tab-icon', 'aria-hidden': 'true' }, TAB_ICONS[href]), h('span', {}, text))))));
  document.getElementById('search').hidden = !state.me || !inventoryPages().includes('search');
  document.getElementById('search-label').textContent = t('nav.search');
  applyView();
  refreshBell();
  document.getElementById('menu-label').textContent = t('nav.menu');
  document.getElementById('menu-close').setAttribute('aria-label', t('nav.close'));
  markCurrent();
}

/** An entry of the menu that is a button and opens more of them. */
function subMenu(id, text, links) {
  const sub = h('ul', { class: 'subnav', id: `nav-${id}`, hidden: true }, links.map(([href, label]) => h('li', {}, h('a', { href }, label))));
  const btn = h('button', { type: 'button', class: 'linklike disclosure', 'aria-expanded': 'false', 'aria-controls': sub.id, onclick: () => openSubMenu(sub, sub.hidden) }, text);
  return h('li', {}, btn, sub);
}

function openSubMenu(sub, open) {
  sub.hidden = !open;
  document.querySelector(`[aria-controls="${sub.id}"]`).setAttribute('aria-expanded', String(open));
}

// Menu: a modal side drawer (focus stays inside, Escape closes, focus returns to the button).
function setupMenu() {
  const dlg = document.getElementById('menu');
  const btn = document.getElementById('menu-btn');
  const open = () => {
    if (dlg.open) return;
    dlg.showModal(); btn.setAttribute('aria-expanded', 'true');
    (dlg.querySelector('#nav [aria-current]') || dlg.querySelector('#nav a, #nav button'))?.focus();
  };
  const close = () => { if (dlg.open) dlg.close(); };
  dlg.addEventListener('close', () => { btn.setAttribute('aria-expanded', 'false'); if (!dlg.dataset.nav) btn.focus(); delete dlg.dataset.nav; });
  btn.addEventListener('click', open);
  document.getElementById('menu-close').addEventListener('click', close);
  dlg.addEventListener('click', (ev) => { if (ev.target === dlg) close(); }); // click on the backdrop
  dlg.addEventListener('click', (ev) => {
    const el = ev.target.closest('#nav a, #nav button:not([aria-controls])'); // a button with a sub-menu only opens it
    if (!el) return;
    // a new page gets the focus itself; for the current page the focus goes back to the menu button
    if (!(el.tagName === 'A' && el.getAttribute('href') === (location.hash || '#/'))) dlg.dataset.nav = '1';
    close();
  });
  document.addEventListener('keydown', (ev) => {
    if ((ev.ctrlKey || ev.metaKey) && !ev.altKey && !ev.shiftKey && ev.key.toLowerCase() === 'm') { ev.preventDefault(); dlg.open ? close() : open(); }
  });
}

function markCurrent() {
  const [path, query] = (location.hash || '#/').split('?');
  const view = `#/view/${new URLSearchParams(query).get('saved')}`;
  const cur = document.querySelector(`#nav a[href="${CSS.escape(view)}"]`) ? view : path; // a saved view in the menu has its own entry
  for (const a of document.querySelectorAll('#nav a')) {
    const href = a.getAttribute('href');
    if (href === cur) a.setAttribute('aria-current', 'page');
    else if (href !== '#/admin' && href !== '#/' && cur.startsWith(`${href}/`)) a.setAttribute('aria-current', 'true'); // one server belongs to "Servers"
    else a.removeAttribute('aria-current');
  }
  // the bar shows the area: a page of the administration belongs to "Administration"
  for (const a of document.querySelectorAll('#tabbar a')) {
    const href = a.getAttribute('href');
    if (href === path) a.setAttribute('aria-current', 'page');
    else if (href !== '#/' && path.startsWith(`${href}/`)) a.setAttribute('aria-current', 'true');
    else a.removeAttribute('aria-current');
  }
  for (const sub of document.querySelectorAll('.subnav:has([aria-current])')) openSubMenu(sub, true); // the current page stays visible
}

async function logout() {
  const r = await post('/auth/logout');
  // single logout: on to the provider, which sends the browser back to the start page
  if (r?.redirect && /^https?:\/\//.test(r.redirect)) { location.assign(r.redirect); return; }
  await refreshMe();
  announce(t('logged_out'));
  goto('#/');
}

// ------------------------------------------------------------ router

const routes = [
  [/^#?\/?$/, homeView],
  [/^#\/login\/([\w-]+)$/, loginLink],
  [/^#\/confirmed$/, confirmedView],
  [/^#\/contact-mail\/([\w-]+)$/, contactMailView],
  ...inventoryRoutes,
  ...layoutRoutes,
  [/^#\/overview$/, overviewView],
  [/^#\/profile$/, profile],
  [/^#\/admin(?:\/([a-z]+)(?:\/([a-z0-9]+))?)?$/, adminView],
  [/^#\/help$/, helpView],
  [/^#\/about$/, aboutView],
];

let started = 0, shown = 0; // pages asked for, and the newest one that is complete
let mixed = false; // an older page was drawn while the newest one was still loading

async function route() {
  if (location.hash === '#main') { history.replaceState(null, '', '#/'); } // old skip-link address
  if (update.pending && !document.querySelector('dialog[open]:not(#menu)')) return applyUpdate(); // a new version waits: load it with the new page
  clearAnnouncement(1500); // old messages go with the page; one from the action that led here stays
  markCurrent();
  const hash = location.hash || '#/', mine = ++started;
  const [re, fn] = routes.find(([x]) => x.test(hash)) || [/^/, () => page(t('notfound.title'), h('p', {}, t('notfound.text')))];
  try { await fn(...hash.match(re).slice(1)); } catch (e) {
    if (e instanceof Left || mine < started || typedMeanwhile()) return; // what is shown stays
    showError(e);
  }
  if (mine < shown) return route(); // a slow page came after the one opened since: draw the current one again
  if (mine < started) { mixed = true; return; } // it may have replaced the start of the newest one
  shown = mine;
  if (!mixed) return;
  mixed = false;
  return route();
}

app.route = route;
app.chrome = renderChrome;
app.mark = markCurrent;
start().catch(e => showError(e, () => location.reload())); // e.g. opened without a connection
