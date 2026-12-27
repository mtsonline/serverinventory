// Logging in: mail link, passkey, OpenID Connect, reverse proxy; the offers after the first login.
import { h, field, setFieldError, announce, dialog } from '../dom.js?v=0.2.0';
import { get, post, ApiError } from '../api.js?v=0.2.0';
import { t, lang } from '../i18n.js?v=0.2.0';
import { state, main, app, goto, refreshMe, APP_VERSION } from '../state.js?v=0.2.0';
import { page, errBox, formError, onLogin } from '../ui.js?v=0.2.0';
import * as passkey from '../passkey.js?v=0.2.0';
import * as notify from '../notify.js?v=0.2.0';

/** Text of a login button: set by an admin per language, else the default. */
export function loginLabel(kind) {
  const o = state.site?.login?.[`${kind}_label`];
  return (o && (o[lang] || o.de)) || t(`login.${kind}`);
}

function loginForm({ next } = {}) {
  const email = h('input', { type: 'email', autocomplete: 'email', name: 'email' });
  const err = errBox();
  const done = h('p', { role: 'status', class: 'success' });
  const form = h('form', { class: 'card', novalidate: true, onsubmit: async (ev) => {
    ev.preventDefault();
    setFieldError(email, email.value.trim() && email.checkValidity() ? '' : t('err.email'));
    if (!email.value.trim() || !email.checkValidity()) return email.focus();
    try {
      await post('/auth/link', { email: email.value.trim(), next: next || location.hash.slice(1) || '/' });
      formError(err, null);
      done.textContent = t('login.sent');
    } catch (e) { formError(err, e); }
  } },
  h('h2', {}, t('login.mail_heading')),
  field(t('login.email'), email, { required: true, help: t('login.email_help') }),
  err, h('button', { class: 'btn primary', type: 'submit' }, t('login.send')), done);
  const parts = [form];
  const lg = state.site?.login || {};
  if (lg.oidc) {
    parts.unshift(h('div', { class: 'card' }, h('button', { class: 'btn primary', type: 'button', onclick: () => {
      location.assign(`api/v1/auth/oidc/start?next=${encodeURIComponent(next || location.hash.slice(1) || '/')}`);
    } }, loginLabel('oidc'))));
  }
  if (passkey.supported()) {
    const perr = errBox();
    parts.push(h('div', { class: 'card' }, h('h2', {}, t('login.passkey_heading')), h('p', {}, t('login.passkey_text')), perr,
      h('button', { class: 'btn', type: 'button', onclick: async () => {
        try { await passkey.login(); await refreshMe(); announce(t('logged_in')); await app.route(); offerPush(); } catch (e) { formError(perr, e instanceof ApiError ? e : new ApiError(0, 'passkey', 'err.passkey')); }
      } }, loginLabel('passkey'))));
  }
  return parts;
}

export function loginView() {
  const failed = loginError;
  loginError = '';
  page(t('login.title'), h('p', {}, t('login.intro')), ...(failed && t(failed) !== failed ? [h('p', { class: 'form-error', role: 'alert' }, t(failed))] : []), ...loginForm());
  proxyLogin();
  // the big logo above the heading (an uploaded logo of the site replaces it)
  const b = state.site?.brand || {};
  main().prepend(h('img', { class: 'login-logo', src: b.logo ? `logo.png?v=${b.logo}` : `icons/logo.svg?v=${APP_VERSION}`,
    alt: state.site?.brand_name || 'Serverinventar', width: '200', height: '200' }));
  document.documentElement.classList.remove('fancy');
}
onLogin.view = loginView;

// error of a login through OpenID Connect (the server sends /?login_error=err.…); only known keys are shown
let loginError = (() => {
  const k = new URLSearchParams(location.search).get('login_error') || '';
  if (k) history.replaceState(null, '', location.pathname + location.hash);
  return /^err\.[a-z_]+$/.test(k) ? k : '';
})();

// behind a reverse proxy that logs people in (REMOTE_USER): try once per tab, so logging out stays logged out
async function proxyLogin() {
  if (!state.site?.login?.proxy || sessionStorage.getItem('si-proxy-tried')) return;
  sessionStorage.setItem('si-proxy-tried', '1');
  try { await post('/auth/proxy'); } catch { return; }
  await refreshMe();
  announce(t('logged_in'));
  await app.route();
}

export async function loginLink(token) {
  const err = errBox();
  page(t('login.title'), h('p', {}, t('login.confirm_text')), err,
    h('button', { class: 'btn primary', onclick: async () => {
      try {
        const r = await post('/auth/link/consume', { token });
        await refreshMe();
        announce(t('logged_in'));
        goto('#' + (r.next || '/'));
        await offerPasskey();
        offerPush();
      } catch (e) { formError(err, e); }
    } }, t('login.confirm')));
}

/** Where a link ends that only confirms a person who is working in another tab (see fresh.js). */
export function confirmedView() {
  if (!state.me) return loginView();
  page(t('fresh.done_title'), h('p', { role: 'status' }, t('fresh.done_text')), h('p', {}, h('a', { href: '#/' }, t('fresh.done_home'))));
}

/** After a login by mail link: offer a passkey for this device (once per device). */
async function offerPasskey() {
  if (!state.me || !passkey.supported() || localStorage.getItem('si-pk-asked')) return;
  const keys = await get('/me/passkeys').catch(() => null);
  if (!keys || keys.length) return;
  localStorage.setItem('si-pk-asked', '1');
  const err = errBox();
  let done;
  const closed = new Promise(r => { done = r; });
  const dlg = dialog(t('passkey.offer_title'), [h('p', {}, t('passkey.text')), h('p', { class: 'help' }, t('passkey.offer_later')), err], [
    h('button', { class: 'btn primary', onclick: async () => {
      try { await passkey.register(''); dlg.close(); announce(t('passkey.added')); } catch (e) { formError(err, e instanceof ApiError ? e : new ApiError(0, 'passkey', 'err.passkey')); }
    } }, t('passkey.add')),
    h('button', { class: 'btn', onclick: () => dlg.close() }, t('passkey.offer_no'))]);
  dlg.addEventListener('close', () => done());
  return closed;
}

/** The one offer to allow notifications on this device: only once per
 *  account, never again (afterwards only in the profile). */
export async function offerPush() {
  const me = state.me;
  if (!me || me.push_asked || !me.notify_push || !notify.supported() || Notification.permission !== 'default' || document.querySelector('dialog[open]')) return;
  me.push_asked = true;
  try { await post('/me/push-asked'); } catch { return; }
  const err = errBox();
  const dlg = dialog(t('push.offer_title'), [h('p', {}, t('push.offer_text')), h('p', { class: 'help' }, t('push.offer_later')), err], [
    h('button', { class: 'btn primary', onclick: async () => {
      try { await notify.enable(state.me.email); dlg.close(); announce(t('push.on_done')); } catch (e) { formError(err, e instanceof ApiError ? e : new ApiError(0, 'push', Notification.permission === 'denied' ? 'push.denied' : 'err.push')); }
    } }, t('push.allow')),
    h('button', { class: 'btn', onclick: () => dlg.close() }, t('push.offer_no'))]);
}
