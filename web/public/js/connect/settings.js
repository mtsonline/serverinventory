// How servers are reached: settings for one server, a list, a network or everywhere.
import { h, field, announce, dialog, uid } from '../dom.js?v=0.20.0';
import { get, put } from '../api.js?v=0.20.0';
import { t } from '../i18n.js?v=0.20.0';
import { app } from '../state.js?v=0.20.0';
import { errBox, formError, showError } from '../ui.js?v=0.20.0';
import { can, areaName, rowsEditor } from '../inventory/common.js?v=0.20.0';
import { CHANGE, SEE } from './common.js?v=0.20.0';

/** A credential in a choice or a list: its name, its user and the outpost it belongs to. */
const credentialText = (c) => `${c.name} (${c.username})${c.outpost ? `, ${t('credential.for_outpost', { name: c.outpost })}` : ''}`;
const option = (value, label, now) => h('option', { value, selected: value === now }, label);

/** Choice of one thing of many: a search and what was found. of: its texts; name(x): what a found one is called. */
function searchPicker(of, now, name) {
  const found = h('select', {}, h('option', { value: '' }, t('choose')), now ? h('option', { value: String(now.id), selected: true }, now.name || t('connection.hidden')) : null);
  const search = h('input', { type: 'search', autocomplete: 'off', maxlength: '200' });
  const status = h('p', { role: 'status', class: 'muted' });
  let timer, turn = 0;
  const load = async () => {
    const mine = ++turn;
    const d = await get(`${of.path}?${new URLSearchParams({ q: search.value.trim(), limit: '25' })}`);
    if (mine !== turn) return;
    const rows = d.hosts || d.items, chosen = found.value;
    found.replaceChildren(h('option', { value: '' }, t('choose')), ...rows.map(x => option(String(x.id), name(x), chosen)));
    if (!found.value && d.total === 1) found.value = String(rows[0].id);
    status.textContent = t(of.found, { n: d.total });
  };
  search.addEventListener('input', () => { clearTimeout(timer); timer = setTimeout(() => load().catch(() => { status.textContent = t('err.offline'); }), 250); });
  return { el: h('div', {}, field(of.search, search), status, field(of.label, found, { required: true })), get: () => (found.value ? Number(found.value) : null) };
}

const hostName = (x) => (x.name === x.address ? x.name : `${x.name} (${x.address})`);
/** Choice of a server. */
export const hostPicker = (label, search, id, name) => searchPicker({ path: '/hosts', found: 'connection.found', label, search }, id ? { id, name } : null, hostName);
/** Choice of a server or a website; now: {id, name} of the chosen one. */
export const picker = (kind, now, label) => (kind === 'sites' ? searchPicker({ path: '/sites', found: 'source.sites_found', label, search: t('source.site_search') }, now, x => `${x.name} (${x.host.name})`)
  : searchPicker({ path: '/hosts', found: 'connection.found', label, search: t('connection.jump_search') }, now, hostName));

/** Dialog for the settings at path ('' = everywhere). */
export async function connectionDialog(path, name) {
  const everywhere = path === '';
  const [s, credentials, outposts] = await Promise.all([get(`${path}/connection`), get('/credentials'), get('/outposts')]);
  const inherit = everywhere ? null : h('option', { value: '' }, t('connection.inherit'));
  const method = h('select', {}, inherit?.cloneNode(true), option('ssh', t('connection.method_ssh'), s.method), option('helper', t('connection.method_helper'), s.method), option('off', t('connection.method_off'), s.method));
  const port = h('input', { type: 'number', min: '1', max: '65535', value: s.port ?? '', inputmode: 'numeric' });
  const route = h('select', {}, inherit?.cloneNode(true), option('direct', t('connection.route_direct'), s.route), option('jump', t('connection.route_jump'), s.route), option('outpost', t('connection.route_outpost'), s.route));
  let jumpName = '';
  if (s.jump_host_id) jumpName = await get(`/hosts/${s.jump_host_id}`).then(x => x.name, () => '');
  const jump = hostPicker(t('connection.jump_host'), t('connection.jump_search'), s.jump_host_id, jumpName);
  const outpost = h('select', {}, h('option', { value: '' }, t('choose')), outposts.map(o => option(String(o.id), o.name, String(s.outpost_id))));
  const place = h('div', {}, outposts.length ? field(t('connection.outpost'), outpost, { required: true }) : h('p', { class: 'notice' }, t('connection.no_outposts'), ' ', h('a', { href: '#/outposts', onclick: () => dlg.close() }, t('nav.outposts'))));
  const legacy = h('select', {}, inherit?.cloneNode(true), option('no', t('no'), s.legacy === false ? 'no' : ''), option('yes', t('yes'), s.legacy ? 'yes' : ''));
  const visit = h('select', {}, inherit?.cloneNode(true), option('yes', t('yes'), s.visit ? 'yes' : ''), option('no', t('no'), s.visit === false ? 'no' : ''));
  const rows = rowsEditor(t('connection.credentials'), t('connection.add_credential'), (id) => {
    const pick = h('select', {}, h('option', { value: '' }, t('choose')), credentials.map(c => option(String(c.id), credentialText(c), String(id))));
    return { fields: field(t('credential.one'), pick), get: () => (pick.value ? Number(pick.value) : null) };
  }, s.credentials || [], { ordered: true });
  const own = h('input', { type: 'checkbox', checked: s.credentials !== null });
  const show = () => { jump.el.hidden = route.value !== 'jump'; place.hidden = route.value !== 'outpost'; rows.el.hidden = !everywhere && !own.checked; };
  route.addEventListener('change', show); own.addEventListener('change', show); show();
  const err = errBox();
  const dlg = dialog(everywhere ? t('connection.edit_global') : t('connection.edit_title', { name }), [h('p', { class: 'help' }, t(everywhere ? 'connection.help_global' : 'connection.help')),
    field(t('connection.method'), method, { help: t('connection.method_help') }), field(t('connection.route'), route), jump.el, place,
    field(t('connection.port'), port, { help: everywhere ? null : t('connection.port_help'), required: everywhere }),
    field(t('connection.legacy'), legacy, { help: t('connection.legacy_help') }), field(t('connection.visit'), visit, { help: t('connection.visit_help') }),
    everywhere ? null : field(t('connection.own_credentials'), own), credentials.length ? null : h('p', { class: 'notice' }, t('connection.no_credentials')), rows.el,
    h('p', { class: 'help' }, t('connection.order_help')), err], [
    h('button', { class: 'btn primary', onclick: async () => {
      try {
        await put(`${path}/connection`, { method: method.value || null, port: port.value ? Number(port.value) : null, route: route.value || null,
          jump_host_id: route.value === 'jump' ? jump.get() : null, outpost_id: route.value === 'outpost' && outpost.value ? Number(outpost.value) : null, legacy: legacy.value ? legacy.value === 'yes' : null,
          visit: visit.value ? visit.value === 'yes' : null, credentials: everywhere || own.checked ? rows.get() : null });
        dlg.close(); announce(t('saved')); app.route();
      } catch (e) { formError(err, e); }
    } }, t('save')), h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

const editButton = (path, name) => (can(CHANGE) ? h('button', { type: 'button', class: 'btn', onclick: () => connectionDialog(path, name).catch(showError) }, t('connection.edit')) : null);

const METHOD = (m) => t(`connection.method_${m}`);
const ROUTE = (r) => t(`connection.route_${r}`);
const list = (names) => (names.length ? h('ol', { class: 'plain-ol' }, names.map(c => h('li', {}, credentialText(c), c.enabled ? null : ` – ${t('credential.disabled')}`))) : t('connection.no_credential'));

/** What is set at a list, a network or everywhere itself. */
export async function connectionSection(path, name) {
  if (!can(SEE) && !can(CHANGE)) return null;
  const [s, credentials, outposts] = await Promise.all([get(`${path}/connection`), get('/credentials'), get('/outposts')]);
  const jump = s.jump_host_id ? await get(`/hosts/${s.jump_host_id}`).catch(() => null) : null;
  const rows = [
    ['connection.method', s.method && METHOD(s.method)],
    ['connection.route', s.route && [ROUTE(s.route), jump ? [': ', h('a', { href: `#/hosts/${jump.id}` }, jump.name)] : null, s.outpost_id ? `: ${outposts.find(o => o.id === s.outpost_id)?.name}` : null]],
    ['connection.port', s.port && String(s.port)],
    ['connection.legacy', s.legacy === null ? null : t(s.legacy ? 'yes' : 'no')],
    ['connection.visit', s.visit === null ? null : t(s.visit ? 'yes' : 'no')],
    ['connection.credentials', s.credentials && list(s.credentials.map(id => credentials.find(c => c.id === id)).filter(Boolean))],
  ];
  const set = path === '' ? rows : rows.filter(r => r[1]);
  return h('section', { class: 'card' }, h('h2', {}, t(path === '' ? 'connection.global' : 'connection.title')), h('p', { class: 'help' }, t(path === '' ? 'connection.help_global' : 'connection.help')),
    set.length ? h('dl', { class: 'facts' }, set.flatMap(([k, v]) => [h('dt', {}, t(k)), h('dd', {}, v)])) : h('p', { class: 'muted' }, t('connection.nothing_set')), editButton(path, name));
}

/** What counts for one server, with where it comes from. */
export async function effectiveSection(path, name) {
  const e = await get(`${path}/effective`);
  const from = (k) => {
    const s = e.from[k];
    if (!s) return null;
    const text = s.kind === 'host' ? t('connection.from_host') : s.kind === 'global' ? t('connection.from_global') : s.name ? t(`connection.from_${s.kind}`, { name: areaName(s) }) : t(`connection.from_hidden_${s.kind}`);
    return h('span', { class: 'muted block' }, text);
  };
  const conflict = (k) => e.conflicts.find(c => c.setting === k);
  const row = (k, content) => [h('dt', {}, t(`connection.${k}`)), h('dd', {}, conflict(k)
    ? h('strong', { class: 'error' }, `▲ ${t('connection.conflict', { lists: conflict(k).lists.map(l => l.name || t('connection.hidden')).join(', ') })}`) : [content, from(k)])];
  const id = uid('conn');
  return h('section', { class: 'card', 'aria-labelledby': id }, h('h2', { id }, t('connection.title')),
    e.conflicts.length ? h('p', { class: 'notice' }, t('connection.conflict_help')) : null,
    h('dl', { class: 'facts' }, row('method', METHOD(e.method)),
      e.method !== 'ssh' ? null : [row('route', e.route === 'jump' ? [ROUTE('jump'), ': ', e.jump_host_id ? (e.jump_host ? h('a', { href: `#/hosts/${e.jump_host_id}` }, e.jump_host) : t('connection.hidden')) : t('connection.jump_gone')]
        : e.route === 'outpost' ? [ROUTE('outpost'), ': ', e.outpost || t('connection.jump_gone'), e.outpost_logs_in ? h('span', { class: 'block' }, t('connection.outpost_logs_in')) : null] : ROUTE('direct')),
        row('port', String(e.port)), row('legacy', t(e.legacy ? 'yes' : 'no')), row('credentials', list(e.credential_names))], row('visit', t(e.visit ? 'yes' : 'no'))), editButton(path, name));
}
