// The warnings: list with filter, acknowledging, muting, and the part on the page of a server.
import { h, field, announce, dialog, uid } from '../dom.js?v=0.26.0';
import { get, post } from '../api.js?v=0.26.0';
import { t, fmtDate, fromZoneInput, toZoneInput } from '../i18n.js?v=0.26.0';
import { app, state } from '../state.js?v=0.26.0';
import { errBox, formError, table, rowButton } from '../ui.js?v=0.26.0';
import { canSomewhere } from '../inventory/common.js?v=0.26.0';
import { createList } from '../lists/list.js?v=0.26.0';
import { areaFields } from '../lists/common.js?v=0.26.0';
import { num } from '../lists/shares.js?v=0.26.0';
import { WARN, LEVELS, WORST, levelBadge, healthOf, describe } from './common.js?v=0.26.0';

const STATES = ['open', 'new', 'acked', 'muted', 'resolved'];
const RULE_IDS = ['security', 'updates', 'flaws', 'reboot', 'support', 'certificate', 'disk', 'wordpress', 'wordpress_files', 'wordpress_flaws', 'admins', 'keys', 'jobs', 'folders', 'backup', 'backup_failed', 'backup_unread', 'backup_none', 'container_flaws', 'container_health', 'container_image', 'container_restarts', 'container_stopped', 'host_key', 'unreachable', 'login', 'list_age', 'clock'];
const what = (w) => `${t(`warn.rule_${w.rule}`)}${w.subject ? ` ${w.subject}` : ''} (${w.host_name})`;

/** Dialog: acknowledge or mute warnings, with a reason. */
function handleDialog(list, mute) {
  const note = h('input', { type: 'text', maxlength: '500', autocomplete: 'off' });
  const until = h('input', { type: 'datetime-local', value: toZoneInput(new Date(Date.now() + 7 * 864e5).toISOString()) });
  const forever = h('input', { type: 'checkbox', onchange: () => { until.disabled = forever.checked; } });
  const err = errBox();
  const dlg = dialog(t(mute ? 'warn.mute_title' : 'warn.ack_title', { n: list.length }), [h('p', {}, t(mute ? 'warn.mute_text' : 'warn.ack_text')),
    h('ul', { class: 'plain' }, list.slice(0, 20).map(w => h('li', {}, what(w)))), list.length > 20 ? h('p', { class: 'muted' }, t('import.more', { n: list.length - 20 })) : null,
    mute ? [field(t('warn.until'), until), field(t('warn.forever'), forever)] : null,
    field(t('warn.note'), note, mute ? { required: true, help: t('warn.note_help') } : { help: t('warn.note_help') }), err], [
    h('button', { class: 'btn primary', onclick: async () => {
      const end = mute && !forever.checked ? fromZoneInput(until.value) : null;
      if (mute && !forever.checked && !end) { err.textContent = t('err.warning_until'); err.hidden = false; return; }
      try {
        await post('/warnings/handle', { ids: list.map(w => w.id), action: mute ? 'mute' : 'ack', note: note.value, until: end });
        dlg.close(); announce(t(mute ? 'warn.muted' : 'warn.acked', { n: list.length })); app.route();
      } catch (e) { formError(err, e); }
    } }, t(mute ? 'warn.mute' : 'warn.ack')), h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

const KINDS = { raised: 'warn.event_raised', higher: 'warn.event_higher', more: 'warn.event_more', lower: 'warn.event_lower', resolved: 'warn.event_resolved', unmuted: 'warn.event_unmuted' };

async function eventsDialog(w) {
  const list = await get(`/warnings/${w.id}/events`);
  const dlg = dialog(t('warn.history'), [h('p', {}, what(w)), h('ol', { class: 'plain' }, list.map(e => h('li', {}, `${fmtDate(e.at)}: ${t(KINDS[e.kind])} `, levelBadge(LEVELS[e.level]))))],
    [h('button', { class: 'btn', onclick: () => dlg.close() }, t('close'))]);
}

/** What the columns of the warnings show; undo and history report to fail. */
function cells(fail) {
  const undo = async (w, action, message) => {
    try { await post('/warnings/handle', { ids: [w.id], action, note: '', until: null }); announce(t(message)); app.route(); } catch (e) { fail(e); }
  };
  return {
    level: (w) => levelBadge(LEVELS[w.level]),
    what: (w) => [t(`warn.rule_${w.rule}`), h('span', { class: 'block normal' }, describe(w))],
    raised: (w) => [fmtDate(w.raised_at), w.resolved_at ? h('span', { class: 'block muted' }, t('warn.resolved_at', { time: fmtDate(w.resolved_at) })) : null],
    handled: (w) => [w.muted ? [t(w.muted_until ? 'warn.muted_until' : 'warn.muted_forever', { time: w.muted_until ? fmtDate(w.muted_until) : '' }), w.muted_by ? h('span', { class: 'block muted' }, w.muted_by) : null]
      : w.acked_at ? [t('warn.acked_at', { time: fmtDate(w.acked_at) }), w.acked_by ? h('span', { class: 'block muted' }, w.acked_by) : null] : t(w.resolved_at ? 'empty' : 'warn.nobody'), w.note ? h('span', { class: 'block' }, w.note) : null],
    action: (w) => h('div', { class: 'row-actions' },
      w.can_handle && !w.resolved_at ? [
        w.muted ? rowButton(t('warn.unmute'), what(w), () => undo(w, 'unmute', 'warn.unmuted')) : [
          w.acked_at ? rowButton(t('warn.unack'), what(w), () => undo(w, 'unack', 'warn.unacked')) : rowButton(t('warn.ack'), what(w), () => handleDialog([w], false)),
          rowButton(t('warn.mute'), what(w), () => handleDialog([w], true))]] : null,
      rowButton(t('warn.history'), what(w), () => eventsDialog(w).catch(fail))),
  };
}

const LABELS = { level: 'warn.level', what: 'warn.what', raised: 'warn.raised', handled: 'warn.handled', action: 'key.action' };

/** What the list of warnings and a tile with it have in common; fail: shows an error of an action. */
export function warningParts(fail) {
  const show = cells(fail);
  const column = (id) => ({ id, label: t(LABELS[id]), cell: show[id] });
  return { path: '/warnings', rows: d => d.warnings, sort: '',
    columns: [column('what'), column('level'), { id: 'host', label: t('nav.host'), cell: (w) => h('a', { href: `#/hosts/${w.host_id}` }, w.host_name) }, column('raised'), column('handled'), column('action')],
    groups: [{ by: 'rule', label: t('warn.rule'), name: (v) => t(`warn.rule_${v}`) }, { by: 'level', label: t('warn.level'), name: (v) => levelBadge(v), colour: (v) => v, order: WORST },
      { by: 'network', label: t('host.network'), name: (v, x) => x }, { by: 'list', label: t('host.lists'), name: (v, x) => x }] };
}

/** The list of all warnings, the most urgent first. */
export async function warningsView(query) {
  let fail = null;
  const l = createList({
    kind: 'warnings', ...warningParts((e) => fail(e)), filters: ['state', 'level', 'rule', 'network', 'list', 'host'], unit: t('nav.warnings'),
    count: (n) => t('warn.count', { n: num(n) }), none: (filtered) => t(filtered ? 'warn.none_found' : 'warn.none'),
    pick: { may: (w) => w.can_handle && !w.resolved_at, key: (w) => w.id, name: what, text: (n) => t('key.chosen', { n }), all: t('found.select_all'), none: t('host.select_none'),
      actions: (list) => [h('button', { type: 'button', class: 'btn small', onclick: () => handleDialog(list, false) }, t('warn.ack_chosen')), h('button', { type: 'button', class: 'btn small', onclick: () => handleDialog(list, true) }, t('warn.mute_chosen'))] },
  }, query);
  fail = l.fail;
  const host = l.f.host ? await get(`/hosts/${l.f.host}`).then(x => x.name, () => t('connection.hidden')) : '';
  await l.open({ title: t('nav.warnings'), label: t('warn.filter'),
    before: [h('p', { class: 'help' }, t('warn.help')), h('div', { class: 'actions' }, h('a', { class: 'btn', href: '#/warning-rules' }, t('warn.rules')), h('a', { class: 'btn', href: '#/maintenance' }, t('nav.maintenance')), h('a', { class: 'btn', href: '#/history' }, t('nav.history')), l.take('serverinventar-warnungen.csv')),
      l.origin('host', t('apps.only_host', { name: host }), t('apps.all_hosts'))],
    fields: [l.select('state', t('warn.state'), STATES.map(s => [s === 'open' ? '' : s, t(`warn.state_${s}`)]), { any: null }),
      l.select('level', t('warn.level'), [...[1, 2].map(n => [String(n), t('warn.level_min', { level: t(`warn.level_${LEVELS[n]}`) })]), ...['critical', 'hard', 'soft'].map(x => [x, t(`warn.level_${x}`)])]),
      l.select('rule', t('warn.what'), RULE_IDS.filter(r => state.backups || !r.startsWith('backup')).map(r => [r, t(`warn.rule_${r}`)])),
      ...await areaFields(l.select)] });
}

/** The part "warnings" on the page of a server, drawn again after a check; null without the right. */
export async function warningsSection(x) {
  if (!canSomewhere(WARN) || x.deleted_at) return null;
  const load = () => Promise.all([get(`/hosts/${x.id}/health`), get(`/warnings?host=${x.id}`), get(`/warnings?host=${x.id}&state=muted`)]);
  let first;
  try { first = await load(); } catch (e) { if (e.status === 403) return null; throw e; }
  const box = h('section', { class: 'card' });
  const err = errBox();
  const show = cells(e => formError(err, e));
  const draw = ([health, open, muted]) => {
    const id = uid('warn');
    const list = [...open.warnings, ...muted.warnings];
    box.replaceChildren(h('h2', { id }, t('nav.warnings')), h('p', {}, levelBadge(healthOf(health.level, health.unknown))),
      ...health.unknown.map(w => h('p', { class: 'muted' }, t(`warn.unknown_${w}`))), err,
      list.length ? table(id, ['level', 'what', 'raised', 'handled', 'action'].map(k => t(LABELS[k])), list.map(w => h('tr', {}, h('td', {}, show.level(w)), h('th', { scope: 'row' }, show.what(w)), ...['raised', 'handled', 'action'].map(k => h('td', {}, show[k](w)))))) : h('p', { class: 'muted' }, t('warn.none_host')),
      ...(open.total > open.warnings.length ? [h('p', {}, h('a', { href: `#/warnings?host=${x.id}` }, t('warn.all_host', { n: open.total })))] : []),
      h('p', {}, h('a', { href: `#/warnings?host=${x.id}&state=resolved` }, t('warn.past'))));
  };
  draw(first);
  // the judgement follows the check within a few seconds
  let judged = first[0].judged_at;
  const again = (left) => setTimeout(async () => {
    if (!box.isConnected && left < 8 || !left) return;
    try {
      const now = await load();
      if (now[0].judged_at !== judged && !document.querySelector('dialog[open]') && !box.contains(document.activeElement)) { judged = now[0].judged_at; draw(now); return; }
    } catch (e) { formError(err, e); return; }
    again(left - 1);
  }, 1500);
  if (first[0].pending) again(8); // a changed threshold or a handled warning
  return Object.assign(box, { refresh: () => again(8) });
}
