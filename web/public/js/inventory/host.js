// One server with everything known about it.
import { h, announce } from '../dom.js?v=0.28.2';
import { get, post } from '../api.js?v=0.28.2';
import { t, fmtDate } from '../i18n.js?v=0.28.2';
import { goto } from '../state.js?v=0.28.2';
import { page, errBox, formError, showError } from '../ui.js?v=0.28.2';
import { CONTACTS, can, canSomewhere, areaName, joined, tagLinks } from './common.js?v=0.28.2';
import { hostDialog, trashDialog } from './hosts.js?v=0.28.2';
import { SEE, CHANGE } from '../connect/common.js?v=0.28.2';
import { loadModules, fieldKeys, statusSections, historySection } from '../connect/status.js?v=0.28.2';
import { warningsSection } from '../warn/list.js?v=0.28.2';
import { rulesSection } from '../warn/rules.js?v=0.28.2';
import { effectiveSection } from '../connect/settings.js?v=0.28.2';
import { helperSection } from '../connect/helpers.js?v=0.28.2';
import { privacySection } from '../privacy/common.js?v=0.28.2';
import { suggestionsSection } from '../sources/suggestions.js?v=0.28.2';
import { doorsSection } from '../doors/list.js?v=0.28.2';
import { backupsSection } from '../backups/list.js?v=0.28.2';
import { maintenanceSection } from '../warn/maintenance.js?v=0.28.2';
import { placesSection } from '../backups/places.js?v=0.28.2';
import { foldersSection, watchesSection } from '../folders/watches.js?v=0.28.2';
import { leadingSection } from './targets.js?v=0.28.2';
import { itemsSection } from './items.js?v=0.28.2';
import { flawsSection } from './flaws.js?v=0.28.2';
import { testFact } from './tests.js?v=0.28.2';
import { facts, commentList, responsibleList, dutiesDialog, accessSection } from './notes.js?v=0.28.2';

/** Waits for all of {name: promise} at once. */
const together = async (o) => Object.fromEntries(await Promise.all(Object.entries(o).map(async ([k, v]) => [k, await v])));

export async function hostView(id) {
  const path = `/hosts/${id}`;
  const x = await get(path);
  const mods = await loadModules();
  const alive = (section) => (x.deleted_at ? null : section()); // nothing of a server in the trash
  const { status, history, connection, duties, comments, lists, access, warnings, rules, items, helper, folders, watches, privacy, suggestions, leading, flaws, doors, backups, places, maintenance } = await together({
    status: get(`${path}/status`), history: historySection(path, mods), duties: get(`${path}/responsible`), comments: get(`${path}/comments`), lists: x.can_edit ? get('/lists') : [], access: accessSection(path, x.name),
    connection: canSomewhere(SEE) || can(CHANGE) ? effectiveSection(path, x.name).catch(e => { if (e.status === 403) return null; throw e; }) : null, helper: helperSection(path, x),
    warnings: warningsSection(x), rules: rulesSection(path, x.name), maintenance: alive(() => maintenanceSection('hosts', x.id, x.name)),
    items: alive(() => itemsSection(x.id)), leading: alive(() => leadingSection(x.id)), flaws: alive(() => flawsSection(x.id)), doors: doorsSection(x),
    folders: foldersSection(x), watches: watchesSection(path, x.name), backups: backupsSection(x), places: placesSection(path, x.name),
    privacy: alive(() => privacySection('hosts', x.id)), suggestions: alive(() => suggestionsSection('hosts', x.id)),
  });
  const err = errBox();
  const change = async (body, to) => { await post('/hosts/change', { ids: [x.id], ...body }); announce(t('saved')); goto(to); };
  const rows = [
    ['address', t('host.address'), x.address],
    ['ip', t('host.ip'), x.ip || t('host.no_ip')],
    ['network', t('host.network'), x.network ? h('a', { href: `#/networks/${x.network.id}` }, areaName(x.network)) : null],
    ['lists', t('host.lists'), x.lists.length ? joined(x.lists.map(l => h('a', { href: `#/lists/${l.id}` }, l.name))) : null],
    ['tags', t('host.tags'), tagLinks(x.tags)],
    ['description', t('host.description'), x.description ? h('span', { class: 'description' }, x.description) : null],
    testFact('hosts', x),
  ];
  page(x.name,
    x.deleted_at ? h('p', { class: 'notice' }, t('host.in_trash', { time: fmtDate(x.deleted_at) })) : null,
    h('div', { class: 'actions' }, h('a', { class: 'btn', href: x.deleted_at ? '#/hosts?trash=true' : '#/hosts' }, t('host.back')),
      x.can_edit && !x.deleted_at ? [h('button', { type: 'button', class: 'btn', onclick: () => hostDialog(x, lists) }, t('edit')),
        h('button', { type: 'button', class: 'btn danger', onclick: () => trashDialog(1, () => change({ trash: true }, '#/hosts')) }, t('host.to_trash'))] : null,
      x.can_edit && x.deleted_at ? h('button', { type: 'button', class: 'btn primary', onclick: async () => { try { await change({ restore: true }, `#/hosts/${x.id}`); } catch (e) { formError(err, e); } } }, t('host.restore')) : null),
    err, maintenance?.notice, warnings, flaws, items, leading, statusSections(x, path, status, mods, comments, () => { warnings?.refresh(); folders?.refresh(); doors?.refresh(); backups?.refresh(); }), backups, doors, folders,
    h('section', { class: 'card' }, h('h2', {}, t('host.facts')), facts(path, rows, comments, x.can_comment, fieldKeys(mods.filter(m => status.results.some(r => r.module === m.id)))),
      h('p', { class: 'muted' }, t('host.times', { created: fmtDate(x.created_at), updated: fmtDate(x.updated_at) }))),
    h('section', { class: 'card' }, h('h2', {}, t('duty.title')), responsibleList(duties),
      x.can_edit && can(CONTACTS) ? h('button', { type: 'button', class: 'btn', onclick: () => dutiesDialog(path, x.name, true).catch(showError) }, t('duty.edit')) : null), suggestions, privacy,
    h('section', { class: 'card' }, h('h2', {}, t('comment.title')), comments.some(c => !c.field) ? null : h('p', { class: 'muted' }, t('comment.none')), commentList(path, comments, '', x.name, x.can_comment)),
    history, connection, helper, places, watches, maintenance, rules, access);
}
