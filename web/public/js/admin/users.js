// Administration: accounts.
import { h, field, announce, dialog, uid } from '../dom.js?v=0.14.0';
import { get, post, put } from '../api.js?v=0.14.0';
import { t, errText } from '../i18n.js?v=0.14.0';
import { app } from '../state.js?v=0.14.0';
import { page, errBox, formError, table, rowButton, filterRows } from '../ui.js?v=0.14.0';
import { roleBoxes, roleFieldset } from './rolepick.js?v=0.14.0';

const welcomeOpen = (u) => u.kind !== 'deleted' && !u.confirmed && !u.disabled;
/** Dialog to add (u missing) or change an account. */
function userDialog(u, groups, roles) {
  const email = h('input', { type: 'email', value: u?.email || '', disabled: !!u, autocomplete: 'off' });
  const name = h('input', { type: 'text', value: u?.name || '' });
  const uname = h('input', { type: 'text', value: u?.username || '', maxlength: '100', autocomplete: 'off', spellcheck: false });
  const lng = h('select', {}, ['de', 'en'].map(l => h('option', { value: l, selected: (u?.lang || 'de') === l }, l === 'de' ? 'Deutsch' : 'English')));
  const dis = h('input', { type: 'checkbox', checked: !!u?.disabled });
  const gb = groups.map(g => h('input', { type: 'checkbox', value: String(g.id), checked: u?.groups.includes(g.id), disabled: g.synced }));
  const pb = roleBoxes(roles, u?.roles);
  const err = errBox();
  const dlg = dialog(u ? t('admin.user_edit', { email: u.email }) : t('admin.user_new'), [
    field(t('login.email'), email, { required: true, help: u ? undefined : t('admin.welcome_help') }), field(t('profile.name'), name),
    field(t('admin.username'), uname, { help: t('admin.username_help') }), field(t('profile.lang'), lng),
    u ? field(t('admin.disabled'), dis, { help: t('admin.disabled_help') }) : null,
    groups.length ? h('fieldset', {}, h('legend', {}, t('admin.groups')), groups.some(g => g.synced) ? h('p', { class: 'help' }, t('synced.groups_help')) : null,
      groups.map((g, i) => field(g.synced ? `${g.name} (${t('synced.' + g.source)})` : g.name, gb[i]))) : null,
    roleFieldset(roles, pb), err], [
    h('button', { class: 'btn primary', onclick: async () => {
      const body = { email: email.value.trim(), name: name.value, username: uname.value.trim(), lang: lng.value, disabled: dis.checked,
        groups: gb.filter(b => b.checked && !b.disabled).map(b => Number(b.value)), roles: pb.filter(b => b.checked).map(b => Number(b.value)) };
      try { if (u) await put(`/users/${u.id}`, body); else await post('/users', body); dlg.close(); announce(u ? t('saved') : t('admin.welcome_sent', { email: body.email })); app.route(); } catch (e) { formError(err, e); }
    } }, t('save')), h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

export async function usersView() {
  const [users, groups, roles] = await Promise.all([get('/users'), get('/groups'), get('/roles')]);
  const cap = uid('cap');
  const status = (u) => (u.kind === 'deleted' ? t('admin.kind.deleted') : u.disabled ? t('admin.is_disabled') : welcomeOpen(u) ? t('admin.unconfirmed') : t('admin.active'));
  const welcome = async (ev, u) => {
    const btn = ev.currentTarget;
    try { await post(`/users/${u.id}/welcome`); announce(t('admin.welcome_sent', { email: u.email })); } catch (e) { announce(errText(e)); }
    btn.focus();
  };
  const tbl = table(cap, [t('login.email'), t('profile.name'), t('admin.state'), t('admin.groups'), t('actions')],
    users.map(u => h('tr', { dataset: { q: `${u.email} ${u.name} ${u.username || ''}`.toLowerCase() } },
      h('th', { scope: 'row' }, u.email), h('td', {}, u.name, u.username ? h('span', { class: 'muted block' }, t('admin.username_is', { name: u.username })) : null), h('td', {}, status(u)),
      h('td', {}, u.groups.map(id => groups.find(g => g.id === id)?.name).filter(Boolean).join(', ')),
      h('td', {}, h('div', { class: 'row-actions' }, u.kind === 'deleted' ? null : rowButton(t('edit'), u.email, () => userDialog(u, groups, roles)),
        welcomeOpen(u) ? rowButton(t('admin.welcome_again'), u.email, (ev) => welcome(ev, u)) : null)))));
  page(t('admin.users'), h('p', { class: 'help', id: cap }, t('admin.users_help')),
    h('p', {}, h('button', { class: 'btn primary', onclick: () => userDialog(null, groups, roles) }, t('admin.user_new'))),
    filterRows(t('filter.users'), tbl), tbl);
}
