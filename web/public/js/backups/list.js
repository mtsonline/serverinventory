// The backups of the servers: how old the last one is, those that need somebody first.
import { h, announce, uid } from '../dom.js?v=0.24.0';
import { get, del } from '../api.js?v=0.24.0';
import { t, fmtDate } from '../i18n.js?v=0.24.0';
import { app } from '../state.js?v=0.24.0';
import { table, rowButton, confirmDialog } from '../ui.js?v=0.24.0';
import { canSomewhere } from '../inventory/common.js?v=0.24.0';
import { bytes } from '../connect/common.js?v=0.24.0';
import { createList } from '../lists/list.js?v=0.24.0';
import { areaFields } from '../lists/common.js?v=0.24.0';
import { num } from '../lists/shares.js?v=0.24.0';
import { SEE_BACKUPS, BACKUP_STATES, BACKUP_KINDS, backupBadge } from './common.js?v=0.24.0';

const none = () => h('span', { class: 'muted' }, t('empty'));
const small = (...x) => h('span', { class: 'block normal muted' }, ...x);

/** Where the backup is: the folder, the service or what somebody has said. */
const place = (b) => (b.kind === 'stated' ? b.note : [h('code', {}, b.path), b.pattern ? small(`${t('backup.pattern')}: `, h('code', {}, b.pattern)) : null,
  b.elsewhere ? small(b.at ? [t('backup.on'), ' ', h('a', { href: `#/hosts/${b.at.id}` }, b.at.name)] : t('backup.on_hidden')) : null, b.note ? small(b.note) : null]);

/** What the state means: why nobody knows, or what is missing. */
function means(b) {
  switch (b.state) {
    case 'unread': return [t(`unread.${b.reason}`), b.since ? ` ${t('backup.since_time', { time: fmtDate(b.since) })}` : ''];
    case 'failed': return b.reason ? t('backup.means_failed', { reason: b.reason }) : null;
    case 'late': return t('backup.means_late', { n: num(b.hours) });
    case 'ok': return b.last_at || b.kind === 'job' ? null : t('backup.means_many');
    case 'new': return t(b.kind === 'job' ? 'backup.means_new_job' : 'backup.means_new');
    default: return t(`backup.means_${b.state}`);
  }
}
const state = (b) => [backupBadge(b.state), means(b) ? h('span', { class: 'block' }, means(b)) : null, b.running_since ? h('span', { class: 'block' }, t('backup.running', { time: fmtDate(b.running_since) })) : null];
const last = (b) => (b.last_at ? [fmtDate(b.last_at), b.last_name || (b.kind === 'files' && b.last_size !== null) ? small([b.last_name, b.kind === 'files' && b.last_size !== null ? bytes(b.last_size) : ''].filter(Boolean).join(', ')) : null] : none());

const forget = (b) => (b.can_forget ? rowButton(t('backup.forget'), `${b.path} (${b.host.name})`, () => confirmDialog(t('backup.forget_title', { name: b.path }), t('backup.forget_text'), t('backup.forget'),
  async () => { await del(`/backups/${b.id}`); announce(t('saved')); app.route(); })) : null);

/** What the list and a tile with it have in common. */
export function backupParts() {
  return { path: '/backups', rows: d => d.backups, sort: 'state', standard: ['host', 'state', 'last', 'kind', 'action'],
    columns: [{ id: 'path', label: t('backup.path'), sort: 'path', cell: place },
      { id: 'host', label: t('nav.host'), sort: 'host', cell: (b) => h('a', { href: `#/hosts/${b.host.id}` }, b.host.name) },
      { id: 'state', label: t('backup.state'), sort: 'state', cell: state },
      { id: 'last', label: t('backup.last'), sort: 'last', first: '-last', cell: last },
      { id: 'kind', label: t('backup.kind'), sort: 'kind', cell: (b) => t(`backup.kind_${b.kind}`) },
      { id: 'hours', label: t('backup.hours'), cell: (b) => (['files', 'folders'].includes(b.kind) ? t('backup.at_most', { n: num(b.hours) }) : none()) },
      { id: 'read', label: t('backup.read'), cell: (b) => (b.read_at ? fmtDate(b.read_at) : none()) },
      { id: 'action', label: t('key.action'), cell: forget }],
    groups: [{ by: 'state', label: t('backup.state'), name: (v) => backupBadge(v), order: BACKUP_STATES }, { by: 'kind', label: t('backup.kind'), name: (v) => t(`backup.kind_${v}`), order: BACKUP_KINDS },
      { by: 'network', label: t('host.network'), name: (v, x) => x }, { by: 'list', label: t('host.lists'), name: (v, x) => x }] };
}

export async function backupsView(query) {
  const l = createList({
    kind: 'backups', ...backupParts(), filters: ['q', 'state', 'kind', 'network', 'list', 'host'], unit: t('nav.backups'),
    count: (n) => t('backup.count', { n: num(n) }), none: (filtered) => t(filtered ? 'backup.none_found' : 'backup.none'),
  }, query);
  const host = l.f.host ? await get(`/hosts/${l.f.host}`).then(x => x.name, () => t('connection.hidden')) : '';
  await l.open({ title: t('nav.backups'), label: t('backup.filter'),
    before: [h('p', { class: 'help' }, t('backup.help')), h('p', { class: 'help' }, t('backup.limits')), h('div', { class: 'actions' }, h('a', { class: 'btn', href: '#/backup-places' }, t('backup.places_all')),
      h('a', { class: 'btn', href: '#/hosts?backup=none' }, t('backup.hosts_none')), l.take('serverinventar-sicherungen.csv')), l.origin('host', t('apps.only_host', { name: host }), t('apps.all_hosts'))],
    fields: [l.select('state', t('backup.state'), [['bad', t('backup.state_bad')], ...BACKUP_STATES.map(s => [s, t(`backup.state_${s}`)])]), l.select('kind', t('backup.kind'), BACKUP_KINDS.map(k => [k, t(`backup.kind_${k}`)])), ...await areaFields(l.select)] });
}

/** The card on the page of server x, drawn again after a check; null without the right. */
export async function backupsSection(x) {
  if (!canSomewhere(SEE_BACKUPS) || x.deleted_at) return null;
  const load = () => get(`/hosts/${x.id}/backups`);
  let d = await load().catch(e => { if (e.status === 403 || e.status === 404) return null; throw e; });
  if (!d) return null;
  const box = h('section', { class: 'card' });
  const draw = () => {
    const id = uid('backups'), act = d.backups.some(b => b.can_forget);
    box.replaceChildren(h('h2', { id }, t('nav.backups')), d.total ? table(id, [t('backup.path'), t('backup.state'), t('backup.last'), t('backup.kind'), ...(act ? [t('key.action')] : [])], d.backups.map(b => h('tr', {}, h('th', { scope: 'row' }, place(b)),
      h('td', {}, state(b)), h('td', {}, last(b)), h('td', {}, t(`backup.kind_${b.kind}`)), act ? h('td', {}, forget(b)) : null))) : h('p', {}, t('backup.none_host')),
    d.total > d.backups.length ? h('p', {}, h('a', { href: `#/backups?host=${x.id}` }, t('apps.all', { n: num(d.total) }))) : '',
    ...(d.hints.length ? [h('p', {}, t('backup.hints')), h('ul', { class: 'plain' }, d.hints.map(j => h('li', {}, h('code', {}, j.command), small(`${t('door.schedule')}: `, h('code', {}, j.schedule), `, ${t('door.file')}: `, h('code', {}, j.file)))))] : []));
  };
  draw();
  return Object.assign(box, { refresh: async () => {
    if (box.contains(document.activeElement)) return;
    try { d = await load(); draw(); } catch { /* what is shown stays; the next look asks again */ }
  } });
}
