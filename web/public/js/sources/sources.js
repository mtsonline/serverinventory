// Sources: Git repositories and folders with texts about servers and websites. Add, change, read, delete.
import { h, field, announce, dialog, uid } from '../dom.js?v=0.26.0';
import { get, post, put, del } from '../api.js?v=0.26.0';
import { t, fmtDate } from '../i18n.js?v=0.26.0';
import { app } from '../state.js?v=0.26.0';
import { page, errBox, formError, showError, confirmDialog, table, rowButton } from '../ui.js?v=0.26.0';
import { picker } from '../connect/settings.js?v=0.26.0';
import { copyBox } from '../connect/common.js?v=0.26.0';
import { listHref } from '../lists/list.js?v=0.26.0';
import { num } from '../lists/shares.js?v=0.26.0';
import { follow, mark } from './common.js?v=0.26.0';

const KINDS = ['git', 'folder', 'server'];
const ABOUT = ['hosts', 'lists', 'networks', 'sites'];
const LEVEL = { ok: 'good', partly: 'soft', new: 'none' };

const isSSH = (url) => /^ssh:/i.test(url.trim()) || (!url.includes('://') && /^[^/\s]+:[^/]/.test(url.trim()));
const due = (s) => s.enabled && (s.reading || new Date(s.next_at) <= Date.now());

function state(s) {
  if (!s.enabled) return mark('none', t('source.off'));
  if (s.offered_key) return s.host_key ? mark('critical', t('source.key_changed')) : mark('none', t('source.key_new'));
  return mark(LEVEL[s.state] || 'hard', t(`source.state_${s.state}`));
}

/** The state of a source with what was read and when. */
const stateCell = (s) => [state(s), due(s) ? h('span', { class: 'block' }, t(s.reading ? 'source.reading' : 'source.waiting')) : null,
  s.readable ? null : h('span', { class: 'block error' }, `▲ ${t('credential.unreadable')}`),
  s.read_at ? h('span', { class: 'muted block' }, t('source.read', { time: fmtDate(s.read_at), n: num(s.files) })) : null,
  s.skipped ? h('span', { class: 'muted block' }, t('source.skipped', { n: num(s.skipped) })) : null,
  s.waiting ? h('span', { class: 'muted block' }, t('model.waiting', { n: num(s.waiting) })) : null, s.unasked ? h('span', { class: 'muted block' }, t('model.unasked', { n: num(s.unasked) })) : null];
const openCell = (s) => (s.open ? h('a', { href: listHref('suggestions', { source: s.id }) }, num(s.open), h('span', { class: 'sr-only' }, ` ${t('source.open_of', { name: s.name })}`)) : '0');

/** Whether the language model runs. */
const modelCell = (m) => [mark({ ok: 'good', unreachable: 'hard', off: 'none' }[m.state], t(`model.${m.state}`, { name: m.name })),
  m.state === 'unreachable' && m.seen_at ? h('span', { class: 'muted block' }, t('model.seen', { time: fmtDate(m.seen_at) })) : null, h('span', { class: 'muted block' }, t(`model.${m.state}_help`))];

/** The public key to enter at the Git server. */
function keyDialog(s) {
  const dlg = dialog(t('source.key_title', { name: s.name }), [h('p', {}, t('source.key_text')), copyBox(t('source.key'), s.public_key)],
    [h('button', { class: 'btn', onclick: () => { dlg.close(); app.route(); } }, t('close'))]);
}

/** Question before the key of the Git server is confirmed. */
function trustDialog(s) {
  const err = errBox();
  const dlg = dialog(t('source.trust_title', { name: s.name }), [h('p', {}, t('source.trust_text')),
    s.host_key ? h('p', { class: 'notice' }, h('strong', {}, `✕ ${t('source.trust_changed')}`)) : null,
    h('dl', { class: 'facts' }, h('dt', {}, t('source.trust_now')), h('dd', {}, h('code', {}, s.offered_key)), s.host_key ? [h('dt', {}, t('key.before')), h('dd', {}, h('code', {}, s.host_key))] : null), err], [
    h('button', { class: `btn ${s.host_key ? 'danger' : 'primary'}`, onclick: async () => {
      try { await post(`/sources/${s.id}/trust`, { fingerprint: s.offered_key }); dlg.close(); announce(t('key.trusted')); app.route(); } catch (e) { formError(err, e); }
    } }, t('key.trust')), h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

/** Dialog to add (s missing) or change a source. */
async function sourceDialog(s) {
  const [lists, networks] = await Promise.all([get('/lists'), get('/networks')]);
  const text = (value, max, attrs = {}) => h('input', { type: 'text', autocomplete: 'off', autocapitalize: 'none', spellcheck: false, maxlength: String(max), value: value || '', ...attrs });
  const name = text(s?.name, 200, { spellcheck: true });
  const kind = h('select', {}, KINDS.map(k => h('option', { value: k, selected: s?.kind === k }, t(`source.kind_${k}`))));
  const url = text(s?.url, 1000), branch = text(s?.branch, 200), user = text(s?.username, 100);
  const login = h('select', {});
  const password = h('input', { type: 'password', autocomplete: 'new-password', maxlength: '1000' });
  const fresh = h('input', { type: 'checkbox' });
  const paths = Object.fromEntries(KINDS.map(k => [k, text(s?.kind === k ? s.path : '', 500)]));
  const on = picker('hosts', s?.on, t('source.on'));
  const what = h('select', {}, h('option', { value: '' }, t('source.about_all')), ABOUT.map(k => h('option', { value: k, selected: s?.about?.kind === k }, t(`source.about_${k}`))));
  const choice = (list, now) => { const c = h('select', {}, h('option', { value: '' }, t('choose')), list.map(x => h('option', { value: String(x.id), selected: x.id === now }, x.name))); return c; };
  const mine = (k) => (s?.about?.kind === k ? s.about : null);
  const places = { lists: choice(lists, mine('lists')?.id), networks: choice(networks, mine('networks')?.id) };
  const about = { hosts: picker('hosts', mine('hosts'), t('source.about_hosts')), sites: picker('sites', mine('sites'), t('source.about_sites')),
    ...Object.fromEntries(Object.entries(places).map(([k, c]) => [k, { el: field(t(`source.about_${k}`), c, { required: true }), get: () => (c.value ? Number(c.value) : null) }])) };
  const hours = h('input', { type: 'number', min: '1', max: '720', inputmode: 'numeric', value: String(s?.every_hours || 24) });
  const enabled = h('input', { type: 'checkbox', checked: s?.enabled ?? true });

  const userBox = field(t('source.username'), user, { help: t('source.username_help') });
  const passBox = field(t('source.password'), password, { help: t(s?.login === 'password' ? 'source.password_keep' : 'source.password_help') });
  const freshBox = field(t('source.new_key'), fresh, { help: t('source.new_key_help') });
  const keyHelp = h('p', { class: 'help' }, t('source.key_help'));
  const git = h('div', {}, field(t('source.url'), url, { required: true, help: t('source.url_help') }), field(t('source.login'), login), keyHelp, userBox, passBox, freshBox,
    field(t('source.branch'), branch, { help: t('source.branch_help') }), field(t('source.path_git'), paths.git, { help: t('source.path_git_help') }));
  const folder = field(t('source.path_folder'), paths.folder, { required: true, help: t('source.path_folder_help') });
  const server = h('div', {}, on.el, field(t('source.path_server'), paths.server, { required: true, help: t('source.path_server_help') }));
  let ssh = null;
  const show = () => {
    git.hidden = kind.value !== 'git'; folder.hidden = kind.value !== 'folder'; server.hidden = kind.value !== 'server';
    if (ssh !== isSSH(url.value)) { // which ways to log in there are depends on the address
      const now = login.value || s?.login;
      ssh = isSSH(url.value);
      login.replaceChildren(...(ssh ? ['key', 'password'] : ['none', 'password']).map(l => h('option', { value: l, selected: l === now }, t(`source.login_${l}`))));
    }
    userBox.hidden = ssh || login.value !== 'password'; // over SSH the name is part of the address
    passBox.hidden = login.value !== 'password'; keyHelp.hidden = login.value !== 'key';
    freshBox.hidden = login.value !== 'key' || s?.login !== 'key';
    for (const k of ABOUT) about[k].el.hidden = what.value !== k;
  };
  for (const c of [kind, login, what]) c.addEventListener('change', show);
  url.addEventListener('input', show); show();

  const err = errBox();
  const dlg = dialog(s ? t('area.edit_title', { name: s.name }) : t('source.new'), [field(t('source.name'), name, { required: true }), field(t('source.kind'), kind), git, folder, server,
    field(t('source.about'), what, { help: t('source.about_help') }), ABOUT.map(k => about[k].el), field(t('source.hours'), hours, { required: true }), field(t('source.enabled'), enabled), err], [
    h('button', { class: 'btn primary', onclick: async () => {
      const isGit = kind.value === 'git', how = isGit ? login.value : 'none', id = what.value ? about[what.value].get() : null;
      if (what.value && !id || kind.value === 'server' && !on.get()) { err.textContent = t('source.choose'); err.hidden = false; return; }
      const body = { name: name.value, kind: kind.value, url: isGit ? url.value : '', branch: isGit ? branch.value.trim() : '', path: paths[kind.value].value, on_host_id: kind.value === 'server' ? on.get() : null,
        about: what.value ? { kind: what.value, id } : null, login: how, username: how === 'password' && !ssh ? user.value.trim() : '', password: how === 'password' ? password.value : '',
        new_key: how === 'key' && fresh.checked, every_hours: Number(hours.value), enabled: enabled.checked };
      try {
        const now = s ? await put(`/sources/${s.id}`, body) : await post('/sources', body);
        dlg.close(); announce(t('saved'));
        await app.route();
        if (now.public_key && now.public_key !== s?.public_key) keyDialog(now);
      } catch (e) { formError(err, e); }
    } }, t('save')), h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

function where(s) {
  if (s.kind === 'git') return h('code', {}, s.url + (s.path ? ` · ${s.path}` : ''));
  return [s.on ? [h('a', { href: `#/hosts/${s.on.id}` }, s.on.name), ': '] : null, h('code', {}, s.path)];
}

export async function sourcesView() {
  const [list, model] = await Promise.all([get('/sources'), get('/model')]);
  const busy = (s, m) => due(s) || (m.state === 'ok' && s.enabled && s.waiting > 0);
  const modelBox = h('p', { class: 'model' }, modelCell(model));
  const id = uid('sources');
  const cells = new Map(list.map(s => [s.id, { state: h('td', {}, stateCell(s)), open: h('td', {}, openCell(s)) }]));
  const err = errBox();
  const read = async (s) => { try { await post(`/sources/${s.id}/read`); announce(t('source.asked')); watch(); formError(err, null); } catch (e) { formError(err, e); } };
  const asked = list.filter(s => s.offered_key);
  const tbl = table(id, [t('source.name'), t('source.about'), t('source.state'), t('nav.suggestions'), t('actions')], list.map(s => h('tr', {},
    h('th', { scope: 'row' }, s.name, h('span', { class: 'muted block normal' }, t(`source.kind_${s.kind}`)), h('span', { class: 'block normal' }, where(s))),
    h('td', {}, s.about ? h('a', { href: `#/${s.about.kind}/${s.about.id}` }, s.about.name) : t('source.about_all')), cells.get(s.id).state, cells.get(s.id).open,
    h('td', {}, h('div', { class: 'row-actions' }, rowButton(t('edit'), s.name, () => sourceDialog(s).catch(showError)), s.enabled ? rowButton(t('source.read_now'), s.name, () => read(s)) : null,
      s.public_key ? rowButton(t('source.key_show'), s.name, () => keyDialog(s)) : null,
      rowButton(t('delete'), s.name, () => confirmDialog(t('source.delete_title'), t('source.delete_text', { name: s.name }), t('delete'), async () => { await del(`/sources/${s.id}`); announce(t('source.deleted')); app.route(); }), 'danger'))))));
  page(t('nav.sources'), h('p', { class: 'help' }, t('source.help')), h('p', { class: 'help' }, t('source.secrets_help')), h('h2', {}, t('model.title')), modelBox, h('h2', {}, t('nav.sources')),
    h('p', {}, h('button', { type: 'button', class: 'btn primary', onclick: () => sourceDialog(null).catch(showError) }, t('source.new'))),
    asked.map(s => h('div', { class: 'notice' }, h('p', {}, h('strong', {}, t(s.host_key ? 'source.key_changed' : 'source.key_new')), `: ${s.name}`), h('button', { type: 'button', class: 'btn', onclick: () => trustDialog(s) }, t('source.trust')))), err,
    list.length ? [h('p', { id }, t('source.count', { n: num(list.length) })), tbl] : h('p', { class: 'muted' }, t('source.none')));

  let watching = false;
  /** Shows what changes while sources are read, without moving anything a person is using. */
  function watch() {
    if (watching || !list.length) return;
    watching = true;
    follow(tbl, async () => {
      const [now, m] = await Promise.all([get('/sources'), get('/model')]);
      modelBox.replaceChildren(...h('p', {}, modelCell(m)).childNodes);
      for (const s of now) { const c = cells.get(s.id); if (c) { c.state.replaceChildren(...h('td', {}, stateCell(s)).childNodes); c.open.replaceChildren(openCell(s)); } }
      if (now.some(s => s.offered_key && !asked.some(a => a.id === s.id && a.offered_key === s.offered_key)) && !document.querySelector('dialog[open]')) { app.route(); return true; }
      watching = now.some(s => busy(s, m));
      return !watching;
    });
  }
  if (list.some(s => busy(s, model))) watch();
}
