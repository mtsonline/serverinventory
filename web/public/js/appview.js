// Web or app view (per device).
import { state } from './state.js?v=0.28.0';
import { standalone } from './pwa.js?v=0.28.0';

// The app view: a bar with the main areas at the bottom.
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
[standaloneMQ, phone].forEach(m => m.addEventListener('change', applyView));
