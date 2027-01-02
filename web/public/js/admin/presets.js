// Administration: what people find in menu and start page, for a person, a group, a role or everyone; and a look at what somebody sees.
import { h, field, announce, uid } from '../dom.js?v=0.28.3';
import { get, post, put, del } from '../api.js?v=0.28.3';
import { t } from '../i18n.js?v=0.28.3';
import { app, goto } from '../state.js?v=0.28.3';
import { page, errBox, formError, confirmDialog, table, rowButton, roleName, guardForm, saved, saveOnce } from '../ui.js?v=0.28.3';
import { inventoryPages } from '../inventory/index.js?v=0.28.3';
import { known, menuViews, viewName } from '../layout/common.js?v=0.28.3';
import { SUPPLIED, board } from '../layout/tiles.js?v=0.28.3';
import { layoutForm } from '../layout/editor.js?v=0.28.3';

const PARTS = ['start', 'tiles', 'pages', 'views', 'looks'];
const PLACE = '#/admin/presets';

async function targets() {
  const [users, groups, roles] = await Promise.all([get('/users'), get('/groups'), get('/roles')]);
  const people = users.filter(u => u.kind !== 'deleted');
  const person = (u) => (u.name ? `${u.name} (${u.email})` : u.email);
  return { people, groups, roles, person,
    /** "Gruppe Betrieb" */
    of: (p) => {
      const find = (l, id, name) => { const x = l.find(y => y.id === id); return x ? name(x) : String(id); };
      if (p.user_id) return t('preset.for_user', { name: find(people, p.user_id, person) });
      if (p.group_id) return t('preset.for_group', { name: find(groups, p.group_id, g => g.name) });
      return p.role_id ? t('preset.for_role', { name: find(roles, p.role_id, roleName) }) : t('preset.for_all');
    } };
}

async function listView() {
  const [l, who] = await Promise.all([get('/presets'), targets()]);
  const id = uid('presets');
  const person = h('select', {}, who.people.filter(u => !u.disabled).map(u => h('option', { value: String(u.id) }, who.person(u))));
  page(t('preset.title'), h('p', { class: 'help', id }, t('preset.help')), h('p', {}, h('a', { class: 'btn primary', href: `${PLACE}/new` }, t('preset.new'))),
    l.length ? table(id, [t('preset.for'), t('preset.decides'), t('preset.rank'), t('preset.change'), t('actions')], l.map(p => h('tr', {}, h('th', { scope: 'row' }, who.of(p)),
      h('td', {}, PARTS.filter(k => p.settings[k] !== undefined).map(k => t(`layout.${k}`)).join(', ') || t('empty')), h('td', {}, p.group_id || p.role_id ? String(p.rank) : t('empty')), h('td', {}, t(p.fixed ? 'preset.is_fixed' : 'preset.is_open')),
      h('td', {}, h('div', { class: 'row-actions' }, h('a', { class: 'btn small', href: `${PLACE}/${p.id}` }, t('edit'), h('span', { class: 'sr-only' }, ` ${who.of(p)}`)),
        rowButton(t('delete'), who.of(p), () => confirmDialog(t('preset.delete_title'), t('preset.delete_text', { name: who.of(p) }), t('delete'), async () => { await del(`/presets/${p.id}`); announce(t('preset.deleted')); app.route(); }), 'danger')))))) : h('p', { class: 'muted' }, t('preset.none')),
    h('section', { class: 'card' }, h('h2', {}, t('preset.look')), h('p', { class: 'help' }, t('preset.look_help')), h('form', { onsubmit: (ev) => { ev.preventDefault(); goto(`${PLACE}/user${person.value}`); } }, field(t('preset.person'), person), h('button', { class: 'btn', type: 'submit' }, t('preset.look_button')))));
}

async function editView(id) {
  const [l, who] = await Promise.all([get('/presets'), targets()]);
  const p = id ? l.find(x => x.id === id) : { settings: {}, rank: 0, fixed: false };
  if (!p) return page(t('notfound.title'), h('p', {}, t('notfound.text')));
  const options = { user: who.people.map(u => [u.id, who.person(u)]), group: who.groups.map(g => [g.id, g.name]), role: who.roles.map(r => [r.id, roleName(r)]) };
  const kind = h('select', { onchange: () => show() }, ['all', 'role', 'group', 'user'].map(k => h('option', { value: k }, t(`preset.kind_${k}`))));
  const one = h('select', {}), oneField = field(t('preset.which'), one, { required: true });
  const rank = h('input', { type: 'number', min: '0', max: '1000', value: String(p.rank), inputmode: 'numeric' }), rankField = field(t('preset.rank'), rank, { help: t('preset.rank_help') });
  const fixed = h('input', { type: 'checkbox', checked: p.fixed });
  const ranked = () => (id ? !!(p.group_id || p.role_id) : ['group', 'role'].includes(kind.value));
  const show = () => {
    oneField.hidden = one.disabled = kind.value === 'all';
    one.replaceChildren(...(options[kind.value] || []).map(([v, x]) => h('option', { value: String(v) }, x)));
    rankField.hidden = rank.disabled = !ranked();
  };
  show();
  const form = await layoutForm({ set: p.settings, now: { tiles: SUPPLIED }, preset: true });
  const err = errBox();
  let savedId = id; // of a new one: known as soon as it is created
  const save = saveOnce(() => el, async () => {
    const to = { user_id: null, group_id: null, role_id: null };
    if (!id && kind.value !== 'all') to[`${kind.value}_id`] = Number(one.value);
    const body = { ...to, rank: ranked() ? Number(rank.value) : 0, fixed: fixed.checked, settings: form.get() };
    try { if (savedId) await put(`/presets/${savedId}`, body); else savedId = (await post('/presets', body)).id; return () => saved(PLACE); } catch (e) { formError(err, e); return false; }
  });
  const el = h('form', { onsubmit: (ev) => { ev.preventDefault(); save(); } }, h('section', { class: 'card' }, h('h2', {}, t('preset.for')), id ? h('p', {}, who.of(p)) : [field(t('preset.kind'), kind), oneField], rankField, field(t('preset.fixed'), fixed, { help: t('preset.fixed_help') })),
    form.el, err, h('div', { class: 'actions' }, h('button', { class: 'btn primary', type: 'submit' }, t('save')), h('a', { class: 'btn', href: PLACE }, t('cancel'))));
  page(id ? t('preset.edit_title', { name: who.of(p) }) : t('preset.new'), h('p', { class: 'help' }, t('preset.edit_help')), el);
  guardForm(el, save);
}

/** What a person finds, with their rights. */
async function lookView(number) {
  const who = await get(`/presets/preview?user=${number}`);
  const l = who.layout, [what, name] = (l.start || 'home').split(':');
  const start = what === 'page' ? t(`nav.${name}`) : what === 'view' ? (known(name, who) ? viewName(known(name, who)) : t('tile.gone_name')) : t('nav.overview');
  const open = inventoryPages(who), pages = open.filter(p => !l.pages || l.pages.includes(p)), views = menuViews(who);
  const b = board(who, number);
  const items = (list) => (list.length ? h('ul', { class: 'columns plain' }, list.map(x => h('li', {}, x))) : h('p', { class: 'muted' }, t('empty')));
  page(t('preset.look_title', { name: who.name }), h('p', { class: 'notice' }, t('preset.look_note', { name: who.name })), h('p', {}, h('a', { class: 'btn', href: PLACE }, t('preset.back'))),
    h('section', { class: 'card' }, h('h2', {}, t('layout.start')), h('p', {}, start)),
    h('section', { class: 'card' }, h('h2', {}, t('layout.pages')), items(pages.map(p => t(`nav.${p}`))), h('h3', {}, t('views.title')), items(views.map(viewName))),
    h('section', { class: 'card' }, h('h2', {}, t('preset.locked')), items(l.fixed.map(f => (f.startsWith('looks:') ? `${t('layout.looks')}: ${t(`nav.${f.slice(6)}`)}` : t(`layout.${f}`))))),
    h('h2', {}, t('nav.overview')), b.left ? h('p', { class: 'notice' }, t('preset.left_out', { n: b.left })) : null, b.count ? b.el : h('p', { class: 'muted' }, t('tile.no_tiles')));
  b.load();
}

/** what: nothing for the list, "new", the number of a preset, or "user12" to look at what a person sees. */
export function presetsView(what) {
  if (what === 'new') return editView(0);
  if (what?.startsWith('user')) return lookView(Number(what.slice(4)));
  return what ? editView(Number(what)) : listView();
}
