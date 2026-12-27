// Shared by the pages of the inventory: rights, links, tags, editing in rows.
import { h, field } from '../dom.js?v=0.2.0';
import { t } from '../i18n.js?v=0.2.0';
import { state } from '../state.js?v=0.2.0';

export const VIEW = 'inventory.view', EDIT = 'inventory.edit', CONTACTS = 'inventory.contacts.read', CONTACTS_EDIT = 'inventory.contacts.edit';

/** The person has the permission for everything. */
export const can = (perm) => state.perms.includes(perm);
/** The person has it for everything or for a part (a network, list or server). */
export const canSomewhere = (perm) => can(perm) || state.scoped.includes(perm);

/** The person may choose from all contacts. */
export const seesContacts = () => can(CONTACTS) || can(CONTACTS_EDIT);

/** "Office (10.1.0.0/16)" */
export const areaName = (a) => (a.cidr ? `${a.name} (${a.cidr})` : a.name);

/** Address of the list of servers with a filter. */
export function hostsHref(filter = {}) {
  const q = new URLSearchParams(Object.entries(filter).filter(([, v]) => v !== '' && v !== undefined && v !== null).map(([k, v]) => [k, String(v)]));
  return `#/hosts${q.size ? `?${q}` : ''}`;
}

/** Links with commas between them. */
export const joined = (links) => links.flatMap((l, i) => (i ? [', ', l] : [l]));
export const tagLinks = (tags) => (tags.length ? h('ul', { class: 'tags' }, tags.map(x => h('li', {}, h('a', { href: hostsHref({ tag: x }) }, x)))) : null);

/** "php, prod" -> ['php', 'prod'] */
export const parseTags = (s) => s.split(',').map(x => x.trim()).filter(Boolean);

/** Check boxes for a set of lists; lists that may not be changed are shown but locked. */
export function listBoxes(lists, have, legend) {
  const boxes = lists.map(l => h('input', { type: 'checkbox', value: String(l.id), checked: have.includes(l.id), disabled: !l.can_edit }));
  return { boxes, el: lists.length ? h('fieldset', { class: 'choices' }, h('legend', {}, legend), lists.map((l, i) => field(l.name, boxes[i]))) : null,
    ids: () => boxes.filter(b => b.checked).map(b => Number(b.value)) };
}

/**
 * Rows of fields that can be added and removed. row(value) returns {fields, get}; get() gives the value
 * of the row, or null while it is empty.
 */
export function rowsEditor(legend, addLabel, row, values) {
  const rows = [];
  const list = h('ul', { class: 'plain rows' });
  const add = h('button', { type: 'button', class: 'btn', onclick: () => put(null).querySelector('select, input').focus() }, addLabel);
  function put(value) {
    const r = row(value);
    const li = h('li', {}, r.fields, h('button', { type: 'button', class: 'btn small', onclick: () => {
      rows.splice(rows.indexOf(r), 1); li.remove(); add.focus();
    } }, t('remove')));
    rows.push(r); list.append(li);
    return li;
  }
  values.forEach(put);
  return { el: h('fieldset', {}, h('legend', {}, legend), list, add), get: () => rows.map(r => r.get()).filter(Boolean) };
}
