// Administration: ways to log in (button texts, OpenID Connect, reverse proxy).
import { h, field, announce } from '../dom.js?v=0.28.0';
import { get, put } from '../api.js?v=0.28.0';
import { t } from '../i18n.js?v=0.28.0';
import { state } from '../state.js?v=0.28.0';
import { page, errBox, formError } from '../ui.js?v=0.28.0';

/** Labels of the login buttons, OpenID Connect and login through a reverse proxy. */
function loginSettingsForm(ls) {
  const text = (v, o = {}) => h('input', { type: 'text', value: v || '', autocomplete: 'off', spellcheck: false, ...o });
  const check = (v) => h('input', { type: 'checkbox', checked: !!v });
  const newSel = (v) => h('select', {}, ['none', 'user'].map(k => h('option', { value: k, selected: v === k }, t('loginset.new_' + k))));
  const matchSel = (v) => h('select', {}, ['email', 'username'].map(k => h('option', { value: k, selected: (v || 'email') === k }, t('loginset.match_' + k))));
  const f = {
    passkey_label_de: text(ls.passkey_label_de, { maxlength: '60', placeholder: t('login.passkey') }),
    passkey_label_en: text(ls.passkey_label_en, { maxlength: '60' }),
    oidc_enabled: check(ls.oidc_enabled),
    oidc_label_de: text(ls.oidc_label_de, { maxlength: '60', placeholder: t('login.oidc') }),
    oidc_label_en: text(ls.oidc_label_en, { maxlength: '60' }),
    oidc_issuer: text(ls.oidc_issuer, { type: 'url', placeholder: 'https://login.example.com/realms/firma' }),
    oidc_client_id: text(ls.oidc_client_id),
    oidc_client_secret: h('input', { type: 'password', autocomplete: 'new-password', disabled: ls.oidc_secret_env }),
    oidc_scopes: text(ls.oidc_scopes),
    oidc_claim_email: text(ls.oidc_claim_email),
    oidc_claim_name: text(ls.oidc_claim_name),
    oidc_trust_email: check(ls.oidc_trust_email),
    oidc_domains: text(ls.oidc_domains, { placeholder: 'example.com' }),
    oidc_new_accounts: newSel(ls.oidc_new_accounts),
    oidc_match: matchSel(ls.oidc_match),
    oidc_claim_username: text(ls.oidc_claim_username),
    oidc_claim_groups: text(ls.oidc_claim_groups, { placeholder: 'groups' }),
    oidc_groups_allowed: h('textarea', { rows: '3', spellcheck: false }, ls.oidc_groups_allowed || ''),
    oidc_single_logout: check(ls.oidc_single_logout),
    proxy_enabled: check(ls.proxy_enabled),
    proxy_header: text(ls.proxy_header),
    proxy_name_header: text(ls.proxy_name_header),
    proxy_email_domain: text(ls.proxy_email_domain, { placeholder: 'example.com' }),
    proxy_trusted: text(ls.proxy_trusted, { placeholder: '127.0.0.1, 172.17.0.0/16' }),
    proxy_match: matchSel(ls.proxy_match),
    proxy_email_header: text(ls.proxy_email_header),
    proxy_new_accounts: newSel(ls.proxy_new_accounts),
  };
  const secretHelp = ls.oidc_secret_env ? t('loginset.secret_env') : ls.oidc_secret_set ? t('loginset.secret_set') : t('loginset.secret_help');
  const err = errBox();
  return h('form', { novalidate: true, onsubmit: async (ev) => {
    ev.preventDefault();
    const body = {};
    for (const [k, el] of Object.entries(f)) body[k] = el.type === 'checkbox' ? el.checked : el.value;
    try {
      await put('/login-settings', body);
      f.oidc_client_secret.value = '';
      state.site = await get('/site');
      formError(err, null); announce(t('saved'));
    } catch (e) { formError(err, e); }
  } }, h('p', { class: 'help' }, t('loginset.help')),
    h('fieldset', {}, h('legend', {}, t('loginset.buttons')),
      field(t('loginset.passkey_de'), f.passkey_label_de, { help: t('loginset.label_help') }), field(t('loginset.passkey_en'), f.passkey_label_en)),
    h('fieldset', {}, h('legend', {}, t('loginset.oidc')),
      field(t('loginset.oidc_enabled'), f.oidc_enabled, { help: t('loginset.oidc_help') }),
      field(t('loginset.oidc_de'), f.oidc_label_de, { help: t('loginset.label_help') }), field(t('loginset.oidc_en'), f.oidc_label_en),
      field(t('loginset.issuer'), f.oidc_issuer, { help: t('loginset.issuer_help') }),
      h('p', { class: 'help' }, t('loginset.redirect'), ' ', h('code', {}, ls.oidc_redirect_uri)),
      field(t('loginset.client_id'), f.oidc_client_id), field(t('loginset.secret'), f.oidc_client_secret, { help: secretHelp }),
      field(t('loginset.scopes'), f.oidc_scopes), field(t('loginset.claim_email'), f.oidc_claim_email), field(t('loginset.claim_name'), f.oidc_claim_name),
      field(t('loginset.claim_username'), f.oidc_claim_username),
      field(t('loginset.oidc_match'), f.oidc_match, { help: t('loginset.match_help') }),
      field(t('loginset.trust_email'), f.oidc_trust_email, { help: t('loginset.trust_email_help') }),
      field(t('loginset.domains'), f.oidc_domains, { help: t('loginset.domains_help') }),
      field(t('loginset.oidc_new'), f.oidc_new_accounts),
      field(t('loginset.claim_groups'), f.oidc_claim_groups, { help: t('loginset.claim_groups_help') }),
      field(t('loginset.groups_allowed'), f.oidc_groups_allowed, { help: t('loginset.groups_allowed_help') }),
      field(t('loginset.single_logout'), f.oidc_single_logout, { help: t('loginset.single_logout_help') }),
      h('p', { class: 'help' }, t('loginset.logout_uri'), ' ', h('code', {}, ls.oidc_logout_uri)),
      h('p', { class: 'help' }, t('loginset.backchannel'), ' ', h('code', {}, ls.oidc_backchannel_uri))),
    h('fieldset', {}, h('legend', {}, t('loginset.proxy')),
      field(t('loginset.proxy_enabled'), f.proxy_enabled, { help: t('loginset.proxy_help') }),
      field(t('loginset.proxy_trusted'), f.proxy_trusted, { help: t('loginset.proxy_trusted_help') }),
      field(t('loginset.proxy_header'), f.proxy_header), field(t('loginset.proxy_match'), f.proxy_match, { help: t('loginset.proxy_match_help') }),
      field(t('loginset.proxy_name_header'), f.proxy_name_header), field(t('loginset.proxy_email_header'), f.proxy_email_header, { help: t('loginset.proxy_email_header_help') }),
      field(t('loginset.proxy_email_domain'), f.proxy_email_domain, { help: t('loginset.proxy_email_domain_help') }),
      field(t('loginset.proxy_new'), f.proxy_new_accounts)),
    err, h('button', { class: 'btn primary', type: 'submit' }, t('save')));
}

export async function loginSettingsView() {
  page(t('loginset.title'), loginSettingsForm(await get('/login-settings')));
}
