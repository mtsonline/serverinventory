// Administration: name, colours and logo.
import { h, field, announce } from '../dom.js?v=0.28.3';
import { get, put, del, ApiError } from '../api.js?v=0.28.3';
import { t } from '../i18n.js?v=0.28.3';
import { reloadSite } from '../state.js?v=0.28.3';
import { page, errBox, formError, confirmDialog, settingsForm, leave, markDirty } from '../ui.js?v=0.28.3';

export async function brandingView() {
  const brand = (await get('/site')).brand || {};
  const name = h('input', { type: 'text', maxlength: '60', value: brand.name || '', placeholder: 'Serverinventar', autocomplete: 'off' });
  const colorIn = (v, example) => h('input', { type: 'text', value: v || '', placeholder: example, pattern: '#[0-9a-fA-F]{6}', maxlength: '7', autocomplete: 'off', spellcheck: false });
  const accent = colorIn(brand.accent, '#2f2a8f'), dark = colorIn(brand.accent_dark, '#a9a3ff');
  // a logo that is chosen but not uploaded is an unsaved change, too: "Save" takes it along
  let edits = 0, stored = 0, chosen = null, uploading = null, hasLogo = !!brand.logo;
  const mark = () => { if (form.isConnected) leave.dirty = edits !== stored || !!chosen; }; // what is still to be saved
  const upload = () => uploading ||= send().finally(() => { uploading = null; }); // a second "Save" waits for the same one
  const send = async () => {
    const file = chosen;
    file.disabled = true; // no other choice until this one is saved and shown
    try {
      const data = await new Promise((res, rej) => { const r = new FileReader(); r.onload = () => res(String(r.result).split(',')[1] || ''); r.onerror = rej; r.readAsDataURL(file.files[0]); });
      await put('/branding/logo', { data });
      hasLogo = true;
      await reloadSite();
    } finally { file.disabled = false; }
  };
  const form = settingsForm([h('p', { class: 'help' }, t('brand.help')),
    field(t('brand.name'), name, { help: t('brand.name_help') }),
    field(t('brand.accent'), accent, { help: t('brand.accent_help') }),
    field(t('brand.accent_dark'), dark, { help: t('brand.accent_dark_help') })],
  async () => {
    const now = edits;
    await put('/branding', { name: name.value, accent: accent.value, accent_dark: dark.value });
    stored = now;
    await reloadSite();
    if (chosen) { await upload(); draw(); }
  });
  form.addEventListener('input', () => { edits++; });
  // the logo is saved on its own; only its part is drawn anew, so that nothing typed above gets lost
  const logo = h('div', {});
  const draw = (focus) => {
    chosen = null; // the new field is empty
    const file = h('input', { type: 'file', accept: 'image/png,image/jpeg', onchange: () => {
      chosen = file.files.length ? file : null;
      if (chosen) markDirty(); else mark();
    } });
    const err = errBox();
    logo.replaceChildren(h('form', { novalidate: true, onsubmit: async (ev) => {
      ev.preventDefault();
      if (!chosen) { formError(err, new ApiError(400, 'bad_request', 'err.logo_format')); return; }
      try {
        await upload(); announce(t('brand.logo_saved'));
        draw(true);
      } catch (e) { formError(err, e); }
      mark();
    } }, field(t('brand.logo'), file, { help: t('brand.logo_help') }), err,
      h('div', { class: 'row-actions' }, h('button', { class: 'btn primary', type: 'submit' }, t('brand.logo_upload')),
        hasLogo ? h('button', { class: 'btn danger', type: 'button', onclick: () => confirmDialog(t('brand.logo_delete_title'), t('brand.logo_delete_text'), t('delete'),
          async () => { await uploading?.catch(() => {}); await del('/branding/logo'); hasLogo = false; await reloadSite(); announce(t('brand.logo_deleted')); draw(true); mark(); }) }, t('brand.logo_delete')) : null)));
    if (focus) file.focus();
  };
  draw();
  page(t('brand.title'), form, logo);
}
