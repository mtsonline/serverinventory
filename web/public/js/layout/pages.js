// The pages about saved views, the own arrangement and reports by mail.
import { h, field, announce, dialog, uid } from '../dom.js?v=0.10.0';
import { get, post, put, del } from '../api.js?v=0.10.0';
import { t, fmtDate, lang } from '../i18n.js?v=0.10.0';
import { state, app, refreshMe } from '../state.js?v=0.10.0';
import { page, errBox, formError, confirmDialog, table, rowButton, onLogin, guardForm, saved } from '../ui.js?v=0.10.0';
import { inventoryPages } from '../inventory/index.js?v=0.10.0';
import { KINDS, seesKind, findView, known, refOf, viewName, viewHref, viewDialog } from './common.js?v=0.10.0';
import { SUPPLIED } from './tiles.js?v=0.10.0';
import { layoutForm, viewOptions } from './editor.js?v=0.10.0';

/** #/view/12: goes on to the list with the filter of the view. */
async function openView(ref) {
  const v = await findView(ref);
  if (!v) return page(t('views.gone_title'), h('p', {}, t('views.gone')), h('p', {}, h('a', { class: 'btn', href: '#/views' }, t('views.title'))));
  if (!seesKind(v.kind)) return page(t('error.title'), h('p', { role: 'alert' }, t('err.forbidden')));
  location.replace(viewHref(v));
}

// ------------------------------------------------------------ all views

function viewsView() {
  const own = state.layout.saved.filter(v => !v.everyone), all = state.layout.saved.filter(v => v.everyone);
  const link = (v) => h('a', { href: `#/view/${refOf(v)}` }, viewName(v));
  const remove = (v) => confirmDialog(t('views.delete_title'), t('views.delete_text', { name: v.name }), t('delete'), async () => { await del(`/views/${v.id}`); await refreshMe(); announce(t('views.deleted')); app.route(); });
  const copy = async (v) => {
    const url = `${location.origin}${location.pathname}#/view/${v.id}`;
    try { await navigator.clipboard.writeText(url); announce(t('copy.done')); } catch { announce(t('copy.failed')); }
  };
  const list = (title, help, l, none) => {
    const id = uid('views');
    return h('section', { class: 'card' }, h('h2', { id }, title), h('p', { class: 'help' }, help), l.length ? table(id, [t('views.name'), t('views.kind'), t('views.link'), t('actions')], l.map(v => h('tr', {}, h('th', { scope: 'row' }, link(v)), h('td', {}, t(`nav.${v.kind}`)),
      h('td', {}, t(v.everyone ? 'views.for_all' : v.shared ? 'views.is_shared' : 'views.is_private')), h('td', {}, h('div', { class: 'row-actions' },
        v.shared || v.everyone ? rowButton(t('views.copy'), v.name, () => copy(v)) : null,
        v.can_edit ? [rowButton(t('edit'), v.name, () => viewDialog(v, () => app.route())), rowButton(t('delete'), v.name, () => remove(v), 'danger')] : null))))) : h('p', { class: 'muted' }, none));
  };
  const ready = state.layout.supplied.filter(v => seesKind(v.kind));
  page(t('views.title'), h('p', { class: 'help' }, t('views.help')), h('div', { class: 'actions' }, h('a', { class: 'btn', href: '#/setup' }, t('layout.setup')), h('a', { class: 'btn', href: '#/reports' }, t('report.title'))),
    list(t('views.mine'), t('views.mine_help'), own, t('views.mine_none')), all.length || state.admin ? list(t('views.for_all'), t('views.for_all_help'), all, t('views.for_all_none')) : null,
    ready.length ? h('section', { class: 'card' }, h('h2', {}, t('views.supplied')), h('ul', { class: 'columns plain' }, ready.map(v => h('li', {}, link(v))))) : null,
    h('section', { class: 'card' }, h('h2', {}, t('views.pages')), h('p', { class: 'help' }, t('views.pages_help')), h('ul', { class: 'columns plain' }, inventoryPages().map(p => h('li', {}, h('a', { href: `#/${p}` }, t(`nav.${p}`)))))));
}

// ------------------------------------------------------------ the own arrangement

async function setupView() {
  const set = await get('/me/layout');
  const l = state.layout, err = errBox();
  const form = await layoutForm({ set, now: { start: l.start, tiles: l.tiles || SUPPLIED, pages: l.pages }, fixed: l.fixed, pages: inventoryPages() });
  const save = async () => {
    try { await put('/me/layout', form.get()); await refreshMe(); announce(t('saved')); saved('#/overview'); return true; } catch (e) { formError(err, e); return false; }
  };
  const reset = () => confirmDialog(t('layout.reset'), t('layout.reset_text'), t('layout.reset'), async () => { await put('/me/layout', {}); await refreshMe(); announce(t('layout.reset_done')); saved('#/setup'); });
  const el = h('form', { onsubmit: (ev) => { ev.preventDefault(); save(); } }, form.el, err, h('div', { class: 'actions' }, h('button', { class: 'btn primary', type: 'submit' }, t('save')),
    Object.keys(set).length ? h('button', { type: 'button', class: 'btn', onclick: reset }, t('layout.reset')) : null));
  page(t('layout.setup'), h('p', { class: 'help' }, t('layout.setup_help')), el);
  guardForm(el, save);
}

// ------------------------------------------------------------ reports

const weekday = (n) => new Date(Date.UTC(2024, 0, n)).toLocaleDateString(lang, { weekday: 'long', timeZone: 'UTC' }); // the 1st was a Monday
const hour = (n) => `${String(n).padStart(2, '0')}:00`;
const rhythm = (r) => t(`report.at_${r.rhythm}`, { day: r.rhythm === 'weekly' ? weekday(r.day) : r.day, time: hour(r.hour) });
const nameOf = (r) => { const v = known(r.view); return v ? viewName(v) : r.name || t('tile.gone_name'); };

function reportDialog(r) {
  const options = (list, now) => list.map(([v, x]) => h('option', { value: String(v), selected: v === now }, x));
  const view = h('select', {}, viewOptions(KINDS.filter(k => k !== 'history'), r?.view)());
  if (r && view.value !== r.view) view.prepend(h('option', { value: r.view, selected: true }, nameOf(r)));
  const often = h('select', { onchange: () => days() }, options(['daily', 'weekly', 'monthly'].map(k => [k, t(`report.${k}`)]), r?.rhythm || 'weekly'));
  const day = h('select', {}), at = h('select', {}, options(Array.from({ length: 24 }, (_, i) => [i, hour(i)]), r?.hour ?? 7));
  const dayField = field(t('report.day'), day);
  const days = () => {
    dayField.hidden = often.value === 'daily';
    const n = often.value === 'weekly' ? 7 : 28;
    day.replaceChildren(...options(Array.from({ length: n }, (_, i) => [i + 1, n === 7 ? weekday(i + 1) : `${i + 1}.`]), r?.rhythm === often.value ? r.day : 1));
  };
  days();
  const skip = h('input', { type: 'checkbox', checked: !!r?.skip_empty }), paused = h('input', { type: 'checkbox', checked: !!r?.paused });
  const err = errBox(), id = uid('form');
  const dlg = dialog(t(r ? 'report.edit_title' : 'report.new'), h('form', { id, onsubmit: async (ev) => {
    ev.preventDefault();
    const body = { view: view.value, rhythm: often.value, day: often.value === 'daily' ? 0 : Number(day.value), hour: Number(at.value), skip_empty: skip.checked, paused: paused.checked };
    try { if (r) await put(`/me/reports/${r.id}`, body); else await post('/me/reports', body); dlg.close(); announce(t('saved')); app.route(); } catch (e) { formError(err, e); }
  } }, field(t('tile.view'), view), field(t('report.rhythm'), often), dayField, field(t('report.hour'), at, { help: state.me.time_zone ? t('report.hour_help', { zone: state.me.time_zone }) : t('report.hour_auto') }), field(t('report.skip_empty'), skip), field(t('report.paused'), paused), err), [
    h('button', { class: 'btn primary', type: 'submit', form: id }, t('save')), h('button', { type: 'button', class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

async function reportsView() {
  const l = await get('/me/reports');
  const err = errBox(), id = uid('reports');
  const send = async (r) => {
    try { const { state: s } = await post(`/me/reports/${r.id}/send`); await reportsView(); announce(t(`report.state_${s}`)); } catch (e) { formError(err, e); }
  };
  const last = (r) => (r.state ? [t(`report.state_${r.state}`), h('span', { class: 'muted block' }, fmtDate(r.handled_at)), r.total === null ? null : h('span', { class: 'muted block' }, t('report.total', { n: r.total }))] : t('report.never'));
  page(t('report.title'), h('p', { class: 'help', id }, t('report.help', { email: state.me.email })), h('p', {}, h('button', { type: 'button', class: 'btn primary', onclick: () => reportDialog(null) }, t('report.new'))), err,
    l.length ? table(id, [t('tile.view'), t('report.rhythm'), t('report.next'), t('report.last'), t('actions')], l.map(r => h('tr', {}, h('th', { scope: 'row' }, h('a', { href: `#/view/${r.view}` }, nameOf(r))), h('td', {}, rhythm(r)),
      h('td', {}, r.next_at ? fmtDate(r.next_at) : t('report.is_paused')), h('td', {}, last(r)), h('td', {}, h('div', { class: 'row-actions' }, rowButton(t('report.send'), nameOf(r), () => send(r)), rowButton(t('edit'), nameOf(r), () => reportDialog(r)),
        rowButton(t('delete'), nameOf(r), () => confirmDialog(t('report.delete_title'), t('report.delete_text', { name: nameOf(r) }), t('delete'), async () => { await del(`/me/reports/${r.id}`); announce(t('report.deleted')); app.route(); }), 'danger')))))) : h('p', { class: 'muted' }, t('report.none')));
}

const guard = (fn) => (...args) => (state.me ? fn(...args) : onLogin.view());
export const layoutRoutes = [
  [/^#\/view\/(\d+|[a-z_]+)$/, guard(openView)],
  [/^#\/views$/, guard(viewsView)],
  [/^#\/setup$/, guard(setupView)],
  [/^#\/reports$/, guard(reportsView)],
];
