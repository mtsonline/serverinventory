// Administration: groups and their roles.
import { h, field, announce, dialog, uid } from '../dom.js?v=0.19.1';
import { get, post, put, del } from '../api.js?v=0.19.1';
import { t } from '../i18n.js?v=0.19.1';
import { app } from '../state.js?v=0.19.1';
import { page, errBox, formError, confirmDialog, table, rowButton, filterRows, roleName } from '../ui.js?v=0.19.1';
import { roleBoxes, roleFieldset } from './rolepick.js?v=0.19.1';

/** Dialog to add (g missing) or change a group. */
function groupDialog(g, roles) {
  const name = h('input', { type: 'text', maxlength: '200', value: g?.name || '', readonly: !!g?.synced });
  const boxes = roleBoxes(roles, g?.roles);
  const err = errBox();
  const dlg = dialog(g ? t('admin.group_edit', { name: g.name }) : t('admin.group_new'), [
    field(t('admin.group_name'), name, { required: true, help: g?.synced ? t(`synced.${g.source}_help`) : undefined }), roleFieldset(roles, boxes), err], [
    h('button', { class: 'btn primary', onclick: async () => {
      const body = { name: name.value, roles: boxes.filter(b => b.checked).map(b => Number(b.value)) };
      try { if (g) await put(`/groups/${g.id}`, body); else await post('/groups', body); dlg.close(); announce(t('saved')); app.route(); } catch (e) { formError(err, e); }
    } }, t('save')), h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

export async function groupsView() {
  const [groups, roles] = await Promise.all([get('/groups'), get('/roles')]);
  const cap = uid('cap');
  const label = (g) => (g.synced ? `${g.name} (${t('synced.' + g.source)})` : g.name);
  const tbl = groups.length ? table(cap, [t('admin.group_name'), t('admin.members'), t('admin.roles'), t('actions')],
    groups.map(g => h('tr', { dataset: { q: g.name.toLowerCase() } }, h('th', { scope: 'row' }, label(g)), h('td', {}, String(g.members)),
      h('td', {}, g.roles.map(id => roles.find(r => r.id === id)).filter(Boolean).map(roleName).join(', ')),
      h('td', {}, h('div', { class: 'row-actions' }, rowButton(t('edit'), g.name, () => groupDialog(g, roles)),
        g.synced ? null : rowButton(t('delete'), g.name, () => confirmDialog(t('admin.group_delete_title'), t('admin.group_delete_text', { name: g.name }), t('delete'),
          async () => { await del(`/groups/${g.id}`); announce(t('admin.group_deleted')); app.route(); }), 'danger')))))) : null;
  page(t('admin.groups'), h('p', { class: 'help', id: cap }, t('admin.groups_help')),
    h('p', {}, h('button', { class: 'btn primary', onclick: () => groupDialog(null, roles) }, t('admin.group_new'))),
    tbl ? filterRows(t('filter.groups'), tbl) : h('p', { class: 'muted' }, t('admin.no_groups')), tbl);
}
