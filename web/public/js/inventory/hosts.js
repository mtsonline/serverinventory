// The servers: list with filter, adding, importing, changing several at once.
import { h, field, announce, dialog, uid } from '../dom.js?v=0.6.0';
import { get, post, put } from '../api.js?v=0.6.0';
import { t, fmtDate } from '../i18n.js?v=0.6.0';
import { app, goto } from '../state.js?v=0.6.0';
import { page, errBox, formError, confirmDialog, download } from '../ui.js?v=0.6.0';
import { CHECK, STATES, stateBadge } from '../connect/common.js?v=0.6.0';
import { kindName } from './items.js?v=0.6.0';
import { WARN, healthOf, levelBadge } from '../warn/common.js?v=0.6.0';
import { EDIT, seesContacts, can, canSomewhere, areaName, hostsHref, joined, tagLinks, parseTags, listBoxes } from './common.js?v=0.6.0';

/** Settings of the list on this device. */
const pref = (key, value) => {
  const k = `si-hosts-${key}`;
  try { if (value === undefined) return localStorage.getItem(k); localStorage.setItem(k, value); } catch { /* private mode: not kept */ }
  return null;
};

const none = () => h('span', { class: 'muted' }, t('empty'));
/** The columns after the name; sort: key of the API. */
const COLUMNS = [
  { id: 'level', sort: 'level', cell: (x) => (x.level === null ? none() : levelBadge(healthOf(x.level, x.unknown))) },
  { id: 'state', cell: (x) => stateBadge(x.state) },
  { id: 'os', sort: 'os', cell: (x) => x.os || none() },
  { id: 'address', sort: 'address', cell: (x) => [x.address, x.ip && x.ip !== x.address ? h('span', { class: 'muted block' }, x.ip) : null, x.ip ? null : h('span', { class: 'muted block' }, t('host.no_ip'))] },
  { id: 'network', cell: (x) => (x.network ? h('a', { href: `#/networks/${x.network.id}` }, x.network.name) : none()) },
  { id: 'lists', cell: (x) => (x.lists.length ? joined(x.lists.map(l => h('a', { href: `#/lists/${l.id}` }, l.name))) : none()) },
  { id: 'tags', cell: (x) => tagLinks(x.tags) || none() },
  { id: 'responsible', cell: (x) => (x.responsible ? t('host.responsible_yes') : h('strong', {}, `⚠ ${t('host.responsible_no')}`)) },
  { id: 'comments', cell: (x) => String(x.comments) },
  { id: 'description', cell: (x) => (x.description ? h('span', { class: 'description' }, x.description) : none()) },
  { id: 'checked', sort: 'checked', cell: (x) => (x.checked_at ? fmtDate(x.checked_at) : none()) },
  { id: 'updated', sort: 'updated', cell: (x) => fmtDate(x.updated_at) },
];
const STANDARD = ['level', 'state', 'os', 'address', 'network', 'lists', 'tags', 'responsible', 'comments'];
const FILTERS = ['q', 'network', 'list', 'tag', 'contact', 'level', 'state', 'os', 'app', 'app_version', 'site', 'trash'];

/** The list; query: filter, order and page in the address, so a view can be kept and shared as a link. */
export async function hostsView(query = '') {
  const [networks, lists, tags, systems, contacts, apps, kinds] = await Promise.all([get('/networks'), get('/lists'), get('/tags'), get('/systems'), seesContacts() ? get('/contacts') : [], get('/app-versions'), get('/site-kinds')]);
  const edit = canSomewhere(EDIT), check = canSomewhere(CHECK);
  const f = Object.fromEntries(new URLSearchParams(query));
  const chosen = new Map(); // id -> host, stays while turning pages
  let columns = (pref('columns') ?? STANDARD.join(' ')).split(' ').filter(id => COLUMNS.some(c => c.id === id));
  let cards = pref('view') === 'cards';
  let data = null, turn = 0;

  // ---- filter
  const search = h('input', { type: 'search', autocomplete: 'off', maxlength: '200', value: f.q || '' });
  const select = (key, options) => {
    const s = h('select', { onchange: () => set(key, s.value) }, h('option', { value: '' }, t('any')), options.map(([v, l]) => h('option', { value: String(v) }, l)));
    const show = () => { s.value = f[key] || ''; if (s.selectedIndex < 0) s.value = ''; };
    show();
    return Object.assign(s, { show });
  };
  const net = select('network', [['none', t('host.no_network')], ...networks.map(n => [n.id, areaName(n)])]);
  const list = select('list', [['none', t('host.no_list')], ...lists.map(l => [l.id, l.name])]);
  const tag = select('tag', tags.map(x => [x.tag, `${x.tag} (${x.hosts})`]));
  const who = select('contact', [['none', t('host.responsible_no')], ...contacts.map(c => [c.id, c.name])]);
  const stateIs = select('state', [['trouble', t('host.trouble')], ...Object.keys(STATES).map(s => [s, t(`check.state_${s}`)])]);
  const level = select('level', ['warning', 'critical', 'hard', 'soft', 'unknown', 'ok'].map(l => [l, t(`warn.level_${l}`)]));
  const system = select('os', systems.map(x => [x.os, `${x.os} (${x.hosts})`]));
  const program = select('app', [...new Set(apps.map(x => x.name))].map(n => [n, n]));
  const series = () => [...new Set([...(f.app && f.app_version ? [f.app_version] : []), ...apps.filter(x => x.name === f.app && x.version).map(x => x.version)])].map(v => [v, v]);
  const programVersion = select('app_version', series());
  const showVersions = () => { programVersion.replaceChildren(h('option', { value: '' }, t('any')), ...series().map(([v, l]) => h('option', { value: v }, l))); programVersion.show(); programVersion.disabled = !f.app; };
  const site = select('site', [...new Set(kinds.map(x => x.name))].map(k => [k, kindName(k)]));
  const trash = h('input', { type: 'checkbox', checked: f.trash === 'true', onchange: () => { chosen.clear(); set('trash', trash.checked ? 'true' : ''); } });
  const reset = h('button', { type: 'button', class: 'btn', onclick: () => {
    for (const k of FILTERS) delete f[k];
    delete f.page; chosen.clear();
    search.value = ''; trash.checked = false; [net, list, tag, who, level, stateIs, system, program, site].forEach(s => s.show());
    showVersions();
    load(); search.focus();
  } }, t('filter.reset'));
  let timer;
  search.addEventListener('input', () => { clearTimeout(timer); timer = setTimeout(() => set('q', search.value.trim()), 250); });

  function set(key, value) {
    if (value) f[key] = value; else delete f[key];
    if (key !== 'page') delete f.page;
    if (key === 'app') { delete f.app_version; showVersions(); }
    return load();
  }

  // ---- result
  const err = errBox();
  const count = h('p', { role: 'status', class: 'count', id: uid('count') });
  const out = h('div', {});
  const bulk = h('div', { class: 'bulk card', role: 'group', 'aria-label': t('host.selection') });
  const pager = h('nav', { class: 'pager', 'aria-label': t('pager.label') });

  async function load() {
    const mine = ++turn;
    history.replaceState(null, '', hostsHref(f));
    reset.hidden = !FILTERS.some(k => f[k]);
    try {
      const d = await get(`/hosts?${new URLSearchParams({ limit: pref('limit') || '50', ...f })}`);
      if (mine !== turn) return; // a newer question is on its way
      if (!d.hosts.length && d.page > 1) { set('page', String(Math.max(1, Math.ceil(d.total / d.limit)))); return; } // the last page got empty
      data = d; formError(err, null); draw();
    } catch (e) { if (mine === turn) formError(err, e); }
  }

  function sorter(c, label) {
    if (!c.sort) return h('th', { scope: 'col' }, label);
    const [key, down] = [(f.sort || 'name').replace(/^-/, ''), (f.sort || '').startsWith('-')];
    const on = key === c.sort;
    return h('th', { scope: 'col', 'aria-sort': on ? (down ? 'descending' : 'ascending') : null }, h('button', { type: 'button', class: 'sort', dataset: { sort: c.sort }, onclick: async () => {
      await set('sort', on && !down ? `-${c.sort}` : c.sort === 'name' ? '' : c.sort);
      out.querySelector(`[data-sort="${c.sort}"]`)?.focus();
    } }, label, h('span', { 'aria-hidden': 'true' }, on ? (down ? ' ▼' : ' ▲') : ' ↕')));
  }

  const pickable = (x) => x.can_edit || (check && !f.trash);
  const pick = (x) => (pickable(x) ? h('input', { type: 'checkbox', checked: chosen.has(x.id), 'aria-label': t('host.select', { name: x.name }), onchange: (ev) => {
    if (ev.target.checked) chosen.set(x.id, x); else chosen.delete(x.id);
    drawBulk();
  } }) : null);

  function draw() {
    const pages = Math.max(1, Math.ceil(data.total / data.limit));
    count.textContent = t(data.total === 1 ? 'host.count_one' : 'host.count', { n: data.total }) + (pages > 1 ? ` · ${t('pager.page', { n: data.page, of: pages })}` : '');
    const cols = COLUMNS.filter(c => columns.includes(c.id));
    const mayPick = data.hosts.some(pickable);
    const link = (x) => h('a', { href: `#/hosts/${x.id}` }, x.name);
    if (!data.hosts.length) out.replaceChildren(empty());
    else if (cards) {
      out.replaceChildren(h('ul', { class: 'cards' }, data.hosts.map(x => h('li', {}, h('div', { class: 'card-head' }, pick(x), link(x)),
        h('dl', { class: 'facts small' }, cols.flatMap(c => [h('dt', {}, t(`host.${c.id}`)), h('dd', {}, c.cell(x))]))))));
    } else {
      out.replaceChildren(h('div', { class: 'table-wrap', tabindex: '0', role: 'region', 'aria-labelledby': count.id }, h('table', { class: 'hosts', 'aria-labelledby': count.id },
        h('thead', {}, h('tr', {}, mayPick ? h('td', { class: 'pick' }, h('span', { class: 'sr-only' }, t('host.selection'))) : null,
          sorter({ sort: 'name' }, t('host.name')), cols.map(c => sorter(c, t(`host.${c.id}`))))),
        h('tbody', {}, data.hosts.map(x => h('tr', {}, mayPick ? h('td', { class: 'pick' }, pick(x)) : null, h('th', { scope: 'row' }, link(x)), cols.map(c => h('td', {}, c.cell(x)))))))));
    }
    pager.hidden = pages === 1;
    const turnTo = (n, label) => h('button', { type: 'button', class: 'btn', disabled: n < 1 || n > pages, onclick: async () => { await set('page', String(n)); count.tabIndex = -1; count.focus(); } }, label);
    pager.replaceChildren(turnTo(data.page - 1, t('pager.back')), turnTo(data.page + 1, t('pager.next')));
    drawBulk();
  }

  function empty() {
    if (FILTERS.some(k => f[k])) return h('p', { class: 'muted' }, t(f.trash ? 'host.trash_empty' : 'host.none_found'));
    return h('p', {}, t(edit ? 'host.none_edit' : 'host.none'));
  }

  // ---- several at once
  function drawBulk() {
    const here = (data?.hosts || []).filter(pickable);
    bulk.hidden = !here.length && !chosen.size;
    const all = here.length > 0 && here.every(x => chosen.has(x.id));
    const ids = [...chosen.keys()];
    const n = ids.length;
    const change = async (body) => { await post('/hosts/change', { ids, ...body }); chosen.clear(); announce(t('host.changed', { n })); await app.route(); };
    bulk.replaceChildren(h('p', { role: 'status' }, t(n === 1 ? 'host.selected_one' : 'host.selected', { n })),
      h('div', { class: 'row-actions' },
        here.length ? h('button', { type: 'button', class: 'btn small', dataset: { all: '1' }, onclick: () => {
          for (const x of here) if (all) chosen.delete(x.id); else chosen.set(x.id, x);
          draw(); bulk.querySelector('[data-all]')?.focus();
        } }, t(all ? 'host.select_none' : 'host.select_page')) : null,
        n && !f.trash && check ? h('button', { type: 'button', class: 'btn small', onclick: async () => {
          try { await post('/hosts/check', { ids }); chosen.clear(); announce(t('check.started')); draw(); } catch (e) { formError(err, e); }
        } }, t('check.now')) : null,
        n && !f.trash && [...chosen.values()].every(x => x.can_edit) ? [
          h('button', { type: 'button', class: 'btn small', onclick: () => tagsDialog(n, [...new Set([...chosen.values()].flatMap(x => x.tags))].sort(), change) }, t('host.change_tags')),
          lists.some(l => l.can_edit) ? h('button', { type: 'button', class: 'btn small', onclick: () => listsDialog(n, lists, change) }, t('host.change_lists')) : null,
          h('button', { type: 'button', class: 'btn small danger', onclick: () => trashDialog(n, () => change({ trash: true })) }, t('host.to_trash'))] : null,
        n && f.trash ? h('button', { type: 'button', class: 'btn small', onclick: async () => { try { await change({ restore: true }); } catch (e) { formError(err, e); } } }, t('host.restore')) : null));
  }

  // ---- how the list looks
  const boxes = COLUMNS.map(c => h('input', { type: 'checkbox', checked: columns.includes(c.id), onchange: () => {
    columns = COLUMNS.filter((x, i) => boxes[i].checked).map(x => x.id);
    pref('columns', columns.join(' ')); if (data) draw();
  } }));
  const view = h('select', { onchange: () => { cards = view.value === 'cards'; pref('view', view.value); if (data) draw(); } },
    ['table', 'cards'].map(v => h('option', { value: v, selected: cards === (v === 'cards') }, t(`host.view_${v}`))));
  const size = h('select', { onchange: () => { pref('limit', size.value); set('page', ''); } }, ['25', '50', '100', '250'].map(n => h('option', { value: n, selected: (pref('limit') || '50') === n }, n)));
  const SORTS = { '': 'name', '-name': 'name_desc', address: 'address', '-updated': 'updated', '-created': 'created' };
  const sort = h('select', { onchange: () => set('sort', sort.value) }, Object.entries(SORTS).map(([v, k]) => h('option', { value: v, selected: (f.sort || '') === v }, t(`host.sort_${k}`))));
  const look = h('details', { class: 'look' }, h('summary', {}, t('host.look')), h('div', { class: 'inline-fields' }, field(t('host.view'), view), field(t('host.sort'), sort), field(t('host.page_size'), size)),
    h('fieldset', { class: 'choices' }, h('legend', {}, t('host.columns')), COLUMNS.map((c, i) => field(t(`host.${c.id}`), boxes[i]))));

  page(t('nav.hosts'),
    h('div', { class: 'actions' }, edit ? [h('button', { type: 'button', class: 'btn primary', onclick: () => hostDialog(null, lists) }, t('host.new')),
      h('button', { type: 'button', class: 'btn', onclick: () => importDialog(lists) }, t('import.button'))] : null,
    h('button', { type: 'button', class: 'btn', onclick: async () => {
      const q = new URLSearchParams({ ...f, sep: 'semicolon' }); q.delete('page');
      try { await download(`/hosts/export.csv?${q}`, 'serverinventar-server.csv'); announce(t('export.done')); } catch (e) { formError(err, e); }
    } }, t('host.export'))),
    h('form', { class: 'filters', role: 'search', 'aria-label': t('host.filter'), onsubmit: (ev) => { ev.preventDefault(); clearTimeout(timer); set('q', search.value.trim()); } },
      field(t('host.search'), search), h('details', { class: 'more', open: matchMedia('(min-width: 48rem)').matches || FILTERS.some(k => k !== 'q' && f[k]) }, h('summary', {}, t('host.more_filters')), h('div', { class: 'filter-grid' }, networks.length ? field(t('host.network'), net) : null, lists.length ? field(t('host.lists'), list) : null, tags.length ? field(t('host.tag'), tag) : null,
      canSomewhere(WARN) ? field(t('host.level'), level) : null, field(t('host.state'), stateIs), systems.length ? field(t('host.os'), system) : null, apps.length ? [field(t('apps.name'), program), field(t('apps.version'), programVersion)] : null, kinds.length ? field(t('web.kind'), site) : null, field(t('duty.title'), who), edit ? field(t('host.trash'), trash) : null)), reset),
    look, err, count, edit || check ? bulk : null, out, pager);
  bulk.hidden = true;
  showVersions();
  await load();
}

function tagsDialog(n, present, change) {
  const add = h('input', { type: 'text', autocomplete: 'off' });
  const boxes = present.map(x => h('input', { type: 'checkbox', value: x }));
  const err = errBox();
  const dlg = dialog(t('host.change_tags_title', { n }), [field(t('host.add_tags'), add, { help: t('host.tags_help') }),
    present.length ? h('fieldset', { class: 'choices' }, h('legend', {}, t('host.remove_tags')), present.map((x, i) => field(x, boxes[i]))) : null, err], [
    h('button', { class: 'btn primary', onclick: async () => {
      try { await change({ add_tags: parseTags(add.value), remove_tags: boxes.filter(b => b.checked).map(b => b.value) }); dlg.close(); } catch (e) { formError(err, e); }
    } }, t('save')), h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

function listsDialog(n, lists, change) {
  const mine = lists.filter(l => l.can_edit);
  const add = listBoxes(mine, [], t('host.add_lists')), remove = listBoxes(mine, [], t('host.remove_lists'));
  const err = errBox();
  const dlg = dialog(t('host.change_lists_title', { n }), [add.el, remove.el, err], [
    h('button', { class: 'btn primary', onclick: async () => {
      try { await change({ add_lists: add.ids(), remove_lists: remove.ids() }); dlg.close(); } catch (e) { formError(err, e); }
    } }, t('save')), h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

export const trashDialog = (n, action) => confirmDialog(t('host.trash_title', { n }), t('host.trash_text'), t('host.to_trash'), action);

/** Dialog to add (x missing) or change a server. */
export function hostDialog(x, lists) {
  const address = h('input', { type: 'text', maxlength: '253', value: x?.address || '', autocomplete: 'off', autocapitalize: 'none', spellcheck: false });
  const name = h('input', { type: 'text', maxlength: '200', value: x?.name || '', autocomplete: 'off' });
  const tags = h('input', { type: 'text', value: x?.tags.join(', ') || '', autocomplete: 'off' });
  const desc = h('textarea', { rows: '3', maxlength: '5000' });
  desc.value = x?.description || '';
  const boxes = listBoxes(x || can(EDIT) ? lists : lists.filter(l => l.can_edit), x?.lists.map(l => l.id) || [], t('host.lists'));
  const err = errBox();
  const dlg = dialog(x ? t('host.edit_title', { name: x.name }) : t('host.new'), [
    field(t('host.address'), address, { required: true, help: t('host.address_help') }), field(t('host.name'), name, { help: t('host.name_help') }),
    field(t('host.tags'), tags, { help: t('host.tags_help') }), field(t('host.description'), desc), boxes.el, err], [
    h('button', { class: 'btn primary', onclick: async () => {
      const body = { address: address.value, name: name.value, description: desc.value, tags: parseTags(tags.value), lists: boxes.ids() };
      try {
        const { id } = x ? await put(`/hosts/${x.id}`, body) : await post('/hosts', body);
        dlg.close(); announce(t('saved')); goto(`#/hosts/${id}`);
      } catch (e) { formError(err, e); }
    } }, t('save')), h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

/** Dialog to add many servers from text: first a preview, then the import. */
function importDialog(lists) {
  const text = h('textarea', { rows: '8', autocapitalize: 'none', spellcheck: false });
  const tags = h('input', { type: 'text', autocomplete: 'off' });
  const boxes = listBoxes(lists.filter(l => l.can_edit), [], t('import.lists'));
  const err = errBox();
  const result = h('div', {});
  const status = h('p', { role: 'status' });
  const cap = uid('cap');
  const send = (dry) => post('/hosts/import', { text: text.value, tags: parseTags(tags.value), lists: boxes.ids(), dry_run: dry });
  const run = h('button', { class: 'btn primary', hidden: true, onclick: async () => {
    try {
      const l = await send(false);
      if (l.some(x => x.status === 'error')) { show(l); return; }
      const n = l.filter(x => x.status === 'new').length;
      dlg.close(); announce(t('import.done', { n })); await app.route();
    } catch (e) { formError(err, e); }
  } }, t('import.run'));
  const show = (l) => {
    const n = (s) => l.filter(x => x.status === s).length;
    status.textContent = t('import.summary', { new: n('new'), exists: n('exists'), error: n('error') });
    run.hidden = n('error') > 0 || !n('new');
    status.id = cap;
    result.replaceChildren(h('div', { class: 'table-wrap', tabindex: '0', role: 'region', 'aria-labelledby': cap }, h('table', { 'aria-labelledby': cap },
      h('thead', {}, h('tr', {}, ['import.line', 'host.address', 'host.name', 'host.tags', 'import.status'].map(k => h('th', { scope: 'col' }, t(k))))),
      h('tbody', {}, [...l].sort((a, b) => (b.status === 'error') - (a.status === 'error') || a.line - b.line).slice(0, 200).map(x => h('tr', {}, h('td', {}, String(x.line)), h('th', { scope: 'row' }, x.address || t('empty')), h('td', {}, x.name), h('td', {}, x.tags.join(', ')),
        h('td', {}, x.status === 'error' ? h('strong', { class: 'error' }, `✕ ${t(x.error)}`) : t(`import.${x.status}`))))))), l.length > 200 ? h('p', { class: 'muted' }, t('import.more', { n: l.length - 200 })) : '');
  };
  for (const el of [text, tags]) el.addEventListener('input', () => { run.hidden = true; }); // only what was checked is imported
  const dlg = dialog(t('import.title'), [field(t('import.text'), text, { required: true, help: t('import.help') }), field(t('import.tags'), tags, { help: t('host.tags_help') }), boxes.el, err, status, result], [
    h('button', { class: 'btn', onclick: async () => { try { const l = await send(true); formError(err, null); show(l); } catch (e) { formError(err, e); run.hidden = true; } } }, t('import.check')), run,
    h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}
