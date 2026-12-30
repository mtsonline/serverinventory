// One watched folder of a server: how it is, what has changed, accepting changes, what was before.
import { h, field, announce, dialog, uid } from '../dom.js?v=0.24.0';
import { get, post } from '../api.js?v=0.24.0';
import { t, fmtDate } from '../i18n.js?v=0.24.0';
import { app } from '../state.js?v=0.24.0';
import { page, errBox, formError, table } from '../ui.js?v=0.24.0';
import { num } from '../lists/shares.js?v=0.24.0';
import { folderBadge, openText, changeText, entryText } from './common.js?v=0.24.0';

const name = (f, c) => c.path || f.path;

/** Dialog: these changes were meant to be. list: the chosen ones, null: all of them. */
function acceptDialog(f, list) {
  const note = h('input', { type: 'text', maxlength: '500', autocomplete: 'off' });
  const err = errBox();
  const n = list ? list.length : f.added + f.changed + f.gone;
  const ok = h('button', { class: 'btn primary', onclick: async () => {
    ok.disabled = true;
    try {
      await post(`/folders/${f.id}/accept`, { seq: f.seq, changes: list && list.map(c => c.id), note: note.value });
      dlg.close(); announce(t('folder.accepted', { n: num(n) })); app.route();
    } catch (e) { formError(err, e); } finally { ok.disabled = false; }
  } }, t('folder.accept_do'));
  const dlg = dialog(t('folder.accept_title', { n: num(n) }), [h('p', {}, t('folder.accept_text')),
    list ? h('ul', { class: 'plain' }, list.slice(0, 20).map(c => h('li', {}, name(f, c)))) : null, list?.length > 20 ? h('p', { class: 'muted' }, t('import.more', { n: num(list.length - 20) })) : null,
    field(t('warn.note'), note, { help: t('folder.note_help') }), err], [ok, h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

/** A list of changes with pages; settled: those that are over. */
function changeList(f, settled) {
  const id = uid('changes');
  const box = h('div', {}), err = errBox();
  const status = h('p', { role: 'status', class: 'count', id, tabindex: '-1' });
  const chosen = new Map();
  const may = !settled && f.can_accept;
  const all = may ? h('button', { type: 'button', class: 'btn', onclick: () => acceptDialog(f, null) }, t('folder.accept_all')) : null;
  const some = may ? h('button', { type: 'button', class: 'btn', onclick: () => acceptDialog(f, [...chosen.values()]) }) : null;
  const drawSome = () => { if (some) { some.textContent = t('folder.accept_some', { n: num(chosen.size) }); some.disabled = !chosen.size; } };

  async function load(n, moved) {
    const d = await get(`/folders/${f.id}/changes?${new URLSearchParams({ state: settled ? 'settled' : 'open', page: String(n) })}`);
    const pages = Math.max(1, Math.ceil(d.total / d.limit));
    if (n > pages) return load(pages, moved);
    status.textContent = [t('folder.change_count', { n: num(d.total) }), pages > 1 ? t('pager.page', { n, of: pages }) : ''].filter(Boolean).join(' · ');
    const boxOf = (c) => h('input', { type: 'checkbox', checked: chosen.has(c.id), 'aria-label': t('host.select', { name: name(f, c) }), onchange: (ev) => { if (ev.target.checked) chosen.set(c.id, c); else chosen.delete(c.id); drawSome(); } });
    const over = (c) => h('td', {}, fmtDate(c.settled_at), h('span', { class: 'block' }, c.settled_as === 'accepted' ? t('folder.settled_accepted', { name: c.settled_by || t('connection.hidden') }) : t(`folder.settled_${c.settled_as}`)), c.note ? h('span', { class: 'block' }, c.note) : null);
    const turn = (to, text) => h('button', { type: 'button', class: 'btn', disabled: to < 1 || to > pages, onclick: () => load(to, true).catch(e => formError(err, e)) }, text);
    box.replaceChildren(...(d.total ? [table(id, [...(may ? [h('span', { class: 'sr-only' }, t('list.selection'))] : []), t('folder.file'), t('folder.change'), t('folder.before'), t('folder.now'), t('folder.found'), ...(settled ? [t('folder.settled')] : [])],
      d.changes.map(c => h('tr', {}, may ? h('td', { class: 'pick' }, boxOf(c)) : null, h('th', { scope: 'row' }, c.path ? h('code', {}, c.path) : t('folder.itself')), h('td', {}, changeText(c)), h('td', {}, entryText(c.old, c.what)), h('td', {}, entryText(c.new, c.what)),
        h('td', {}, fmtDate(c.found_at)), settled ? over(c) : null)), { class: 'files' }),
    ...(pages > 1 ? [h('nav', { class: 'pager', 'aria-label': t('pager.label') }, turn(n - 1, t('pager.back')), turn(n + 1, t('pager.next')))] : [])]
      : [h('p', { class: 'muted' }, t(settled ? 'folder.settled_none' : 'folder.changes_none'))]));
    if (moved) status.focus();
  }
  drawSome();
  const actions = may ? h('div', { class: 'actions' }, all, some) : null;
  return { load, el: [status, err, actions, box] };
}

export async function folderView(id) {
  const f = await get(`/folders/${id}`);
  const open = f.added + f.changed + f.gone;
  const now = open ? changeList(f, false) : null, over = changeList(f, true);
  await Promise.all([now?.load(1), over.load(1)]);
  const rows = [[t('nav.host'), h('a', { href: `#/hosts/${f.host.id}` }, f.host.name)],
    [t('folder.level'), t(`folder.level_${f.level}`)],
    [t('folder.base'), f.base_at ? (f.base_by ? t('folder.base_by', { time: fmtDate(f.base_at), name: f.base_by }) : t('folder.base_first', { time: fmtDate(f.base_at) })) : t('empty')],
    [t('folder.read'), f.read_at ? fmtDate(f.read_at) : t('empty')], [t('folder.entries'), num(f.entries)], [t('folder.content'), t(f.content ? 'folder.content_yes' : 'folder.content_no')],
    [t('folder.excludes'), f.excludes.length ? h('ul', { class: 'plain' }, f.excludes.map(x => h('li', {}, h('code', {}, x)))) : t('empty')], [t('folder.hours'), t('folder.every', { n: num(f.hours) })]];
  const why = f.reason && f.reason !== 'missing';
  page(t('folder.of', { path: f.path, host: f.host.name }),
    h('div', { class: 'actions' }, h('a', { class: 'btn', href: '#/folders' }, t('folder.back'))),
    f.automatic ? h('p', { class: 'help' }, t('folder.automatic')) : null,
    f.watched ? null : h('p', { class: 'notice' }, t('folder.over')),
    h('section', { class: 'card' }, h('h2', {}, t('folder.state')), h('p', {}, folderBadge(f.state), openText(f) ? ` · ${openText(f)}` : ''),
      why ? h('p', { class: 'unread' }, h('span', { 'aria-hidden': 'true' }, '○ '), `${t(`unread.${f.reason}`)} ${t('folder.tried', { time: fmtDate(f.tried_at) })}`) : null,
      f.state === 'changed' ? null : h('p', { class: 'muted' }, t(`folder.means_${f.state}`)),
      h('dl', { class: 'facts' }, rows.flatMap(([k, v]) => [h('dt', {}, k), h('dd', {}, v)]))),
    now ? h('section', { class: 'card' }, h('h2', {}, t('folder.changes')), h('p', { class: 'help' }, t('folder.changes_help')), now.el) : null,
    h('section', { class: 'card' }, h('h2', {}, t('folder.past')), over.el));
}
