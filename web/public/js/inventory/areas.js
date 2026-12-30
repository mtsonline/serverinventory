// Networks and lists: both group servers and can give rights and responsible people to them.
import { h, field, announce, dialog, uid } from '../dom.js?v=0.26.1';
import { get, post, put, del } from '../api.js?v=0.26.1';
import { t, fmtDate } from '../i18n.js?v=0.26.1';
import { goto } from '../state.js?v=0.26.1';
import { page, errBox, formError, confirmDialog, table, filterRows, showError } from '../ui.js?v=0.26.1';
import { EDIT, CONTACTS, can, canSomewhere, areaName, hostsHref } from './common.js?v=0.26.1';
import { connectionSection } from '../connect/settings.js?v=0.26.1';
import { privacySection } from '../privacy/common.js?v=0.26.1';
import { maintenanceSection } from '../warn/maintenance.js?v=0.26.1';
import { placesSection } from '../backups/places.js?v=0.26.1';
import { watchesSection } from '../folders/watches.js?v=0.26.1';
import { rulesSection } from '../warn/rules.js?v=0.26.1';
import { scanSection } from '../connect/scan.js?v=0.26.1';
import { facts, commentList, assignedList, dutiesDialog, accessSection } from './notes.js?v=0.26.1';

/** Dialog to add (a missing) or change a network or list. */
function areaDialog(kind, a) {
  const net = kind === 'networks';
  const name = h('input', { type: 'text', maxlength: '200', value: a?.name || '', autocomplete: 'off' });
  const cidr = h('input', { type: 'text', maxlength: '50', value: a?.cidr || '', autocomplete: 'off', spellcheck: false, disabled: !can(EDIT) });
  const desc = h('textarea', { rows: '3', maxlength: '5000' });
  desc.value = a?.description || '';
  const err = errBox();
  const dlg = dialog(a ? t('area.edit_title', { name: a.name }) : t(`kind.${kind}.new`), [field(t('area.name'), name, { required: true }),
    net ? field(t('area.cidr'), cidr, { required: true, help: t('area.cidr_help') }) : null, field(t('host.description'), desc), err], [
    h('button', { class: 'btn primary', onclick: async () => {
      const body = { name: name.value, description: desc.value, ...(net ? { cidr: cidr.value } : {}) };
      try {
        const { id } = a ? await put(`/${kind}/${a.id}`, body) : await post(`/${kind}`, body);
        dlg.close(); announce(t('saved')); goto(`#/${kind}/${id}`);
      } catch (e) { formError(err, e); }
    } }, t('save')), h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

const hostsLink = (kind, a) => h('a', { href: hostsHref({ [kind === 'networks' ? 'network' : 'list']: a.id }) }, String(a.hosts), h('span', { class: 'sr-only' }, ` ${t('area.hosts_of', { name: a.name })}`));

export async function areasView(kind) {
  const net = kind === 'networks';
  const list = await get(`/${kind}`);
  const cap = uid('cap');
  const tbl = table(cap, [t('area.name'), net ? t('area.cidr') : null, t('nav.hosts'), net ? t('area.parent') : null, t('host.comments'), t('host.description')].filter(Boolean),
    list.map(a => h('tr', { dataset: { q: `${a.name} ${a.cidr || ''} ${a.description}`.toLowerCase() } }, h('th', { scope: 'row' }, h('a', { href: `#/${kind}/${a.id}` }, a.name)),
      net ? h('td', {}, a.cidr) : null, h('td', {}, hostsLink(kind, a)), net ? h('td', {}, a.parent ? h('a', { href: `#/networks/${a.parent.id}` }, a.parent.name) : t('empty')) : null,
      h('td', {}, String(a.comments)), h('td', { class: 'description' }, a.description))));
  page(t(`nav.${kind}`), h('p', { class: 'help', id: cap }, t(`kind.${kind}.help`)),
    can(EDIT) ? h('p', {}, h('button', { type: 'button', class: 'btn primary', onclick: () => areaDialog(kind) }, t(`kind.${kind}.new`))) : null,
    list.length ? [filterRows(t(`kind.${kind}.filter`), tbl), tbl] : h('p', { class: 'muted' }, t(`kind.${kind}.none`)));
}

export async function areaView(kind, id) {
  const path = `/${kind}/${id}`;
  const a = await get(path);
  const net = kind === 'networks';
  const see = canSomewhere(CONTACTS);
  const [comments, entries, all, access, connection, search, rules, watches, privacy, places, maintenance] = await Promise.all([get(`${path}/comments`),
    see ? get(`${path}/duties`).catch(e => { if (e.status === 403) return null; throw e; }) : null, net ? get('/networks') : [], accessSection(path, a.name), connectionSection(path, a.name), net ? scanSection(id) : null, rulesSection(path, a.name), watchesSection(path, a.name), privacySection(kind, a.id), placesSection(path, a.name), maintenanceSection(kind, a.id, a.name)]);
  const inside = all.filter(x => x.parent?.id === a.id);
  const rows = [...(net ? [['cidr', t('area.cidr'), a.cidr], ['parent', t('area.parent'), a.parent ? h('a', { href: `#/networks/${a.parent.id}` }, areaName(a.parent)) : null],
    ['inside', t('area.inside'), inside.length ? h('ul', { class: 'plain' }, inside.map(x => h('li', {}, h('a', { href: `#/networks/${x.id}` }, areaName(x))))) : null]] : []),
  ['hosts', t('nav.hosts'), hostsLink(kind, a)],
  ['description', t('host.description'), a.description ? h('span', { class: 'description' }, a.description) : null]];
  page(a.name,
    h('div', { class: 'actions' }, h('a', { class: 'btn', href: `#/${kind}` }, t(`kind.${kind}.back`)),
      a.can_edit ? h('button', { type: 'button', class: 'btn', onclick: () => areaDialog(kind, a) }, t('edit')) : null,
      can(EDIT) ? h('button', { type: 'button', class: 'btn danger', onclick: () => confirmDialog(t(`kind.${kind}.delete_title`), t(`kind.${kind}.delete_text`, { name: a.name }), t('delete'),
        async () => { await del(path); announce(t('area.deleted')); goto(`#/${kind}`); }) }, t('delete')) : null),
    h('section', { class: 'card' }, h('h2', {}, t('host.facts')), facts(path, rows, comments, a.can_comment),
      h('p', { class: 'muted' }, t('host.times', { created: fmtDate(a.created_at), updated: fmtDate(a.updated_at) }))),
    entries ? h('section', { class: 'card' }, h('h2', {}, t('duty.title')), h('p', { class: 'help' }, t('duty.help_area')), assignedList(entries),
      a.can_edit && can(CONTACTS) ? h('button', { type: 'button', class: 'btn', onclick: () => dutiesDialog(path, a.name, false).catch(showError) }, t('duty.edit')) : null) : null, privacy,
    h('section', { class: 'card' }, h('h2', {}, t('comment.title')), comments.some(c => !c.field) ? null : h('p', { class: 'muted' }, t('comment.none')), commentList(path, comments, '', a.name, a.can_comment)),
    search, connection, places, watches, maintenance, rules, access);
}
