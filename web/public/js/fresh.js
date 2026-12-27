// Changes that give lasting access (accounts, roles, passkeys, keys …) need a login a short while ago.
// When the server asks for it, this dialog lets the person confirm; then the request goes out again.
import { h, dialog, announce } from './dom.js?v=0.11.0';
import { get, post, fresh, ApiError } from './api.js?v=0.11.0';
import { t } from './i18n.js?v=0.11.0';
import { state } from './state.js?v=0.11.0';
import { errBox, formError } from './ui.js?v=0.11.0';
import { loginLabel } from './views/login.js?v=0.11.0';
import * as passkey from './passkey.js?v=0.11.0';

/** Asks once; true: confirmed as the same person, false: cancelled. again: the last answer was not enough. */
fresh.ask = (again) => new Promise(resolve => {
  const me = state.me;
  const err = errBox();
  const sent = h('p', { role: 'status', class: 'success' });
  let ok = false;
  const check = async () => {
    const now = (await get('/me')).user;
    if (now?.id !== me?.id) { location.reload(); return; } // logged in as someone else: start again as that person
    ok = true;
    dlg.close();
  };
  const run = (fn, kind) => async () => {
    try { await fn(); formError(err, null); } catch (e) { formError(err, e instanceof ApiError ? e : new ApiError(0, kind, `err.${kind}`)); }
  };
  const byLink = async () => {
    await post('/auth/link', { email: me.email, next: '/confirmed' });
    sent.textContent = t('fresh.mail_sent');
    go.hidden = false;
  };
  const go = h('button', { type: 'button', class: 'btn', hidden: !again, onclick: run(check, 'internal') }, t('fresh.continue'));
  const oidc = state.site?.login?.oidc ? h('a', { class: 'btn', target: '_blank', rel: 'noopener', href: 'api/v1/auth/oidc/start?fresh=1&next=%2Fconfirmed', onclick: () => { go.hidden = false; } },
    loginLabel('oidc'), h('span', { class: 'sr-only' }, ` (${t('fresh.new_tab')})`)) : null;
  const dlg = dialog(t('fresh.title'), [h('p', {}, t('fresh.text')), err,
    h('div', { class: 'actions' },
      passkey.supported() ? h('button', { type: 'button', class: 'btn primary', onclick: run(async () => { await passkey.login(); await check(); }, 'passkey') }, t('fresh.passkey')) : null,
      oidc, h('button', { type: 'button', class: 'btn', onclick: run(byLink, 'internal') }, t('fresh.mail'))), sent],
  [go, h('button', { type: 'button', class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
  if (again) formError(err, new ApiError(403, 'fresh_login', 'fresh.not_yet'));
  dlg.addEventListener('close', () => { if (ok) announce(t('fresh.ok')); resolve(ok); });
});
