// The app on the device: installing, connection state, updates, tapped notifications.
import { h, dialog, announce } from './dom.js?v=0.13.0';
import { t } from './i18n.js?v=0.13.0';
import { app, goto, main, APP_VERSION } from './state.js?v=0.13.0';
import { leave, unsaved } from './ui.js?v=0.13.0';

// Install as an app: Chrome/Edge/Android offer a prompt, iPhone/iPad need "Add to Home Screen".
export const standalone = () => matchMedia('(display-mode: standalone)').matches || navigator.standalone === true;
export const install = { prompt: null, ios: /iPad|iPhone|iPod/.test(navigator.userAgent) && !standalone() };
window.addEventListener('beforeinstallprompt', (ev) => { ev.preventDefault(); install.prompt = ev; app.chrome(); });
window.addEventListener('appinstalled', () => { install.prompt = null; app.chrome(); announce(t('install.done')); });
export async function installApp() {
  const ev = install.prompt;
  if (!ev) return;
  install.prompt = null;
  document.getElementById('menu').close();
  await ev.prompt();
  app.chrome();
}

// Connection state for everyone, also screen reader users (WCAG 4.1.3).
function setupOnline() {
  const bar = document.getElementById('offline');
  const show = () => { bar.hidden = navigator.onLine; bar.textContent = navigator.onLine ? '' : t('offline.text'); };
  window.addEventListener('online', () => { show(); announce(t('offline.back')); });
  window.addEventListener('offline', show);
  show();
}

// Updates: a new service worker takes over at once (skipWaiting + clients.claim). The page then
// loads again by itself, unless someone is typing or a dialog is open: then a dialog offers the
// update and it happens with the next page change. Nothing typed gets lost.
export const update = { pending: false };

function hasUnsavedInput() {
  return unsaved.typed || leave.dirty || !!document.querySelector('dialog[open]:not(#menu)');
}

export function applyUpdate() {
  sessionStorage.setItem('si-updated', '1');
  location.reload();
}

/** After an update: a dialog with heading says which version now runs; the focus is on "OK".
 * Also when the new version came with a reload by hand (F5) or in a new tab: the device keeps
 * the last version it showed. The first start on a device shows nothing. */
function showUpdated() {
  const reloaded = sessionStorage.getItem('si-updated') === '1';
  sessionStorage.removeItem('si-updated');
  let seen = null;
  try { seen = localStorage.getItem('si-version'); localStorage.setItem('si-version', String(APP_VERSION)); } catch { /* storage off */ }
  if (!reloaded && (seen === null || seen === String(APP_VERSION))) return;
  const dlg = dialog(t('update.done_title'), [h('p', {}, t('update.done', { version: APP_VERSION }))],
    [h('button', { class: 'btn primary', onclick: () => dlg.close() }, t('update.ok'))]);
  dlg.addEventListener('close', () => setTimeout(() => main().focus()));
}

/** A new version while something is typed or a dialog is open: ask, nothing gets lost. */
function offerUpdate() {
  const dlg = dialog(t('update.ready_title'), [h('p', {}, t('update.ready'))], [
    h('button', { class: 'btn primary', onclick: () => dlg.close() }, t('update.later')),
    h('button', { class: 'btn', onclick: () => { dlg.close(); applyUpdate(); } }, t('update.reload'))]);
}

export function registerSW() {
  setupOnline();
  showUpdated();
  document.addEventListener('input', (ev) => { if (!ev.target.closest?.('#menu')) unsaved.typed = true; });
  if (!('serviceWorker' in navigator)) return;
  // a tapped notification while the app is open: show its page (own addresses only)
  navigator.serviceWorker.addEventListener('message', (ev) => {
    if (ev.data?.type !== 'open') return;
    let u;
    try { u = new URL(ev.data.url, location.href); } catch { return; }
    if (u.origin !== location.origin) return;
    const hash = u.hash || '#/';
    goto(hash);
  });
  const hadController = !!navigator.serviceWorker.controller;
  navigator.serviceWorker.addEventListener('controllerchange', () => {
    if (!hadController || update.pending) return; // the first install is no update
    update.pending = true;
    if (!hasUnsavedInput()) return applyUpdate();
    offerUpdate();
  });
  navigator.serviceWorker.register('sw.js').then(reg => {
    setInterval(() => reg.update().catch(() => {}), 60 * 60 * 1000);
    document.addEventListener('visibilitychange', () => { if (!document.hidden) reg.update().catch(() => {}); });
  }).catch(() => {});
}
