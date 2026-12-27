// One server with everything known about it.
import { h, announce } from '../dom.js?v=0.2.0';
import { get, post } from '../api.js?v=0.2.0';
import { t, fmtDate } from '../i18n.js?v=0.2.0';
import { goto } from '../state.js?v=0.2.0';
import { page, errBox, formError, showError } from '../ui.js?v=0.2.0';
import { CONTACTS, can, areaName, joined, tagLinks } from './common.js?v=0.2.0';
import { hostDialog, trashDialog } from './hosts.js?v=0.2.0';
import { facts, commentList, responsibleList, dutiesDialog, accessSection } from './notes.js?v=0.2.0';

export async function hostView(id) {
  const path = `/hosts/${id}`;
  const x = await get(path);
  const [duties, comments, lists, access] = await Promise.all([get(`${path}/responsible`), get(`${path}/comments`), x.can_edit ? get('/lists') : [], accessSection(path, x.name)]);
  const err = errBox();
  const change = async (body, to) => { await post('/hosts/change', { ids: [x.id], ...body }); announce(t('saved')); goto(to); };
  const rows = [
    ['address', t('host.address'), x.address],
    ['ip', t('host.ip'), x.ip || t('host.no_ip')],
    ['network', t('host.network'), x.network ? h('a', { href: `#/networks/${x.network.id}` }, areaName(x.network)) : null],
    ['lists', t('host.lists'), x.lists.length ? joined(x.lists.map(l => h('a', { href: `#/lists/${l.id}` }, l.name))) : null],
    ['tags', t('host.tags'), tagLinks(x.tags)],
    ['description', t('host.description'), x.description ? h('span', { class: 'description' }, x.description) : null],
  ];
  page(x.name,
    x.deleted_at ? h('p', { class: 'notice' }, t('host.in_trash', { time: fmtDate(x.deleted_at) })) : null,
    h('div', { class: 'actions' }, h('a', { class: 'btn', href: x.deleted_at ? '#/hosts?trash=true' : '#/hosts' }, t('host.back')),
      x.can_edit && !x.deleted_at ? [h('button', { type: 'button', class: 'btn', onclick: () => hostDialog(x, lists) }, t('edit')),
        h('button', { type: 'button', class: 'btn danger', onclick: () => trashDialog(1, () => change({ trash: true }, '#/hosts')) }, t('host.to_trash'))] : null,
      x.can_edit && x.deleted_at ? h('button', { type: 'button', class: 'btn primary', onclick: async () => { try { await change({ restore: true }, `#/hosts/${x.id}`); } catch (e) { formError(err, e); } } }, t('host.restore')) : null),
    err,
    h('section', { class: 'card' }, h('h2', {}, t('host.facts')), facts(path, rows, comments, x.can_comment),
      h('p', { class: 'muted' }, t('host.times', { created: fmtDate(x.created_at), updated: fmtDate(x.updated_at) }))),
    h('section', { class: 'card' }, h('h2', {}, t('duty.title')), responsibleList(duties),
      x.can_edit && can(CONTACTS) ? h('button', { type: 'button', class: 'btn', onclick: () => dutiesDialog(path, x.name, true).catch(showError) }, t('duty.edit')) : null),
    h('section', { class: 'card' }, h('h2', {}, t('comment.title')), comments.some(c => !c.field) ? null : h('p', { class: 'muted' }, t('comment.none')), commentList(path, comments, '', x.name, x.can_comment)),
    access);
}
