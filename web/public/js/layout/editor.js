// The form in which a person arranges start page, tiles and menu, and admins preset them; both decide the same things.
import { h, field, announce, dialog, uid } from '../dom.js?v=0.26.1';
import { t } from '../i18n.js?v=0.26.1';
import { state } from '../state.js?v=0.26.1';
import { markDirty, rowButton } from '../ui.js?v=0.26.1';
import { partsOf } from '../lists/kinds.js?v=0.26.1';
import { KINDS, seesKind, known, findView, refOf, viewName } from './common.js?v=0.26.1';
import { TYPES, tileName } from './tiles.js?v=0.26.1';

/** The pages a menu can have, in its order; the server knows the same. */
export const PAGES = ['search', 'notices', 'warnings', 'maintenance', 'history', 'hosts', 'sites', 'apps', 'containers', 'updates', 'changes', 'calendar', 'folders', 'doors', 'backups', 'privacy', 'register', 'suggestions', 'networks', 'lists', 'contacts', 'found', 'connections', 'helpers', 'outposts', 'hostkeys', 'sources'];
const LISTS = KINDS.filter(k => !['calendar', 'history'].includes(k)); // those with columns

const option = (value, text, selected) => h('option', { value, selected: value === selected }, text);

/** The views as groups of options: own ones, those for everyone, those of the app. preset: only what everybody can open. */
export function viewOptions(kinds, selected, preset = false) {
  const l = state.layout.saved.filter(v => kinds.includes(v.kind)), app = state.layout.supplied.filter(v => kinds.includes(v.kind) && (preset || seesKind(v.kind)));
  const group = (label, views, prefix = '') => (views.length ? h('optgroup', { label }, views.map(v => option(prefix + refOf(v), viewName(v), prefix + selected))) : null);
  return (prefix = '') => [preset ? null : group(t('views.mine'), l.filter(v => !v.everyone), prefix), group(t('views.for_all'), l.filter(v => v.everyone), prefix), group(t('views.supplied'), app, prefix)].filter(Boolean);
}

/** Dialog for one tile; x: null for a new one. */
function tileDialog(x, preset, done) {
  const type = h('select', { onchange: () => views() }, Object.keys(TYPES).map(k => option(k, t(`tile.type_${k}`), x?.type || 'list')));
  const view = h('select', { onchange: () => groups() });
  const by = h('select', {});
  const rows = h('input', { type: 'number', min: '1', max: '25', value: String(x?.rows || 5), inputmode: 'numeric' });
  const title = h('input', { type: 'text', maxlength: '100', autocomplete: 'off', value: x?.title || '' });
  const wide = h('input', { type: 'checkbox', checked: x ? !!x.wide : false });
  const parts = { view: field(t('tile.view'), view), by: field(t('tile.by'), by), rows: field(t('tile.rows'), rows, { help: t('tile.rows_help') }) };
  function views() {
    const kinds = TYPES[type.value];
    parts.view.hidden = !kinds;
    parts.rows.hidden = rows.disabled = !['list', 'share'].includes(type.value);
    if (kinds) {
      const now = view.value || x?.view;
      view.replaceChildren(...viewOptions(kinds, now, preset)());
      if (view.selectedIndex < 0) view.selectedIndex = 0;
    }
    return groups();
  }
  async function groups() {
    parts.by.hidden = type.value !== 'share';
    if (parts.by.hidden) return;
    const now = by.value || x?.by, l = (await partsOf(known(view.value).kind)).groups;
    by.replaceChildren(...l.map(g => option(g.by, g.label, now)));
  }
  const send = async (ev) => {
    ev.preventDefault();
    const kinds = TYPES[type.value];
    dlg.close();
    done({ type: type.value, ...(kinds ? { view: view.value } : {}), ...(type.value === 'share' ? { by: by.value } : {}), ...(parts.rows.hidden ? {} : { rows: Number(rows.value) }),
      ...(title.value.trim() ? { title: title.value.trim() } : {}), ...(wide.checked ? { wide: true } : {}) });
  };
  views();
  const id = uid('form');
  const dlg = dialog(t(x ? 'tile.edit_title' : 'tile.add_title'), h('form', { id, onsubmit: send }, field(t('tile.type'), type), parts.view, parts.by, parts.rows,
    field(t('tile.title'), title, { help: t('tile.title_help') }), field(t('tile.wide'), wide)), [
    h('button', { class: 'btn primary', type: 'submit', form: id }, t('tile.take')), h('button', { type: 'button', class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

/** The list of the tiles: with buttons to move, and by pulling as well. */
function tilesEditor(tiles, preset) {
  const list = h('ol', { class: 'rows tile-rows' });
  const get = () => [...list.children].map(li => li.tile);
  const renumber = (li) => { markDirty(); announce(t('row.moved', { n: [...list.children].indexOf(li) + 1 })); };
  function row(x) {
    const name = h('span', {}), about = h('span', { class: 'muted block' });
    const li = h('li', {});
    const label = async () => {
      const v = TYPES[li.tile.type] && await findView(li.tile.view);
      name.textContent = await tileName(li.tile, v);
      about.textContent = [t(`tile.type_${li.tile.type}`), li.tile.rows ? t('tile.rows_n', { n: li.tile.rows }) : '', li.tile.wide ? t('tile.is_wide') : ''].filter(Boolean).join(' · ');
      buttons.replaceChildren(rowButton(t('edit'), name.textContent, () => tileDialog(li.tile, preset, (y) => { li.tile = y; markDirty(); label(); })),
        mover(-1, 'row.up'), mover(1, 'row.down'), rowButton(t('remove'), name.textContent, () => { const next = li.nextElementSibling || li.previousElementSibling; li.remove(); markDirty(); (next?.querySelector('button') || add).focus(); }));
    };
    const mover = (by, key) => rowButton(t(key), name.textContent, (ev) => {
      const to = by < 0 ? li.previousElementSibling : li.nextElementSibling;
      if (!to) return;
      if (by < 0) to.before(li); else to.after(li);
      ev.currentTarget.focus(); renumber(li);
    });
    const buttons = h('div', { class: 'row-actions' });
    // pulling is only for the mouse and only an addition: the buttons do the same
    const grip = h('span', { class: 'grip', 'aria-hidden': 'true', title: t('tile.pull'), onpointerdown: () => { li.draggable = true; }, onpointerup: () => { li.draggable = false; } }, '⠿');
    li.append(grip, h('div', {}, name, about, buttons));
    li.addEventListener('dragstart', (ev) => { ev.dataTransfer.effectAllowed = 'move'; ev.dataTransfer.setData('text/plain', name.textContent); li.classList.add('pulled'); });
    li.addEventListener('dragend', () => { li.draggable = false; li.classList.remove('pulled'); renumber(li); });
    li.tile = x;
    label();
    return li;
  }
  list.addEventListener('dragover', (ev) => {
    const li = list.querySelector('.pulled'), over = ev.target.closest('.tile-rows > li');
    if (!li || !over) return;
    ev.preventDefault();
    if (over === li) return;
    const r = over.getBoundingClientRect();
    if (ev.clientY < r.top + r.height / 2) over.before(li); else over.after(li);
  });
  list.addEventListener('drop', (ev) => ev.preventDefault());
  list.append(...tiles.map(row));
  const add = h('button', { type: 'button', class: 'btn', onclick: () => tileDialog(null, preset, (x) => { const li = row(x); list.append(li); markDirty(); announce(t('tile.added')); }) }, t('tile.add'));
  return { el: [list, add], get };
}

/** Check boxes for a set of names. */
function boxes(names, label, chosen, legend) {
  const l = names.map(n => h('input', { type: 'checkbox', value: n, checked: chosen.includes(n) }));
  return { el: h('fieldset', { class: 'choices' }, h('legend', {}, legend), names.map((n, i) => field(label(n), l[i]))), get: () => l.filter(b => b.checked).map(b => b.value) };
}

/**
 * The parts of the arrangement, each with a switch whether it is decided here at all.
 *   set       what is decided so far, now: what is used when a part is switched on
 *   preset    by admins for others: also views in the menu and how the lists look
 *   fixed     names of the parts the person cannot change
 *   pages     the names of the pages to choose from
 */
export async function layoutForm({ set, now, preset = false, fixed = [], pages = PAGES }) {
  const parts = [];
  function part(name, make) {
    const on = h('input', { type: 'checkbox', checked: set[name] !== undefined, onchange: () => { box.hidden = !on.checked; } });
    const x = make(), box = h('div', { hidden: !on.checked }, x.el);
    const locked = fixed.includes(name);
    parts.push({ name, get: () => (locked ? set[name] : on.checked ? x.get() : undefined) });
    return h('section', { class: 'card' }, h('h2', {}, t(`layout.${name}`)), h('p', { class: 'help' }, t(`layout.${name}_help`)),
      locked ? h('p', { class: 'notice' }, t('layout.fixed')) : [field(t(preset ? 'layout.preset_on' : 'layout.own_on', { name: t(`layout.${name}`) }), on), box]);
  }
  const start = part('start', () => {
    const value = set.start || now.start || 'home';
    const [what, name] = value.split(':');
    const s = h('select', {}, option('home', t('nav.overview'), value), h('optgroup', { label: t('layout.pages_group') }, pages.map(p => option(`page:${p}`, t(`nav.${p}`), value))), viewOptions(KINDS, what === 'view' ? name : '', preset)('view:'));
    return { el: field(t('layout.start_field'), s), get: () => s.value };
  });
  const tiles = part('tiles', () => tilesEditor(set.tiles || now.tiles, preset));
  const menu = part('pages', () => {
    const chosen = set.pages || now.pages || pages, x = boxes(pages, p => t(`nav.${p}`), chosen, t('layout.pages_legend'));
    // what is chosen but cannot be opened at the moment stays chosen
    return { ...x, get: () => { const l = x.get(); return PAGES.filter(p => l.includes(p) || (chosen.includes(p) && !pages.includes(p))); } };
  });
  if (!preset) return { el: [start, tiles, menu], get: () => collect() };

  const forAll = state.layout.saved.filter(v => v.everyone);
  const views = part('views', () => {
    const x = boxes(forAll.map(refOf), ref => viewName(known(ref)), set.views || forAll.map(refOf), t('layout.views_legend'));
    return forAll.length ? x : { ...x, el: h('p', { class: 'muted' }, t('layout.views_none')) };
  });
  const looks = await Promise.all(LISTS.map(async (kind) => {
    const { columns, standard } = await partsOf(kind);
    const x = set.looks?.[kind] || {}, rest = columns.slice(1);
    const view = h('select', {}, option('', t('layout.open'), x.view || ''), ['table', 'cards'].map(v => option(v, t(`host.view_${v}`), x.view)));
    const limit = h('select', {}, option('', t('layout.open'), String(x.limit || '')), ['25', '50', '100', '250'].map(n => option(n, n, String(x.limit || ''))));
    const cols = boxes(rest.map(c => c.id), id => rest.find(c => c.id === id).label, x.columns || standard || rest.map(c => c.id), t('host.columns'));
    const on = h('input', { type: 'checkbox', checked: !!x.columns, onchange: () => { cols.el.hidden = !on.checked; } });
    cols.el.hidden = !on.checked;
    return { kind, el: h('details', { class: 'look', open: Object.keys(x).length > 0 }, h('summary', {}, t(`nav.${kind}`)), h('div', { role: 'group', 'aria-label': t(`nav.${kind}`) }, h('div', { class: 'inline-fields' }, field(t('host.view'), view), kind === 'changes' ? null : field(t('list.page_size'), limit)), field(t('layout.columns_on'), on), cols.el)),
      get: () => ({ ...(view.value ? { view: view.value } : {}), ...(limit.value ? { limit: Number(limit.value) } : {}), ...(on.checked ? { columns: cols.get() } : {}) }) };
  }));
  const look = h('section', { class: 'card' }, h('h2', {}, t('layout.looks')), h('p', { class: 'help' }, t('layout.looks_help')), looks.map(l => l.el));

  function collect() {
    const s = Object.fromEntries(parts.map(p => [p.name, p.get()]).filter(([, v]) => v !== undefined));
    const l = preset ? looks.map(x => [x.kind, x.get()]).filter(([, v]) => Object.keys(v).length) : [];
    return l.length ? { ...s, looks: Object.fromEntries(l) } : s;
  }
  return { el: [start, tiles, menu, views, look], get: collect };
}
