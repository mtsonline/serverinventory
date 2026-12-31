// Administration: one page per area, each loads only what it shows.
import { h } from '../dom.js?v=0.28.2';
import { t } from '../i18n.js?v=0.28.2';
import { state } from '../state.js?v=0.28.2';
import { page, onLogin } from '../ui.js?v=0.28.2';
import { usersView } from './users.js?v=0.28.2';
import { groupsView } from './groups.js?v=0.28.2';
import { rolesView } from './roles.js?v=0.28.2';
import { loginSettingsView } from './login.js?v=0.28.2';
import { directoryView } from './directory.js?v=0.28.2';
import { scimView } from './scim.js?v=0.28.2';
import { brandingView } from './branding.js?v=0.28.2';
import { presetsView } from './presets.js?v=0.28.2';
import { mailView } from './mail.js?v=0.28.2';
import { privacySettingsView, backupSettingsView, retentionView, sessionView, pushView } from './settings.js?v=0.28.2';
import { auditView } from './audit.js?v=0.28.2';

/** The areas in the order of the menu; perm: who may open it (administrators may open all). */
const PAGES = [
  { id: 'users', title: 'admin.users', view: usersView, perm: 'core.admin' },
  { id: 'groups', title: 'admin.groups', view: groupsView, perm: 'core.admin' },
  { id: 'roles', title: 'admin.roles', view: rolesView, perm: 'core.admin' },
  { id: 'presets', title: 'preset.title', view: presetsView, perm: 'core.admin' },
  { id: 'login', title: 'loginset.title', view: loginSettingsView, perm: 'core.admin' },
  { id: 'directory', title: 'directory.title', view: directoryView, perm: 'core.admin' },
  { id: 'scim', title: 'scim.title', view: scimView, perm: 'core.admin' },
  { id: 'session', title: 'session.title', view: sessionView, perm: 'core.admin' },
  { id: 'branding', title: 'brand.title', view: brandingView, perm: 'core.admin' },
  { id: 'mail', title: 'mailtpl.title', view: mailView, perm: 'core.admin' },
  { id: 'push', title: 'push.admin_title', view: pushView, perm: 'core.admin' },
  { id: 'retention', title: 'retention.title', view: retentionView, perm: 'core.admin' },
  { id: 'privacy', title: 'nav.privacy', view: privacySettingsView, perm: 'core.admin' },
  { id: 'backups', title: 'backup.settings_title', view: backupSettingsView, perm: 'core.admin' },
  { id: 'audit', title: 'audit.title', view: auditView, perm: 'core.audit.read' },
];

/** The areas the logged-in person may open. */
export const adminPages = () => PAGES.filter(p => state.admin || state.perms.includes(p.perm));

/** One area (part: a page in it), or without an id the overview of all areas. */
export function adminView(id, part) {
  if (!state.me) return onLogin.view();
  const pages = adminPages();
  if (id) {
    const p = PAGES.find(x => x.id === id);
    if (!p) return page(t('notfound.title'), h('p', {}, t('notfound.text')));
    if (pages.includes(p)) return p.view(part);
  } else if (pages.length) {
    return page(t('admin.title'), h('ul', { class: 'cards' }, pages.map(p => h('li', {}, h('a', { href: `#/admin/${p.id}` }, t(p.title)), h('p', { class: 'muted' }, t(`admin.about.${p.id}`))))));
  }
  return page(t('error.title'), h('p', { role: 'alert' }, t('err.forbidden')));
}
