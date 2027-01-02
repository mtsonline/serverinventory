// Administration: small settings with one form each.
import { h, field } from '../dom.js?v=0.28.3';
import { get, put } from '../api.js?v=0.28.3';
import { t } from '../i18n.js?v=0.28.3';
import { refreshMe } from '../state.js?v=0.28.3';
import { page, settingsForm } from '../ui.js?v=0.28.3';

/** A number of days. */
const days = (v, min) => h('input', { type: 'number', min: String(min), max: '3650', step: '1', required: true, value: String(v), inputmode: 'numeric' });

/** The menu has the page or not. It is saved: when this fails, the menu is right with the next start. */
const menuAgain = () => refreshMe().catch(() => {});

/** How long the change log and the list of sent mails are kept. */
export async function retentionView() {
  const ret = await get('/retention');
  const rAudit = days(ret.audit_days, 30), rMail = days(ret.mail_days, 1), rTrash = days(ret.trash_days, 1), rContact = days(ret.contact_days, 0);
  page(t('retention.title'), settingsForm([h('p', { class: 'help' }, t('retention.help')),
    field(t('retention.audit'), rAudit, { required: true, help: t('retention.audit_help') }),
    field(t('retention.mail'), rMail, { required: true }),
    field(t('retention.trash'), rTrash, { required: true, help: t('retention.trash_help') }),
    field(t('retention.contact'), rContact, { required: true, help: t('retention.contact_help') })],
  () => put('/retention', { audit_days: Number(rAudit.value), mail_days: Number(rMail.value), trash_days: Number(rTrash.value), contact_days: Number(rContact.value) })));
}

/** How long logins last. */
export async function sessionView() {
  const sess = await get('/session-days');
  const sPk = days(sess.passkey_days, 0), sLink = days(sess.link_days, 0);
  page(t('session.title'), settingsForm([h('p', { class: 'help' }, t('session.help')),
    field(t('session.passkey'), sPk, { required: true }), field(t('session.link'), sLink, { required: true })],
  () => put('/session-days', { passkey_days: Number(sPk.value), link_days: Number(sLink.value) })));
}

/** Default urgency of notifications. */
export async function pushView() {
  const pushU = await get('/push-urgency');
  const puSel = h('select', {}, ['high', 'normal'].map(u => h('option', { value: u, selected: pushU.urgency === u }, t('push.urgency_' + u))));
  page(t('push.admin_title'), settingsForm(field(t('push.admin_urgency'), puSel, { help: t('push.admin_help') }), () => put('/push-urgency', { urgency: puSel.value })));
}

/** Whether the data protection overview is used as the records of processing activities, and who answers for them. */
export async function privacySettingsView() {
  const s = await get('/privacy/settings');
  const on = h('input', { type: 'checkbox', checked: s.on });
  const parts = ['controller', 'joint', 'representative', 'officer'].map(k => {
    const c = h('textarea', { rows: '3', maxlength: '1000' });
    c.value = s[k];
    return { k, c, el: field(t(`register.${k}`), c, { help: t(`register.${k}_help`) }) };
  });
  const link = h('p', { hidden: !s.on }, h('a', { href: '#/register' }, t('register.open')));
  page(t('nav.privacy'), settingsForm([h('p', { class: 'help' }, t('register.settings_help')), field(t('register.on'), on, { help: t('register.on_help') }),
  h('h2', {}, t('register.who')), h('p', { class: 'help' }, t('register.who_help')), parts.map(p => p.el)], async () => {
    const now = on.checked;
    await put('/privacy/settings', { on: now, ...Object.fromEntries(parts.map(p => [p.k, p.c.value])) });
    link.hidden = !now;
    await menuAgain();
  }), link);
}

/** Whether the app looks after backups at all. */
export async function backupSettingsView() {
  const s = await get('/backups/settings');
  const on = h('input', { type: 'checkbox', checked: s.on });
  const links = h('ul', { class: 'plain', hidden: !s.on }, h('li', {}, h('a', { href: '#/backup-places' }, t('backup.places_all'))), h('li', {}, h('a', { href: '#/modules' }, t('credential.sudo_link'))));
  page(t('backup.settings_title'), settingsForm([h('p', { class: 'help' }, t('backup.settings_help')), field(t('backup.use'), on, { help: t('backup.use_help') }),
  h('p', {}, t('backup.how'))], async () => {
    const now = on.checked;
    await put('/backups/settings', { on: now });
    links.hidden = !now;
    await menuAgain();
  }), links);
}
