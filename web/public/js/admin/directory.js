// Administration: sync of accounts and groups from a directory (LDAP).
import { h, field, announce } from '../dom.js?v=0.19.1';
import { get, post, put } from '../api.js?v=0.19.1';
import { t, fmtDate } from '../i18n.js?v=0.19.1';
import { page, errBox, formError } from '../ui.js?v=0.19.1';

/** Sync of people and groups from a directory (LDAP), with preview, run and the newest runs. */
function directoryPart(ds, runs) {
  const text = (v, o = {}) => h('input', { type: 'text', value: v ?? '', autocomplete: 'off', spellcheck: false, ...o });
  const check = (v) => h('input', { type: 'checkbox', checked: !!v });
  const num = (v, min, max) => h('input', { type: 'number', inputmode: 'numeric', min: String(min), max: String(max), value: String(v) });
  const sel = (v, opts, key) => h('select', {}, opts.map(o => h('option', { value: o, selected: v === o }, t(key + o))));
  const f = {
    enabled: check(ds.enabled), url: text(ds.url, { type: 'url', placeholder: 'ldaps://ldap.example.com' }), start_tls: check(ds.start_tls),
    ca_cert: h('textarea', { rows: '4', spellcheck: false }, ds.ca_cert || ''),
    bind_dn: text(ds.bind_dn, { placeholder: 'cn=serverinventory,ou=services,dc=example,dc=com' }),
    bind_password: h('input', { type: 'password', autocomplete: 'new-password', disabled: ds.password_env }),
    base_dn: text(ds.base_dn, { placeholder: 'dc=example,dc=com' }), user_filter: text(ds.user_filter), disabled_filter: text(ds.disabled_filter),
    attr_subject: text(ds.attr_subject), attr_email: text(ds.attr_email), attr_name: text(ds.attr_name), attr_username: text(ds.attr_username, { placeholder: 'uid' }),
    group_mode: sel(ds.group_mode, ['none', 'memberof', 'search'], 'directory.group_mode_'), attr_groups: text(ds.attr_groups),
    group_base_dn: text(ds.group_base_dn), group_filter: text(ds.group_filter), group_member_attr: text(ds.group_member_attr),
    group_name_attr: text(ds.group_name_attr), interval_minutes: num(ds.interval_minutes, 5, 10080), create_users: check(ds.create_users),
    disable_missing: check(ds.disable_missing),
    max_disable_percent: num(ds.max_disable_percent, 0, 100),
  };
  const body = () => {
    const b = {};
    for (const [k, el] of Object.entries(f)) b[k] = el.type === 'checkbox' ? el.checked : el.type === 'number' ? Number(el.value) : el.value;
    return b;
  };
  const err = errBox();
  const result = h('div', { role: 'status' });
  const counts = (c) => Object.entries(c || {}).filter(([, n]) => n).map(([k, n]) => `${t('directory.count_' + k)}: ${n}`).join(', ');
  const show = (r) => {
    result.replaceChildren(h('p', {}, t('directory.status_' + r.status), r.message ? ` ${t(r.message)}` : '', ' ', counts(r.counts)),
      r.notes?.length ? h('ul', {}, r.notes.map(n => { const [k, v] = n.split(/:(.*)/s); return h('li', {}, t('directory.note_' + k, { v })); })) : null,
      r.status === 'refused' ? h('button', { class: 'btn danger', type: 'button', onclick: () => run(false, true) }, t('directory.force')) : null);
  };
  const run = async (preview, force = false) => {
    try {
      const r = await post('/directory/run', { preview, force });
      formError(err, null); show(r);
      if (!preview) renderRuns(await get('/directory/runs'));
    } catch (e) { formError(err, e); }
  };
  const save = async () => { await put('/directory', body()); f.bind_password.value = ''; };
  const pwHelp = ds.password_env ? t('directory.password_env') : ds.password_set ? t('loginset.secret_set') : t('directory.password_help');
  const when = (x) => x ? fmtDate(x) : '';
  const runRows = (rs) => rs.map(r => h('li', {}, `${when(r.started_at)}: ${t('directory.status_' + r.status)}`, r.message ? ` ${t(r.message)}` : '',
    ` (${r.triggered_by || t(r.manual ? 'directory.by_deleted' : 'directory.schedule')})`, counts(r.counts) ? ` – ${counts(r.counts)}` : ''));
  const runBox = h('div', {});
  const renderRuns = (rs) => runBox.replaceChildren(rs.length ? h('ul', {}, runRows(rs)) : h('p', { class: 'muted' }, t('directory.no_runs')));
  renderRuns(runs);
  const form = h('form', { novalidate: true, onsubmit: async (ev) => {
    ev.preventDefault();
    try { await save(); formError(err, null); announce(t('saved')); } catch (e) { formError(err, e); }
  } }, h('p', { class: 'help' }, t('directory.help')),
    field(t('directory.enabled'), f.enabled, { help: t('directory.enabled_help') }),
    h('fieldset', {}, h('legend', {}, t('directory.connection')),
      field(t('directory.url'), f.url, { help: t('directory.url_help') }), field(t('directory.start_tls'), f.start_tls),
      field(t('directory.ca_cert'), f.ca_cert, { help: t('directory.ca_help') }),
      field(t('directory.bind_dn'), f.bind_dn), field(t('directory.password'), f.bind_password, { help: pwHelp })),
    h('fieldset', {}, h('legend', {}, t('directory.people')),
      field(t('directory.base_dn'), f.base_dn), field(t('directory.user_filter'), f.user_filter),
      field(t('directory.disabled_filter'), f.disabled_filter, { help: t('directory.disabled_help') }),
      field(t('directory.attr_subject'), f.attr_subject, { help: t('directory.subject_help') }),
      field(t('directory.attr_email'), f.attr_email), field(t('directory.attr_name'), f.attr_name),
      field(t('directory.attr_username'), f.attr_username, { help: t('directory.username_help') }),
      field(t('directory.create_users'), f.create_users),
      field(t('directory.disable_missing'), f.disable_missing, { help: t('directory.disable_help') }),
      field(t('directory.max_disable'), f.max_disable_percent, { help: t('directory.max_disable_help') })),
    h('fieldset', {}, h('legend', {}, t('directory.groups')),
      field(t('directory.group_mode'), f.group_mode), field(t('directory.attr_groups'), f.attr_groups),
      field(t('directory.group_base_dn'), f.group_base_dn, { help: t('directory.group_base_help') }),
      field(t('directory.group_filter'), f.group_filter), field(t('directory.group_member_attr'), f.group_member_attr),
      field(t('directory.group_name_attr'), f.group_name_attr)),
    field(t('directory.interval'), f.interval_minutes, { help: t('directory.interval_help') }),
    err, h('div', { class: 'row-actions' }, h('button', { class: 'btn primary', type: 'submit' }, t('save')),
      h('button', { class: 'btn', type: 'button', onclick: async () => { try { await save(); await run(true); } catch (e) { formError(err, e); } } }, t('directory.preview')),
      h('button', { class: 'btn', type: 'button', onclick: async () => { try { await save(); await run(false); } catch (e) { formError(err, e); } } }, t('directory.run'))),
    result);
  return [form, h('h2', {}, t('directory.runs')), runBox];
}

export async function directoryView() {
  const [settings, runs] = await Promise.all([get('/directory'), get('/directory/runs')]);
  page(t('directory.title'), ...directoryPart(settings, runs));
}
