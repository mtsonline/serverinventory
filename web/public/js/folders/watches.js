// Which folders are watched: everywhere, in a network, on a list or on one server.
import { h, field, announce, dialog, uid } from '../dom.js?v=0.24.0';
import { get, post, put, del } from '../api.js?v=0.24.0';
import { t, fmtDate } from '../i18n.js?v=0.24.0';
import { app } from '../state.js?v=0.24.0';
import { page, errBox, formError, table, rowButton, confirmDialog } from '../ui.js?v=0.24.0';
import { can, canSomewhere } from '../inventory/common.js?v=0.24.0';
import { wordpressSection } from './suspects.js?v=0.24.0';
import { SEE_FOLDERS, EDIT_FOLDERS, folderBadge, folderHref, openText } from './common.js?v=0.24.0';

const LEVELS = [0, 1, 2, 3];

function watchDialog(path, w, name) {
  const text = (value, attrs) => h('input', { type: 'text', value, autocomplete: 'off', autocapitalize: 'none', spellcheck: false, ...attrs });
  const folder = text(w?.path || '', { maxlength: '200' });
  const excludes = h('textarea', { rows: '4', autocomplete: 'off', autocapitalize: 'none', spellcheck: false });
  excludes.value = w?.excludes.join('\n') || '';
  const content = h('input', { type: 'checkbox', checked: w?.content ?? true });
  const level = h('select', {}, LEVELS.map(v => h('option', { value: String(v), selected: v === (w?.level ?? 2) }, t(`folder.level_${v}`))));
  const hours = h('input', { type: 'number', min: '1', max: '168', step: '1', value: String(w?.hours ?? 6) });
  const off = h('input', { type: 'checkbox', checked: w ? !w.active : false });
  const note = text(w?.note || '', { maxlength: '500' });
  const details = h('div', {}, field(t('folder.excludes'), excludes, { help: t('folder.excludes_help') }), field(t('folder.content_yes'), content, { help: t('folder.content_help') }),
    field(t('folder.level'), level, { help: t('folder.level_help') }), field(t('folder.hours'), hours, { required: true, help: t('folder.hours_help') }));
  const show = () => { details.hidden = off.checked; };
  off.addEventListener('change', show); show();
  const err = errBox();
  const save = h('button', { class: 'btn primary', onclick: async () => {
    save.disabled = true;
    try {
      await (w ? put : post)(`${path}/watches${w ? `/${w.id}` : ''}`, { path: folder.value, excludes: excludes.value.split('\n').map(x => x.trim()).filter(Boolean), content: content.checked, level: Number(level.value), hours: Number(hours.value), active: !off.checked, note: note.value });
      dlg.close(); announce(t('saved')); app.route();
    } catch (e) { formError(err, e); } finally { save.disabled = false; }
  } }, t('save'));
  const dlg = dialog(`${t(w ? 'folder.watch_edit' : 'folder.watch_new')}${name ? ` (${name})` : ''}`, [field(t('folder.path'), folder, { required: true, help: t('folder.path_help') }),
    path ? field(t('folder.off'), off, { help: t('folder.off_help') }) : null, details, field(t('folder.note'), note), err], [save, h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

/** What is set at one place, with the buttons to change it. label: id of the text that names the table. */
function watchTable(label, path, list, name, edit) {
  const remove = (w) => confirmDialog(t('folder.unwatch_title', { path: w.path }), t('folder.unwatch_text'), t('folder.unwatch'), async () => { await del(`${path}/watches/${w.id}`); announce(t('folder.unwatched')); app.route(); });
  return [list.length ? table(label, [t('folder.path'), t('folder.level'), t('folder.excludes'), t('folder.content'), t('folder.hours'), ...(edit ? [t('key.action')] : [])], list.map(w => h('tr', {},
    h('th', { scope: 'row' }, h('code', {}, w.path), w.note ? h('span', { class: 'block normal muted' }, w.note) : null),
    w.active ? [h('td', {}, t(`folder.level_${w.level}`)), h('td', {}, w.excludes.length ? h('code', {}, w.excludes.join(', ')) : t('empty')), h('td', {}, t(w.content ? 'folder.content_yes' : 'folder.content_no')), h('td', {}, t('folder.every', { n: w.hours }))]
      : h('td', { colspan: '4' }, t('folder.off')),
    edit ? h('td', {}, h('div', { class: 'row-actions' }, rowButton(t('edit'), w.path, () => watchDialog(path, w, name)), rowButton(t('folder.unwatch'), w.path, () => remove(w), 'danger'))) : null))) : h('p', { class: 'muted' }, t('folder.watch_none')),
  edit ? h('p', {}, h('button', { type: 'button', class: 'btn', onclick: () => watchDialog(path, null, name) }, t('folder.watch_new'))) : null];
}

/** What is watched on every server. */
export async function watchesView() {
  const [list, wordpress] = await Promise.all([get('/watches').catch(e => { if (e.status === 403) return null; throw e; }), wordpressSection()]);
  const id = uid('watches');
  page(t('folder.watches_all'), h('p', { class: 'help', id }, t('folder.watches_help')), h('p', {}, t('folder.how')),
    list ? watchTable(id, '', list, '', can(EDIT_FOLDERS)) : h('p', { class: 'notice' }, t('folder.watches_hidden')), wordpress, h('p', {}, h('a', { class: 'btn', href: '#/folders' }, t('folder.back'))));
}

/** What is set at one place, on the page of a network, a list or a server; null without the right to see it there. */
export async function watchesSection(path, name) {
  if (!canSomewhere(SEE_FOLDERS)) return null;
  const list = await get(`${path}/watches`).catch(e => { if (e.status === 403) return null; throw e; });
  if (!list) return null;
  const id = uid('watches'), edit = canSomewhere(EDIT_FOLDERS);
  return h('section', { class: 'card' }, h('h2', { id }, t('folder.watches')), h('p', { class: 'help' }, t(path.startsWith('/hosts') ? 'folder.watches_help_host' : 'folder.watches_help_area')), watchTable(id, path, list, name, edit));
}

/** The watched folders of server x with their state, drawn again after a check; null without the right. */
export async function foldersSection(x) {
  if (!canSomewhere(SEE_FOLDERS) || x.deleted_at) return null;
  const load = () => get(`/folders?host=${x.id}&limit=250`);
  let d = await load().catch(e => { if (e.status === 403) return null; throw e; });
  if (!d) return null;
  const box = h('section', { class: 'card' });
  const draw = () => {
    box.hidden = !d.total;
    const id = uid('folders');
    box.replaceChildren(h('h2', { id }, t('nav.folders')), table(id, [t('folder.path'), t('folder.state'), t('folder.level'), t('folder.read')], d.folders.map(f => h('tr', {}, h('th', { scope: 'row' }, h('a', { href: folderHref(f) }, f.path)),
      h('td', {}, folderBadge(f.state), openText(f) ? h('span', { class: 'block' }, openText(f)) : null), h('td', {}, t(`folder.level_${f.level}`)), h('td', {}, f.read_at ? fmtDate(f.read_at) : t('empty'))))),
    ...(d.total > d.folders.length ? [h('p', {}, h('a', { href: `#/folders?host=${x.id}` }, t('apps.all', { n: d.total })))] : []));
  };
  draw();
  return Object.assign(box, { refresh: async () => {
    if (box.contains(document.activeElement)) return;
    try { d = await load(); draw(); } catch { /* what is shown stays; the next look asks again */ }
  } });
}
