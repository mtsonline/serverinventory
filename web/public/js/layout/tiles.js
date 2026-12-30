// The tiles of the start page. Each loads by itself: a slow or broken one keeps none of the others waiting.
import { h, uid } from '../dom.js?v=0.25.0';
import { ApiError, get } from '../api.js?v=0.25.0';
import { t, errText } from '../i18n.js?v=0.25.0';
import { state } from '../state.js?v=0.25.0';
import { VIEW, canSomewhere, hostsHref } from '../inventory/common.js?v=0.25.0';
import { mayTrust, mayScan, seesConnections } from '../connect/common.js?v=0.25.0';
import { WORST, seesWarnings, levelBadge } from '../warn/common.js?v=0.25.0';
import { shareTable, num } from '../lists/shares.js?v=0.25.0';
import { historyChart } from '../lists/history.js?v=0.25.0';
import { listHref } from '../lists/list.js?v=0.25.0';
import { partsOf } from '../lists/kinds.js?v=0.25.0';
import { KINDS, seesKind, findView, known, viewName, viewHref, params, plain } from './common.js?v=0.25.0';

/** What a tile can show, and of which lists. */
export const TYPES = {
  number: ['hosts', 'sites', 'apps', 'containers', 'warnings', 'updates', 'folders', 'doors', 'backups', 'privacy'],
  list: KINDS.filter(k => k !== 'history'),
  share: ['hosts', 'sites', 'apps', 'containers', 'warnings', 'folders', 'doors', 'backups', 'privacy'],
  history: ['history'], levels: null, tasks: null,
};

/** The start page as long as nobody has arranged another one. */
export const SUPPLIED = [{ type: 'levels', wide: true }, { type: 'tasks', wide: true }, { type: 'list', view: 'new', rows: 5 }, { type: 'share', view: 'hosts', by: 'os', rows: 8 },
  { type: 'list', view: 'calendar', rows: 5 }, { type: 'list', view: 'changes', rows: 5 }];

/** What a narrow tile says about an entry, besides its name. */
const BRIEF = { hosts: ['level', 'os'], sites: ['kind', 'host'], apps: ['version', 'host'], containers: ['state', 'host'], warnings: ['level', 'host', 'raised'], updates: ['hosts', 'security'], changes: ['host', 'at', 'new'], calendar: ['day'], folders: ['state', 'host'], doors: ['kind', 'host'], backups: ['host', 'state', 'last'], privacy: ['host', 'missing'] };

/** The person may see what the tile shows; a view that is not at hand is asked for when the tile loads. */
export function allowed(x, who = state) {
  if (x.type === 'tasks') return canSomewhere(VIEW, who);
  if (x.type === 'levels') return seesWarnings(who);
  const v = known(x.view, who);
  return !v || seesKind(v.kind, who);
}

/** "Verteilung: Alle Server nach Betriebssystem" for the arrangement; v: the view or null. */
export async function tileName(x, v) {
  if (x.title) return x.title;
  if (!TYPES[x.type]) return t(`tile.${x.type}`);
  if (!v) return t('tile.gone_name');
  if (x.type !== 'share') return viewName(v);
  const by = (await partsOf(v.kind)).groups.find(g => g.by === x.by);
  return t('tile.share_name', { name: viewName(v), by: by?.label || x.by });
}

/** A figure; warn: it is something to take care of (sign and text, not only colour). */
const figure = (href, label, n, warn) => h('li', { class: warn && n ? 'tile warn' : 'tile' }, h('a', { href }, label), h('p', { class: 'figure' }, warn && n ? h('span', { 'aria-hidden': 'true' }, '⚠ ') : null, num(n)),
  warn ? h('p', { class: 'muted' }, t(n ? 'home.todo' : 'home.fine')) : null);

/** How the servers are, by level; each number leads to these servers. */
async function levels(x, { ask }) {
  const s = await ask('/warnings/summary');
  return [h('ul', { class: 'levels' }, WORST.map(l => h('li', { class: l }, h('a', { href: hostsHref({ level: l }) }, levelBadge(l), h('span', { class: 'figure' }, num(s.hosts[l])))))),
    h('p', {}, h('a', { href: s.new ? '#/warnings?state=new' : '#/warnings' }, s.new ? t('warn.new_count', { n: num(s.new) }) : t('warn.no_new')), ' · ', h('a', { href: '#/history' }, t('nav.history')))];
}

/** What is there and what waits for somebody. */
async function tasks(x, { ask, who }) {
  const total = async (filter) => (await ask(`/hosts?${new URLSearchParams({ limit: '25', ...filter })}`)).total;
  const [all, trouble, missing, keys, found, nobody, alone, networks, lists, helpers] = await Promise.all([total({}), total({ state: 'trouble' }), total({ updates: 'security' }), mayTrust(who) ? ask('/host-keys').then(k => k.total) : null,
    mayScan(who) ? ask('/found').then(f => f.total) : null, total({ contact: 'none' }), total({ network: 'none' }), ask('/networks'), ask('/lists'), seesConnections(who) ? ask('/helpers').then(d => d.waiting_total) : null]);
  return h('ul', { class: 'cards tiles' }, figure('#/hosts', t('nav.hosts'), all), figure(hostsHref({ state: 'trouble' }), t('home.trouble'), trouble, true),
    keys === null ? null : figure('#/hostkeys', t('home.keys'), keys, true),
    helpers ? figure('#/helpers', t('home.helpers'), helpers, true) : null,
    found === null ? null : figure('#/found', t('home.found'), found, true),
    figure(hostsHref({ contact: 'none' }), t('home.nobody'), nobody, true),
    networks.length ? figure(hostsHref({ network: 'none' }), t('home.no_network'), alone, true) : null,
    missing ? figure(hostsHref({ updates: 'security' }), t('home.security'), missing, true) : null,
    figure('#/networks', t('nav.networks'), networks.length), figure('#/lists', t('nav.lists'), lists.length));
}

/** The tiles that show a view. id: of the heading; c: {ask, who, href(view)} */
const SHOW = {
  levels, tasks,
  async number(x, { ask }, v, q) {
    return h('p', { class: 'figure' }, num((await ask(`/${v.kind}?${new URLSearchParams({ ...q, limit: '25' })}`)).total));
  },
  async share(x, { ask, who }, v, q, id) {
    const g = (await partsOf(v.kind, { who })).groups.find(y => y.by === x.by);
    const d = g && await ask(`/${v.kind}/counts?${new URLSearchParams({ ...q, by: x.by })}`);
    if (!g) return h('p', { class: 'notice' }, t('tile.no_group'));
    if (!d.total) return h('p', { class: 'muted' }, t('tile.none'));
    if (g.order) d.items.sort((a, b) => g.order.indexOf(a.value) - g.order.indexOf(b.value));
    return [shareTable(d, { ...g, count: t(`nav.${v.kind}`), href: (value) => listHref(v.kind, { ...q, [x.by]: value }) }, { id, rows: x.rows }),
      d.items.length > x.rows ? h('p', {}, h('a', { href: listHref(v.kind, { ...q, view: 'chart', group: x.by }) }, t('list.all_values', { n: num(d.items.length) }))) : null];
  },
  async history(x, { ask }, v, q) {
    const days = await ask(`/warnings/history?${new URLSearchParams(q)}`);
    return days.length > 1 ? historyChart(days) : h('p', { class: 'notice' }, t('history.begins'));
  },
  async list(x, { ask, who }, v, q, id) {
    const paged = !['changes', 'calendar'].includes(v.kind);
    const p = await partsOf(v.kind, { f: q, who });
    const d = await ask(`/${v.kind}?${new URLSearchParams(paged ? { ...q, limit: '25' } : q)}`);
    const rows = p.rows(d).slice(0, x.rows);
    if (!rows.length) return h('p', { class: 'muted' }, t('tile.none'));
    const [head, ...rest] = p.columns.filter(c => c.id !== 'action');
    if (!x.wide) {
      const cols = BRIEF[v.kind].map(b => rest.find(c => c.id === b)).filter(c => c && (c.id !== 'level' || seesWarnings(who)));
      return h('ul', { class: 'plain entries' }, rows.map(e => h('li', {}, h('strong', {}, head.cell(e)), h('dl', { class: 'brief' }, cols.map(c => h('div', {}, h('dt', {}, `${c.label}:`), h('dd', {}, c.cell(e))))))));
    }
    const ids = params(v.query).columns?.split(' ') || p.standard;
    const cols = ids ? rest.filter(c => ids.includes(c.id)) : rest;
    return h('div', { class: 'table-wrap', tabindex: '0', role: 'region', 'aria-labelledby': id }, h('table', { 'aria-labelledby': id }, h('thead', {}, h('tr', {}, [head, ...cols].map(c => h('th', { scope: 'col' }, c.label)))),
      h('tbody', {}, rows.map(e => h('tr', {}, h('th', { scope: 'row' }, head.cell(e)), cols.map(c => h('td', {}, c.cell(e))))))));
  },
};

function tile(x, c) {
  const id = uid('tile');
  const title = h('h2', { id }, x.title || '…');
  const body = h('div', { class: 'tile-body' }, h('p', { class: 'muted' }, t('tile.loading')));
  const el = h('section', { class: x.wide ? 'card wide' : 'card', 'aria-busy': 'true' }, title, body);
  const load = async () => {
    try {
      const v = TYPES[x.type] ? await findView(x.view, c.who) : undefined; // null: the view is gone
      title.textContent = await tileName(x, v);
      if (v === null) { body.replaceChildren(h('p', { class: 'notice' }, t('tile.gone'))); return; }
      if (v && !seesKind(v.kind, c.who)) { body.replaceChildren(h('p', { class: 'notice' }, t('tile.forbidden'))); return; }
      const q = v ? plain(params(v.query)) : {};
      for (const k of ['group', 'view', 'columns', 'limit', 'month']) delete q[k];
      const parts = await SHOW[x.type](x, c, v, q, id);
      body.replaceChildren(...[parts].flat().filter(Boolean),
        ...(v ? [h('p', { class: 'more-link' }, h('a', { href: c.own ? viewHref(v) : listHref(v.kind, params(v.query)) }, t('tile.open'), h('span', { class: 'sr-only' }, `: ${title.textContent}`)))] : []));
    } catch (e) {
      if (!(e instanceof ApiError)) console.error(e);
      body.replaceChildren(h('p', { class: 'form-error' }, e instanceof ApiError ? errText(e) : t('err.internal')));
    } finally { el.removeAttribute('aria-busy'); }
  };
  return { el, load };
}

/** The tiles of somebody; as: the number of the person when an admin looks at what they see. {el, load(), left}: left out for want of a right */
export function board(who = state, as = 0) {
  const all = who.layout?.tiles || SUPPLIED, own = all.filter(x => allowed(x, who));
  const ask = (path) => get(as ? `${path}${path.includes('?') ? '&' : '?'}as=${as}` : path);
  const l = own.map(x => tile(x, { ask, who, own: !as }));
  return { el: h('div', { class: 'board' }, l.map(x => x.el)), load: () => Promise.all(l.map(x => x.load())), left: all.length - own.length, count: l.length };
}
