// The servers: list with filter, adding, importing, changing several at once.
import { h, field, announce, dialog, uid } from '../dom.js?v=0.26.1';
import { get, post, put } from '../api.js?v=0.26.1';
import { t, fmtDate } from '../i18n.js?v=0.26.1';
import { app, goto } from '../state.js?v=0.26.1';
import { errBox, formError, confirmDialog } from '../ui.js?v=0.26.1';
import { CHECK, STATES, stateBadge } from '../connect/common.js?v=0.26.1';
import { kindName, badge, support, day, flaws } from './items.js?v=0.26.1';
import { createList } from '../lists/list.js?v=0.26.1';
import { num } from '../lists/shares.js?v=0.26.1';
import { WARN, WORST, healthOf, levelBadge } from '../warn/common.js?v=0.26.1';
import { seesBackups } from '../backups/common.js?v=0.26.1';
import { testBadge, testDialog, testFilter, testGroup } from './tests.js?v=0.26.1';
import { EDIT, seesContacts, can, canSomewhere, areaName, joined, tagLinks, parseTags, listBoxes } from './common.js?v=0.26.1';

const none = () => h('span', { class: 'muted' }, t('empty'));
/** Missing updates; "not known" is never "none". */
const missing = (n) => (n === null ? badge('unknown', t('host.updates_unknown')) : n ? badge('soft', num(n)) : badge('ok', t('host.updates_none')));
/** The columns after the name; sort: key of the API. */
const columns = () => [
  { id: 'name', label: t('host.name'), sort: 'name', cell: (x) => [h('a', { href: `#/hosts/${x.id}` }, x.name), testBadge(x)] },
  { id: 'level', sort: 'level', first: '-level', cell: (x) => (x.level === null ? none() : levelBadge(healthOf(x.level, x.unknown))) },
  { id: 'state', cell: (x) => stateBadge(x.state) },
  { id: 'os', sort: 'os', cell: (x) => (x.os ? [x.os, ['soon', 'ended'].includes(x.support) ? h('span', { class: 'block' }, support(x)) : null] : none()) },
  { id: 'updates', sort: 'updates', first: '-updates', cell: (x) => [missing(x.updates), x.security ? h('span', { class: 'block' }, t('host.updates_security_n', { n: num(x.security) })) : null] },
  { id: 'flaws', label: t('container.flaws'), sort: 'flaws', first: '-flaws', cell: flaws },
  { id: 'support', label: t('apps.support'), sort: 'support', cell: support },
  { id: 'address', sort: 'address', cell: (x) => [x.address, x.ip && x.ip !== x.address ? h('span', { class: 'muted block' }, x.ip) : null, x.ip ? null : h('span', { class: 'muted block' }, t('host.no_ip'))] },
  { id: 'network', cell: (x) => (x.network ? h('a', { href: `#/networks/${x.network.id}` }, x.network.name) : none()) },
  { id: 'lists', cell: (x) => (x.lists.length ? joined(x.lists.map(l => h('a', { href: `#/lists/${l.id}` }, l.name))) : none()) },
  { id: 'tags', cell: (x) => tagLinks(x.tags) || none() },
  { id: 'responsible', cell: (x) => (x.responsible ? t('host.responsible_yes') : h('strong', {}, `⚠ ${t('host.responsible_no')}`)) },
  { id: 'comments', cell: (x) => String(x.comments) },
  { id: 'description', cell: (x) => (x.description ? h('span', { class: 'description' }, x.description) : none()) },
  { id: 'checked', sort: 'checked', first: '-checked', cell: (x) => (x.checked_at ? fmtDate(x.checked_at) : none()) },
  { id: 'updated', sort: 'updated', first: '-updated', cell: (x) => fmtDate(x.updated_at) },
].map(c => ({ label: t(`host.${c.id}`), ...c }));
const STANDARD = ['level', 'state', 'os', 'updates', 'flaws', 'address', 'network', 'lists', 'tags', 'responsible', 'comments'];
const FILTERS = ['q', 'network', 'list', 'tag', 'contact', 'level', 'state', 'os', 'support', 'expires', 'updates', 'update', 'flaws', 'flaw', 'backup', 'app', 'app_version', 'site', 'test', 'trash'];
const UPDATES = ['any', 'security', 'normal', 'none', 'unknown'];
const SUPPORT = ['ended', 'soon', 'unknown', 'ok'];

/** Ways to group and count; warnings: the person sees them. */
const groups = (warnings) => [
  { by: 'os', label: t('host.os'), name: (v, l) => l || t('host.os_none') },
  ...(warnings ? [{ by: 'level', label: t('host.level'), name: (v) => levelBadge(v), colour: (v) => v, order: WORST }] : []),
  { by: 'updates', label: t('host.updates'), name: (v) => t(`host.updates_is_${v}`), order: ['security', 'normal', 'unknown', 'none'] },
  { by: 'flaws', label: t('container.flaws'), name: (v) => t(`container.flaws_${v}`), order: ['fixed', 'unknown', 'none'] },
  { by: 'support', label: t('apps.support'), name: (v) => t(`apps.support_${v}`), order: SUPPORT },
  { by: 'state', label: t('host.state'), name: (v) => stateBadge(v) },
  { by: 'network', label: t('host.network'), name: (v, l) => l || t('host.no_network') },
  { by: 'list', label: t('host.lists'), name: (v, l) => l || t('host.no_list') },
  { by: 'tag', label: t('host.tag'), name: (v) => v },
  { ...testGroup, label: t(testGroup.label) },
];

/** What the list of servers and a tile with it have in common. */
export const hostParts = (who) => ({ path: '/hosts', rows: d => d.hosts, columns: columns(), standard: STANDARD, sort: 'name', groups: groups(canSomewhere(WARN, who)) });

/** The list; query: filter, order and page in the address, so a view can be kept and shared as a link. */
export async function hostsView(query = '') {
  const [networks, lists, tags, systems, contacts, apps, kinds] = await Promise.all([get('/networks'), get('/lists'), get('/tags'), get('/systems'), seesContacts() ? get('/contacts') : [], get('/app-versions'), get('/site-kinds')]);
  const edit = canSomewhere(EDIT), check = canSomewhere(CHECK);
  const count = (n) => t(n === 1 ? 'host.count_one' : 'host.count', { n: num(n) });
  const l = createList({
    kind: 'hosts', ...hostParts(), filters: FILTERS,
    sorts: [['', 'name'], ['-name', 'name_desc'], ['address', 'address'], ['-updated', 'updated'], ['-created', 'created']].map(([v, k]) => [v, t(`host.sort_${k}`)]),
    size: t('host.page_size'), unit: t('nav.hosts'), count,
    none: (filtered) => (filtered ? t(l.f.trash ? 'host.trash_empty' : 'host.none_found') : t(edit ? 'host.none_edit' : 'host.none')),
    onSet: (key) => { if (key === 'app') { delete l.f.app_version; versions(); } }, onReset: () => versions(),
    pick: edit || check ? { may: (x) => x.can_edit || (check && !l.f.trash), key: (x) => x.id, name: (x) => x.name, text: (n) => t(n === 1 ? 'host.selected_one' : 'host.selected', { n }), all: t('host.select_page'), none: t('host.select_none'), actions } : null,
  }, query);
  const { f, select } = l;

  const program = select('app', t('apps.name'), [...new Set(apps.map(x => x.name))].map(n => [n, n]));
  const series = () => [...new Set([...(f.app && f.app_version ? [f.app_version] : []), ...apps.filter(x => x.name === f.app && x.version).map(x => x.version)])].map(v => [v, v]);
  const version = select('app_version', t('apps.version'), series());
  const versions = () => { version.show(series()); version.control.disabled = !f.app; };
  versions();

  /** What can be done with the chosen servers. */
  function actions(list) {
    const ids = list.map(x => x.id), n = ids.length;
    const change = async (body) => { await post('/hosts/change', { ids, ...body }); l.chosen.clear(); announce(t('host.changed', { n })); await app.route(); };
    return [!f.trash && check ? h('button', { type: 'button', class: 'btn small', onclick: async () => {
      try { await post('/hosts/check', { ids }); l.chosen.clear(); announce(t('check.started')); l.redraw(); } catch (e) { l.fail(e); }
    } }, t('check.now')) : null,
    !f.trash && list.every(x => x.can_edit) ? [
      h('button', { type: 'button', class: 'btn small', onclick: () => tagsDialog(n, [...new Set(list.flatMap(x => x.tags))].sort(), change) }, t('host.change_tags')),
      lists.some(x => x.can_edit) ? h('button', { type: 'button', class: 'btn small', onclick: () => listsDialog(n, lists, change) }, t('host.change_lists')) : null,
      h('button', { type: 'button', class: 'btn small', onclick: () => testDialog('hosts', list, () => { l.chosen.clear(); return app.route(); }) }, t('test.change')),
      h('button', { type: 'button', class: 'btn small danger', onclick: () => trashDialog(n, () => change({ trash: true })) }, t('host.to_trash'))] : null,
    f.trash ? h('button', { type: 'button', class: 'btn small', onclick: async () => { try { await change({ restore: true }); } catch (e) { l.fail(e); } } }, t('host.restore')) : null];
  }

  await l.open({ title: t('nav.hosts'), label: t('host.filter'),
    before: [h('div', { class: 'actions' }, edit ? [h('button', { type: 'button', class: 'btn primary', onclick: () => hostDialog(null, lists) }, t('host.new')),
      h('button', { type: 'button', class: 'btn', onclick: () => importDialog(lists) }, t('import.button'))] : null, l.take('serverinventar-server.csv')),
    l.origin('expires', t('apps.only_expires', { date: f.expires ? day(f.expires) : '' }), t('list.all_again')), l.origin('update', t('host.only_update', { name: f.update }), t('list.all_again')), l.origin('flaw', t('host.only_flaw', { name: f.flaw }), t('list.all_again'))],
    fields: [networks.length ? select('network', t('host.network'), [['none', t('host.no_network')], ...networks.map(n => [n.id, areaName(n)])]) : null,
      lists.length ? select('list', t('host.lists'), [['none', t('host.no_list')], ...lists.map(x => [x.id, x.name])]) : null,
      tags.length ? select('tag', t('host.tag'), tags.map(x => [x.tag, `${x.tag} (${x.hosts})`])) : null,
      canSomewhere(WARN) ? select('level', t('host.level'), ['warning', 'critical', 'hard', 'soft', 'unknown', 'ok'].map(x => [x, t(`warn.level_${x}`)])) : null,
      select('state', t('host.state'), [['trouble', t('host.trouble')], ...Object.keys(STATES).map(s => [s, t(`check.state_${s}`)])]),
      select('updates', t('host.updates'), UPDATES.map(x => [x, t(`host.updates_is_${x}`)])),
      select('flaws', t('container.flaws'), ['fixed', 'none', 'unknown'].map(x => [x, t(`container.flaws_${x}`)])),
      seesBackups() ? select('backup', t('nav.backups'), ['bad', 'unread', 'ok', 'stated', 'none'].map(x => [x, t(`host.backup_${x}`)])) : null,
      systems.length ? [select('os', t('host.os'), [...systems.map(x => [x.os, `${x.os} (${x.hosts})`]), ['none', t('host.os_none')]]), select('support', t('host.os_support'), SUPPORT.map(x => [x, t(`apps.support_${x}`)]))] : null,
      apps.length ? [program, version] : null, kinds.length ? select('site', t('web.kind'), [...new Set(kinds.map(x => x.name))].map(k => [k, kindName(k)])) : null,
      select('contact', t('duty.title'), [['none', t('host.responsible_no')], ...contacts.map(c => [c.id, c.name])]), select('test', t('test.title'), testFilter()), edit ? l.check('trash', t('host.trash'), () => l.chosen.clear()) : null] });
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
