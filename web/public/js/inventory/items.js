// The websites, applications and containers found on the servers: lists with filter, and a page for each.
import { h, field, announce, uid } from '../dom.js?v=0.6.0';
import { get, del } from '../api.js?v=0.6.0';
import { t, fmtDate } from '../i18n.js?v=0.6.0';
import { goto } from '../state.js?v=0.6.0';
import { page, errBox, formError, showError, table, confirmDialog } from '../ui.js?v=0.6.0';
import { CONTACTS, can, seesContacts, areaName, hostsHref } from './common.js?v=0.6.0';
import { facts, commentList, responsibleList, dutiesDialog } from './notes.js?v=0.6.0';

const none = () => h('span', { class: 'muted' }, t('empty'));
const LOOK = { ok: ['good', '✓'], soon: ['soft', '◆'], ended: ['hard', '▲'], unknown: ['none', '○'], package: ['none', '□'], expired: ['critical', '✕'], changed: ['critical', '✕'], gone: ['none', '○'],
  running: ['good', '✓'], restarting: ['hard', '▲'], paused: ['none', '□'], exited: ['none', '○'], created: ['none', '○'], removing: ['none', '○'], dead: ['hard', '▲'], other: ['none', '○'],
  healthy: ['good', '✓'], unhealthy: ['hard', '▲'], starting: ['none', '○'], current: ['good', '✓'], newer: ['soft', '◆'], pinned: ['none', '□'], risk: ['soft', '◆'], flaws: ['soft', '◆'] };
/** A state as sign and words, not only as a colour. */
const badge = (look, text) => h('span', { class: `state ${LOOK[look][0]}` }, h('span', { 'aria-hidden': 'true' }, `${LOOK[look][1]} `), text);

/** A date without a time of day, as endoflife.date gives it. */
const day = (s) => new Date(`${s}T12:00:00Z`).toLocaleDateString(document.documentElement.lang === 'en' ? 'en-GB' : 'de-AT', { dateStyle: 'medium', timeZone: 'UTC' });

/** How long the version is supported. */
function support(x) {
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
const flaws = (x) => (x.flaws === null ? badge('unknown', t('container.flaws_unknown')) : [badge(x.flaws ? 'flaws' : 'ok', t(x.flaws ? 'container.flaws_n' : 'container.flaws_none', { n: x.flaws })),
  x.flaws_open ? h('span', { class: 'muted block' }, t('container.flaws_open', { n: x.flaws_open })) : null]);
const risks = (x) => (x.risks ? h('ul', { class: 'plain' }, x.risks.split(', ').map(r => h('li', {}, badge('risk', t(`container.risk_${r}`))))) : null);

const LISTS = {
  containers: {
    text: { back: 'container.back', count: 'container.count', filter: 'container.filter', help: 'container.help', none: 'container.none', none_found: 'container.none_found', name: 'container.name', state: 'container.state', image: 'container.image', flaws: 'container.flaws', os: 'container.os', host: 'nav.host' },
    filters: ['q', 'state', 'image_state', 'flaws', 'risk', 'support', 'network', 'list', 'contact', 'host', 'project', 'gone'],
    columns: [
      ['name', 'name', null], ['state', 'state', boxState], ['image', 'image', (x) => [h('code', {}, x.image), h('span', { class: 'block' }, image(x))]],
      ['os', 'os', (x) => (x.os ? [x.os, x.support === 'unknown' ? null : h('span', { class: 'block' }, support(x))] : none())], ['flaws', 'flaws', flaws], ['host', 'host', hostLink],
    ],
  },
  sites: {
    text: { back: 'web.back', count: 'web.count', filter: 'web.filter', help: 'web.help', none: 'web.none', none_found: 'web.none_found', name: 'web.name', kind: 'web.kind', support: 'apps.support', host: 'nav.host', directory: 'web.directory', certificate: 'web.certificate' }, filters: ['q', 'kind', 'version', 'support', 'certificate', 'core', 'network', 'list', 'contact', 'host', 'container', 'gone'],
    columns: [
      ['name', 'name', null], ['kind', 'kind', (x) => [kindName(x.kind), x.version ? ` ${x.version}` : null, x.core === 'changed' ? h('span', { class: 'block' }, core(x)) : null]],
      ['support', '', support], ['host', 'host', (x) => [hostLink(x), inside(x)]], ['directory', 'directory', (x) => (x.directory ? h('code', {}, x.directory) : x.target ? h('code', {}, x.target) : none())],
      ['certificate', 'certificate', certificate],
    ],
  },
  apps: {
    text: { back: 'apps.back', count: 'apps.count', filter: 'apps.filter', help: 'apps.help', none: 'apps.none', none_found: 'apps.none_found', name: 'apps.name', version: 'apps.version', support: 'apps.support', host: 'nav.host', running: 'apps.running', place: 'apps.place' }, filters: ['q', 'name', 'version', 'support', 'network', 'list', 'contact', 'host', 'container', 'gone'],
    columns: [
      ['name', 'name', null], ['version', 'version', (x) => x.version || t('apps.version_unknown')], ['support', 'support', support], ['host', 'host', (x) => [hostLink(x), inside(x)]],
      ['running', '', running], ['place', '', (x) => (x.place ? h('code', {}, x.place) : none())],
    ],
  },
};

/** Address of a list with a filter. */
export function itemsHref(kind, filter = {}) {
  const q = new URLSearchParams(Object.entries(filter).filter(([, v]) => v !== '' && v !== undefined && v !== null).map(([k, v]) => [k, String(v)]));
  return `#/${kind}${q.size ? `?${q}` : ''}`;
}

const listView = (kind) => async (query = '') => {
  const { text, filters, columns } = LISTS[kind];
  const tt = (k, v) => t(text[k], v);
  const names = kind === 'sites' ? 'kind' : 'name';
  const boxes = kind === 'containers';
  const [counts, networks, lists, contacts] = await Promise.all([boxes ? [] : get(kind === 'sites' ? '/site-kinds' : '/app-versions'), get('/networks'), get('/lists'), seesContacts() ? get('/contacts') : []]);
  const f = Object.fromEntries(new URLSearchParams(query));
  const label = (n) => (kind === 'sites' ? kindName(n) : n);
  let turn = 0;

  const search = h('input', { type: 'search', autocomplete: 'off', maxlength: '200', value: f.q || '' });
  const select = (key, options) => {
    const s = h('select', { onchange: () => set(key, s.value) });
    const show = (l = options) => { s.replaceChildren(h('option', { value: '' }, t('any')), ...l.map(([v, x]) => h('option', { value: String(v) }, x))); s.value = f[key] || ''; if (s.selectedIndex < 0) s.value = ''; };
    show();
    return Object.assign(s, { show });
  };
  const byName = Object.entries(Object.groupBy(counts, c => c.name));
  const what = select(names, byName.map(([n, l]) => [n, `${label(n)} (${l.reduce((sum, c) => sum + c.count, 0)})`]).sort((a, b) => a[1].localeCompare(b[1])));
  // the versions of the chosen one, and their series: "8.4" is also 8.4.1
  const versions = () => {
    const l = counts.filter(c => c.name === f[names] && c.version).map(c => c.version);
    const series = l.flatMap(v => { const p = v.split('.'); return p.length > 1 && /^\d+$/.test(p[0]) ? [p[0], ...(p.length > 2 && /^\d+$/.test(p[1]) ? [`${p[0]}.${p[1]}`] : [])] : []; });
    return [...new Set([...series, ...l])].sort((a, b) => a.localeCompare(b, undefined, { numeric: true })).map(v => [v, l.includes(v) ? v : t('apps.series', { version: v })]);
  };
  const version = select('version', versions());
  const life = select('support', ['ended', 'soon', 'ok', 'unknown', ...(kind === 'apps' ? ['package'] : [])].map(s => [s, t(`apps.support_${s}`)]));
  const cert = select('certificate', ['expired', 'soon', 'ok', 'unknown', 'none'].map(s => [s, t(`web.is_${s}`)]));
  const files = select('core', ['changed', 'unknown', 'ok'].map(s => [s, t(`web.core_${s}`)]));
  const box = boxes ? [['container.state', 'state', ['running', 'restarting', 'unhealthy', 'exited', 'paused', 'created', 'other'].map(s => [s, t(s === 'unhealthy' ? 'container.health_unhealthy' : `container.state_${s}`)])],
    ['container.image', 'image_state', ['newer', 'current', 'pinned', 'unknown'].map(s => [s, t(`container.image_${s}`)])], ['container.flaws', 'flaws', ['fixed', 'none', 'unknown'].map(s => [s, t(`container.flaws_${s}`)])],
    ['container.risks', 'risk', ['any', 'none'].map(s => [s, t(`container.risk_is_${s}`)])]].map(([l, key, options]) => [l, select(key, options)]) : [];
  const net = select('network', networks.map(n => [n.id, areaName(n)]));
  const list = select('list', lists.map(l => [l.id, l.name]));
  const who = select('contact', [['none', t('host.responsible_no')], ...contacts.map(c => [c.id, c.name])]);
  const gone = h('input', { type: 'checkbox', checked: f.gone === 'true', onchange: () => set('gone', gone.checked ? 'true' : '') });
  const reset = h('button', { type: 'button', class: 'btn', onclick: () => {
    for (const k of filters) delete f[k];
    delete f.page; search.value = ''; gone.checked = false;
    for (const s of [what, life, cert, files, net, list, who, ...box.map(b => b[1])]) s.show();
    only?.remove(); version.show(versions()); load(); search.focus();
  } }, t('filter.reset'));
  let timer;
  search.addEventListener('input', () => { clearTimeout(timer); timer = setTimeout(() => set('q', search.value.trim()), 250); });

  function set(key, value) {
    if (value) f[key] = value; else delete f[key];
    if (key !== 'page') delete f.page;
    if (key === names) { delete f.version; version.show(versions()); }
    return load();
  }

  const err = errBox();
  const count = h('p', { role: 'status', class: 'count', id: uid('count') });
  const out = h('div', {});
  const pager = h('nav', { class: 'pager', 'aria-label': t('pager.label') });

  async function load() {
    const mine = ++turn;
    history.replaceState(null, '', itemsHref(kind, f));
    reset.hidden = !filters.some(k => f[k]);
    version.disabled = !f[names];
    try {
      const d = await get(`/${kind}?${new URLSearchParams({ limit: '50', ...f })}`);
      if (mine !== turn) return;
      if (!d.items.length && d.page > 1) { set('page', String(Math.max(1, Math.ceil(d.total / d.limit)))); return; }
      formError(err, null); draw(d);
    } catch (e) { if (mine === turn) formError(err, e); }
  }

  function head([id, sort]) {
    if (!sort) return h('th', { scope: 'col' }, tt(id));
    const [key, down] = [(f.sort || 'name').replace(/^-/, ''), (f.sort || '').startsWith('-')];
    const on = key === sort;
    return h('th', { scope: 'col', 'aria-sort': on ? (down ? 'descending' : 'ascending') : null }, h('button', { type: 'button', class: 'sort', dataset: { sort }, onclick: async () => {
      await set('sort', on && !down ? `-${sort}` : sort === 'name' ? '' : sort);
      out.querySelector(`[data-sort="${sort}"]`)?.focus();
    } }, tt(id), h('span', { 'aria-hidden': 'true' }, on ? (down ? ' ▼' : ' ▲') : ' ↕')));
  }

  function draw(d) {
    const pages = Math.max(1, Math.ceil(d.total / d.limit));
    count.textContent = tt('count', { n: d.total }) + (pages > 1 ? ` · ${t('pager.page', { n: d.page, of: pages })}` : '');
    if (!d.items.length) out.replaceChildren(h('p', { class: 'muted' }, filters.some(k => f[k]) ? tt('none_found') : tt('none')));
    else {
      out.replaceChildren(h('div', { class: 'table-wrap', tabindex: '0', role: 'region', 'aria-labelledby': count.id }, h('table', { 'aria-labelledby': count.id }, h('thead', {}, h('tr', {}, columns.map(head))),
        h('tbody', {}, d.items.map(x => h('tr', {}, h('th', { scope: 'row' }, h('a', { href: `#/${kind}/${x.id}` }, x.name), x.aliases ? h('span', { class: 'muted block' }, x.aliases) : null,
          x.gone_at ? h('span', { class: 'block' }, badge('gone', t('apps.gone_since', { time: fmtDate(x.gone_at) }))) : null), columns.slice(1).map(c => h('td', {}, c[2](x)))))))));
    }
    pager.hidden = pages === 1;
    const turnTo = (n, text) => h('button', { type: 'button', class: 'btn', disabled: n < 1 || n > pages, onclick: async () => { await set('page', String(n)); count.tabIndex = -1; count.focus(); } }, text);
    pager.replaceChildren(turnTo(d.page - 1, t('pager.back')), turnTo(d.page + 1, t('pager.next')));
  }

  // a filter that comes with a link and has no field of its own
  const from = f.container ? ['container', 'container.only', '/containers/'] : f.project ? ['project', 'container.only_project'] : f.host ? ['host', 'apps.only_host', '/hosts/'] : null;
  const origin = from?.[2] ? await get(from[2] + f[from[0]]).catch(() => null) : { name: f.project };
  const only = from ? h('p', { class: 'notice' }, t(from[1], { name: origin?.name || t('connection.hidden') }), ' ', h('button', { type: 'button', class: 'btn small', onclick: () => { delete f[from[0]]; only.remove(); load(); search.focus(); } }, t(from[0] === 'host' ? 'apps.all_hosts' : 'container.all'))) : null;
  page(t(`nav.${kind}`), h('p', { class: 'help' }, tt('help')), only,
    h('form', { class: 'filters', role: 'search', 'aria-label': tt('filter'), onsubmit: (ev) => { ev.preventDefault(); clearTimeout(timer); set('q', search.value.trim()); } },
      field(t('host.search'), search), h('details', { class: 'more', open: matchMedia('(min-width: 48rem)').matches || filters.some(k => k !== 'q' && f[k]) }, h('summary', {}, t('host.more_filters')), h('div', { class: 'filter-grid' },
        boxes ? box.map(([l, s]) => field(t(l), s)) : [field(tt(names), what), field(t('apps.version'), version)], field(t('apps.support'), life), kind === 'sites' ? [field(t('web.certificate'), cert), field(t('web.core'), files)] : null,
        networks.length ? field(t('host.network'), net) : null, lists.length ? field(t('host.lists'), list) : null, field(t('duty.title'), who), field(t('apps.gone'), gone))), reset),
    err, count, out, pager, kind === 'apps' ? versionsCard(counts) : null);
  await load();
};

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
  const [x, comments, duties] = await Promise.all([get(path), get(`${path}/comments`), get(`${path}/responsible`)]);
  const own = kind.slice(0, -1);
  const code = (s) => (s ? h('code', {}, s) : null);
  const common = [['host', t('nav.host'), [hostLink(x), inside(x)]], ['running', t('apps.running'), running(x)]];
  const rows = kind === 'containers' ? boxRows(x, common[0]) : kind === 'sites' ? [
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
    h('section', { class: 'card' }, h('h2', {}, t('host.facts')), facts(path, rows, comments, x.can_comment), h('p', { class: 'muted' }, t('apps.seen', { first: fmtDate(x.first_seen), last: fmtDate(x.last_seen) }))),
    kind === 'sites' && x.kind === 'wordpress' && !x.container ? wordpress(x) : null, kind === 'containers' ? [await contentsSection(x), flawList(x)] : null,
    h('section', { class: 'card' }, h('h2', {}, t('duty.title')), responsibleList(duties, own),
      x.can_edit && can(CONTACTS) ? h('button', { type: 'button', class: 'btn', onclick: () => dutiesDialog(path, x.name, 'item').catch(showError) }, t('duty.edit')) : null),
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
    h('th', { scope: 'row' }, /^CVE-[0-9-]+$/.test(f.flaw) ? h('a', { href: `https://www.cve.org/CVERecord?id=${f.flaw}`, rel: 'noopener noreferrer' }, f.flaw) : f.flaw), h('td', {}, f.packages), h('td', {}, h('code', {}, f.version)),
    h('td', {}, f.fixed ? h('code', {}, f.fixed) : h('span', { class: 'muted' }, t('container.not_fixed')))))), x.flaws_more ? h('p', { class: 'muted' }, t('container.flaws_more', { n: x.flaws_more })) : null);
}

/** Files that are not as published, and the plugins and themes. */
function wordpress(x) {
  const files = uid('files'), list = uid('extensions');
  return [x.files.length ? h('section', { class: 'card' }, h('h2', { id: files }, t('web.files')), h('p', {}, t('web.files_help')), table(files, [t('web.file'), t('web.change')], x.files.map(f => h('tr', {},
    h('th', { scope: 'row' }, h('code', {}, f.file)), h('td', {}, t(`web.change_${f.change}`)))))) : null,
  h('section', { class: 'card' }, h('h2', { id: list }, t('web.extensions')), x.extensions.length ? table(list, [t('web.extension'), t('web.extension_kind'), t('apps.version'), t('web.latest')], x.extensions.map(e => h('tr', {},
    h('th', { scope: 'row' }, e.name, h('span', { class: 'muted block' }, e.slug)), h('td', {}, t(`web.${e.kind}`)), h('td', {}, e.version || t('apps.version_unknown')),
    h('td', {}, e.latest ? (e.latest === e.version ? badge('ok', e.latest) : badge('soon', e.latest)) : t(e.known === false ? 'web.not_listed' : 'web.not_asked'))))) : h('p', { class: 'muted' }, t('web.no_extensions')))];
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
