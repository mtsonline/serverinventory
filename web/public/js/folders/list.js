// All watched folders, those with changes first.
import { h } from '../dom.js?v=0.22.0';
import { get } from '../api.js?v=0.22.0';
import { t, fmtDate } from '../i18n.js?v=0.22.0';
import { createList } from '../lists/list.js?v=0.22.0';
import { areaFields } from '../lists/common.js?v=0.22.0';
import { num } from '../lists/shares.js?v=0.22.0';
import { FOLDER_STATES, folderBadge, folderHref, openText } from './common.js?v=0.22.0';

const LEVELS = ['3', '2', '1', '0'];
const none = () => h('span', { class: 'muted' }, t('empty'));
const date = (at) => (at ? fmtDate(at) : none());

/** What the list of folders and a tile with it have in common. */
export function folderParts() {
  const level = (v) => t(`folder.level_${v}`);
  return { path: '/folders', rows: d => d.folders, sort: 'changes', standard: ['state', 'host', 'level', 'since', 'read'],
    columns: [{ id: 'path', label: t('folder.path'), sort: 'path', cell: (f) => h('a', { href: folderHref(f) }, f.path) },
      { id: 'state', label: t('folder.state'), sort: 'changes', down: true, cell: (f) => [folderBadge(f.state), openText(f) ? h('span', { class: 'block normal' }, openText(f)) : null] },
      { id: 'host', label: t('nav.host'), sort: 'host', cell: (f) => h('a', { href: `#/hosts/${f.host.id}` }, f.host.name) },
      { id: 'level', label: t('folder.level'), sort: 'level', first: '-level', cell: (f) => level(f.level) },
      { id: 'since', label: t('folder.since'), sort: 'since', cell: (f) => date(f.since) },
      { id: 'entries', label: t('folder.entries'), sort: 'entries', first: '-entries', cell: (f) => num(f.entries) },
      { id: 'read', label: t('folder.read'), sort: 'read', cell: (f) => date(f.read_at) },
      { id: 'base', label: t('folder.base'), cell: (f) => date(f.base_at) }],
    groups: [{ by: 'state', label: t('folder.state'), name: (v) => folderBadge(v), order: FOLDER_STATES }, { by: 'level', label: t('folder.level'), name: level, order: LEVELS },
      { by: 'path', label: t('folder.path'), name: (v) => v }, { by: 'network', label: t('host.network'), name: (v, x) => x }, { by: 'list', label: t('host.lists'), name: (v, x) => x }] };
}

export async function foldersView(query) {
  const l = createList({
    kind: 'folders', ...folderParts(), filters: ['q', 'state', 'level', 'path', 'network', 'list', 'host'], unit: t('nav.folders'),
    count: (n) => t('folder.count', { n: num(n) }), none: (filtered) => t(filtered ? 'folder.none_found' : 'folder.none'),
  }, query);
  const [paths, host] = await Promise.all([get('/folders/counts?by=path'), l.f.host ? get(`/hosts/${l.f.host}`).then(x => x.name, () => t('connection.hidden')) : '']);
  await l.open({ title: t('nav.folders'), label: t('folder.filter'),
    before: [h('p', { class: 'help' }, t('folder.help')), h('div', { class: 'actions' }, h('a', { class: 'btn', href: '#/watches' }, t('folder.watches_all')), l.take('serverinventar-verzeichnisse.csv')),
      l.origin('host', t('apps.only_host', { name: host }), t('apps.all_hosts'))],
    fields: [l.select('state', t('folder.state'), FOLDER_STATES.map(s => [s, t(`folder.state_${s}`)])), l.select('level', t('folder.level'), LEVELS.map(v => [v, t(`folder.level_${v}`)])),
      l.select('path', t('folder.path'), paths.items.map(x => x.value).sort().map(p => [p, p])), ...await areaFields(l.select)] });
}
