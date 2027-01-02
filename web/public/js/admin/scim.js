// Administration: SCIM, through which an identity provider keeps accounts and groups up to date.
import { h, field, announce, dialog, uid } from '../dom.js?v=0.28.3';
import { get, post, put, del } from '../api.js?v=0.28.3';
import { t, fmtDate } from '../i18n.js?v=0.28.3';
import { page, settingsForm, formDialog, confirmDialog, table, rowButton } from '../ui.js?v=0.28.3';

/** A text to copy: it is selected as soon as it has the focus. */
const copyable = (value) => h('input', { type: 'text', readonly: true, value, spellcheck: false, onfocus: (ev) => ev.currentTarget.select() });

/** The new token, shown only this once, with the address it belongs to. */
function tokenShown(url, token) {
  const out = copyable(token);
  const dlg = dialog(t('scim.token_created'), [h('p', {}, t('scim.token_created_text')), field(t('scim.url'), copyable(url)), field(t('scim.token'), out)],
    [h('button', { type: 'button', class: 'btn primary', onclick: () => dlg.close() }, t('close'))]);
  out.focus();
}

function tokenDialog(url, again) {
  const name = h('input', { type: 'text', maxlength: '100', autocomplete: 'off' });
  const days = h('select', {}, [90, 365, 730, 0].map(d => h('option', { value: String(d), selected: d === 365 }, d ? t('scim.days', { n: d }) : t('scim.no_end'))));
  formDialog(t('scim.token_new'), [field(t('scim.token_name'), name, { required: true, help: t('scim.token_name_help') }), field(t('scim.validity'), days, { help: t('scim.valid_help') })],
    () => post('/scim/tokens', { name: name.value, days: Number(days.value) }), { label: t('scim.token_make'), said: null, then: async (r) => { tokenShown(url, r.token); await again(); } });
}

/** Until when a token is valid; a word tells what is wrong, not only a colour. */
const validity = (x) => (!x.expires_at ? t('scim.no_end') : x.expired ? h('strong', {}, t('scim.expired', { date: fmtDate(x.expires_at) }))
  : x.expires_soon ? h('strong', {}, t('scim.expires_soon', { date: fmtDate(x.expires_at) })) : fmtDate(x.expires_at));

export async function scimView() {
  const s = await get('/scim');
  const enabled = h('input', { type: 'checkbox', checked: s.enabled }), link = h('input', { type: 'checkbox', checked: s.link_existing });
  const cap = uid('cap');
  const form = settingsForm([field(t('scim.enabled'), enabled, { help: t('scim.enabled_help') }), field(t('scim.link'), link, { help: t('scim.link_help') })],
  () => put('/scim', { enabled: enabled.checked, link_existing: link.checked }));
  const remove = (x) => confirmDialog(t('scim.token_delete_title'), t('scim.token_delete_text', { name: x.name }), t('delete'), async () => { await del(`/scim/tokens/${x.id}`); announce(t('scim.token_deleted')); await again(); setTimeout(() => make.focus()); });
  // only the tokens are drawn anew, so that nothing chosen above gets lost
  const box = h('div', {});
  const draw = (tokens) => box.replaceChildren(tokens.length ? table(cap, [t('scim.token_name'), t('scim.valid'), t('scim.last_used'), t('actions')], tokens.map(x => h('tr', {}, h('th', { scope: 'row' }, x.name), h('td', {}, validity(x)),
    h('td', {}, x.last_used ? fmtDate(x.last_used) : t('scim.unused')), h('td', {}, rowButton(t('delete'), x.name, () => remove(x), 'danger'))))) : h('p', { class: 'muted' }, t('scim.no_tokens')));
  const again = async () => draw((await get('/scim')).tokens);
  const make = h('button', { type: 'button', class: 'btn', onclick: () => tokenDialog(s.url, again) }, t('scim.token_new'));
  draw(s.tokens);
  page(t('scim.title'), h('p', { class: 'help' }, t('scim.help')), form,
    h('h2', {}, t('scim.provider')), field(t('scim.url'), copyable(s.url), { help: t('scim.url_help') }),
    h('p', {}, s.last_request_at ? t('scim.state', { users: s.users, groups: s.groups, date: fmtDate(s.last_request_at) }) : t('scim.never')),
    h('h2', { id: cap }, t('scim.tokens')), h('p', { class: 'help' }, t('scim.tokens_help')),
    box, h('p', {}, make));
}
