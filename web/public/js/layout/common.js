// Saved views and what holds for how a person sees the app: finding, naming and saving a view.
import { h, field, announce, dialog } from '../dom.js?v=0.24.0';
import { get, post, put } from '../api.js?v=0.24.0';
import { t } from '../i18n.js?v=0.24.0';
import { state, goto, refreshMe } from '../state.js?v=0.24.0';
import { errBox, formError } from '../ui.js?v=0.24.0';
import { VIEW, canSomewhere } from '../inventory/common.js?v=0.24.0';
import { seesWarnings } from '../warn/common.js?v=0.24.0';
import { seesPrivacy } from '../privacy/common.js?v=0.24.0';
import { seesFolders } from '../folders/common.js?v=0.24.0';
import { seesDoors } from '../doors/common.js?v=0.24.0';
import { seesBackups } from '../backups/common.js?v=0.24.0';
import { listHref } from '../lists/list.js?v=0.24.0';

/** The lists a view can be of. */
export const KINDS = ['hosts', 'sites', 'apps', 'containers', 'warnings', 'updates', 'changes', 'calendar', 'folders', 'doors', 'backups', 'privacy', 'history'];
/** Somebody has the right for this list; who: somebody else. */
export const seesKind = (kind, who) => (['warnings', 'history'].includes(kind) ? seesWarnings(who) : kind === 'privacy' ? seesPrivacy(who) : canSomewhere(VIEW, who) && (kind !== 'folders' || seesFolders(who)) && (kind !== 'doors' || seesDoors(who)) && (kind !== 'backups' || seesBackups(who)));

/** What refers to a view: the short name of one that comes with the app, or the number of a saved one. */
export const refOf = (v) => v.key || String(v.id);
export const viewName = (v) => (v.key ? t(`view.std_${v.key}`) : v.name);
/** The view if the person has it at hand. */
export const known = (ref, who = state) => who.layout?.supplied.find(v => v.key === ref) || who.layout?.saved.find(v => String(v.id) === ref) || null;
/** The view, also one that somebody shared; null when it is gone. */
export async function findView(ref, who = state) {
  const v = known(ref, who);
  if (v || !/^\d+$/.test(ref)) return v;
  try { return await get(`/views/${ref}`); } catch (e) { if (e.status === 404) return null; throw e; }
}

/** The saved views in the menu of somebody: the own ones, and those for everyone as far as admins chose. */
export const menuViews = (who = state) => (who.layout?.saved || []).filter(v => seesKind(v.kind, who) && (v.mine || !who.layout.views || who.layout.views.includes(refOf(v))));

export const params = (query) => Object.fromEntries(new URLSearchParams(query));
/** A filter without what belongs to the reading and not to the view. */
export const plain = (f) => { const q = { ...f }; for (const k of ['page', 'saved']) delete q[k]; return q; };
/** Address of the list a view shows. */
export const viewHref = (v) => listHref(v.kind, { ...params(v.query), saved: refOf(v) });

/** What admins decided about how a list looks: {view, columns, limit, fixed: the ones of these that cannot be changed}. */
export function lookOf(kind) {
  const x = state.layout?.looks?.[kind] || {};
  const look = { ...(x.view ? { view: x.view } : {}), ...(x.columns ? { columns: x.columns.join(' ') || '-' } : {}), ...(x.limit ? { limit: String(x.limit) } : {}) };
  return { ...look, fixed: state.layout?.fixed.includes(`looks:${kind}`) ? Object.keys(look) : [] };
}

/** Dialog to name a view. v: its data, with id when it exists; done(id): after it was saved. */
export function viewDialog(v, done) {
  const name = h('input', { type: 'text', maxlength: '100', autocomplete: 'off', value: v.name || '' });
  const shared = h('input', { type: 'checkbox', checked: !!v.shared });
  const everyone = h('input', { type: 'checkbox', checked: !!v.everyone, disabled: !!v.everyone && !!v.id });
  const err = errBox();
  const dlg = dialog(t(v.id ? 'views.edit_title' : 'views.save_title'), [h('form', { id: 'view-form', onsubmit: async (ev) => {
    ev.preventDefault();
    const body = { name: name.value, kind: v.kind, query: v.query, shared: shared.checked, everyone: everyone.checked };
    try {
      const { id } = v.id ? await put(`/views/${v.id}`, body) : await post('/views', body);
      await refreshMe(); dlg.close(); announce(t('saved')); await done(id);
    } catch (e) { formError(err, e); }
  } }, field(t('views.name'), name, { required: true }), field(t('views.shared'), shared, { help: t('views.shared_help') }),
  state.admin ? field(t('views.everyone'), everyone, { help: t('views.everyone_help') }) : null, err)], [
    h('button', { class: 'btn primary', type: 'submit', form: 'view-form' }, t('save')), h('button', { type: 'button', class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
  name.focus();
}

/**
 * What a list says about the saved view it shows, and the buttons to save what is on the screen. f: the
 * filter of the address, whole(f): all that a view keeps of it. {title, about, el, show()}: show() after each change.
 */
export async function viewBar(kind, f, whole = plain) {
  let v = f.saved ? await findView(f.saved) : null;
  if (v?.kind !== kind) { v = null; delete f.saved; }
  const text = (q) => { const p = new URLSearchParams(Object.entries(q).filter(([, x]) => x)); p.sort(); return p.toString(); };
  const now = () => text(whole(f));
  let was = v && text(whole(params(v.query)));
  const status = h('span', { role: 'status' });
  const save = h('button', { type: 'button', class: 'btn', onclick: async () => {
    try {
      await put(`/views/${v.id}`, { name: v.name, kind, query: now(), shared: v.shared, everyone: v.everyone });
      await refreshMe(); was = now(); show(); announce(t('saved')); add.focus();
    } catch (e) { formError(err, e); }
  } }, t('views.save_changes'));
  const add = h('button', { type: 'button', class: 'btn', onclick: () => viewDialog({ kind, query: now() }, (id) => goto(`#/view/${id}`)) }, t(v ? 'views.save_as' : 'views.save'));
  const err = errBox();
  function show() {
    const changed = !!v && now() !== was;
    save.hidden = !changed || !v.can_edit;
    status.textContent = changed ? ` · ${t('views.changed')}` : '';
  }
  show();
  return { title: v && viewName(v), show,
    about: v ? h('p', { class: 'muted' }, t('views.of'), ' ', h('a', { href: `#/${kind}` }, t(`nav.${kind}`)), status) : null,
    el: h('div', { class: 'no-print' }, h('div', { class: 'actions' }, save, add), err) };
}
