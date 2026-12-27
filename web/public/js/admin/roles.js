// Administration: roles and their permissions.
import { h, field, announce, dialog, uid } from '../dom.js?v=0.14.0';
import { get, post, put, del } from '../api.js?v=0.14.0';
import { t, tx } from '../i18n.js?v=0.14.0';
import { state, app } from '../state.js?v=0.14.0';
import { page, errBox, formError, confirmDialog, table, rowButton, roleName, permLabel } from '../ui.js?v=0.14.0';

/** What a role for data protection needs: the overview and who is responsible, nothing technical. */
const PRIVACY = ['privacy.view', 'privacy.edit', 'inventory.contacts.read'];

/** Dialog to add (r missing) or change a role; start: name and permissions to begin a new one with. */
function roleDialog(r, start) {
  const name = h('input', { type: 'text', maxlength: '100', value: (r || start)?.name || '', disabled: !!r?.builtin });
  const perms = state.site.permissions;
  const boxes = perms.map(p => h('input', { type: 'checkbox', value: p.key, checked: (r || start)?.perms.includes(p.key), disabled: r?.builtin === 'admin' }));
  const err = errBox();
  const dlg = dialog(r ? t('roles.edit_title', { name: roleName(r) }) : t('roles.new'), [
    r?.builtin ? h('p', {}, t('roles.builtin_help', { name: roleName(r) })) : field(t('roles.name'), name, { required: true }),
    h('fieldset', {}, h('legend', {}, t('roles.perms')), perms.map((p, i) => field(tx(p.label), boxes[i]))), err], [
    h('button', { class: 'btn primary', onclick: async () => {
      const body = { name: name.value, perms: boxes.filter(b => b.checked).map(b => b.value) };
      try { if (r) await put(`/roles/${r.id}`, body); else await post('/roles', body); dlg.close(); announce(t('saved')); app.route(); } catch (e) { formError(err, e); }
    } }, t('save')), h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

export async function rolesView() {
  const roles = await get('/roles');
  const cap = uid('cap');
  page(t('admin.roles'), h('p', { class: 'help', id: cap }, t('roles.admin_help')),
    h('p', {}, h('button', { class: 'btn primary', onclick: () => roleDialog(null) }, t('roles.new')), ' ',
      roles.some(r => !r.builtin && r.perms.includes('privacy.view')) ? null : h('button', { class: 'btn', onclick: () => roleDialog(null, { name: t('nav.privacy'), perms: PRIVACY }) }, t('roles.new_privacy'))),
    table(cap, [t('roles.name'), t('roles.perms'), t('admin.members'), t('actions')], roles.map(r => h('tr', {}, h('th', { scope: 'row' }, roleName(r)),
      h('td', {}, r.perms.map(permLabel).join(', ') || t('roles.no_perms')), h('td', {}, r.builtin === 'everyone' ? t('roles.everyone_members') : String(r.members)),
      h('td', {}, h('div', { class: 'row-actions' }, rowButton(t('edit'), roleName(r), () => roleDialog(r)),
        r.builtin ? null : rowButton(t('delete'), r.name, () => confirmDialog(t('roles.delete_title'), t('roles.delete_text', { name: r.name }), t('delete'),
          async () => { await del(`/roles/${r.id}`); announce(t('roles.deleted')); app.route(); }), 'danger')))))));
}
