// Host keys that wait for a decision. Nobody logs in to a server before its key is confirmed.
import { h, announce, dialog, uid } from '../dom.js?v=0.17.0';
import { get, post } from '../api.js?v=0.17.0';
import { t, fmtDate } from '../i18n.js?v=0.17.0';
import { app } from '../state.js?v=0.17.0';
import { page, errBox, formError, table, rowButton } from '../ui.js?v=0.17.0';

/** Question before host keys are confirmed or refused, with all fingerprints. */
export function decideDialog(keys, trust) {
  const err = errBox();
  const changed = keys.filter(k => k.known);
  const title = trust ? 'key.trust_title' : 'key.reject_title';
  const dlg = dialog(t(title, { n: keys.length }), [
    h('p', {}, t(trust ? 'key.trust_text' : 'key.reject_text')),
    trust && changed.length ? h('p', { class: 'notice' }, h('strong', {}, `✕ ${t('key.trust_changed')}`)) : null,
    h('ul', { class: 'plain keys' }, keys.slice(0, 50).map(k => h('li', {}, h('strong', {}, k.host_name), h('span', { class: 'block' }, `${k.key_type} `, h('code', {}, k.fingerprint)),
      k.known ? h('span', { class: 'block muted' }, `${t('key.before')} `, h('code', {}, k.known)) : null))),
    keys.length > 50 ? h('p', { class: 'muted' }, t('import.more', { n: keys.length - 50 })) : null, err], [
    h('button', { class: `btn ${trust && !changed.length ? 'primary' : 'danger'}`, onclick: async () => {
      try {
        await post('/host-keys/decide', { ids: keys.map(k => k.id), trust });
        dlg.close(); announce(t(trust ? 'key.trusted' : 'key.rejected')); app.route();
      } catch (e) { formError(err, e); }
    } }, t(trust ? 'key.trust' : 'key.reject')), h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

export async function keysView() {
  const d = await get('/host-keys');
  const id = uid('keys');
  const chosen = new Set();
  const status = h('p', { role: 'status' });
  const act = (trust) => h('button', { type: 'button', class: trust ? 'btn primary' : 'btn', onclick: () => decideDialog(d.keys.filter(k => chosen.has(k.id)), trust) }, t(trust ? 'key.trust_chosen' : 'key.reject_chosen'));
  const buttons = [act(true), act(false)];
  const boxes = d.keys.map(k => h('input', { type: 'checkbox', 'aria-label': t('host.select', { name: k.host_name }), onchange: (ev) => { if (ev.target.checked) chosen.add(k.id); else chosen.delete(k.id); show(); } }));
  const show = () => { status.textContent = t('key.chosen', { n: chosen.size }); for (const b of buttons) b.disabled = !chosen.size; };
  show();
  const plain = d.keys.filter(k => !k.known); // a changed key is a decision of its own
  page(t('nav.hostkeys'), h('p', { class: 'help' }, t('key.help')),
    d.total ? [h('p', { id }, t(d.total > d.keys.length ? 'key.count_part' : 'key.count', { n: d.total, shown: d.keys.length })),
      h('div', { class: 'actions' }, plain.length ? h('button', { type: 'button', class: 'btn', onclick: () => {
        const all = plain.every(k => chosen.has(k.id));
        d.keys.forEach((k, i) => { if (k.known) return; boxes[i].checked = !all; if (all) chosen.delete(k.id); else chosen.add(k.id); });
        show();
      } }, t('key.select_new')) : null, buttons), status,
      table(id, [t('host.select_head'), t('host.name'), t('key.fingerprint'), t('key.seen'), t('key.note'), t('key.action')], d.keys.map((k, i) => h('tr', {}, h('td', {}, boxes[i]),
        h('th', { scope: 'row' }, h('a', { href: `#/hosts/${k.host_id}` }, k.host_name), k.address === k.host_name ? null : h('span', { class: 'muted block' }, k.address)),
        h('td', {}, `${k.key_type} `, h('code', {}, k.fingerprint)), h('td', {}, fmtDate(k.first_seen)),
        h('td', {}, k.known ? h('span', { class: 'state critical' }, `✕ ${t('key.changed')}`) : null, k.shared ? h('span', { class: 'block' }, t('key.shared', { n: k.shared })) : null, !k.known && !k.shared ? t('key.new') : null),
        h('td', {}, h('div', { class: 'row-actions' }, rowButton(t('key.trust'), k.host_name, () => decideDialog([k], true)), rowButton(t('key.reject'), k.host_name, () => decideDialog([k], false)))))))]
      : h('p', { class: 'muted' }, t('key.none')));
}
