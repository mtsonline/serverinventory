// Shared by the pages of the inventory: rights, links, tags, editing in rows.
import { h, field, announce } from '../dom.js?v=0.28.1';
import { t } from '../i18n.js?v=0.28.1';
import { state } from '../state.js?v=0.28.1';

export const VIEW = 'inventory.view', EDIT = 'inventory.edit', CONTACTS = 'inventory.contacts.read', CONTACTS_EDIT = 'inventory.contacts.edit', CONTACT_MAIL = 'warnings.duty';

/** The person has the permission for everything. who: somebody else, when an admin looks at what they see. */
export const can = (perm, who = state) => who.perms.includes(perm);
/** The person has it for everything or for a part (a network, list or server). */
export const canSomewhere = (perm, who = state) => can(perm, who) || who.scoped.includes(perm);

/** The person may choose from all contacts. */
export const seesContacts = (who) => can(CONTACTS, who) || can(CONTACTS_EDIT, who);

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
 * of the row, or null while it is empty. ordered: rows can be moved up and down.
 */
export function rowsEditor(legend, addLabel, row, values, { ordered } = {}) {
  const rows = [];
  const list = h(ordered ? 'ol' : 'ul', { class: ordered ? 'rows' : 'plain rows' });
  const add = h('button', { type: 'button', class: 'btn', onclick: () => put(null).querySelector('select, input').focus() }, addLabel);
  function put(value) {
    const r = row(value);
    const move = (by) => {
      const i = rows.indexOf(r), to = i + by;
      if (to < 0 || to >= rows.length) return;
      rows.splice(i, 1); rows.splice(to, 0, r);
      if (by < 0) li.previousElementSibling.before(li); else li.nextElementSibling.after(li);
      announce(t('row.moved', { n: to + 1 }));
    };
    const mover = (by, key) => h('button', { type: 'button', class: 'btn small', onclick: (ev) => { move(by); ev.target.focus(); } }, t(key));
    const li = h('li', {}, r.fields, ordered ? [mover(-1, 'row.up'), ' ', mover(1, 'row.down'), ' '] : null, h('button', { type: 'button', class: 'btn small', onclick: () => {
      rows.splice(rows.indexOf(r), 1); li.remove(); add.focus();
    } }, t('remove')));
    rows.push(r); list.append(li);
    return li;
  }
  values.forEach(put);
  return { el: h('fieldset', {}, h('legend', {}, legend), list, add), get: () => rows.map(r => r.get()).filter(Boolean) };
}

/**
 * A card on the page of a server that is drawn again after a check. load: gets what it shows, draw(box, d): fills
 * the card. null without the right to see it.
 */
export async function liveCard(load, draw) {
  const d = await load().catch(e => { if (e.status === 403 || e.status === 404) return null; throw e; });
  if (!d) return null;
  const box = h('section', { class: 'card' });
  draw(box, d);
  return Object.assign(box, { refresh: async () => {
    if (box.contains(document.activeElement)) return;
    try { draw(box, await load()); } catch { /* what is shown stays; the next look asks again */ }
  } });
}
