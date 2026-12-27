// Administration: texts of the mails.
import { h, field, announce, dialog, uid } from '../dom.js?v=0.14.0';
import { get, put, del } from '../api.js?v=0.14.0';
import { t } from '../i18n.js?v=0.14.0';
import { app } from '../state.js?v=0.14.0';
import { page, errBox, formError, confirmDialog, table, rowButton } from '../ui.js?v=0.14.0';

const langName = (l) => (l === 'en' ? 'English' : 'Deutsch');
const mailName = (m) => `${t('mailtpl.' + m.key)} (${langName(m.lang)})`;
const mailDialog = (m) => {
  const subject = h('input', { type: 'text', maxlength: '200', value: m.text.subject, lang: m.lang, spellcheck: true });
  const body = h('textarea', { rows: '12', maxlength: '5000', lang: m.lang, spellcheck: true }, m.text.body);
  const vars = m.vars.map(v => `{{${v}}} ${t('mailtpl.var.' + v)}`).join(', ');
  const err = errBox();
  // insert a placeholder where the cursor was last (subject or text)
  let target = body;
  subject.addEventListener('focus', () => { target = subject; });
  body.addEventListener('focus', () => { target = body; });
  const varSel = h('select', {}, m.vars.map(v => h('option', { value: v }, `{{${v}}} ${t('mailtpl.var.' + v)}`)));
  const insert = h('button', { type: 'button', class: 'btn', onclick: () => {
    const text = `{{${varSel.value}}}`;
    target.setRangeText(text, target.selectionStart ?? target.value.length, target.selectionEnd ?? target.value.length, 'end');
    target.focus();
    announce(t('mailtpl.inserted', { v: text, field: t(target === subject ? 'mailtpl.subject' : 'mailtpl.body') }));
  } }, t('mailtpl.insert'));
  const dlg = dialog(t('mailtpl.edit_title', { name: mailName(m) }), [
    h('p', { class: 'help' }, t('mailtpl.help')),
    field(t('mailtpl.subject'), subject, { required: true }),
    field(t('mailtpl.body'), body, { required: true, help: t('mailtpl.vars', { vars }) }),
    h('div', { class: 'inline-fields' }, field(t('mailtpl.var_choose'), varSel, { help: t('mailtpl.insert_help') }), h('p', {}, insert)), err], [
    h('button', { class: 'btn primary', onclick: async () => {
      try { await put(`/mail-templates/${m.key}/${m.lang}`, { subject: subject.value, body: body.value }); dlg.close(); announce(t('saved')); app.route(); } catch (e) { formError(err, e); }
    } }, t('save')),
    h('button', { class: 'btn', onclick: () => { subject.value = m.default.subject; body.value = m.default.body; announce(t('mailtpl.default_filled')); } }, t('mailtpl.fill_default')),
    h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
};

export async function mailView() {
  const mails = await get('/mail-templates');
  const cap = uid('cap');
  page(t('mailtpl.title'), h('p', { class: 'help', id: cap }, t('mailtpl.intro')),
    table(cap, [t('mailtpl.mail'), t('mailtpl.subject'), t('mailtpl.state'), t('actions')], mails.map(m => h('tr', {}, h('th', { scope: 'row' }, mailName(m)), h('td', {}, m.text.subject),
      h('td', {}, m.custom ? t('mailtpl.custom') : t('mailtpl.builtin')),
      h('td', {}, h('div', { class: 'row-actions' }, rowButton(t('edit'), mailName(m), () => mailDialog(m)),
        m.custom ? rowButton(t('mailtpl.reset'), mailName(m), () => confirmDialog(t('mailtpl.reset_title'), t('mailtpl.reset_text', { name: mailName(m) }), t('mailtpl.reset'),
          async () => { await del(`/mail-templates/${m.key}/${m.lang}`); announce(t('mailtpl.reset_done')); app.route(); }), 'danger') : null))))));
}
