// Where backups are and how old the last one may be: everywhere, in a network, on a list or on one server.
import { h, field, announce, dialog, uid } from '../dom.js?v=0.26.1';
import { get, post, put, del } from '../api.js?v=0.26.1';
import { t } from '../i18n.js?v=0.26.1';
import { app } from '../state.js?v=0.26.1';
import { page, errBox, formError, table, rowButton, confirmDialog } from '../ui.js?v=0.26.1';
import { can, canSomewhere } from '../inventory/common.js?v=0.26.1';
import { bytes } from '../connect/common.js?v=0.26.1';
import { hostPicker } from '../connect/settings.js?v=0.26.1';
import { num } from '../lists/shares.js?v=0.26.1';
import { seesBackups, EDIT_BACKUPS } from './common.js?v=0.26.1';

const MIB = 1024 * 1024;
const said = (b) => (b.kind === 'stated' ? b.note || t('backup.kind_stated') : `${b.path}${b.pattern ? ` (${b.pattern})` : ''}`);

function placeDialog(path, b, name) {
  const text = (value, attrs) => h('input', { type: 'text', value, autocomplete: 'off', autocapitalize: 'none', spellcheck: false, ...attrs });
  const kind = h('select', {}, ['files', 'folders', 'stated'].map(k => h('option', { value: k, selected: k === b?.kind }, t(`backup.choose_${k}`))));
  const folder = text(b?.path || '', { maxlength: '200' }), pattern = text(b?.pattern || '', { maxlength: '100' });
  const hours = h('input', { type: 'number', min: '1', max: '9000', step: '1', value: String(b?.path ? b.hours : 26) });
  const size = h('input', { type: 'number', min: '0', step: 'any', value: b?.path && b.bytes > 1 ? String(b.bytes / MIB) : '' });
  const off = h('input', { type: 'checkbox', checked: b ? !b.active : false });
  const note = h('input', { type: 'text', value: b?.note || '', maxlength: '500', autocomplete: 'off' });
  const onHost = path.startsWith('/hosts');
  const other = h('input', { type: 'checkbox', checked: !!b?.covers });
  const covers = hostPicker(t('backup.covers'), t('backup.covers_search'), b?.covers?.id, b?.covers?.name);
  const sizeField = field(t('backup.min_size'), size, { help: t('backup.min_size_help') });
  const limits = h('div', {}, field(t('backup.hours'), hours, { required: true, help: t('backup.hours_help') }), sizeField);
  const where = h('div', {}, field(t('backup.folder'), folder, { required: true, help: t('backup.folder_help') }), field(t('backup.pattern'), pattern, { help: t('backup.pattern_help') }),
    onHost ? [field(t('backup.other'), other, { help: t('backup.other_help') }), covers.el] : null, limits);
  const show = () => {
    where.hidden = kind.value === 'stated'; limits.hidden = off.checked; sizeField.hidden = kind.value !== 'files'; covers.el.hidden = !other.checked;
  };
  for (const x of [kind, off, other]) x.addEventListener('change', show);
  show();
  const err = errBox();
  const save = h('button', { class: 'btn primary', onclick: async () => {
    const elsewhere = onHost && other.checked && kind.value !== 'stated';
    if (elsewhere && !covers.get()) { err.textContent = t('backup.covers_missing'); err.hidden = false; return; }
    save.disabled = true;
    try {
      await (b ? put : post)(`${path}/backup-places${b ? `/${b.id}` : ''}`, { kind: kind.value, path: folder.value, pattern: pattern.value, hours: Number(hours.value), bytes: Math.max(1, Math.round(Number(size.value) * MIB)),
        covers: elsewhere ? { id: covers.get(), name: '' } : null, active: !off.checked, note: note.value });
      dlg.close(); announce(t('saved')); app.route();
    } catch (e) { formError(err, e); } finally { save.disabled = false; }
  } }, t('save'));
  const dlg = dialog(`${t(b ? 'backup.place_edit' : 'backup.place_new')}${name ? ` (${name})` : ''}`, [field(t('backup.kind'), kind, { help: t('backup.kind_help') }), where,
    path ? field(t('backup.off'), off, { help: t('backup.off_help') }) : null, field(t('backup.note'), note, { help: t('backup.note_help') }), err], [save, h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

/** What is set at one place, with the buttons to change it. label: id of the text that names the table. */
function placeTable(label, path, list, name, edit) {
  const remove = (b) => confirmDialog(t('backup.unplace_title', { name: said(b) }), t('backup.unplace_text'), t('backup.unplace'), async () => { await del(`${path}/backup-places/${b.id}`); announce(t('backup.unplaced')); app.route(); });
  const covers = (b) => (!b.covers ? t('backup.covers_self') : b.covers.name ? h('a', { href: `#/hosts/${b.covers.id}` }, b.covers.name) : t('connection.hidden'));
  const onHost = path.startsWith('/hosts');
  return [list.length ? table(label, [t('backup.path'), ...(onHost ? [t('backup.covers')] : []), t('backup.kind'), t('backup.hours'), t('backup.min_size_short'), ...(edit ? [t('key.action')] : [])], list.map(b => h('tr', {},
    h('th', { scope: 'row' }, b.kind === 'stated' ? said(b) : [h('code', {}, b.path), b.pattern ? h('span', { class: 'block normal muted' }, `${t('backup.pattern')}: `, h('code', {}, b.pattern)) : null, b.note ? h('span', { class: 'block normal muted' }, b.note) : null]),
    onHost ? h('td', {}, covers(b)) : null,
    b.active ? [h('td', {}, t(`backup.kind_${b.kind}`)), h('td', {}, b.kind === 'stated' ? t('empty') : t('backup.at_most', { n: num(b.hours) })), h('td', {}, b.kind === 'files' && b.bytes > 1 ? bytes(b.bytes) : t('empty'))] : h('td', { colspan: '3' }, t('backup.off')),
    edit ? h('td', {}, b.covers && !b.covers.name ? null : h('div', { class: 'row-actions' }, rowButton(t('edit'), said(b), () => placeDialog(path, b, name)), rowButton(t('backup.unplace'), said(b), () => remove(b), 'danger'))) : null))) : h('p', { class: 'muted' }, t('backup.place_none')),
  edit ? h('p', {}, h('button', { type: 'button', class: 'btn', onclick: () => placeDialog(path, null, name) }, t('backup.place_new'))) : null];
}

/** What holds for every server. */
export async function placesView() {
  const list = await get('/backup-places').catch(e => { if (e.status === 403) return null; throw e; });
  const id = uid('places');
  page(t('backup.places_all'), h('p', { class: 'help', id }, t('backup.places_help')), h('p', {}, t('backup.how')),
    list ? placeTable(id, '', list, '', can(EDIT_BACKUPS)) : h('p', { class: 'notice' }, t('backup.places_hidden')), h('p', {}, h('a', { class: 'btn', href: '#/backups' }, t('backup.back'))));
}

/** What is set at one place, on the page of a network, a list or a server; null without the right to see it there. */
export async function placesSection(path, name) {
  if (!seesBackups()) return null;
  const list = await get(`${path}/backup-places`).catch(e => { if (e.status === 403 || e.status === 404) return null; throw e; });
  if (!list) return null;
  const id = uid('places');
  return h('section', { class: 'card' }, h('h2', { id }, t('backup.places')), h('p', { class: 'help' }, t(path.startsWith('/hosts') ? 'backup.places_help_host' : 'backup.places_help_area')), placeTable(id, path, list, name, canSomewhere(EDIT_BACKUPS)));
}
