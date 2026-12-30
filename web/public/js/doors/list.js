// Who gets into the servers and what runs there at set times: accounts with the rights of an administrator,
// SSH keys and scheduled jobs. What is new stays open until somebody says that it belongs there.
import { h, field, announce, dialog, uid } from '../dom.js?v=0.23.0';
import { get, post } from '../api.js?v=0.23.0';
import { t, fmtDate } from '../i18n.js?v=0.23.0';
import { app } from '../state.js?v=0.23.0';
import { errBox, formError, table, rowButton } from '../ui.js?v=0.23.0';
import { canSomewhere } from '../inventory/common.js?v=0.23.0';
import { createList } from '../lists/list.js?v=0.23.0';
import { areaFields } from '../lists/common.js?v=0.23.0';
import { num } from '../lists/shares.js?v=0.23.0';
import { SEE_DOORS } from './common.js?v=0.23.0';

const KINDS = ['admin', 'key', 'job'], STATES = ['open', 'known', 'gone'];
const LOOK = { open: ['soft', '◆'], known: ['good', '✓'], gone: ['none', '○'] };
const badge = (s) => h('span', { class: `state ${LOOK[s][0]}` }, h('span', { 'aria-hidden': 'true' }, `${LOOK[s][1]} `), t(`door.state_${s}`));

const named = (d) => (d.kind === 'admin' ? d.account : d.name || d.what);
/** With the kind, the account and the server: the name for buttons and dialogs. */
const full = (d) => t('door.full', { kind: t(`door.kind_${d.kind}`), name: named(d), account: d.account, host: d.host.name });
const reason = (r) => { const [kind, name] = r.split(':'); return t(`door.reason_${kind}`, { name }); };

/** What an entry is, besides its name. */
function about(d) {
  const line = (label, v) => (v ? h('span', { class: 'block normal' }, `${label}: `, h('code', {}, v)) : null);
  if (d.kind === 'admin') return d.reasons.map(r => h('span', { class: 'block normal' }, reason(r)));
  if (d.kind === 'key') return [line(t('door.fingerprint'), d.what), line(t('door.type'), d.type), line(t('door.file'), d.file)];
  return [line(t('door.schedule'), d.what), line(t('door.file'), d.file), line(t('door.package'), d.package)];
}

const code = (d) => (d.kind === 'job' ? h('code', {}, named(d)) : named(d));
/** How it became known: a person, or by itself and why. */
const known = (d) => (d.state !== 'known' ? null : d.origin === 'new' ? t('door.known_by', { time: fmtDate(d.accepted_at), name: d.accepted_by || t('connection.hidden') }) : t(`door.origin_${d.origin}`));

const AS = { fine: 'door.fine', removed: 'door.removed', open: 'door.open_again' };

/** Dialog: these entries were looked at. as: fine (they belong there), removed (somebody has taken them away), open (look again). */
function lookDialog(list, as) {
  const note = h('input', { type: 'text', maxlength: '500', autocomplete: 'off' });
  const err = errBox();
  const ok = h('button', { class: 'btn primary', onclick: async () => {
    ok.disabled = true;
    try {
      await post('/doors/look', { ids: list.map(d => d.id), seq: Math.max(...list.map(d => d.seq)), as, note: note.value });
      dlg.close(); announce(t('saved')); app.route();
    } catch (e) { formError(err, e); } finally { ok.disabled = false; }
  } }, t(AS[as]));
  const dlg = dialog(t(`door.${as}_title`, { n: num(list.length) }), [h('p', {}, t(`door.${as}_text`)), h('ul', { class: 'plain' }, list.slice(0, 20).map(d => h('li', {}, full(d)))),
    list.length > 20 ? h('p', { class: 'muted' }, t('import.more', { n: num(list.length - 20) })) : null, field(t('warn.note'), note, { help: t('door.note_help') }), err], [ok, h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

const actions = (d) => (!d.can_accept || d.state === 'gone' ? null : h('div', { class: 'row-actions' }, d.state === 'open'
  ? [rowButton(t('door.fine'), full(d), () => lookDialog([d], 'fine')), rowButton(t('door.removed'), full(d), () => lookDialog([d], 'removed'))]
  : rowButton(t('door.open_again'), full(d), () => lookDialog([d], 'open'))));

/** What the list and a tile with it have in common. */
export function doorParts() {
  return { path: '/doors', rows: d => d.doors, sort: 'state', standard: ['kind', 'state', 'account', 'host', 'since', 'action'],
    columns: [{ id: 'name', label: t('door.name'), sort: 'name', cell: (d) => [code(d), about(d)] },
      { id: 'kind', label: t('door.kind'), sort: 'kind', cell: (d) => t(`door.kind_${d.kind}`) },
      { id: 'state', label: t('door.state'), sort: 'state', cell: (d) => [badge(d.state), known(d) ? h('span', { class: 'block muted' }, known(d)) : null, d.note ? h('span', { class: 'block' }, d.note) : null] },
      { id: 'account', label: t('door.account'), sort: 'account', cell: (d) => d.account },
      { id: 'host', label: t('nav.host'), sort: 'host', cell: (d) => h('a', { href: `#/hosts/${d.host.id}` }, d.host.name) },
      { id: 'since', label: t('door.since'), sort: 'since', first: '-since', cell: (d) => [d.origin === 'first' ? t('door.before', { time: fmtDate(d.first_seen) }) : fmtDate(d.first_seen), d.gone_at ? h('span', { class: 'block' }, t('door.gone_at', { time: fmtDate(d.gone_at) })) : null] },
      { id: 'action', label: t('key.action'), cell: actions }],
    groups: [{ by: 'kind', label: t('door.kind'), name: (v) => t(`door.kind_${v}`), order: KINDS }, { by: 'state', label: t('door.state'), name: (v) => badge(v), order: STATES },
      { by: 'account', label: t('door.account'), name: (v) => v }, { by: 'network', label: t('host.network'), name: (v, x) => x }, { by: 'list', label: t('host.lists'), name: (v, x) => x }] };
}

export async function doorsView(query) {
  const l = createList({
    kind: 'doors', ...doorParts(), filters: ['q', 'kind', 'state', 'account', 'network', 'list', 'host'], unit: t('nav.doors'),
    count: (n) => t('door.count', { n: num(n) }), none: (filtered) => t(filtered ? 'door.none_found' : 'door.none'),
    pick: { may: (d) => d.can_accept && d.state === 'open', key: (d) => d.id, name: full, text: (n) => t('key.chosen', { n }), all: t('found.select_all'), none: t('host.select_none'),
      actions: (list) => [h('button', { type: 'button', class: 'btn small', onclick: () => lookDialog(list, 'fine') }, t('door.fine_chosen')), h('button', { type: 'button', class: 'btn small', onclick: () => lookDialog(list, 'removed') }, t('door.removed_chosen'))] },
  }, query);
  const host = l.f.host ? await get(`/hosts/${l.f.host}`).then(x => x.name, () => t('connection.hidden')) : '';
  await l.open({ title: t('nav.doors'), label: t('door.filter'),
    before: [h('p', { class: 'help' }, t('door.help')), h('p', { class: 'help' }, t('door.limits')), h('div', { class: 'actions' }, l.take('serverinventar-konten-keys-zeitplaene.csv')),
      l.origin('host', t('apps.only_host', { name: host }), t('apps.all_hosts')), l.origin('account', t('door.only_account', { name: l.f.account || '' }), t('door.all_accounts'))],
    fields: [l.select('kind', t('door.kind'), KINDS.map(k => [k, t(`door.kinds_${k}`)])), l.select('state', t('door.state'), STATES.map(s => [s, t(`door.state_${s}`)]), { any: t('door.state_there') }), ...await areaFields(l.select)] });
}

/** The card on the page of a server: how many there are, and what nobody has looked at yet. null without the right. */
export async function doorsSection(x) {
  if (!canSomewhere(SEE_DOORS) || x.deleted_at) return null;
  const load = () => get(`/hosts/${x.id}/doors`);
  let d = await load().catch(e => { if (e.status === 403 || e.status === 404) return null; throw e; });
  if (!d) return null;
  const box = h('section', { class: 'card' });
  const draw = () => {
    box.hidden = !d.reads.length;
    const id = uid('doors'), open = d.reads.reduce((n, r) => n + r.open, 0);
    box.replaceChildren(h('h2', { id }, t('nav.doors')), h('ul', { class: 'plain' }, d.reads.map(r => h('li', {}, h('a', { href: `#/doors?host=${x.id}&kind=${r.kind}` }, t('door.n_kind', { kind: t(`door.kinds_${r.kind}`), n: num(r.total) })),
      h('span', { class: 'muted' }, ` ${t(r.whole ? 'door.read' : 'door.read_partly', { time: fmtDate(r.read_at) })}`)))),
    open ? h('p', {}, t('door.open_n', { n: num(open) })) : h('p', { class: 'muted' }, t('door.open_none')),
    d.can_accept && d.open.length > 1 ? h('div', { class: 'actions' }, h('button', { type: 'button', class: 'btn', onclick: () => lookDialog(d.open, 'fine') }, t('door.fine_all', { n: num(d.open.length) }))) : '',
    d.open.length ? table(id, [t('door.name'), t('door.kind'), t('door.account'), t('door.since'), ...(d.can_accept ? [t('key.action')] : [])], d.open.map(e => h('tr', {}, h('th', { scope: 'row' }, code(e), about(e)), h('td', {}, t(`door.kind_${e.kind}`)),
      h('td', {}, e.account), h('td', {}, fmtDate(e.first_seen)), d.can_accept ? h('td', {}, actions(e)) : null))) : '',
    open > d.open.length ? h('p', {}, h('a', { href: `#/doors?host=${x.id}&state=open` }, t('apps.all', { n: num(open) }))) : '');
  };
  draw();
  return Object.assign(box, { refresh: async () => {
    if (box.contains(document.activeElement)) return;
    try { d = await load(); draw(); } catch { /* what is shown stays; the next look asks again */ }
  } });
}
