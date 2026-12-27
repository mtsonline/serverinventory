// Administration: name, colours and logo.
import { h, field, announce } from '../dom.js?v=0.11.0';
import { put, del, ApiError } from '../api.js?v=0.11.0';
import { t } from '../i18n.js?v=0.11.0';
import { state, app, reloadBrand } from '../state.js?v=0.11.0';
import { page, errBox, formError, confirmDialog } from '../ui.js?v=0.11.0';

export function brandingView() {
  const brand = state.site.brand || {};
  const bName = h('input', { type: 'text', maxlength: '60', value: brand.name || '', placeholder: 'Serverinventar', autocomplete: 'off' });
  const colorIn = (v) => h('input', { type: 'text', value: v || '', placeholder: '#2f2a8f', pattern: '#[0-9a-fA-F]{6}', maxlength: '7', autocomplete: 'off', spellcheck: false });
  const bAccent = colorIn(brand.accent), bDark = colorIn(brand.accent_dark);
  bDark.placeholder = '#a9a3ff';
  const brandErr = errBox();
  const brandForm = h('form', { novalidate: true, onsubmit: async (ev) => {
    ev.preventDefault();
    try {
      await put('/branding', { name: bName.value, accent: bAccent.value, accent_dark: bDark.value });
      formError(brandErr, null); await reloadBrand(); announce(t('saved'));
    } catch (e) { formError(brandErr, e); }
  } }, h('p', { class: 'help' }, t('brand.help')),
    field(t('brand.name'), bName, { help: t('brand.name_help') }),
    field(t('brand.accent'), bAccent, { help: t('brand.accent_help') }),
    field(t('brand.accent_dark'), bDark, { help: t('brand.accent_dark_help') }),
    brandErr, h('button', { class: 'btn primary', type: 'submit' }, t('save')));
  const logoFile = h('input', { type: 'file', accept: 'image/png,image/jpeg' });
  const logoErr = errBox();
  const logoForm = h('form', { novalidate: true, onsubmit: async (ev) => {
    ev.preventDefault();
    const f = logoFile.files[0];
    if (!f) { formError(logoErr, new ApiError(400, 'bad_request', 'err.logo_format')); return; }
    try {
      const data = await new Promise((res, rej) => { const r = new FileReader(); r.onload = () => res(String(r.result).split(',')[1] || ''); r.onerror = rej; r.readAsDataURL(f); });
      await put('/branding/logo', { data });
      formError(logoErr, null); await reloadBrand(); announce(t('brand.logo_saved')); app.route();
    } catch (e) { formError(logoErr, e); }
  } }, field(t('brand.logo'), logoFile, { help: t('brand.logo_help') }), logoErr,
    h('div', { class: 'row-actions' }, h('button', { class: 'btn primary', type: 'submit' }, t('brand.logo_upload')),
      brand.logo ? h('button', { class: 'btn danger', type: 'button', onclick: () => confirmDialog(t('brand.logo_delete_title'), t('brand.logo_delete_text'), t('delete'),
        async () => { await del('/branding/logo'); await reloadBrand(); announce(t('brand.logo_deleted')); app.route(); }) }, t('brand.logo_delete')) : null));
  page(t('brand.title'), brandForm, logoForm);
}
