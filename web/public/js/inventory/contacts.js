// People and units that are responsible for servers. They need no account.
import { h, field, announce, dialog, uid } from '../dom.js?v=0.24.0';
import { get, post, put, del } from '../api.js?v=0.24.0';
import { t } from '../i18n.js?v=0.24.0';
import { app } from '../state.js?v=0.24.0';
import { page, errBox, formError, confirmDialog, table, rowButton, filterRows } from '../ui.js?v=0.24.0';
import { CONTACTS_EDIT, can, hostsHref } from './common.js?v=0.24.0';

/** Dialog to add (c missing) or change a contact. */
function contactDialog(c) {
  const kind = h('select', {}, ['person', 'unit'].map(k => h('option', { value: k, selected: c?.kind === k }, t(`contact.${k}`))));
  const name = h('input', { type: 'text', maxlength: '200', value: c?.name || '', autocomplete: 'off' });
  const email = h('input', { type: 'email', maxlength: '320', value: c?.email || '', autocomplete: 'off' });
  const phone = h('input', { type: 'text', inputmode: 'tel', maxlength: '50', value: c?.phone || '', autocomplete: 'off' });
  const note = h('textarea', { rows: '3', maxlength: '2000' });
  note.value = c?.note || '';
  const err = errBox();
  const dlg = dialog(c ? t('area.edit_title', { name: c.name }) : t('contact.new'), [field(t('contact.kind'), kind), field(t('area.name'), name, { required: true }), field(t('contact.email'), email),
    field(t('contact.phone'), phone), field(t('contact.note'), note), err], [
    h('button', { class: 'btn primary', onclick: async () => {
      const body = { kind: kind.value, name: name.value, email: email.value.trim(), phone: phone.value, note: note.value };
      try { if (c) await put(`/contacts/${c.id}`, body); else await post('/contacts', body); dlg.close(); announce(t('saved')); app.route(); } catch (e) { formError(err, e); }
    } }, t('save')), h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

/** A contact in use is only deleted after a decision who takes over. */
function deleteDialog(c, contacts) {
  const done = async (query) => { await del(`/contacts/${c.id}${query}`); announce(t('contact.deleted')); app.route(); };
  if (!c.used) return confirmDialog(t('contact.delete_title'), t('contact.delete_text', { name: c.name }), t('delete'), () => done(''));
  const to = h('select', {}, h('option', { value: '' }, t('choose')), h('option', { value: 'none' }, t('contact.replace_none')),
    contacts.filter(x => x.id !== c.id).map(x => h('option', { value: String(x.id) }, x.email ? `${x.name} (${x.email})` : x.name)));
  const err = errBox();
  const dlg = dialog(t('contact.delete_title'), [h('p', {}, t('contact.delete_used', { name: c.name, n: c.used })), field(t('contact.replace'), to, { required: true }), err], [
    h('button', { class: 'btn danger', onclick: async () => {
      if (!to.value) { err.textContent = t('contact.replace_missing'); err.hidden = false; return; }
      try { await done(`?replace=${to.value}`); dlg.close(); } catch (e) { formError(err, e); }
    } }, t('delete')), h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
  return dlg;
}

export async function contactsView() {
  const contacts = await get('/contacts');
  const edit = can(CONTACTS_EDIT);
  const cap = uid('cap');
  const tbl = table(cap, [t('area.name'), t('contact.kind'), t('contact.email'), t('contact.phone'), t('contact.note'), t('contact.used'), ...(edit ? [t('actions')] : [])],
    contacts.map(c => h('tr', { dataset: { q: `${c.name} ${c.email} ${c.phone} ${c.note}`.toLowerCase() } }, h('th', { scope: 'row' }, c.name), h('td', {}, t(`contact.${c.kind}`)),
      h('td', {}, c.email ? h('a', { href: `mailto:${c.email}` }, c.email) : t('empty')), h('td', {}, c.phone || t('empty')), h('td', { class: 'description' }, c.note),
      h('td', {}, c.used ? h('a', { href: hostsHref({ contact: c.id }) }, t('contact.show_hosts'), h('span', { class: 'sr-only' }, ` ${t('area.hosts_of', { name: c.name })}`)) : t('contact.unused')),
      edit ? h('td', {}, h('div', { class: 'row-actions' }, rowButton(t('edit'), c.name, () => contactDialog(c)), rowButton(t('delete'), c.name, () => deleteDialog(c, contacts), 'danger'))) : null)));
  page(t('nav.contacts'), h('p', { class: 'help', id: cap }, t('contact.help')),
    edit ? h('p', {}, h('button', { type: 'button', class: 'btn primary', onclick: () => contactDialog(null) }, t('contact.new'))) : null,
    contacts.length ? [filterRows(t('contact.filter'), tbl), tbl] : h('p', { class: 'muted' }, t('contact.none')));
}
