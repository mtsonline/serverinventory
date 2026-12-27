// Comments, who is responsible, and roles for one server, list or network.
import { h, field, announce, dialog } from '../dom.js?v=0.13.0';
import { get, post, put, del } from '../api.js?v=0.13.0';
import { t, fmtDate } from '../i18n.js?v=0.13.0';
import { state, app } from '../state.js?v=0.13.0';
import { errBox, formError, confirmDialog, rowButton, roleName, showError } from '../ui.js?v=0.13.0';
import { rowsEditor, areaName } from './common.js?v=0.13.0';

export const DUTIES = ['technical', 'business', 'privacy'];

// ------------------------------------------------------------ comments

/** Dialog to write (c missing) or change a comment. */
function commentDialog(path, fieldKey, about, c) {
  const body = h('textarea', { rows: '6', maxlength: '10000' });
  body.value = c?.body || '';
  const err = errBox();
  const dlg = dialog(t(c ? 'comment.edit_title' : 'comment.new_title', { about }), [field(t('comment.text'), body, { required: true, help: t('comment.help') }), err], [
    h('button', { class: 'btn primary', onclick: async () => {
      try {
        if (c) await put(`/comments/${c.id}`, { body: body.value }); else await post(`${path}/comments`, { field: fieldKey, body: body.value });
        dlg.close(); announce(t('saved')); app.route();
      } catch (e) { formError(err, e); }
    } }, t('save')), h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

const authorName = (name) => name || t('comment.no_author');

/** Earlier versions of a comment. */
async function versionsDialog(c) {
  const old = await get(`/comments/${c.id}/versions`);
  const dlg = dialog(t('comment.versions_title'), h('ol', { class: 'plain comments' }, old.map(v => h('li', {},
    h('p', { class: 'muted' }, t('comment.written', { name: authorName(v.author), time: fmtDate(v.written_at) })), h('p', { class: 'description' }, v.body)))),
  [h('button', { class: 'btn', onclick: () => dlg.close() }, t('close'))]);
}

/**
 * The comments of an object at one of its details ('' = the object as a whole). They stay until a
 * person changes or deletes them. about: what it is about, for the names of the buttons.
 */
export function commentList(path, all, fieldKey, about, mayAdd) {
  const list = all.filter(c => c.field === fieldKey);
  const items = list.map(c => {
    const short = c.body.length > 40 ? `${c.body.slice(0, 40)}…` : c.body;
    return h('li', {}, h('p', { class: 'description' }, c.body),
      h('p', { class: 'muted' }, t('comment.written', { name: authorName(c.author), time: fmtDate(c.created_at) }),
        c.edited_at ? ` · ${t('comment.edited', { name: authorName(c.edited_by), time: fmtDate(c.edited_at) })}` : null),
      c.can_edit || c.versions ? h('div', { class: 'row-actions' },
        c.can_edit ? rowButton(t('edit'), short, () => commentDialog(path, fieldKey, about, c)) : null,
        c.versions ? rowButton(t('comment.versions', { n: c.versions }), short, () => versionsDialog(c).catch(showError)) : null,
        c.can_edit ? rowButton(t('delete'), short, () => confirmDialog(t('comment.delete_title'), t('comment.delete_text'), t('delete'),
          async () => { await del(`/comments/${c.id}`); announce(t('comment.deleted')); app.route(); }), 'danger') : null) : null);
  });
  return [items.length ? h('ul', { class: 'plain comments' }, items) : null,
    mayAdd ? h('button', { type: 'button', class: fieldKey ? 'btn small quiet' : 'btn', onclick: () => commentDialog(path, fieldKey, about) }, t('comment.add'),
      fieldKey ? h('span', { class: 'sr-only' }, ` ${t('comment.to', { about })}`) : null) : null];
}

/**
 * Details of an object as a list: [key, label, content]. Each can have comments of its own.
 * Comments at details that are not shown (any more) follow at the end, so none gets out of sight;
 * elsewhere: details that other parts of the page show, or null when this part must not add any.
 */
export function facts(path, rows, comments, mayAdd, elsewhere = []) {
  const known = ['', ...rows.map(r => r[0]), ...(elsewhere || [])];
  const lost = !elsewhere ? [] : [...new Set(comments.map(c => c.field))].filter(f => !known.includes(f));
  return h('dl', { class: 'facts' }, [...rows, ...lost.map(f => [f, f, null])].flatMap(([key, label, content]) => [h('dt', {}, label),
    h('dd', { class: 'fact' }, h('div', {}, content ?? h('span', { class: 'muted' }, t('empty'))), commentList(path, comments, key, label, mayAdd))]));
}

// ------------------------------------------------------------ responsible

/** Name and ways to reach a contact. */
export const contactInfo = (c) => [h('strong', {}, c.name), c.kind === 'unit' ? ` (${t('contact.unit')})` : null,
  c.email ? [' · ', h('a', { href: `mailto:${c.email}` }, c.email)] : null, c.phone ? [' · ', h('a', { href: `tel:${c.phone.replace(/[^+\d]/g, '')}` }, c.phone)] : null];

/** Who is responsible for a server, a website or an application (own), with where that is set. */
export function responsibleList(duties, own = 'host') {
  const from = (d) => (d.from === 'host' ? t(own === 'host' ? 'duty.from_host' : 'duty.from_server') : d.from === own ? t('duty.from_host') : d.source ? t(`duty.from_${d.from}`, { name: areaName(d.source) }) : t(`duty.from_hidden_${d.from}`));
  return h('dl', { class: 'facts' }, DUTIES.flatMap(k => {
    const l = duties.filter(d => d.duty === k);
    return [h('dt', {}, t(`duty.${k}`)), h('dd', {}, l.length
      ? h('ul', { class: 'plain' }, l.map(d => h('li', {}, d.contact ? contactInfo(d.contact) : t('duty.hidden'), d.from ? h('span', { class: 'muted block' }, from(d)) : null)))
      : h('span', { class: 'muted' }, t('duty.nobody')))];
  }));
}

/** Who is entered at a list or network itself. */
export const assignedList = (entries) => responsibleList(entries.map(e => ({ duty: e.duty, contact: e.contact })));

/** Dialog: who is responsible, set at this object. */
export async function dutiesDialog(path, name, isHost) {
  const [entries, contacts] = await Promise.all([get(`${path}/duties`), get('/contacts')]);
  if (!contacts.length) {
    const dlg = dialog(t('duty.edit_title', { name }), h('p', {}, t('duty.no_contacts')), [
      h('a', { class: 'btn primary', href: '#/contacts', onclick: () => dlg.close() }, t('nav.contacts')), h('button', { class: 'btn', onclick: () => dlg.close() }, t('close'))]);
    return;
  }
  const rows = rowsEditor(t('duty.title'), t('duty.add'), (v) => {
    const duty = h('select', {}, DUTIES.map(d => h('option', { value: d, selected: v?.duty === d }, t(`duty.${d}`))));
    const who = h('select', {}, h('option', { value: '' }, t('choose')), contacts.map(c => h('option', { value: String(c.id), selected: v?.contact_id === c.id }, c.email ? `${c.name} (${c.email})` : c.name)));
    return { fields: [field(t('duty.duty'), duty), field(t('duty.who'), who)], get: () => (who.value ? { duty: duty.value, contact_id: Number(who.value) } : null) };
  }, entries);
  const err = errBox();
  const dlg = dialog(t('duty.edit_title', { name }), [h('p', { class: 'help' }, t(isHost === 'item' ? 'duty.help_item' : isHost ? 'duty.help_host' : 'duty.help_area')), rows.el, err], [
    h('button', { class: 'btn primary', onclick: async () => {
      try { await put(`${path}/duties`, rows.get()); dlg.close(); announce(t('saved')); app.route(); } catch (e) { formError(err, e); }
    } }, t('save')), h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

// ------------------------------------------------------------ roles for this object

/** Section for administrators: who has a role for this object only. */
export async function accessSection(path, name) {
  if (!state.admin) return null;
  const [entries, roles, users, groups] = await Promise.all([get(`${path}/access`), get('/roles'), get('/users'), get('/groups')]);
  const scoped = state.site.permissions.filter(p => p.scoped).map(p => p.key);
  const usable = roles.filter(r => !r.builtin && r.perms.some(p => scoped.includes(p)));
  const userName = (u) => (u.name ? `${u.name} (${u.email})` : u.email);
  const who = (e) => (e.user_id ? userName(users.find(u => u.id === e.user_id)) : t('access.group', { name: groups.find(g => g.id === e.group_id).name }));
  const edit = () => {
    const rows = rowsEditor(t('access.title'), t('access.add'), (v) => {
      const role = h('select', {}, usable.map(r => h('option', { value: String(r.id), selected: v?.role_id === r.id }, roleName(r))));
      const person = h('select', {}, h('option', { value: '' }, t('choose')),
        groups.length ? h('optgroup', { label: t('admin.groups') }, groups.map(g => h('option', { value: `g${g.id}`, selected: v?.group_id === g.id }, g.name))) : null,
        h('optgroup', { label: t('admin.users') }, users.filter(u => u.kind !== 'deleted').map(u => h('option', { value: `u${u.id}`, selected: v?.user_id === u.id }, userName(u)))));
      return { fields: [field(t('access.who'), person), field(t('access.role'), role)], get: () => {
        const id = Number(person.value.slice(1));
        return person.value ? { role_id: Number(role.value), user_id: person.value[0] === 'u' ? id : null, group_id: person.value[0] === 'g' ? id : null } : null;
      } };
    }, entries);
    const err = errBox();
    const dlg = dialog(t('access.edit_title', { name }), [h('p', { class: 'help' }, t('access.help')), rows.el, err], [
      h('button', { class: 'btn primary', onclick: async () => {
        try { await put(`${path}/access`, rows.get()); dlg.close(); announce(t('saved')); app.route(); } catch (e) { formError(err, e); }
      } }, t('save')), h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
  };
  return h('section', { class: 'card' }, h('h2', {}, t('access.title')), h('p', { class: 'help' }, t('access.help')),
    entries.length ? h('ul', {}, entries.map(e => h('li', {}, `${who(e)}: ${roleName(roles.find(r => r.id === e.role_id))}`))) : h('p', { class: 'muted' }, t('access.none')),
    usable.length ? h('button', { type: 'button', class: 'btn', onclick: edit }, t('access.edit')) : h('p', {}, t('access.no_roles'), ' ', h('a', { href: '#/admin/roles' }, t('admin.roles'))));
}
