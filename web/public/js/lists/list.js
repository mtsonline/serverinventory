// The frame all long lists share: filter in the address, columns, table, cards, chart, groups, pages,
// several at once, CSV and print. The page of a list says what its columns, filters and actions are.
import { h, field, announce, uid } from '../dom.js?v=0.28.3';
import { get } from '../api.js?v=0.28.3';
import { t, fmtDate, num } from '../i18n.js?v=0.28.3';
import { app } from '../state.js?v=0.28.3';
import { page, errBox, formError, download } from '../ui.js?v=0.28.3';
import { shareTable, remarks } from './shares.js?v=0.28.3';
import { lookOf, plain, viewBar } from '../layout/common.js?v=0.28.3';

/** Settings of a list on this device. */
const pref = (kind, key, value) => {
  const k = `si-${kind}-${key}`;
  try { if (value === undefined) return localStorage.getItem(k); if (value === null) localStorage.removeItem(k); else localStorage.setItem(k, value); } catch { /* private mode: not kept */ }
  return null;
};
const LOOKS = ['view', 'columns', 'limit'];

/** Address of a list with a filter. */
export function listHref(kind, filter = {}) {
  const q = new URLSearchParams(Object.entries(filter).filter(([, v]) => v !== '' && v !== undefined && v !== null).map(([k, v]) => [k, String(v)]));
  return `#/${kind}${q.size ? `?${q}` : ''}`;
}

const opened = new Map(); // "hosts os" -> the open groups; they stay open while the page is open

/**
 * A list. spec:
 *   kind      name in the address and for the settings, path: of the API, rows(answer): the entries
 *   filters   the keys of the filter, sort: the order without a choice
 *   columns   [{id, label, cell(x), sort, first, down}]: sort is the key of the API, first the order of the first
 *             click, down: the key without "-" already puts the highest first. The first column is the head of
 *             the row and always there; standard: the ids shown at first (all when missing)
 *   sorts     [[order, label]] with better names than "ascending"
 *   groups    [{by, label, name(value, label), order}]: by is a key of /counts and of the filter; order: values
 *             in their own order, without it the most frequent come first
 *   count(n), none(filtered), size: texts
 *   endless   the API has no pages: it goes on with before=<id of the last entry>
 *   pick      {may(x), key(x), name(x), text(n), all, none, actions(chosen, list)}: choosing several
 * query: of the address, or the filter as an object, which then goes on being used
 */
export function createList(spec, query) {
  const { kind, columns } = spec;
  const f = typeof query === 'object' ? query : Object.fromEntries(new URLSearchParams(query || ''));
  const controls = [];
  const chosen = new Map(); // key -> entry, stays while turning pages
  const [head, ...rest] = columns;
  const standard = spec.standard || rest.map(c => c.id);
  // how it looks: what the address says (a saved view), what admins fixed, what was chosen on this device, what admins suggest
  const look = lookOf(kind);
  const kept = (key) => (look.fixed.includes(key) ? look[key] : pref(kind, key) ?? look[key]);
  const columnsOf = (q) => (q.columns ?? kept('columns') ?? standard.join(' ')).split(' ').filter(id => rest.some(c => c.id === id));
  const limitOf = (q) => q.limit || kept('limit') || '50';
  let shown = columnsOf(f);
  let blocks = [], turn = 0, bar = null;

  const groups = spec.groups || [];
  // a list that is filtered by a property cannot be grouped by it as well
  const group = () => groups.find(g => g.by === f.group && !f[g.by]);
  const tableOrCards = (q) => (['table', 'cards'].includes(q.view) ? q.view : kept('view') === 'cards' ? 'cards' : 'table');
  const view = () => (f.view === 'chart' && groups.length ? 'chart' : tableOrCards(f));
  const filter = () => { const q = plain(f); for (const k of ['group', 'view', 'columns', 'limit']) delete q[k]; return q; };
  /** All that a saved view keeps of an address: the filter and how the list looks. */
  const whole = (q) => ({ ...plain(q), view: q.view === 'chart' ? 'chart' : tableOrCards(q), columns: columnsOf(q).join(' ') || '-', ...(spec.endless ? {} : { limit: limitOf(q) }) });
  const filtered = () => spec.filters.some(k => f[k]);

  // ---- filter
  const search = h('input', { type: 'search', autocomplete: 'off', maxlength: '200', value: f.q || '' });
  let timer;
  search.addEventListener('input', () => { clearTimeout(timer); timer = setTimeout(() => set('q', search.value.trim()), 250); });

  /** The focus goes to the filter: to the search, in a list without one to its first field, or to what opens the fields. */
  const toFilter = () => (search.isConnected ? search : document.querySelector('.filters details[open] :is(select, input)') || document.querySelector('.filters summary'))?.focus();

  /** A field to choose the value of a filter; any: what no choice is called. */
  function select(key, label, options, { any = t('any'), change } = {}) {
    const s = h('select', { onchange: () => { change?.(s.value); set(key, s.value); } });
    const show = (l = options) => {
      options = l;
      s.replaceChildren(...(any === null ? [] : [h('option', { value: '' }, any)]), ...l.map(([v, x]) => h('option', { value: String(v) }, x)));
      s.value = f[key] || ''; if (s.selectedIndex < 0) s.value = '';
    };
    show();
    controls.push({ key, label, show, text: () => s.selectedOptions[0]?.textContent });
    return Object.assign(field(label, s), { control: s, show });
  }

  function check(key, label, change) {
    const c = h('input', { type: 'checkbox', checked: f[key] === 'true', onchange: () => { change?.(); set(key, c.checked ? 'true' : ''); } });
    controls.push({ key, label, show: () => { c.checked = f[key] === 'true'; }, text: () => t('yes') });
    return field(label, c);
  }

  function day(key, label) {
    const c = h('input', { type: 'date', value: f[key] || '', onchange: () => set(key, c.value) });
    controls.push({ key, label, show: () => { c.value = f[key] || ''; }, text: () => c.value });
    return field(label, c);
  }

  /** A filter that came with a link and has no field: said above the list, with a way out. always: it can also be set on the page. */
  function origin(key, text, clear, always) {
    if (!f[key] && !always) return null;
    const box = h('p', { class: 'notice', hidden: !f[key] }, text, ' ', h('button', { type: 'button', class: 'btn small', onclick: () => { set(key, ''); toFilter(); } }, clear));
    controls.push({ key, show: () => { box.hidden = !f[key]; } });
    return box;
  }

  const reset = h('button', { type: 'button', class: 'btn', onclick: () => {
    for (const k of spec.filters) delete f[k];
    delete f.page; chosen.clear(); search.value = '';
    for (const c of controls) c.show();
    spec.onReset?.(); load(); toFilter();
  } }, t('filter.reset'));

  function set(key, value) {
    if (value) f[key] = value; else delete f[key];
    if (key !== 'page') delete f.page;
    spec.onSet?.(key);
    for (const c of controls) if (c.key === key || !f[c.key]) c.show();
    return load();
  }

  // ---- one table or its cards: the whole list, or one group of it
  const err = errBox();
  const count = h('p', { role: 'status', class: 'count', id: uid('count') });
  const out = h('div', {});
  const printed = h('p', { class: 'print-only' });

  /** extra: what a group adds to the filter; label: id of the text that names the table. */
  function block(extra, label, status) {
    const body = h('div', {});
    const pager = h('nav', { class: 'pager', 'aria-label': t('pager.label'), hidden: true });
    const b = { el: h('div', {}, extra ? status : null, body, pager), rows: [], load: loadBlock, draw };
    let data = null, at = 1, mine = 0;

    async function loadBlock() {
      const now = ++mine, all = turn;
      if (spec.endless) {
        const l = await get(`${spec.path}?${new URLSearchParams(filter())}`);
        if (all !== turn) return;
        b.rows = l; data = { more: l.length === spec.endless }; draw();
        return;
      }
      const q = { ...filter(), limit: limitOf(f), ...extra };
      const n = extra ? at : Number(f.page) || 1;
      const d = await get(`${spec.path}?${new URLSearchParams(n > 1 ? { ...q, page: String(n) } : q)}`);
      if (now !== mine || all !== turn) return; // a newer question is on its way
      if (!spec.rows(d).length && d.page > 1) { await go(Math.max(1, Math.ceil(d.total / d.limit))); return; } // the last page got empty
      data = d; b.rows = spec.rows(d); draw();
    }

    /** The next entries of an endless list; the focus goes to the first of them. */
    async function goOn() {
      const all = turn, had = b.rows.length;
      try {
        const l = await get(`${spec.path}?${new URLSearchParams({ ...filter(), before: b.rows[had - 1].id })}`);
        if (all !== turn) return;
        b.rows = [...b.rows, ...l]; data = { more: l.length === spec.endless }; draw();
        const first = body.querySelectorAll('tbody > tr, .cards > li')[had];
        if (first) { first.tabIndex = -1; first.focus(); } else announce(t('list.end'));
      } catch (e) { formError(err, e); }
    }

    async function go(n) {
      if (!extra) return set('page', n > 1 ? String(n) : '');
      at = n;
      return loadBlock().catch(e => formError(err, e));
    }

    function sorter(c) {
      if (!c.sort) return h('th', { scope: 'col' }, c.label);
      const now = f.sort || spec.sort, on = now.replace(/^-/, '') === c.sort, minus = now.startsWith('-');
      const down = minus !== !!c.down;
      return h('th', { scope: 'col', 'aria-sort': on ? (down ? 'descending' : 'ascending') : null }, h('button', { type: 'button', class: 'sort', dataset: { sort: c.sort }, onclick: async () => {
        const next = on ? (minus ? c.sort : `-${c.sort}`) : c.first || c.sort;
        const place = blocks.indexOf(b);
        await set('sort', next === spec.sort ? '' : next);
        (blocks[place] || blocks[0])?.el.querySelector(`[data-sort="${c.sort}"]`)?.focus();
      } }, c.label, h('span', { 'aria-hidden': 'true' }, on ? (down ? ' ▼' : ' ▲') : ' ↕')));
    }

    function draw() {
      if (!data) return;
      const pages = spec.endless ? 1 : Math.max(1, Math.ceil(data.total / data.limit));
      const where = pages > 1 ? t('pager.page', { n: data.page, of: pages }) : '';
      status.textContent = extra ? where : [spec.count(spec.endless ? b.rows.length : data.total), where].filter(Boolean).join(' · ');
      status.hidden = !status.textContent;
      const cols = rest.filter(c => shown.includes(c.id));
      const may = spec.pick && b.rows.some(spec.pick.may);
      const box = (x) => (may && spec.pick.may(x) ? h('input', { type: 'checkbox', checked: chosen.has(spec.pick.key(x)), 'aria-label': t('host.select', { name: spec.pick.name(x) }), onchange: (ev) => {
        if (ev.target.checked) chosen.set(spec.pick.key(x), x); else chosen.delete(spec.pick.key(x));
        drawBulk();
      } }) : null);
      if (!b.rows.length) body.replaceChildren(h('p', { class: 'muted' }, spec.none(filtered())));
      else if (view() === 'cards') {
        body.replaceChildren(h('ul', { class: 'cards' }, b.rows.map(x => h('li', {}, h('div', { class: 'card-head' }, box(x), h('div', {}, head.cell(x))),
          h('dl', { class: 'facts small' }, cols.flatMap(c => [h('dt', {}, c.label), h('dd', {}, c.cell(x))]))))));
      } else {
        body.replaceChildren(h('div', { class: 'table-wrap', tabindex: '0', role: 'region', 'aria-labelledby': label }, h('table', { class: kind, 'aria-labelledby': label },
          h('thead', {}, h('tr', {}, may ? h('td', { class: 'pick' }, h('span', { class: 'sr-only' }, t('list.selection'))) : null, [head, ...cols].map(sorter))),
          h('tbody', {}, b.rows.map(x => h('tr', {}, may ? h('td', { class: 'pick' }, box(x)) : null, h('th', { scope: 'row' }, head.cell(x)), cols.map(c => h('td', {}, c.cell(x)))))))));
      }
      if (spec.endless) {
        pager.hidden = !data.more;
        pager.replaceChildren(h('button', { type: 'button', class: 'btn', onclick: goOn }, t('history.more')));
        return;
      }
      pager.hidden = pages === 1;
      const turnTo = (n, text) => h('button', { type: 'button', class: 'btn', disabled: n < 1 || n > pages, onclick: async () => { await go(n); status.tabIndex = -1; status.focus(); } }, text);
      pager.replaceChildren(turnTo(data.page - 1, t('pager.back')), turnTo(data.page + 1, t('pager.next')));
      drawBulk();
    }
    return b;
  }

  // ---- the whole
  async function load() {
    const mine = ++turn;
    history.replaceState(null, '', listHref(kind, f));
    reset.hidden = !filtered();
    show();
    try {
      const g = group();
      if (!g && view() !== 'chart') {
        const b = block(null, count.id, count);
        await b.load();
        if (mine !== turn) return;
        blocks = [b]; out.replaceChildren(b.el);
      } else {
        const by = g || groups.find(x => !f[x.by]);
        const q = filter(); delete q.sort;
        const d = await get(`${spec.path}/counts?${new URLSearchParams({ ...q, by: by.by })}`);
        if (mine !== turn) return;
        blocks = [];
        if (by.order) d.items.sort((a, b) => by.order.indexOf(a.value) - by.order.indexOf(b.value));
        count.textContent = spec.count(d.total); count.hidden = false;
        out.replaceChildren(...(d.total ? (view() === 'chart' ? [shareTable(d, { ...by, count: spec.unit, href: (v) => listHref(kind, { ...filter(), [by.by]: v }) })] : grouped(by, d)) : [h('p', { class: 'muted' }, spec.none(filtered()))]));
      }
      formError(err, null); print(); drawBulk();
    } catch (e) { if (mine === turn) formError(err, e); }
  }

  /** Headings that open: what is in a group is loaded with the first opening. */
  function grouped(g, d) {
    const key = `${kind} ${g.by}`;
    const open = opened.get(key) || opened.set(key, new Set()).get(key);
    const list = d.items.map(x => {
      const id = uid('group'), panel = h('div', { id: `${id}-p`, class: 'fold-body', hidden: true });
      let b = null;
      const toggle = async (now) => {
        btn.setAttribute('aria-expanded', String(now)); panel.hidden = !now;
        if (now) open.add(x.value); else open.delete(x.value);
        if (!now || b) return;
        b = block({ [g.by]: x.value }, id, h('p', { role: 'status', class: 'count' }));
        blocks.push(b); panel.append(b.el);
        try { await b.load(); } catch (e) { formError(err, e); }
      };
      const btn = h('button', { type: 'button', class: 'fold', id, 'aria-expanded': 'false', 'aria-controls': panel.id, onclick: () => toggle(panel.hidden) },
        h('span', {}, g.name(x.value, x.label), ' ', h('span', { class: 'normal' }, `(${num(x.count)})`)));
      if (open.has(x.value)) toggle(true);
      return h('section', { class: 'card group' }, h('h2', {}, btn), panel);
    });
    return [...remarks(d, g), ...list];
  }

  // ---- several at once
  const bulk = h('div', { class: 'bulk card', role: 'group', 'aria-label': t('list.selection'), hidden: true });
  function drawBulk() {
    if (!spec.pick) return;
    const p = spec.pick, here = blocks.flatMap(b => (b.el.parentElement?.hidden ? [] : b.rows)).filter(p.may);
    bulk.hidden = !here.length && !chosen.size;
    const all = here.length > 0 && here.every(x => chosen.has(p.key(x)));
    bulk.replaceChildren(h('p', { role: 'status' }, p.text(chosen.size)), h('div', { class: 'row-actions' },
      here.length ? h('button', { type: 'button', class: 'btn small', dataset: { all: '1' }, onclick: () => {
        for (const x of here) if (all) chosen.delete(p.key(x)); else chosen.set(p.key(x), x);
        for (const b of blocks) b.draw();
        drawBulk(); bulk.querySelector('[data-all]')?.focus();
      } }, all ? p.none : p.all) : null, chosen.size ? p.actions([...chosen.values()], api) : null));
  }

  // ---- how the list looks
  /** Keeps a choice: in the address when it is there (a saved view), else on this device. */
  const keep = (key, value) => {
    if (key in f || f.saved) { f[key] = value; history.replaceState(null, '', listHref(kind, f)); bar?.show(); } else pref(kind, key, value);
    ownLook.hidden = !LOOKS.some(k => pref(kind, k) !== null);
  };
  const ownLook = h('button', { type: 'button', class: 'btn small', hidden: !LOOKS.some(k => pref(kind, k) !== null), onclick: () => {
    for (const k of LOOKS) pref(kind, k, null);
    announce(t('layout.look_reset_done')); app.route();
  } }, t('layout.look_reset'));
  const boxes = rest.map(c => h('input', { type: 'checkbox', checked: shown.includes(c.id), onchange: () => {
    shown = rest.filter((x, i) => boxes[i].checked).map(x => x.id);
    keep('columns', shown.join(' ') || '-'); for (const b of blocks) b.draw();
  } }));
  const viewIs = h('select', { onchange: () => {
    if (viewIs.value === 'chart') { f.view = 'chart'; if (!group()) f.group = groups.find(g => !f[g.by])?.by; } else { if (f.view === 'chart') delete f.view; keep('view', viewIs.value); }
    delete f.page; load();
  } });
  const groupIs = h('select', { onchange: () => { if (groupIs.value) f.group = groupIs.value; else delete f.group; delete f.page; load(); } });
  const size = h('select', { onchange: () => { keep('limit', size.value); set('page', ''); } }, ['25', '50', '100', '250'].map(n => h('option', { value: n, selected: limitOf(f) === n }, n)));
  const known = spec.sorts || [];
  const orders = [...known, ...columns.filter(c => c.sort).flatMap(c => [c.sort, `-${c.sort}`].filter(k => k !== spec.sort || !known.some(([v]) => v === '')).filter(k => !known.some(([v]) => v === k))
    .map(k => [k === spec.sort ? '' : k, t(k.startsWith('-') !== !!c.down ? 'list.sort_down' : 'list.sort_up', { name: c.label })]))];
  const sort = orders.length ? h('select', { onchange: () => set('sort', sort.value) }, orders.map(([v, l]) => h('option', { value: v }, l))) : null;
  function show() {
    const free = groups.filter(g => !f[g.by]), chart = view() === 'chart' && free.length > 0;
    if (f.view === 'chart' && !free.length) delete f.view;
    viewIs.replaceChildren(...[...['table', 'cards'].filter(v => !look.fixed.includes('view') || v === tableOrCards(f)), ...(free.length ? ['chart'] : [])].map(v => h('option', { value: v, selected: view() === v }, t(`host.view_${v}`))));
    groupIs.replaceChildren(...(chart ? [] : [h('option', { value: '' }, t('list.no_group'))]), ...free.map(g => h('option', { value: g.by, selected: g === group() }, g.label)));
    groupWrap.querySelector('label').textContent = t(chart ? 'list.chart_by' : 'list.group');
    groupWrap.hidden = !free.length;
    if (sort) sort.value = f.sort || '';
    for (const [el, key] of [[sortWrap], [sizeWrap, 'limit'], [colsWrap, 'columns']]) if (el) el.hidden = chart || look.fixed.includes(key); // a chart has none of these
    bar?.show();
  }
  const groupWrap = field(t('list.group'), groupIs);
  const sortWrap = sort ? field(t('host.sort'), sort) : null, sizeWrap = spec.endless ? null : field(spec.size || t('list.page_size'), size);
  const colsWrap = h('fieldset', { class: 'choices' }, h('legend', {}, t('host.columns')), rest.map((c, i) => field(c.label, boxes[i])));
  const lookBox = h('details', { class: 'look', open: f.view === 'chart' || !!f.group }, h('summary', {}, t('host.look')), h('div', { class: 'inline-fields' }, field(t('host.view'), viewIs), groups.length ? groupWrap : null, sortWrap, sizeWrap), colsWrap,
    look.fixed.length ? h('p', { class: 'help' }, t('layout.look_fixed')) : null, ownLook);

  /** On paper: which filter it was and when. */
  function print() {
    const used = controls.filter(c => f[c.key] && c.label).map(c => `${c.label}: ${c.text()}`);
    if (f.q) used.unshift(`${t('host.search')}: ${f.q}`);
    printed.textContent = [t('list.printed', { time: fmtDate(new Date().toISOString()) }), ...used].join(' · ');
  }

  /** Buttons to take the list along. */
  const take = (name) => [h('button', { type: 'button', class: 'btn', onclick: async () => {
    try { await download(`${spec.path}/export.csv?${new URLSearchParams({ ...filter(), sep: 'semicolon' })}`, name); announce(t('export.done')); } catch (e) { formError(err, e); }
  } }, t('host.export')), h('button', { type: 'button', class: 'btn', onclick: () => window.print() }, t('list.print'))];

  const api = { f, chosen, select, check, day, origin, set, load, take, redraw: () => { for (const b of blocks) b.draw(); drawBulk(); }, fail: (e) => formError(err, e) };

  /** Draws the page. before: above the filter; fields: of the filter; after: below the list. */
  api.open = async ({ title, before, label, fields, after }) => {
    bar = await viewBar(kind, f, whole);
    page(bar.title || title, bar.about, before, printed,
      h('form', { class: 'filters', role: 'search', 'aria-label': label, onsubmit: (ev) => { ev.preventDefault(); clearTimeout(timer); set('q', search.value.trim()); } },
        spec.filters.includes('q') ? field(t('host.search'), search) : null,
        h('details', { class: 'more', open: matchMedia('(min-width: 48rem)').matches || spec.filters.some(k => k !== 'q' && f[k]) }, h('summary', {}, t(spec.filters.includes('q') ? 'host.more_filters' : 'list.filter')), h('div', { class: 'filter-grid' }, fields)), reset),
      lookBox, bar.el, err, count, bulk, out, after);
    await load();
  };
  return api;
}
