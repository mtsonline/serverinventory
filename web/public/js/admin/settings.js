// Administration: small settings with one form each.
import { h, field, announce } from '../dom.js?v=0.14.0';
import { get, put } from '../api.js?v=0.14.0';
import { t } from '../i18n.js?v=0.14.0';
import { page, errBox, formError } from '../ui.js?v=0.14.0';

/** A number of days. */
const days = (v, min) => h('input', { type: 'number', min: String(min), max: '3650', step: '1', required: true, value: String(v), inputmode: 'numeric' });

/** How long the change log and the list of sent mails are kept. */
export async function retentionView() {
  const ret = await get('/retention');
  const rAudit = days(ret.audit_days, 30), rMail = days(ret.mail_days, 1), rTrash = days(ret.trash_days, 1), rContact = days(ret.contact_days, 0);
  const retErr = errBox();
  const retForm = h('form', { novalidate: true, onsubmit: async (ev) => {
    ev.preventDefault();
    try {
      await put('/retention', { audit_days: Number(rAudit.value), mail_days: Number(rMail.value), trash_days: Number(rTrash.value), contact_days: Number(rContact.value) });
      formError(retErr, null); announce(t('saved'));
    } catch (e) { formError(retErr, e); }
  } }, h('p', { class: 'help' }, t('retention.help')),
    field(t('retention.audit'), rAudit, { required: true, help: t('retention.audit_help') }),
    field(t('retention.mail'), rMail, { required: true }),
    field(t('retention.trash'), rTrash, { required: true, help: t('retention.trash_help') }),
    field(t('retention.contact'), rContact, { required: true, help: t('retention.contact_help') }), retErr, h('button', { class: 'btn primary', type: 'submit' }, t('save')));
  page(t('retention.title'), retForm);
}

/** How long logins last. */
export async function sessionView() {
  const sess = await get('/session-days');
  const sPk = days(sess.passkey_days, 0), sLink = days(sess.link_days, 0);
  const sessErr = errBox();
  const sessForm = h('form', { novalidate: true, onsubmit: async (ev) => {
    ev.preventDefault();
    try { await put('/session-days', { passkey_days: Number(sPk.value), link_days: Number(sLink.value) }); formError(sessErr, null); announce(t('saved')); } catch (e) { formError(sessErr, e); }
  } }, h('p', { class: 'help' }, t('session.help')),
    field(t('session.passkey'), sPk, { required: true }), field(t('session.link'), sLink, { required: true }),
    sessErr, h('button', { class: 'btn primary', type: 'submit' }, t('save')));
  page(t('session.title'), sessForm);
}

/** Default urgency of notifications. */
export async function pushView() {
  const pushU = await get('/push-urgency');
  const puSel = h('select', {}, ['high', 'normal'].map(u => h('option', { value: u, selected: pushU.urgency === u }, t('push.urgency_' + u))));
  const puErr = errBox();
  const puForm = h('form', { novalidate: true, onsubmit: async (ev) => {
    ev.preventDefault();
    try { await put('/push-urgency', { urgency: puSel.value }); formError(puErr, null); announce(t('saved')); } catch (e) { formError(puErr, e); }
  } }, field(t('push.admin_urgency'), puSel, { help: t('push.admin_help') }), puErr, h('button', { class: 'btn primary', type: 'submit' }, t('save')));
  page(t('push.admin_title'), puForm);
}
