// Files of a WordPress that somebody may have smuggled in: why, when, and what the logs say about it.
import { h, field, announce, dialog, uid } from '../dom.js?v=0.24.0';
import { get, post, put } from '../api.js?v=0.24.0';
import { t, fmtDate } from '../i18n.js?v=0.24.0';
import { app } from '../state.js?v=0.24.0';
import { errBox, formError, table, rowButton } from '../ui.js?v=0.24.0';
import { can, canSomewhere } from '../inventory/common.js?v=0.24.0';
import { bytes } from '../connect/common.js?v=0.24.0';
import { num } from '../lists/shares.js?v=0.24.0';
import { SEE_FOLDERS, EDIT_FOLDERS } from './common.js?v=0.24.0';

const time = (at) => (at ? fmtDate(at) : t('empty'));
const isOpen = (s) => !s.gone_at && !s.accepted_at;

/** Dialog: these files were looked at. as: fine (they belong there) or removed (somebody has deleted them). */
function lookDialog(path, list, as) {
  const note = h('input', { type: 'text', maxlength: '500', autocomplete: 'off' });
  const err = errBox();
  const ok = h('button', { class: 'btn primary', onclick: async () => {
    ok.disabled = true;
    try {
      await post(`${path}/look`, { ids: list.map(s => s.id), seq: Math.max(...list.map(s => s.seq)), as, note: note.value });
      dlg.close(); announce(t('saved')); app.route();
    } catch (e) { formError(err, e); } finally { ok.disabled = false; }
  } }, t(`suspect.${as}`));
  const dlg = dialog(t(`suspect.${as}_title`, { n: num(list.length) }), [h('p', {}, t(`suspect.${as}_text`)), h('ul', { class: 'plain' }, list.slice(0, 20).map(s => h('li', {}, h('code', {}, s.file)))),
    list.length > 20 ? h('p', { class: 'muted' }, t('import.more', { n: num(list.length - 20) })) : null, field(t('warn.note'), note, { help: t('suspect.note_help') }), err], [ok, h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

const reasons = (s) => h('ul', { class: 'plain' }, s.reasons.map(r => h('li', {}, t(`suspect.reason_${r}`))));

/** What is known about one file; it opens with its name. */
function details(s, d) {
  const near = uid('near'), traces = uid('traces');
  const rows = [[t('suspect.placed'), time(s.placed_at)], [t('suspect.written'), time(s.written_at)], [t('folder.size'), s.size === null ? t('empty') : bytes(s.size)], [t('folder.what_owner'), s.owner || t('empty')],
    [t('folder.sum'), s.sum ? h('code', {}, s.sum) : t('empty')], [t('suspect.found'), time(s.first_seen)]];
  const faked = s.written_at && s.placed_at && new Date(s.placed_at) - new Date(s.written_at) > 86400000;
  return [h('dl', { class: 'facts' }, rows.flatMap(([k, v]) => [h('dt', {}, k), h('dd', {}, v)])), faked ? h('p', { class: 'help' }, t('suspect.times_differ')) : null,
    h('h4', { id: near }, t('suspect.near')), s.near ? [h('p', {}, t('suspect.near_n', { n: num(s.near) })), table(near, [t('folder.file'), t('suspect.time')], s.near_files.map(f => h('tr', {}, h('th', { scope: 'row' }, h('code', {}, f.name)), h('td', {}, fmtDate(f.at * 1000)))))]
      : h('p', { class: 'muted' }, t('suspect.near_none')),
    h('h4', { id: traces }, t('suspect.traces')), s.traces_hidden ? h('p', { class: 'muted' }, t('suspect.traces_hidden'))
      : s.traces.length ? table(traces, [t('suspect.trace'), t('suspect.address'), t('suspect.what'), t('suspect.time'), t('suspect.count'), t('suspect.log')], s.traces.map(x => h('tr', {}, h('th', { scope: 'row' }, t(`suspect.trace_${x.kind}`)), h('td', {}, h('code', {}, x.address)),
        h('td', {}, h('code', {}, x.what)), h('td', {}, x.first_at === x.last_at ? fmtDate(x.last_at) : t('suspect.from_to', { from: fmtDate(x.first_at), to: fmtDate(x.last_at) })), h('td', {}, num(x.count)), h('td', {}, h('code', {}, x.log)))))
        : h('p', { class: 'muted' }, t(d.can_trace ? 'suspect.traces_none' : 'suspect.traces_no_right'))];
}

function one(s, d, path) {
  const over = s.gone_at ? t('suspect.gone_at', { time: fmtDate(s.gone_at) }) : s.accepted_at ? t('suspect.fine_by', { time: fmtDate(s.accepted_at), name: s.accepted_by || t('connection.hidden') }) : null;
  return h('li', { class: 'suspect' }, h('h3', {}, h('code', {}, s.file)), over ? h('p', {}, over, s.note ? h('span', { class: 'block' }, s.note) : null) : null, reasons(s),
    h('p', { class: 'muted' }, t('suspect.since', { time: time(s.placed_at) })), h('details', {}, h('summary', {}, t('suspect.details'), h('span', { class: 'sr-only' }, ` ${s.file}`)), details(s, d)),
    d.can_accept && isOpen(s) ? h('div', { class: 'row-actions' }, rowButton(t('suspect.fine'), s.file, () => lookDialog(path, [s], 'fine')), rowButton(t('suspect.removed'), s.file, () => lookDialog(path, [s], 'removed'))) : null);
}

/** The card on the page of a website with WordPress; null without the right to see it. */
export async function suspectsSection(id) {
  if (!canSomewhere(SEE_FOLDERS)) return null;
  const path = `/sites/${id}/suspects`;
  const d = await get(path).catch(e => { if (e.status === 403 || e.status === 404) return null; throw e; });
  if (!d) return null;
  const open = d.suspects.filter(isOpen), over = d.suspects.filter(s => !isOpen(s));
  return h('section', { class: 'card' }, h('h2', {}, t('suspect.title')), h('p', { class: 'help' }, t('suspect.help')),
    open.length ? [h('p', {}, t('suspect.open_n', { n: num(open.length) })), d.can_accept && open.length > 1 ? h('div', { class: 'actions' }, h('button', { type: 'button', class: 'btn', onclick: () => lookDialog(path, open, 'fine') }, t('suspect.fine_all')),
      h('button', { type: 'button', class: 'btn', onclick: () => lookDialog(path, open, 'removed') }, t('suspect.removed_all'))) : null, h('ul', { class: 'plain suspects' }, open.map(s => one(s, d, path)))] : h('p', {}, t('suspect.none')),
    over.length ? h('details', {}, h('summary', {}, t('suspect.over', { n: num(over.length) })), h('ul', { class: 'plain suspects' }, over.map(s => one(s, d, path)))) : null,
    h('p', { class: 'muted' }, t('suspect.days', { n: num(d.trace_days) })), d.folder ? h('p', {}, h('a', { href: `#/folders/${d.folder}` }, t('suspect.folder'))) : null);
}

function settingDialog(w) {
  const watch = h('input', { type: 'checkbox', checked: w.watch });
  const level = h('select', {}, [0, 1, 2, 3].map(v => h('option', { value: String(v), selected: v === w.level }, t(`folder.level_${v}`))));
  const days = h('input', { type: 'number', min: '1', max: '90', step: '1', value: String(w.trace_days) });
  const err = errBox();
  const save = h('button', { class: 'btn primary', onclick: async () => {
    save.disabled = true;
    try {
      await put('/folders/wordpress', { watch: watch.checked, level: Number(level.value), trace_days: Number(days.value) });
      dlg.close(); announce(t('saved')); app.route();
    } catch (e) { formError(err, e); } finally { save.disabled = false; }
  } }, t('save'));
  const dlg = dialog(t('folder.wordpress'), [field(t('folder.wordpress_watch'), watch, { help: t('folder.wordpress_watch_help') }), field(t('folder.level'), level, { help: t('folder.wordpress_level_help') }),
    field(t('folder.trace_days'), days, { required: true, help: t('folder.trace_days_help') }), err], [save, h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

/** How every WordPress is watched, on the page with what is set for all servers. */
export async function wordpressSection() {
  const w = await get('/folders/wordpress').catch(e => { if (e.status === 403) return null; throw e; });
  if (!w) return null;
  return h('section', { class: 'card' }, h('h2', {}, t('folder.wordpress')), h('p', { class: 'help' }, t('folder.wordpress_help')),
    h('dl', { class: 'facts' }, h('dt', {}, t('folder.wordpress_watch')), h('dd', {}, t(w.watch ? 'yes' : 'no')), h('dt', {}, t('folder.level')), h('dd', {}, t(`folder.level_${w.level}`)), h('dt', {}, t('folder.trace_days')), h('dd', {}, num(w.trace_days))),
    can(EDIT_FOLDERS) ? h('p', {}, h('button', { type: 'button', class: 'btn', onclick: () => settingDialog(w) }, t('folder.wordpress_edit'))) : null);
}
