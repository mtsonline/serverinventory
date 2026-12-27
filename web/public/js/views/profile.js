// The own account: data, view, notifications, passkeys, API keys, download and deletion.
import { h, field, announce, dialog, uid } from '../dom.js?v=0.2.0';
import { api, get, post, put, del, ApiError } from '../api.js?v=0.2.0';
import { t, fmtDate, deviceZone } from '../i18n.js?v=0.2.0';
import { state, app, refreshMe, goto } from '../state.js?v=0.2.0';
import { page, errBox, formError, confirmDialog, fold, download, onLogin } from '../ui.js?v=0.2.0';
import { VIEW_KEY, viewSetting, applyView, appView } from '../appview.js?v=0.2.0';
import * as passkey from '../passkey.js?v=0.2.0';
import * as notify from '../notify.js?v=0.2.0';

export async function profile() {
  if (!state.me) return onLogin.view();
  const name = h('input', { type: 'text', autocomplete: 'name', maxlength: '200', value: state.me.name });
  const lng = h('select', {}, h('option', { value: 'de', selected: state.me.lang === 'de' }, 'Deutsch'), h('option', { value: 'en', selected: state.me.lang === 'en' }, 'English'));
  const mine = state.me.time_zone || '';
  const zones = [...new Set(['UTC', mine, ...(Intl.supportedValuesOf?.('timeZone') || [])])].filter(Boolean).sort();
  const tz = h('select', { autocomplete: 'off' }, h('option', { value: '', selected: !mine }, t('profile.zone_auto', { zone: deviceZone() })),
    zones.map(z => h('option', { value: z, selected: z === mine }, z.replaceAll('_', ' '))));
  const err = errBox();
  const form = fold('data', t('profile.data'), h('form', { onsubmit: async (ev) => {
    ev.preventDefault();
    try { await put('/me', { name: name.value, lang: lng.value, time_zone: tz.value }); await refreshMe(); announce(t('saved')); app.route(); } catch (e) { formError(err, e); }
  } }, h('p', {}, t('profile.email', { email: state.me.email })),
    state.me.username ? h('p', {}, t('profile.username', { name: state.me.username })) : null,
  field(t('profile.name'), name), field(t('profile.lang'), lng), field(t('profile.zone'), tz, { help: t('profile.zone_help') }), err, h('button', { class: 'btn primary', type: 'submit' }, t('save'))));

  // notifications: by mail, on devices, and this device
  const byMail = h('input', { type: 'checkbox', checked: state.me.notify_mail !== false });
  const byPush = h('input', { type: 'checkbox', checked: state.me.notify_push !== false });
  const nErr = errBox();
  const device = h('div', {});
  const drawDevice = async (focus) => {
    let parts;
    if (!notify.supported()) parts = [h('p', { class: 'notice' }, t(notify.needsInstall() ? 'push.ios_install' : 'push.unsupported'))];
    else if (notify.blocked()) parts = [h('p', { class: 'notice' }, t('push.blocked'))];
    else {
      const st = await notify.status().catch(() => null);
      const on = !!st?.this;
      const dErr = errBox();
      parts = [h('p', {}, t(on ? 'push.device_on' : 'push.device_off')), dErr,
        h('button', { type: 'button', class: 'btn', onclick: async () => {
          try {
            if (on) { await notify.disable(); announce(t('push.off_done')); } else { await notify.enable(state.me.email); announce(t('push.on_done')); }
            drawDevice('button');
          } catch (e) { formError(dErr, e instanceof ApiError ? e : new ApiError(0, 'push', notify.blocked() ? 'push.denied' : 'err.push')); }
        } }, t(on ? 'push.device_disable' : 'push.allow'))];
      if (on) { // how urgent: "high" at once, "normal" lets the device collect them (saves battery)
        const urg = h('select', {},
          h('option', { value: '', selected: !st.urgency }, t('push.urgency_default', { value: t('push.urgency_' + (st.default_urgency || 'high') + '_short') })),
          ['high', 'normal'].map(u => h('option', { value: u, selected: st.urgency === u }, t('push.urgency_' + u))));
        const uErr = errBox();
        parts.push(h('form', { onsubmit: async (ev) => {
          ev.preventDefault();
          try { await notify.setUrgency(urg.value); formError(uErr, null); announce(t('saved')); } catch (e) { formError(uErr, e instanceof ApiError ? e : new ApiError(0, 'push', 'err.push')); }
        } }, field(t('push.urgency'), urg, { help: t('push.urgency_help') }), uErr, h('button', { class: 'btn', type: 'submit' }, t('save'))));
      }
    }
    device.replaceChildren(h('h3', {}, t('push.device')), ...parts);
    if (focus) device.querySelector(focus)?.focus();
  };
  await drawDevice();
  const notif = fold('notify', t('push.title'), h('form', { onsubmit: async (ev) => {
    ev.preventDefault();
    try { await put('/me', { name: state.me.name, lang: state.me.lang, notify_mail: byMail.checked, notify_push: byPush.checked }); await refreshMe(); announce(t('saved')); } catch (e) { formError(nErr, e); }
  } },
  h('fieldset', {}, h('legend', {}, t('push.how')), field(t('push.by_mail'), byMail), field(t('push.by_push'), byPush)),
  h('p', { class: 'help' }, t('push.how_help')), nErr, h('button', { class: 'btn primary', type: 'submit' }, t('save'))), device);

  const keys = await get('/me/passkeys');
  const pkErr = errBox();
  const pkName = h('input', { type: 'text', maxlength: '100', value: '' });
  const pk = fold('passkey', t('passkey.title'), h('p', {}, t('passkey.text')),
    keys.length ? h('ul', {}, keys.map(k => h('li', {}, `${k.name || t('passkey.unnamed')} – ${t('passkey.created', { date: fmtDate(k.created_at) })} `,
      h('button', { class: 'btn small danger', onclick: () => confirmDialog(t('passkey.delete_title'), t('passkey.delete_text'), t('delete'), async () => { await del(`/me/passkeys/${k.id}`); app.route(); }) },
        t('delete'), h('span', { class: 'sr-only' }, ` ${k.name || t('passkey.unnamed')}`))))) : h('p', { class: 'notice' }, t('passkey.none')),
    passkey.supported() ? [field(t('passkey.name'), pkName, { help: t('passkey.name_help') }), pkErr,
      h('button', { class: 'btn primary', onclick: async () => {
        try { await passkey.register(pkName.value); announce(t('passkey.added')); app.route(); } catch (e) { formError(pkErr, e instanceof ApiError ? e : new ApiError(0, 'passkey', 'err.passkey')); }
      } }, t('passkey.add'))] : h('p', {}, t('passkey.unsupported')));

  const apiKeys = await get('/me/apikeys');
  const akName = h('input', { type: 'text', maxlength: '100' });
  const akErr = errBox();
  const ak = fold('apikey', t('apikey.title'), h('p', {}, t('apikey.text')),
    apiKeys.length ? h('ul', {}, apiKeys.map(k => h('li', {}, `${k.name} – ${t('passkey.created', { date: fmtDate(k.created_at) })} `,
      h('button', { class: 'btn small danger', onclick: () => confirmDialog(t('apikey.delete_title'), t('apikey.delete_text'), t('delete'), async () => { await del(`/me/apikeys/${k.id}`); app.route(); }) },
        t('delete'), h('span', { class: 'sr-only' }, ` ${k.name}`))))) : null,
    field(t('apikey.name'), akName), akErr,
    h('button', { class: 'btn', onclick: async () => {
      try {
        const r = await post('/me/apikeys', { name: akName.value });
        const out = h('input', { type: 'text', readonly: true, value: r.token });
        const dlg = dialog(t('apikey.created_title'), [h('p', {}, t('apikey.created_text')), field(t('apikey.token'), out)],
          [h('button', { class: 'btn primary', onclick: () => { dlg.close(); app.route(); } }, t('close'))]);
        out.select();
      } catch (e) { formError(akErr, e); }
    } }, t('apikey.create')));
  const dataErr = errBox();
  const mydata = fold('mydata', t('mydata.title'), h('p', {}, t('mydata.text')), dataErr,
    h('button', { class: 'btn', onclick: async () => {
      try {
        await download('/me/export', 'serverinventar-meine-daten.json');
        formError(dataErr, null);
        announce(t('mydata.done'));
      } catch (e) { formError(dataErr, e); }
    } }, t('mydata.download')));
  const delEmail = h('input', { type: 'email', autocomplete: 'off', spellcheck: false });
  const delErr = errBox();
  const delAcc = fold('delete', t('account.delete_title'), h('p', {}, t('account.delete_text')),
    h('button', { class: 'btn danger', onclick: () => {
      delEmail.value = '';
      formError(delErr, null);
      const dlg = dialog(t('account.delete_title'), [h('p', {}, t('account.delete_confirm_text')),
        field(t('account.delete_confirm', { email: state.me.email }), delEmail, { required: true }), delErr], [
        h('button', { class: 'btn danger', onclick: async () => {
          try {
            await api('DELETE', '/me', { confirm: delEmail.value });
            dlg.close();
            await refreshMe();
            announce(t('account.deleted'));
            goto('#/');
          } catch (e) { formError(delErr, e); }
        } }, t('account.delete_button')),
        h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
    } }, t('account.delete_button')));
  const everywhere = fold('everywhere', t('session.all_title'), h('p', {}, t('session.all_text')),
    h('button', { class: 'btn', onclick: () => confirmDialog(t('session.all_title'), t('session.all_confirm'), t('session.all_button'), async () => {
      await post('/auth/logout-all');
      await refreshMe(); announce(t('logged_out'));
      goto('#/');
    }) }, t('session.all_button')));
  const viewName = uid('view');
  const viewRadios = ['auto', 'app', 'web'].map(v => h('input', { type: 'radio', name: viewName, value: v, checked: viewSetting() === v, onchange: () => {
    try { localStorage.setItem(VIEW_KEY, v); } catch {}
    applyView();
    announce(appView() ? t('view.now_app') : t('view.now_web'));
  } }));
  const viewBox = fold('view', t('view.title'), h('fieldset', {}, h('legend', {}, t('view.legend')),
    viewRadios.map(r => field(t('view.' + r.value), r, { help: t('view.' + r.value + '_help') }))));
  page(t('profile.title'), h('p', { class: 'help' }, t('profile.fold_help')), form, viewBox, notif, pk, everywhere, ak, mydata, delAcc);
}
