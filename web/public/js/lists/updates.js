// The missing updates by package, and what has changed on all servers.
import { h } from '../dom.js?v=0.22.0';
import { get } from '../api.js?v=0.22.0';
import { t, tx, fmtDate } from '../i18n.js?v=0.22.0';
import { listHref, createList } from './list.js?v=0.22.0';
import { num } from './shares.js?v=0.22.0';
import { areaFields } from './common.js?v=0.22.0';
import { value } from '../connect/common.js?v=0.22.0';
import { loadModules, changed } from '../connect/status.js?v=0.22.0';

const none = () => h('span', { class: 'muted' }, t('empty'));

/** What the list of missing updates and a tile with it have in common; f: the filter, for the links to the servers. */
export function updateParts(f) {
  const many = (n) => (n ? num(n) : none());
  return { path: '/updates', rows: d => d.items, sort: 'hosts',
    columns: [{ id: 'name', label: t('updates.package'), sort: 'name', cell: (x) => h('a', { href: listHref('hosts', { update: x.name, network: f.network, list: f.list }) }, x.name) },
      { id: 'hosts', label: t('updates.hosts'), sort: 'hosts', down: true, cell: (x) => num(x.hosts) }, { id: 'security', label: t('updates.security'), sort: 'security', down: true, cell: (x) => many(x.security) },
      { id: 'held', label: t('updates.held'), cell: (x) => many(x.held) }, { id: 'available', label: t('updates.available'), cell: (x) => (x.available.length ? h('code', {}, x.available.join(', ')) : none()) },
      { id: 'since', label: t('updates.since'), sort: 'since', cell: (x) => fmtDate(x.since) }] };
}

/** The packages for which there is something newer, those missing on the most servers first. */
export async function updatesView(query) {
  const f = Object.fromEntries(new URLSearchParams(query || ''));
  const l = createList({
    kind: 'updates', ...updateParts(f), filters: ['q', 'kind', 'network', 'list'],
    count: (n) => t('updates.count', { n: num(n) }), none: (filtered) => t(filtered ? 'updates.none_found' : 'updates.none'),
  }, f);
  await l.open({ title: t('nav.updates'), label: t('updates.filter'), before: [h('p', { class: 'help' }, t('updates.help')), h('div', { class: 'actions' }, l.take('serverinventar-updates.csv'))],
    fields: [l.select('kind', t('updates.kind'), ['security', 'normal', 'held'].map(k => [k, t(`updates.kind_${k}`)])), ...await areaFields(l.select)] });
}

const PAGE = 50; // entries the API gives at once

/** What the list of changes and a tile with it have in common. */
export async function changeParts() {
  const mods = await loadModules();
  const of = (c) => mods.find(m => m.id === c.module)?.fields.find(y => y.id === c.field);
  return { mods, path: '/changes', endless: PAGE, rows: d => d, sort: '',
    columns: [{ id: 'field', label: t('history.field'), cell: (c) => [tx(of(c)?.label) || c.field, h('span', { class: 'muted block normal' }, tx(mods.find(m => m.id === c.module)?.name) || c.module)] },
      { id: 'host', label: t('nav.host'), cell: (c) => h('a', { href: `#/hosts/${c.host.id}` }, c.host.name) }, { id: 'at', label: t('history.at'), cell: (c) => fmtDate(c.at) },
      { id: 'old', label: t('history.old'), cell: (c) => value(...changed(of(c), c.old, c.new)) ?? none() }, { id: 'new', label: t('history.new'), cell: (c) => value(...changed(of(c), c.new, c.old)) ?? none() }] };
}

/** Every change on every server, newest first. */
export async function changesView(query) {
  const { mods, ...parts } = await changeParts();
  const l = createList({
    kind: 'changes', ...parts, filters: ['q', 'module', 'field', 'network', 'list', 'host', 'days', 'from', 'to'],
    count: (n) => t('changes.count', { n: num(n) }), none: (filtered) => t(filtered ? 'changes.none_found' : 'history.none'),
    onSet: (key) => {
      if (key === 'module') { delete l.f.field; again(); }
      if (key === 'days' && l.f.days) { delete l.f.from; delete l.f.to; } // the last days, or from one day to another
      if (key === 'from' || key === 'to') delete l.f.days;
    }, onReset: () => again(),
  }, query);
  const fields = () => (mods.find(m => m.id === l.f.module)?.fields || []).map(f => [f.id, tx(f.label)]);
  const field = l.select('field', t('history.field'), fields());
  const again = () => { field.show(fields()); field.control.disabled = !l.f.module; };
  again();
  const host = l.f.host ? await get(`/hosts/${l.f.host}`).then(x => x.name, () => t('connection.hidden')) : '';
  await l.open({ title: t('nav.changes'), label: t('changes.filter'), before: [h('p', { class: 'help' }, t('changes.help')), h('div', { class: 'actions' }, l.take('serverinventar-aenderungen.csv')),
    l.origin('host', t('apps.only_host', { name: host }), t('apps.all_hosts'))],
  fields: [l.select('module', t('changes.module'), mods.filter(m => m.fields.length).map(m => [m.id, tx(m.name)])), field, ...await areaFields(l.select),
    l.select('days', t('changes.span'), [1, 7, 30, 90].map(n => [n, n === 1 ? t('changes.today') : t('history.days', { n })])), l.day('from', t('changes.from')), l.day('to', t('changes.to'))] });
}
