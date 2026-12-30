// What the collector found out about one server: result of the check, host key, data, history.
import { h, announce } from '../dom.js?v=0.26.0';
import { get, post } from '../api.js?v=0.26.0';
import { t, tx, fmtDate } from '../i18n.js?v=0.26.0';
import { state } from '../state.js?v=0.26.0';
import { errBox, formError } from '../ui.js?v=0.26.0';
import { facts } from '../inventory/notes.js?v=0.26.0';
import { stateBadge, value, outpostDetail } from './common.js?v=0.26.0';
import { decideDialog } from './keys.js?v=0.26.0';

let modules = null, withBackups = false;
/** What the check modules declare: names of fields, their types, the commands. */
export async function loadModules() {
  if (withBackups !== state.backups) { modules = null; withBackups = state.backups; } // it has been switched
  return modules ??= await get('/modules');
}

/** Names of the fields that have comments of their own on the page of a server. */
export const fieldKeys = (mods) => mods.flatMap(m => m.fields.map(f => `${m.id}.${f.id}`));

const DETAILS = ['jump', 'outpost', 'no_access', 'conflict']; // states whose detail is a word of ours, not a technical text

/** Text for the detail of a state. */
function detail(s) {
  if (!s.detail) return null;
  if (s.state === 'no_access' && ['address', 'outpost'].includes(s.detail)) return t(`check.no_access_${s.detail}`);
  if (s.state === 'unreachable' && s.detail === 'helper') return t('check.helper_silent');
  if (s.state === 'conflict') return s.detail.split(', ').map(k => t(`connection.${k}`)).join(', ');
  if (s.state === 'outpost') return outpostDetail(s.detail);
  if (s.state === 'jump') return ['gone', 'loop', 'own_login'].includes(s.detail) ? t(`check.jump_${s.detail}`) : [t('check.jump_state'), ' ', stateBadge(s.detail.split(' ')[0])];
  return DETAILS.includes(s.state) ? s.detail : h('code', {}, s.detail);
}

/** The keys of a server; a new one can be confirmed right here. */
function keys(s, x) {
  const fresh = s.keys.filter(k => k.state === 'new');
  const known = s.keys.find(k => k.state === 'trusted');
  return [
    fresh.map(k => h('div', { class: 'notice' }, h('p', {}, h('strong', {}, t(known ? 'key.changed' : 'key.new'))), h('p', {}, t(known ? 'key.changed_help' : 'key.new_help')),
      h('p', {}, k.key_type, ' ', h('code', {}, k.fingerprint)),
      s.can_trust ? h('div', { class: 'row-actions' }, h('button', { type: 'button', class: 'btn small primary', onclick: () => decideDialog([{ ...k, host_name: x.name, known: known?.fingerprint || '' }], true) }, t('key.trust')),
        h('button', { type: 'button', class: 'btn small', onclick: () => decideDialog([{ ...k, host_name: x.name, known: known?.fingerprint || '' }], false) }, t('key.reject'))) : null)),
    s.keys.length > fresh.length ? h('details', {}, h('summary', {}, t('key.title')), h('ul', { class: 'plain' }, s.keys.filter(k => k.state !== 'new').map(k => h('li', {}, `${t(`key.state_${k.state}`)}: ${k.key_type} `, h('code', {}, k.fingerprint),
      h('span', { class: 'muted block' }, t('key.times', { first: fmtDate(k.first_seen), last: fmtDate(k.last_seen) })),
      k.state === 'rejected' && s.can_trust ? h('button', { type: 'button', class: 'btn small', onclick: () => decideDialog([{ ...k, host_name: x.name, known: known?.fingerprint || '' }], true) }, t('key.trust')) : null)))) : null];
}

/** The part of the page of server x that is drawn again when a check has ended. */
export function statusSections(x, path, first, mods, comments, onDone) {
  const box = h('div', { class: 'stack' });
  const err = errBox();
  let timer = null;
  const taken = (s) => s.checking || s.asked;
  const busy = (s) => !x.deleted_at && (taken(s) || !s.next_at); // without a next time it is due

  async function poll(until) {
    clearTimeout(timer);
    timer = setTimeout(async () => {
      if (!box.isConnected) return; // another page is open
      try {
        const s = await get(`${path}/status`);
        if (busy(s) && Date.now() < until) return poll(until);
        if (document.querySelector('dialog[open]')) return poll(until); // do not draw behind a dialog
        draw(s);
        if (!busy(s)) onDone();
        if (!busy(s)) announce(`${t('check.finished')} ${t(`check.state_${s.state}`)}`);
      } catch (e) { formError(err, e); }
    }, 1500);
  }

  function draw(s) {
    const had = box.contains(document.activeElement);
    const again = h('button', { type: 'button', class: 'btn', disabled: taken(s) && s.collector, onclick: async () => {
      try { await post('/hosts/check', { ids: [x.id] }); draw({ ...s, asked: true }); announce(t('check.started')); poll(Date.now() + 120000); } catch (e) { formError(err, e); }
    } }, t('check.now'));
    const line = h('p', { tabindex: '-1' }, stateBadge(s.state), s.finished_at ? h('span', { class: 'muted' }, ` · ${t('check.at', { time: fmtDate(s.finished_at) })}`) : null);
    const more = detail(s);
    const help = ['ok', 'new'].includes(s.state) ? null : h('p', {}, t(`check.help_${s.state}`));
    box.replaceChildren(
      h('section', { class: 'card' }, h('h2', {}, t('check.title')),
        s.collector ? null : h('p', { class: 'notice' }, t('check.no_collector')), line, more ? h('p', {}, more) : null, help, keys(s, x),
        busy(s) ? h('p', { class: 'muted' }, t(s.checking ? 'check.running' : 'check.waiting')) : null,
        s.state !== 'ok' && s.ok_at ? h('p', { class: 'muted' }, t('check.last_ok', { time: fmtDate(s.ok_at) })) : null,
        s.credential ? h('p', { class: 'muted' }, t('check.credential', { name: s.credential })) : null,
        s.next_at && !busy(s) ? h('p', { class: 'muted' }, t('check.next', { time: fmtDate(s.next_at) })) : null,
        s.can_check && !x.deleted_at ? again : null, err),
      ...s.results.map(r => result(r, mods.find(m => m.id === r.module), x, path, comments)));
    if (had) (again.disabled || !again.isConnected ? line : again).focus();
  }

  draw(first);
  if (busy(first)) poll(Date.now() + 120000);
  return box;
}

/** The data of one module. Fields without a value and without a reason are left out. */
const TABLES = { 'containers.containers': 'containers', 'containers.programs': 'apps', 'container_web.sites': 'sites' }; // have pages of their own

function result(r, m, x, path, comments) {
  if (!m) return null;
  const rows = m.fields.filter(f => f.id in r.data || r.unread[f.id] || comments.some(c => c.field === `${m.id}.${f.id}`)).map(f => {
    const why = r.unread[f.id];
    const list = TABLES[`${m.id}.${f.id}`], n = r.data[f.id]?.length;
    const v = list ? (n ? h('a', { href: `#/${list}?host=${x.id}` }, t('apps.all', { n })) : null) : value(f, r.data[f.id]);
    return [`${m.id}.${f.id}`, tx(f.label), [v, why ? h('span', { class: 'unread block' }, h('span', { 'aria-hidden': 'true' }, '○ '), t(`unread.${why}`), v === null ? null : ` ${t(['incomplete', 'part_root'].includes(why) ? 'unread.partly' : 'unread.last')}`) : null, v === null && !why ? h('span', { class: 'muted' }, t('empty')) : null]];
  });
  return h('section', { class: 'card' }, h('h2', {}, tx(m.name)), facts(path, rows, comments, x.can_comment, null),
    h('p', { class: 'muted' }, t('check.data_times', { checked: fmtDate(r.checked_at), changed: fmtDate(r.changed_at) })));
}

/** Of a wide table only the rows and columns in which it differs from the other one. */
export function changed(f, v, other) {
  if (!(f?.id === 'containers' && Array.isArray(v) && Array.isArray(other))) return [f, v];
  const columns = f.columns.filter(c => !c.volatile && c.id !== 'name');
  const pairs = v.map(r => [r, other.find(o => o.name === r.name && o.engine === r.engine)]).filter(([r, o]) => !o || columns.some(c => r[c.id] !== o[c.id]));
  const shown = columns.filter(c => pairs.some(([r, o]) => o && r[c.id] !== o[c.id]));
  return [{ ...f, columns: [f.columns.find(c => c.id === 'name'), ...(shown.length ? shown : columns.filter(c => ['image', 'state'].includes(c.id)))] }, pairs.map(p => p[0])];
}

/** What changed on a server, newest first. */
export async function historySection(path, mods) {
  const body = h('tbody', {});
  const more = h('button', { type: 'button', class: 'btn', hidden: true, onclick: () => load().catch(e => formError(err, e)) }, t('history.more'));
  const err = errBox();
  const none = h('p', { class: 'muted' }, t('history.none'));
  let last = 0;
  const frame = h('div', { class: 'table-wrap', tabindex: '0', role: 'region', 'aria-label': t('history.title') }, h('table', { 'aria-label': t('history.title') },
    h('thead', {}, h('tr', {}, ['history.at', 'history.field', 'history.old', 'history.new'].map(k => h('th', { scope: 'col' }, t(k))))), body));
  async function load() {
    const l = await get(`${path}/changes${last ? `?before=${last}` : ''}`);
    const rows = l.map(c => {
      const f = mods.find(m => m.id === c.module)?.fields.find(y => y.id === c.field);
      return h('tr', {}, h('td', {}, fmtDate(c.at)), h('th', { scope: 'row' }, tx(f?.label) || c.field), h('td', {}, value(...changed(f, c.old, c.new)) ?? t('empty')), h('td', {}, value(...changed(f, c.new, c.old)) ?? t('empty')));
    });
    body.append(...rows);
    if (last && rows[0]) { rows[0].tabIndex = -1; rows[0].focus(); }
    if (l.length) last = l[l.length - 1].id;
    more.hidden = l.length < 50;
  }
  await load();
  none.hidden = last > 0; frame.hidden = !last;
  return h('section', { class: 'card' }, h('h2', {}, t('history.title')), none, frame, err, more);
}
