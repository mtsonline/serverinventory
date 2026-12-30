// The websites, applications and containers found on the servers: lists with filter, and a page for each.
import { h, field, announce, dialog, uid } from '../dom.js?v=0.22.0';
import { get, post, del } from '../api.js?v=0.22.0';
import { t, fmtDate } from '../i18n.js?v=0.22.0';
import { goto } from '../state.js?v=0.22.0';
import { page, errBox, formError, showError, table, confirmDialog } from '../ui.js?v=0.22.0';
import { CONTACTS, EDIT, can, canSomewhere, seesContacts, areaName, hostsHref } from './common.js?v=0.22.0';
import { createList, listHref } from '../lists/list.js?v=0.22.0';
import { num } from '../lists/shares.js?v=0.22.0';
import { privacySection } from '../privacy/common.js?v=0.22.0';
import { suggestionsSection } from '../sources/suggestions.js?v=0.22.0';
import { suspectsSection } from '../folders/suspects.js?v=0.22.0';
import { flawName } from './flaws.js?v=0.22.0';
import { targetsSection } from './targets.js?v=0.22.0';
import { testBadge, testDialog, testFact, testFilter, testGroup } from './tests.js?v=0.22.0';
import { DUTIES, facts, commentList, responsibleList, dutiesDialog } from './notes.js?v=0.22.0';

const none = () => h('span', { class: 'muted' }, t('empty'));
const LOOK = { soft: ['soft', '◆'], ok: ['good', '✓'], soon: ['soft', '◆'], ended: ['hard', '▲'], unknown: ['none', '○'], package: ['none', '□'], expired: ['critical', '✕'], changed: ['critical', '✕'], gone: ['none', '○'],
  running: ['good', '✓'], restarting: ['hard', '▲'], paused: ['none', '□'], exited: ['none', '○'], created: ['none', '○'], removing: ['none', '○'], dead: ['hard', '▲'], other: ['none', '○'],
  healthy: ['good', '✓'], unhealthy: ['hard', '▲'], starting: ['none', '○'], current: ['good', '✓'], newer: ['soft', '◆'], pinned: ['none', '□'], risk: ['soft', '◆'], flaws: ['soft', '◆'] };
/** A state as sign and words, not only as a colour. */
export const badge = (look, text) => h('span', { class: `state ${LOOK[look][0]}` }, h('span', { 'aria-hidden': 'true' }, `${LOOK[look][1]} `), text);

/** A date without a time of day, as endoflife.date gives it. */
export const day = (s) => new Date(`${s}T12:00:00Z`).toLocaleDateString(document.documentElement.lang === 'en' ? 'en-GB' : 'de-AT', { dateStyle: 'medium', timeZone: 'UTC' });

/** How long the version is supported. */
export function support(x) {
  if (!x.support) return none();
  return [badge(x.support, t(`apps.support_${x.support}`)), x.support_ends && x.support !== 'package' ? h('span', { class: 'muted block' }, t(x.support === 'ended' ? 'apps.ended_on' : 'apps.ends_on', { date: day(x.support_ends) })) : null];
}

/** The certificate of a website. */
function certificate(x) {
  if (!x.tls) return h('span', { class: 'muted' }, t('web.no_tls'));
  if (!x.cert_until) return badge('unknown', t('web.cert_unknown'));
  const days = (new Date(x.cert_until) - Date.now()) / 86400000;
  return badge(days <= 0 ? 'expired' : days <= 30 ? 'soon' : 'ok', t(days <= 0 ? 'web.cert_expired' : 'web.cert_until', { time: fmtDate(x.cert_until) }));
}

const core = (x) => (x.core ? badge(x.core, t(`web.core_${x.core}`)) : none());
/** "WordPress", "Weiterleitung" */
export const kindName = (id) => t(`web.kind_${id}`);
const hostLink = (x) => h('a', { href: `#/hosts/${x.host.id}` }, x.host.name);
const running = (x) => (x.running === null ? t('apps.running_unknown') : t(x.running ? 'yes' : 'no'));

const inside = (x) => (x.container ? h('span', { class: 'muted block' }, t('container.in'), ' ', h('a', { href: `#/containers/${x.container.id}` }, x.container.name)) : null);
const boxState = (x) => [badge(x.state, t(`container.state_${x.state}`)), x.health ? h('span', { class: 'block' }, badge(x.health, t(`container.health_${x.health}`))) : null,
  x.restarts ? h('span', { class: 'muted block' }, t('container.restarts_day', { n: x.restarts })) : null];
const image = (x) => badge(x.image_state, t(`container.image_${x.image_state}`));
/** Known flaws: those with a correction count, "not compared" is never "none". */
export const flaws = (x) => (x.flaws === null ? badge('unknown', t('container.flaws_unknown')) : [badge(x.flaws ? 'flaws' : 'ok', t(x.flaws ? 'container.flaws_n' : 'container.flaws_none', { n: x.flaws })),
  x.flaws_open ? h('span', { class: 'muted block' }, t('container.flaws_open', { n: x.flaws_open })) : null]);
const risks = (x) => (x.risks ? h('ul', { class: 'plain' }, x.risks.split(', ').map(r => h('li', {}, badge('risk', t(`container.risk_${r}`))))) : null);

const code = (s) => (s ? h('code', {}, s) : none());
/** Columns every kind has; the texts are the same everywhere. */
const COMMON = [
  { id: 'latest', label: 'apps.latest', cell: (x) => x.latest || none() },
  { id: 'responsible', label: 'host.responsible', cell: (x) => t(x.responsible ? 'host.responsible_yes' : 'host.responsible_no') },
  { id: 'comments', label: 'host.comments', cell: (x) => String(x.comments) },
  { id: 'first_seen', label: 'apps.first_seen', cell: (x) => fmtDate(x.first_seen) },
  { id: 'last_seen', label: 'apps.last_seen', cell: (x) => fmtDate(x.last_seen) },
];
const HOST = { id: 'host', label: 'nav.host', sort: 'host' };
const name = (kind, label) => ({ id: 'name', label, sort: 'name', cell: (x) => [h('a', { href: `#/${kind}/${x.id}` }, x.name), testBadge(x), x.aliases ? h('span', { class: 'muted block' }, x.aliases) : null,
  x.gone_at ? h('span', { class: 'block' }, badge('gone', t('apps.gone_since', { time: fmtDate(x.gone_at) }))) : null] });
const AREAS = [{ by: 'network', label: 'host.network', name: (v, l) => l }, { by: 'list', label: 'host.lists', name: (v, l) => l }, testGroup];
const words = (by, label, prefix, order) => ({ by, label, name: (v) => t(prefix + v), order });
const SUPPORT = ['ended', 'soon', 'unknown', 'ok', 'package'];

const LISTS = {
  containers: {
    text: { back: 'container.back', count: 'container.count', filter: 'container.filter', help: 'container.help', none: 'container.none', none_found: 'container.none_found', file: 'serverinventar-container.csv' },
    filters: ['q', 'state', 'image_state', 'flaws', 'risk', 'support', 'expires', 'os', 'network', 'list', 'contact', 'host', 'project', 'test', 'gone'],
    columns: [name('containers', 'container.name'), { id: 'state', label: 'container.state', sort: 'state', cell: boxState }, { id: 'image', label: 'container.image', sort: 'image', cell: (x) => [h('code', {}, x.image), h('span', { class: 'block' }, image(x))] },
      { id: 'os', label: 'container.os', sort: 'os', cell: (x) => (x.os ? [x.os, x.support === 'unknown' ? null : h('span', { class: 'block' }, support(x))] : none()) }, { id: 'flaws', label: 'container.flaws', sort: 'flaws', cell: flaws }, { ...HOST, cell: hostLink },
      { id: 'version', label: 'container.version', cell: (x) => x.version || none() }, { id: 'project', label: 'container.project', cell: (x) => (x.project ? h('a', { href: itemsHref('containers', { project: x.project }) }, x.project) : none()) },
      { id: 'ports', label: 'container.ports', cell: (x) => code(x.ports) }, { id: 'risks', label: 'container.risks', cell: (x) => risks(x) || none() }, { id: 'started', label: 'container.started', cell: (x) => (x.started_at ? fmtDate(x.started_at) : none()) }, ...COMMON.slice(1)],
    standard: ['state', 'image', 'os', 'flaws', 'host'],
    groups: [{ by: 'state', label: 'container.state', name: (v) => badge(v, t(`container.state_${v}`)) }, { by: 'image_state', label: 'container.image', name: (v) => badge(v, t(`container.image_${v}`)) }, words('flaws', 'container.flaws', 'container.flaws_'),
      words('risk', 'container.risks', 'container.risk_is_'), words('support', 'container.os_support', 'apps.support_', SUPPORT), { by: 'project', label: 'container.project', name: (v) => v }, ...AREAS],
  },
  sites: {
    text: { back: 'web.back', count: 'web.count', filter: 'web.filter', help: 'web.help', none: 'web.none', none_found: 'web.none_found', file: 'serverinventar-webseiten.csv' }, filters: ['q', 'kind', 'version', 'support', 'certificate', 'expires', 'core', 'suspects', 'flaws', 'network', 'list', 'contact', 'host', 'container', 'test', 'gone'],
    columns: [name('sites', 'web.name'), { id: 'kind', label: 'web.kind', sort: 'kind', cell: (x) => [kindName(x.kind), x.version ? ` ${x.version}` : null, x.core === 'changed' ? h('span', { class: 'block' }, core(x)) : null, x.suspects ? h('span', { class: 'block' }, badge('risk', t('suspect.n', { n: x.suspects }))) : null, x.flaws ? h('span', { class: 'block' }, badge('flaws', t('web.flaws_n', { n: x.flaws }))) : null] },
      { id: 'support', label: 'apps.support', cell: support }, { ...HOST, cell: (x) => [hostLink(x), inside(x)] }, { id: 'directory', label: 'web.directory', sort: 'directory', cell: (x) => code(x.directory || x.target) },
      { id: 'certificate', label: 'web.certificate', sort: 'certificate', cell: certificate }, { id: 'issuer', label: 'web.issuer', cell: (x) => x.cert_issuer || none() }, { id: 'server', label: 'web.server', cell: (x) => t(`web.server_${x.server}`) },
      { id: 'ports', label: 'web.ports', cell: (x) => x.ports || none() }, ...COMMON],
    standard: ['kind', 'support', 'host', 'directory', 'certificate'],
    groups: [{ by: 'kind', label: 'web.kind', name: (v) => kindName(v) }, { by: 'certificate', label: 'web.certificate', name: (v) => t(`web.is_${v}`), order: ['expired', 'soon', 'unknown', 'ok', 'none'] }, words('support', 'apps.support', 'apps.support_', SUPPORT), words('core', 'web.core', 'web.core_'), words('suspects', 'suspect.title', 'suspect.is_'), words('flaws', 'web.flaws', 'web.flaws_'), ...AREAS],
  },
  apps: {
    text: { back: 'apps.back', count: 'apps.count', filter: 'apps.filter', help: 'apps.help', none: 'apps.none', none_found: 'apps.none_found', file: 'serverinventar-anwendungen.csv' }, filters: ['q', 'name', 'version', 'support', 'expires', 'network', 'list', 'contact', 'host', 'container', 'test', 'gone'],
    columns: [name('apps', 'apps.name'), { id: 'version', label: 'apps.version', sort: 'version', cell: (x) => x.version || t('apps.version_unknown') }, { id: 'support', label: 'apps.support', sort: 'support', cell: support },
      { ...HOST, cell: (x) => [hostLink(x), inside(x)] }, { id: 'running', label: 'apps.running', cell: running }, { id: 'place', label: 'apps.place', cell: (x) => code(x.place) }, { id: 'account', label: 'apps.account', cell: (x) => x.account || none() }, ...COMMON],
    standard: ['version', 'support', 'host', 'running', 'place'],
    groups: [{ by: 'name', label: 'apps.name', name: (v) => v }, words('support', 'apps.support', 'apps.support_', SUPPORT), ...AREAS],
  },
};

/** Address of a list with a filter. */
export const itemsHref = listHref;

const said = (l) => l.map(x => ({ ...x, label: t(x.label) }));

/** What a list of these and a tile with it have in common. */
export const itemParts = (kind) => ({ path: `/${kind}`, rows: d => d.items, columns: said(LISTS[kind].columns), standard: LISTS[kind].standard, sort: 'name', groups: said(LISTS[kind].groups) });

const listView = (kind) => async (query = '') => {
  const { text, filters } = LISTS[kind];
  const tt = (k, v) => t(text[k], v);
  const names = kind === 'sites' ? 'kind' : 'name';
  const boxes = kind === 'containers';
  const [counts, networks, lists, contacts] = await Promise.all([boxes ? [] : get(kind === 'sites' ? '/site-kinds' : '/app-versions'), get('/networks'), get('/lists'), seesContacts() ? get('/contacts') : []]);
  const label = (n) => (kind === 'sites' ? kindName(n) : n);
  const l = createList({
    kind, ...itemParts(kind), filters, unit: t(`nav.${kind}`),
    count: (n) => tt('count', { n: num(n) }), none: (filtered) => tt(filtered ? 'none_found' : 'none'),
    onSet: (key) => { if (key === names) { delete l.f.version; again(); } }, onReset: () => again(),
    pick: canSomewhere(EDIT) ? { may: (x) => x.can_edit, key: (x) => x.id, name: (x) => (x.host ? `${x.name} (${x.host.name})` : x.name), text: (n) => t('key.chosen', { n }), all: t('host.select_page'), none: t('host.select_none'),
      actions: (list) => {
        const again = () => { l.chosen.clear(); return l.load(); };
        return [contacts.length && can(CONTACTS) ? h('button', { type: 'button', class: 'btn small', onclick: () => dutyDialog(kind, list, contacts, again) }, t('duty.change_many')) : null,
          h('button', { type: 'button', class: 'btn small', onclick: () => testDialog(kind, list, again) }, t('test.change'))];
      } } : null,
  }, query);
  const { f, select } = l;

  // the versions of the chosen one, and their series: "8.4" is also 8.4.1
  const versions = () => {
    const own = counts.filter(c => c.name === f[names] && c.version).map(c => c.version);
    const series = own.flatMap(v => { const p = v.split('.'); return p.length > 1 && /^\d+$/.test(p[0]) ? [p[0], ...(p.length > 2 && /^\d+$/.test(p[1]) ? [`${p[0]}.${p[1]}`] : [])] : []; });
    return [...new Set([...(f.version ? [f.version] : []), ...series, ...own])].sort((a, b) => a.localeCompare(b, undefined, { numeric: true })).map(v => [v, own.includes(v) ? v : t('apps.series', { version: v })]);
  };
  const byName = Object.entries(Object.groupBy(counts, c => c.name));
  const version = select('version', t('apps.version'), versions());
  const again = () => { version.show(versions()); version.control.disabled = !f[names]; };
  again();
  const chosen = (key) => (f[key] ? get(`/${key}s/${f[key]}`).then(x => x.name, () => t('connection.hidden')) : null); // the name of what a link filters by
  const [box, host] = await Promise.all([filters.includes('container') ? chosen('container') : null, chosen('host')]);

  await l.open({ title: t(`nav.${kind}`), label: tt('filter'), before: [h('p', { class: 'help' }, tt('help')), h('div', { class: 'actions' }, l.take(text.file)),
    filters.includes('container') ? l.origin('container', t('container.only', { name: box }), t('container.all')) : null, l.origin('host', t('apps.only_host', { name: host }), t('apps.all_hosts')),
    filters.includes('project') ? l.origin('project', t('container.only_project', { name: f.project }), t('container.all')) : null,
    l.origin('expires', t(kind === 'sites' ? 'web.only_expires' : 'apps.only_expires', { date: f.expires ? day(f.expires) : '' }), t('list.all_again')), boxes ? l.origin('os', t('container.only_os', { name: f.os }), t('list.all_again')) : null],
  fields: [boxes ? [['container.state', 'state', ['running', 'restarting', 'unhealthy', 'exited', 'paused', 'created', 'other'].map(s => [s, t(s === 'unhealthy' ? 'container.health_unhealthy' : `container.state_${s}`)])],
    ['container.image', 'image_state', ['newer', 'current', 'pinned', 'unknown'].map(s => [s, t(`container.image_${s}`)])], ['container.flaws', 'flaws', ['fixed', 'none', 'unknown'].map(s => [s, t(`container.flaws_${s}`)])],
    ['container.risks', 'risk', ['any', 'none'].map(s => [s, t(`container.risk_is_${s}`)])]].map(([text, key, options]) => select(key, t(text), options))
    : [select(names, t(kind === 'sites' ? 'web.kind' : 'apps.name'), byName.map(([n, own]) => [n, `${label(n)} (${own.reduce((sum, c) => sum + c.count, 0)})`]).sort((a, b) => a[1].localeCompare(b[1]))), version],
  select('support', t('apps.support'), ['ended', 'soon', 'ok', 'unknown', ...(kind === 'apps' ? ['package'] : [])].map(s => [s, t(`apps.support_${s}`)])),
  kind === 'sites' ? [select('certificate', t('web.certificate'), ['expired', 'soon', 'ok', 'unknown', 'none'].map(s => [s, t(`web.is_${s}`)])), select('core', t('web.core'), ['changed', 'unknown', 'ok'].map(s => [s, t(`web.core_${s}`)])), select('suspects', t('suspect.title'), ['open', 'none'].map(s => [s, t(`suspect.is_${s}`)])), select('flaws', t('web.flaws'), ['any', 'none', 'unknown'].map(s => [s, t(`web.flaws_${s}`)]))] : null,
  networks.length ? select('network', t('host.network'), networks.map(n => [n.id, areaName(n)])) : null, lists.length ? select('list', t('host.lists'), lists.map(x => [x.id, x.name])) : null,
  select('contact', t('duty.title'), [['none', t('host.responsible_no')], ...contacts.map(c => [c.id, c.name])]), select('test', t('test.title'), testFilter()), l.check('gone', t('apps.gone'))],
  after: kind === 'apps' ? versionsCard(counts) : null });
};

/** Dialog: enter somebody as responsible for several at once, or take them out. */
function dutyDialog(kind, list, contacts, done) {
  const what = h('select', {}, ['add', 'remove'].map(v => h('option', { value: v }, t(`duty.many_${v}`))));
  const duty = h('select', {}, DUTIES.map(d => h('option', { value: d }, t(`duty.${d}`))));
  const who = h('select', {}, h('option', { value: '' }, t('choose')), contacts.map(c => h('option', { value: String(c.id) }, c.email ? `${c.name} (${c.email})` : c.name)));
  const err = errBox();
  const dlg = dialog(t('duty.many_title', { n: list.length }), [h('p', { class: 'help' }, t('duty.many_help')), h('ul', { class: 'plain' }, list.slice(0, 10).map(x => h('li', {}, `${x.name} (${x.host.name})`))),
    list.length > 10 ? h('p', { class: 'muted' }, t('import.more', { n: list.length - 10 })) : null, field(t('duty.many_what'), what), field(t('duty.duty'), duty), field(t('duty.who'), who, { required: true }), err], [
    h('button', { class: 'btn primary', onclick: async () => {
      if (!who.value) { err.textContent = t('duty.many_who'); err.hidden = false; who.focus(); return; }
      try {
        await post(`/${kind}/duties`, { ids: list.map(x => x.id), duty: duty.value, contact_id: Number(who.value), remove: what.value === 'remove' });
        dlg.close(); announce(t('saved')); done();
      } catch (e) { formError(err, e); }
    } }, t('save')), h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

/** Every application with all its versions and on how many servers they are. */
function versionsCard(counts) {
  if (!counts.length) return null;
  const id = uid('versions');
  return h('section', { class: 'card' }, h('h2', { id }, t('apps.versions')), h('p', { class: 'help' }, t('apps.versions_help')), table(id, [t('apps.name'), t('apps.version'), t('apps.support'), t('nav.hosts')], counts.map(c => h('tr', {},
    h('th', { scope: 'row' }, c.name), h('td', {}, c.version || t('apps.version_unknown')), h('td', {}, support(c)),
    h('td', {}, h('a', { href: hostsHref({ app: c.name, app_version: c.version }) }, String(c.hosts), h('span', { class: 'sr-only' }, ` ${t('nav.hosts')}: ${c.name} ${c.version}`)))))));
}

export const sitesView = listView('sites');
export const appsView = listView('apps');
export const containersView = listView('containers');

const itemView = (kind) => async (id) => {
  const path = `/${kind}/${id}`;
  const [x, comments, duties, privacy, suggestions, targets, suspects] = await Promise.all([get(path), get(`${path}/comments`), get(`${path}/responsible`), privacySection(kind, id), kind === 'sites' ? suggestionsSection(kind, id) : null, kind === 'sites' ? targetsSection(id) : null, kind === 'sites' ? suspectsSection(id) : null]);
  const own = kind.slice(0, -1);
  const common = [['host', t('nav.host'), [hostLink(x), inside(x)]], ['running', t('apps.running'), running(x)], testFact(kind, x)];
  const rows = kind === 'containers' ? [...boxRows(x, common[0]), common[2]] : kind === 'sites' ? [
    ['kind', t('web.kind'), [kindName(x.kind), x.version ? ` ${x.version}` : null]], ...(x.support ? [['support', t('apps.support'), support(x)], ['latest', t('apps.latest'), x.latest || null]] : []),
    ...(x.core ? [['core', t('web.core'), [core(x), x.compared_at ? h('span', { class: 'muted block' }, t('web.compared', { time: fmtDate(x.compared_at) })) : null]]] : []), ...common,
    ['aliases', t('web.aliases'), x.aliases || null], ['directory', t('web.folder'), code(x.directory)], ['target', t('web.target'), code(x.target)], ['server', t('web.server'), t(`web.server_${x.server}`)], ['ports', t('web.ports'), x.ports || null],
    ['certificate', t('web.certificate'), certificate(x)], ...(x.cert_until ? [['issuer', t('web.issuer'), x.cert_issuer || null], ['cert_names', t('web.cert_names'), x.cert_names || null]] : []), ['config', t('web.config'), code(x.config)],
  ] : [['version', t('apps.version'), x.version || t('apps.version_unknown')], ['source', t('apps.source'), x.source ? t(`apps.source_${x.source}`) : t('apps.version_unknown')], ['support', t('apps.support'), support(x)],
    ['latest', t('apps.latest'), x.latest || null], ...common, ['account', t('apps.account'), x.account || null], ['place', t('apps.place'), code(x.place)]];
  page(x.name, x.gone_at ? h('p', { class: 'notice' }, t('apps.gone_text', { time: fmtDate(x.gone_at) })) : null,
    h('div', { class: 'actions' }, h('a', { class: 'btn', href: itemsHref(kind, x.gone_at ? { gone: 'true' } : {}) }, t(LISTS[kind].text.back)),
      x.gone_at && x.can_edit ? h('button', { type: 'button', class: 'btn danger', onclick: () => confirmDialog(t('apps.forget_title', { name: x.name }), t('apps.forget_text'), t('delete'),
        async () => { await del(path); announce(t('apps.forgotten')); goto(itemsHref(kind)); }) }, t('delete')) : null),
    h('section', { class: 'card' }, h('h2', {}, t('host.facts')), facts(path, rows, comments, x.can_comment), h('p', { class: 'muted' }, t('apps.seen', { first: fmtDate(x.first_seen), last: fmtDate(x.last_seen) }))), x.gone_at ? null : targets,
    suspects, kind === 'sites' && x.kind === 'wordpress' && !x.container ? wordpress(x) : null, kind === 'containers' ? [await contentsSection(x), flawList(x)] : null,
    h('section', { class: 'card' }, h('h2', {}, t('duty.title')), responsibleList(duties, own),
      x.can_edit && can(CONTACTS) ? h('button', { type: 'button', class: 'btn', onclick: () => dutiesDialog(path, x.name, 'item').catch(showError) }, t('duty.edit')) : null), suggestions, privacy,
    h('section', { class: 'card' }, h('h2', {}, t('comment.title')), comments.some(c => !c.field) ? null : h('p', { class: 'muted' }, t('comment.none')), commentList(path, comments, '', x.name, x.can_comment)));
};

/** What is known about a container. */
function boxRows(x, host) {
  const list = (s) => (s ? h('ul', { class: 'plain' }, s.split(', ').map(p => h('li', {}, h('code', {}, p)))) : null);
  return [['state', t('container.state'), boxState(x)], ['ended', t('container.ended'), x.finished_at ? [fmtDate(x.finished_at), h('span', { class: 'muted block' }, t(x.memory_kill ? 'container.memory_kill' : 'container.exit', { n: x.exit_code }))] : null],
    ['started', t('container.started'), x.started_at ? fmtDate(x.started_at) : null], ['restart_policy', t('container.restart_policy'), x.restart_policy ? h('code', {}, x.restart_policy) : null], host,
    ['image', t('container.image'), [h('code', {}, x.image), h('span', { class: 'block' }, image(x))]], ['version', t('container.version'), x.version || null], ['image_id', t('container.image_id'), h('code', {}, x.image_id)],
    ['os', t('container.os'), x.os ? [x.os, h('span', { class: 'block' }, support(x))] : null], ['packages', t('container.packages'), x.packages === null ? t('container.packages_unknown') : String(x.packages)],
    ['flaws', t('container.flaws'), [flaws(x), x.compared_at && x.flaws !== null ? h('span', { class: 'muted block' }, t('web.compared', { time: fmtDate(x.compared_at) })) : null]],
    ['risks', t('container.risks'), risks(x)], ['ports', t('container.ports'), list(x.ports)], ['mounts', t('container.mounts'), list(x.mounts)], ['network', t('container.network'), x.network || null],
    ['project', t('container.project'), x.project ? [h('a', { href: itemsHref('containers', { project: x.project }) }, x.project), x.service ? ` (${x.service})` : null] : null], ['engine', t('container.engine'), t(`container.engine_${x.engine}`)]];
}

/** The applications and websites inside a container. */
async function contentsSection(x) {
  const found = await Promise.all(['sites', 'apps'].map(k => get(`/${k}?${new URLSearchParams({ container: x.id, limit: '100' })}`)));
  return h('section', { class: 'card' }, h('h2', {}, t('container.contents')), found.some(d => d.total) ? [links('sites', found[0], { container: x.id }), links('apps', found[1], { container: x.id })] : h('p', { class: 'muted' }, t('container.contents_none')));
}

function flawList(x) {
  if (!x.flaw_list.length) return null;
  const id = uid('flaws');
  return h('section', { class: 'card' }, h('h2', { id }, t('container.flaw_list')), h('p', { class: 'help' }, t('container.flaw_help')), table(id, [t('container.flaw'), t('container.package'), t('container.installed'), t('container.fixed')], x.flaw_list.map(f => h('tr', {},
    h('th', { scope: 'row' }, flawName(f.flaw)), h('td', {}, f.packages), h('td', {}, h('code', {}, f.version)),
    h('td', {}, f.fixed ? h('code', {}, f.fixed) : h('span', { class: 'muted' }, t('container.not_fixed')))))), x.flaws_more ? h('p', { class: 'muted' }, t('container.flaws_more', { n: x.flaws_more })) : null);
}

/** Known flaws of a plugin or theme in the version that is there. */
const extensionFlaws = (e) => (e.flaws.length ? h('details', {}, h('summary', {}, badge('ended', t('web.flaws_n', { n: e.flaws.length })), h('span', { class: 'sr-only' }, ` ${e.name}`)),
  h('ul', { class: 'plain' }, e.flaws.map(f => h('li', {}, flawName(f.flaw), ` ${f.fixed ? t('web.flaw_fixed', { version: f.fixed }) : f.up_to ? t('web.flaw_up_to', { version: f.up_to }) : t('container.not_fixed')}`)))) : null);
const FILES = { ok: 'ok', missing: 'soon', changed: 'changed', other: 'soon', unknown: 'unknown' };
/** Files that are not as published, and the plugins and themes. */
function wordpress(x) {
  const files = uid('files'), list = uid('extensions');
  return [x.files.length ? h('section', { class: 'card' }, h('h2', { id: files }, t('web.files')), h('p', {}, t('web.files_help')), table(files, [t('web.file'), t('web.change')], x.files.map(f => h('tr', {},
    h('th', { scope: 'row' }, h('code', {}, f.file)), h('td', {}, t(`web.change_${f.change}`)))))) : null,
  h('section', { class: 'card' }, h('h2', { id: list }, t('web.extensions')), x.flaws ? h('p', {}, t('web.flaws_help')) : null, x.extensions.length ? table(list, [t('web.extension'), t('web.extension_kind'), t('apps.version'), t('web.latest'), t('web.plugin_files')], x.extensions.map(e => h('tr', {},
    h('th', { scope: 'row' }, e.name, h('span', { class: 'muted block' }, e.slug)), h('td', {}, t(`web.${e.kind}`)), h('td', {}, e.version || t('apps.version_unknown'), extensionFlaws(e)),
    h('td', {}, e.latest ? (e.latest === e.version ? badge('ok', e.latest) : badge('soon', e.latest)) : t(e.known === false ? 'web.not_listed' : 'web.not_asked')),
    h('td', {}, e.files ? badge(FILES[e.files], t(`web.plugin_${e.files}`)) : t('web.plugin_unknown'))))) : h('p', { class: 'muted' }, t('web.no_extensions')))];
}

export const siteView = itemView('sites');
export const appView = itemView('apps');
export const containerView = itemView('containers');

const links = (kind, d, filter) => (d.total ? [h('h3', {}, t(`nav.${kind}`)), h('ul', { class: 'plain' }, d.items.map(x => h('li', {}, h('a', { href: `#/${kind}/${x.id}` }, x.name), ` ${[kind === 'sites' ? kindName(x.kind) : null, x.version].filter(Boolean).join(' ')}`,
  x.container && !filter.container ? ` (${t('container.in')} ${x.container.name})` : null, kind === 'containers' ? [' ', badge(x.state, t(`container.state_${x.state}`)), x.health === 'unhealthy' ? [' ', badge('unhealthy', t('container.health_unhealthy'))] : null]
    : x.support && x.support !== 'package' && x.support !== 'unknown' && x.support !== 'ok' ? [' ', badge(x.support, t(`apps.support_${x.support}`))] : null))),
d.total > d.items.length ? h('p', {}, h('a', { href: itemsHref(kind, filter) }, t('apps.all', { n: d.total }))) : null] : null);

/** For the page of a server: its containers, websites and applications. */
export async function itemsSection(id) {
  const kinds = ['containers', 'sites', 'apps'];
  const found = await Promise.all(kinds.map(k => get(`/${k}?${new URLSearchParams({ host: id, limit: '25' })}`)));
  return found.some(d => d.total) ? h('section', { class: 'card' }, h('h2', {}, t('apps.on_host')), kinds.map((k, i) => links(k, found[i], { host: id }))) : null;
}
