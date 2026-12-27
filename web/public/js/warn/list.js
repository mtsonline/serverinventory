// The warnings: list with filter, acknowledging, muting, and the part on the page of a server.
import { h, field, announce, dialog, uid } from '../dom.js?v=0.7.0';
import { get, post } from '../api.js?v=0.7.0';
import { t, fmtDate, fromZoneInput, toZoneInput } from '../i18n.js?v=0.7.0';
import { app, goto } from '../state.js?v=0.7.0';
import { page, errBox, formError, table, rowButton } from '../ui.js?v=0.7.0';
import { canSomewhere } from '../inventory/common.js?v=0.7.0';
import { WARN, LEVELS, levelBadge, healthOf, describe } from './common.js?v=0.7.0';

const STATES = ['open', 'new', 'acked', 'muted', 'resolved'];
const RULE_IDS = ['security', 'updates', 'reboot', 'disk', 'host_key', 'unreachable', 'login', 'list_age', 'clock'];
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

const KINDS = { raised: 'warn.event_raised', higher: 'warn.event_higher', lower: 'warn.event_lower', resolved: 'warn.event_resolved', unmuted: 'warn.event_unmuted' };

async function eventsDialog(w) {
  const list = await get(`/warnings/${w.id}/events`);
  const dlg = dialog(t('warn.history'), [h('p', {}, what(w)), h('ol', { class: 'plain' }, list.map(e => h('li', {}, `${fmtDate(e.at)}: ${t(KINDS[e.kind])} `, levelBadge(LEVELS[e.level]))))],
    [h('button', { class: 'btn', onclick: () => dlg.close() }, t('close'))]);
}

/** The rows of warnings. host: also name the server; boxes: checkboxes to choose. */
function rows(list, err, { host = true, boxes } = {}) {
  const undo = async (w, action, message) => {
    try { await post('/warnings/handle', { ids: [w.id], action, note: '', until: null }); announce(t(message)); app.route(); } catch (e) { formError(err, e); }
  };
  return list.map((w, i) => h('tr', {}, boxes ? h('td', {}, boxes[i]) : null, h('td', {}, levelBadge(LEVELS[w.level])),
    h('th', { scope: 'row' }, t(`warn.rule_${w.rule}`), h('span', { class: 'block normal' }, describe(w))),
    host ? h('td', {}, h('a', { href: `#/hosts/${w.host_id}` }, w.host_name)) : null,
    h('td', {}, fmtDate(w.raised_at), w.resolved_at ? h('span', { class: 'block muted' }, t('warn.resolved_at', { time: fmtDate(w.resolved_at) })) : null),
    h('td', {}, w.muted ? [t(w.muted_until ? 'warn.muted_until' : 'warn.muted_forever', { time: w.muted_until ? fmtDate(w.muted_until) : '' }), w.muted_by ? h('span', { class: 'block muted' }, w.muted_by) : null]
      : w.acked_at ? [t('warn.acked_at', { time: fmtDate(w.acked_at) }), w.acked_by ? h('span', { class: 'block muted' }, w.acked_by) : null] : t(w.resolved_at ? 'empty' : 'warn.nobody'), w.note ? h('span', { class: 'block' }, w.note) : null),
    h('td', {}, h('div', { class: 'row-actions' },
      w.can_handle && !w.resolved_at ? [
        w.muted ? rowButton(t('warn.unmute'), what(w), () => undo(w, 'unmute', 'warn.unmuted')) : [
          w.acked_at ? rowButton(t('warn.unack'), what(w), () => undo(w, 'unack', 'warn.unacked')) : rowButton(t('warn.ack'), what(w), () => handleDialog([w], false)),
          rowButton(t('warn.mute'), what(w), () => handleDialog([w], true))]] : null,
      rowButton(t('warn.history'), what(w), () => eventsDialog(w).catch(e => formError(err, e)))))));
}

const heads = (host) => [t('warn.level'), t('warn.what'), host ? t('nav.host') : null, t('warn.raised'), t('warn.handled'), t('key.action')].filter(Boolean);

export async function warningsView(query) {
  const f = Object.fromEntries(new URLSearchParams(query || ''));
  const d = await get(`/warnings?${new URLSearchParams(f)}`);
  const open = (change) => {
    const q = new URLSearchParams(Object.entries({ ...f, page: '', ...change }).filter(([, v]) => v));
    goto(`#/warnings${q.size ? `?${q}` : ''}`);
  };
  const select = (key, all, options) => {
    const s = h('select', { onchange: () => open({ [key]: s.value }) }, all ? h('option', { value: '' }, all) : null, options.map(([v, l]) => h('option', { value: v, selected: (f[key] || '') === v }, l)));
    return s;
  };
  const id = uid('warn');
  const err = errBox();
  const chosen = new Set();
  const picked = () => d.warnings.filter(w => chosen.has(w.id));
  const mayAll = d.warnings.some(w => w.can_handle && !w.resolved_at && !w.muted);
  const status = h('p', { role: 'status' });
  const buttons = [h('button', { type: 'button', class: 'btn', onclick: () => handleDialog(picked(), false) }, t('warn.ack_chosen')), h('button', { type: 'button', class: 'btn', onclick: () => handleDialog(picked(), true) }, t('warn.mute_chosen'))];
  const show = () => { status.textContent = t('key.chosen', { n: chosen.size }); for (const b of buttons) b.disabled = !chosen.size; };
  const boxes = mayAll ? d.warnings.map(w => (w.can_handle ? h('input', { type: 'checkbox', 'aria-label': t('host.select', { name: what(w) }), onchange: (ev) => { if (ev.target.checked) chosen.add(w.id); else chosen.delete(w.id); show(); } }) : null)) : null;
  show();
  const pages = Math.max(1, Math.ceil(d.total / d.limit));
  const turn = (n, label) => h('button', { type: 'button', class: 'btn', disabled: n < 1 || n > pages, onclick: () => open({ page: String(n) }) }, label);
  page(t('nav.warnings'), h('p', { class: 'help' }, t('warn.help')), h('p', {}, h('a', { class: 'btn', href: '#/warning-rules' }, t('warn.rules'))),
    h('div', { class: 'filter-grid' }, field(t('warn.state'), select('state', null, STATES.map(s => [s === 'open' ? '' : s, t(`warn.state_${s}`)]))),
      field(t('warn.level_from'), select('level', t('any'), [1, 2, 3].map(n => [String(n), t(`warn.level_${LEVELS[n]}`)]))),
      field(t('warn.what'), select('rule', t('any'), RULE_IDS.map(r => [r, t(`warn.rule_${r}`)])))), err,
    d.total ? [h('p', { id }, t('warn.count', { n: d.total }), pages > 1 ? ` · ${t('pager.page', { n: d.page, of: pages })}` : null),
      boxes ? [h('div', { class: 'actions' }, h('button', { type: 'button', class: 'btn', onclick: () => {
        const some = d.warnings.filter(w => w.can_handle);
        const all = some.every(w => chosen.has(w.id));
        d.warnings.forEach((w, i) => { if (!boxes[i]) return; boxes[i].checked = !all; if (all) chosen.delete(w.id); else chosen.add(w.id); });
        show();
      } }, t('found.select_all')), buttons), status] : null,
      table(id, [...(boxes ? [t('host.select_head')] : []), ...heads(true)], rows(d.warnings, err, { boxes })),
      pages > 1 ? h('nav', { class: 'pager', 'aria-label': t('pager.label') }, turn(d.page - 1, t('pager.back')), turn(d.page + 1, t('pager.next'))) : null]
      : h('p', { class: 'muted' }, t(Object.keys(f).length ? 'warn.none_found' : 'warn.none')));
}

/** The part "warnings" on the page of a server, drawn again after a check; null without the right. */
export async function warningsSection(x) {
  if (!canSomewhere(WARN) || x.deleted_at) return null;
  const load = () => Promise.all([get(`/hosts/${x.id}/health`), get(`/warnings?host=${x.id}`), get(`/warnings?host=${x.id}&state=muted`)]);
  let first;
  try { first = await load(); } catch (e) { if (e.status === 403) return null; throw e; }
  const box = h('section', { class: 'card' });
  const err = errBox();
  const draw = ([health, open, muted]) => {
    const id = uid('warn');
    const list = [...open.warnings, ...muted.warnings];
    box.replaceChildren(h('h2', { id }, t('nav.warnings')), h('p', {}, levelBadge(healthOf(health.level, health.unknown))),
      ...health.unknown.map(w => h('p', { class: 'muted' }, t(`warn.unknown_${w}`))), err,
      list.length ? table(id, heads(false), rows(list, err, { host: false })) : h('p', { class: 'muted' }, t('warn.none_host')),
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
