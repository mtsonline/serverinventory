// Web or app view (per device).
import { h, uid } from './dom.js?v=0.19.1';
import { t } from './i18n.js?v=0.19.1';
import { state } from './state.js?v=0.19.1';
import { standalone } from './pwa.js?v=0.19.1';

// The app view: a bar with the main areas at the bottom and, in forms, "Cancel" and "Save" at the top.
// Per device: automatic (installed app or phone), always app, always web.
export const VIEW_KEY = 'si-view';
export const viewSetting = () => { try { return localStorage.getItem(VIEW_KEY) || 'auto'; } catch { return 'auto'; } };
const standaloneMQ = matchMedia('(display-mode: standalone)');
const phone = matchMedia('(pointer: coarse) and (max-width: 48rem)');
export function appView() {
  const v = viewSetting();
  return !!state.me && (v === 'app' || (v === 'auto' && (standalone() || phone.matches)));
}
export function applyView() {
  const on = appView();
  document.documentElement.classList.toggle('appview', on);
  document.getElementById('tabbar').hidden = !on;
}
[standaloneMQ, phone].forEach(m => m.addEventListener('change', () => { applyView(); }));

/** In the app view: a bar above a form with "Cancel" (link) and "Save" (submits the form). */
export function formBar(form, cancelHref) {
  if (!appView()) return null;
  form.id ||= uid('form');
  return h('div', { class: 'formbar' }, h('a', { class: 'btn', href: cancelHref }, t('cancel')),
    h('button', { class: 'btn primary', type: 'submit', form: form.id }, t('save')));
}
