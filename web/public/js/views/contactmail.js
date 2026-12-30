// Where the link in a mail to somebody responsible ends: agree to the warnings, or stop them. Needs no account.
import { h } from '../dom.js?v=0.25.0';
import { post } from '../api.js?v=0.25.0';
import { t } from '../i18n.js?v=0.25.0';
import { page, errBox, formError } from '../ui.js?v=0.25.0';
import { LEVELS } from '../warn/common.js?v=0.25.0';

export async function contactMailView(token) {
  let x;
  try { x = await post('/contact-mail/look', { token }); } catch (e) {
    const err = errBox();
    page(t('contactmail.title'), err);
    formError(err, e);
    return;
  }
  show(x, '');
  function show(now, done) {
    const err = errBox();
    const button = (yes, text, cls) => h('button', { type: 'button', class: `btn ${cls}`.trim(), onclick: async () => {
      try { show(await post('/contact-mail', { token, yes }), t(yes ? 'contactmail.agreed' : 'contactmail.stopped')); } catch (e) { formError(err, e); }
    } }, text);
    const what = { name: now.name, email: now.email, level: t(`warn.level_${LEVELS[now.level]}`) };
    page(t('contactmail.title'), done ? h('p', { role: 'status', class: 'success' }, done) : null,
      now.state === 'off' ? h('p', {}, t('contactmail.off', what)) : h('p', {}, t(`contactmail.${now.state}`, what)), now.state === 'ask' ? h('p', {}, t('contactmail.later')) : null, err,
      now.state === 'ask' ? h('div', { class: 'actions' }, button(true, t('contactmail.yes'), 'primary'), button(false, t('contactmail.no'), '')) : null,
      now.state === 'on' ? h('p', {}, button(false, t('contactmail.stop'), 'primary')) : null);
  }
}
