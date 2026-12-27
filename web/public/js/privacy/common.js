// Data protection: rights, words and the dialog to enter it, shared by the overview and the pages of the inventory.
import { h, field, announce, dialog } from '../dom.js?v=0.14.0';
import { get, post } from '../api.js?v=0.14.0';
import { t, fmtDate } from '../i18n.js?v=0.14.0';
import { app } from '../state.js?v=0.14.0';
import { errBox, formError } from '../ui.js?v=0.14.0';
import { canSomewhere, joined, rowsEditor } from '../inventory/common.js?v=0.14.0';

const VIEW = 'privacy.view', EDIT = 'privacy.edit';
export const KINDS = ['sites', 'apps', 'containers', 'hosts'];
export const GAPS = ['responsible', 'personal', 'data', 'purpose', 'legal', 'retention', 'processing', 'contract'];
export const FIELDS = ['personal', 'data', 'purpose', 'legal', 'retention', 'processing'];
export const DATA = ['identity', 'contact', 'account', 'usage', 'content', 'payment', 'contract', 'staff', 'applicants', 'location', 'images', 'children'];
export const SPECIAL = ['health', 'origin', 'politics', 'religion', 'union', 'genetic', 'biometric', 'sexuality', 'offences'];
export const LEGAL = ['a', 'b', 'c', 'd', 'e', 'f'];

export const seesPrivacy = (who) => canSomewhere(VIEW, who);
export const editsPrivacy = () => canSomewhere(EDIT);
export const privacyHref = (x) => `#/privacy/${x.kind}/${x.id}`;

const none = () => h('span', { class: 'muted' }, t('privacy.not_stated'));
/** A sign and words, not only a colour. */
const mark = (look, sign, text) => h('span', { class: `state ${look}` }, h('span', { 'aria-hidden': 'true' }, `${sign} `), text);
const list = (l) => h('ul', { class: 'plain' }, l.map(x => h('li', {}, x)));

/** What is missing, as signs with words; "complete" when nothing is. */
export const gaps = (missing) => (missing.length ? list(missing.map(g => mark('hard', '▲', t(`privacy.missing_${g}`)))) : mark('good', '✓', t('privacy.missing_none')));

/** The value of a field in words. */
export function said(e, name) {
  switch (name) {
    case 'personal': return e.personal ? t(`privacy.personal_${e.personal}`) : none();
    case 'data': return e.data.length || e.data_other ? list([...e.data.map(d => (SPECIAL.includes(d) ? mark('soft', '◆', `${t(`privacy.data_${d}`)} (${t('privacy.special')})`) : t(`privacy.data_${d}`))), ...(e.data_other ? [e.data_other] : [])]) : none();
    case 'legal': return e.legal.length ? list(e.legal.map(l => t(`privacy.legal_${l}`))) : none();
    case 'processing': return e.processing === 'none' ? t('privacy.processing_none') : e.processors.length ? list(e.processors.map(p => [h('strong', {}, p.name), p.service ? ` (${p.service})` : null, ' · ',
      p.contract === 'yes' ? mark('good', '✓', t('privacy.has_contract')) : mark('hard', '▲', t(p.contract === 'no' ? 'privacy.no_contract' : 'privacy.contract_open'))])) : none();
    default: return e[name] ? h('span', { class: 'description' }, e[name]) : none();
  }
}

/** The fields of one kind of statement: el, first control, and take(entry), which writes what was entered. */
function editor(name, e) {
  const text = (key, rows, max, help) => {
    const c = rows ? h('textarea', { rows: String(rows), maxlength: String(max) }) : h('input', { type: 'text', maxlength: String(max), autocomplete: 'off' });
    c.value = e[key];
    return { el: field(t(`privacy.${key}`), c, { help: t(help) }), take: (to) => { to[key] = c.value; } };
  };
  const boxes = (legend, help, ids, chosen, label) => {
    const l = ids.map(v => h('input', { type: 'checkbox', value: v, checked: chosen.includes(v) }));
    return { el: h('fieldset', { class: 'choices' }, h('legend', {}, legend), help ? h('p', { class: 'help' }, help) : null, l.map(c => field(label(c.value), c))), get: () => l.filter(c => c.checked).map(c => c.value) };
  };
  switch (name) {
    case 'personal': {
      const c = h('select', {}, ['', 'yes', 'no'].map(v => h('option', { value: v, selected: v === e.personal }, t(`privacy.personal_${v || 'unknown'}`))));
      return { el: field(t('privacy.personal'), c, { help: t('privacy.personal_help') }), take: (to) => { to.personal = c.value; } };
    }
    case 'data': {
      const usual = boxes(t('privacy.data'), null, DATA, e.data, v => t(`privacy.data_${v}`));
      const special = boxes(t('privacy.data_special'), t('privacy.data_special_help'), SPECIAL, e.data, v => t(`privacy.data_${v}`));
      const other = text('data_other', 0, 500, 'privacy.data_other_help');
      return { el: h('div', {}, usual.el, special.el, other.el), take: (to) => { to.data = [...usual.get(), ...special.get()]; other.take(to); } };
    }
    case 'legal': {
      const b = boxes(t('privacy.legal'), t('privacy.legal_help'), LEGAL, e.legal, v => t(`privacy.legal_${v}`));
      return { el: b.el, take: (to) => { to.legal = b.get(); } };
    }
    case 'processing': {
      const c = h('select', {}, ['', 'none', 'some'].map(v => h('option', { value: v, selected: v === e.processing }, t(v ? `privacy.processing_${v}` : 'privacy.not_stated'))));
      const rows = rowsEditor(t('privacy.processors'), t('privacy.processor_add'), (v) => {
        const who = h('input', { type: 'text', maxlength: '200', autocomplete: 'off', value: v?.name || '' }), what = h('input', { type: 'text', maxlength: '200', autocomplete: 'off', value: v?.service || '' });
        const contract = h('select', {}, ['unknown', 'yes', 'no'].map(x => h('option', { value: x, selected: x === v?.contract }, t(`privacy.contract_${x}`))));
        return { fields: [field(t('privacy.processor'), who), field(t('privacy.service'), what), field(t('privacy.contract'), contract)], get: () => (who.value.trim() || what.value.trim() ? { name: who.value, service: what.value, contract: contract.value } : null) };
      }, e.processors);
      const show = () => { rows.el.hidden = c.value !== 'some'; };
      c.addEventListener('change', show); show();
      return { el: h('div', {}, field(t('privacy.processing'), c, { help: t('privacy.processing_help') }), rows.el), take: (to) => { to.processing = c.value; to.processors = c.value === 'some' ? rows.get() : []; } };
    }
    case 'purpose': return text('purpose', 3, 2000, 'privacy.purpose_help');
    case 'retention': return text('retention', 0, 500, 'privacy.retention_help');
    default: return text('note', 3, 2000, 'privacy.note_help');
  }
}

const EMPTY = { personal: '', data: [], data_other: '', purpose: '', legal: [], retention: '', processing: '', processors: [], note: '' };

/** Sends it and closes the dialog. */
const saving = (dlg, err, kind, body, done) => async (ev) => {
  const b = ev.target;
  b.disabled = true;
  try { await post(`/privacy/${kind}`, body()); dlg().close(); announce(t('saved')); done(); } catch (e) { formError(err, e); } finally { b.disabled = false; }
};

/** Dialog: all that is entered at one place. */
export function privacyDialog(d) {
  const names = [...FIELDS, 'note'], parts = names.map(n => editor(n, d.own)), err = errBox();
  const dlg = dialog(t('privacy.edit_title', { name: d.name }), [h('p', { class: 'help' }, t(d.thing ? 'privacy.edit_help' : 'privacy.edit_help_area')), parts.map(p => p.el), err], [
    h('button', { class: 'btn primary', onclick: saving(() => dlg, err, d.kind, () => { const entry = { ...EMPTY }; for (const p of parts) p.take(entry); return { ids: [d.id], fields: names, entry }; }, () => app.route()) }, t('save')),
    h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

/** Dialog: one statement for several things at once; the others stay. */
export function manyDialog(kind, things, done) {
  const what = h('select', {}, FIELDS.map(n => h('option', { value: n }, t(`privacy.field_${n}`)))), box = h('div', {}), err = errBox();
  let part;
  const show = () => { part = editor(what.value, EMPTY); box.replaceChildren(part.el); };
  what.addEventListener('change', show); show();
  const dlg = dialog(t('privacy.many_title', { n: things.length }), [h('p', { class: 'help' }, t('privacy.many_help')), h('ul', { class: 'plain' }, things.slice(0, 10).map(x => h('li', {}, x.host ? `${x.name} (${x.host.name})` : x.name))),
    things.length > 10 ? h('p', { class: 'muted' }, t('import.more', { n: things.length - 10 })) : null, field(t('privacy.many_what'), what), box, err], [
    h('button', { class: 'btn primary', onclick: saving(() => dlg, err, kind, () => { const entry = { ...EMPTY }; part.take(entry); return { ids: things.map(x => x.id), fields: [what.value], entry }; }, done) }, t('save')),
    h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

/** Notes that somebody has looked at it and that it is right. */
export async function reviewed(kind, ids) {
  await post(`/privacy/${kind}`, { ids, fields: [], entry: EMPTY });
  announce(t('privacy.reviewed_now'));
}

/** Where a statement comes from. kind: of the thing it is shown for. */
export function origin(p, kind) {
  if (p.kind === kind) return t('duty.from_host');
  const text = t(`privacy.from_${p.kind}`);
  return p.name || p.kind === 'containers' ? [`${text}: `, h('a', { href: privacyHref(p) }, p.name || t('privacy.kind_containers'))] : text;
}

/** The names of those responsible. */
export const names = (people) => joined([...new Set(people.map(p => p.name || t('privacy.hidden')))]);

/** For the pages of the inventory: what is missing, and the way to the statements; null without the right. */
export async function privacySection(kind, id) {
  if (!seesPrivacy()) return null;
  const d = await get(`/privacy/${kind}/${id}`).catch(e => { if (e.status === 403 || e.status === 404) return null; throw e; });
  if (!d) return null;
  return h('section', { class: 'card' }, h('h2', {}, t('nav.privacy')), d.thing ? gaps(d.thing.missing) : h('p', {}, d.reviewed_at ? t('privacy.entered', { time: fmtDate(d.reviewed_at) }) : t('privacy.nothing_here')),
    h('p', {}, h('a', { class: 'btn', href: privacyHref(d) }, t('privacy.open'))));
}
