// What the whole interface shares: who is logged in, the site, and the parts app.js provides.
import { get } from './api.js?v=0.28.3';
import { loadLang, lang, setZone } from './i18n.js?v=0.28.3';

export const APP_VERSION = '0.28.3';

export const state = { me: null, perms: [], scoped: [], admin: false, site: null, title: '', layout: null, register: false, backups: false };
export const main = () => document.getElementById('main');

/** Set by app.js at the start: route() draws the current page again, chrome() the menu and the bars, mark() shows where one is. */
export const app = { route: async () => {}, chrome: () => {}, mark: () => {} };

/** Goes to a page; when it is already open, it is drawn again. */
export function goto(hash) {
  if ((location.hash || '#/') === hash) return app.route();
  location.hash = hash;
}

export const setTitle = () => {
  const name = state.site?.brand_name || 'Serverinventar'; // opened without a connection the site is not known
  document.title = state.title ? `${state.title} – ${name}` : name;
};

/** Shows the name, logo and browser colour set by admins. */
export function applyBrand() {
  setTitle();
  const b = state.site.brand || {};
  for (const el of document.querySelectorAll('.brand-name')) el.textContent = state.site.brand_name;
  for (const el of document.querySelectorAll('.brand-logo')) el.src = b.logo ? `logo.png?v=${b.logo}` : `icons/icon.svg?v=${APP_VERSION}`;
  document.querySelector('meta[name="theme-color"]')?.setAttribute('content', state.site.theme_color);
}

/** Loads name, look and login buttons again after an admin changed them. They are saved: when this fails, they show with the next start. */
export async function reloadSite() {
  try { state.site = await get('/site'); } catch { return; }
  applyBrand();
  const css = document.getElementById('theme-css');
  css.href = `theme.css?t=${Date.now()}`;
}

/** Asks the server who is logged in. */
export async function refreshMe() {
  const r = await get('/me');
  state.me = r.user;
  setZone(state.me?.time_zone);
  state.perms = r.perms || [];
  state.scoped = r.scoped || [];
  state.admin = !!r.admin;
  state.layout = r.layout || null;
  state.register = !!r.register;
  state.backups = !!r.backups;
  if (state.me && state.me.lang !== lang) {
    localStorage.setItem('si-lang', state.me.lang);
    await loadLang(state.me.lang);
  }
  app.chrome();
}
