// Building blocks of the pages: page frame, errors, questions, tables, forms that ask before they are left.
import { h, field, dialog, uid } from './dom.js?v=0.14.0';
import { ApiError } from './api.js?v=0.14.0';
import { t, tx, errText } from './i18n.js?v=0.14.0';
import { state, main, setTitle, app } from './state.js?v=0.14.0';

/** typed: something was typed on this page (an update of the app then waits). */
export const unsaved = { typed: false };

/** Replaces the main area, sets the title and moves the focus to the heading. */
export function page(title, ...content) {
  state.title = title;
  setTitle();
  // the modern look (glass, gradient) for signed-in people; the login page stays as it is
  document.documentElement.classList.toggle('fancy', !!state.me);
  const h1 = h('h1', { tabindex: '-1' }, title);
  unsaved.typed = false;
  Object.assign(leave, { form: null, save: null, dirty: false, from: location.hash || '#/' });
  main().replaceChildren(h1, ...content.flat(Infinity).filter(c => c !== null && c !== undefined && c !== false));
  h1.focus();
  // no slide-in of the page: in Chromium, animating <main> right after a modal dialog closed could leave
  // the whole content inert (nothing clickable or focusable) until the next dialog
}

/** The page of an error; without a login the login page (set by views/login.js). */
export const onLogin = { view: null };
export function showError(e) {
  if (e instanceof ApiError && e.status === 401) return onLogin.view();
  const msg = e instanceof ApiError ? errText(e) : t('err.internal');
  if (!(e instanceof ApiError)) console.error(e);
  page(t('error.title'), h('p', { role: 'alert' }, msg));
}

/** Error box in a form (role=alert is read at once). */
export function formError(box, e) {
  box.textContent = e ? (e instanceof ApiError ? errText(e) : t('err.internal')) : '';
  box.hidden = !e;
  if (e && !(e instanceof ApiError)) console.error(e);
}

export const errBox = () => h('p', { class: 'form-error', role: 'alert', hidden: true });

export function confirmDialog(title, text, okLabel, action) {
  const err = errBox();
  const dlg = dialog(title, [h('p', {}, text), err], [
    h('button', { class: 'btn danger', onclick: async () => { try { await action(); dlg.close(); } catch (e) { formError(err, e); } } }, okLabel),
    h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

/**
 * A card that opens and closes with its heading (disclosure pattern: a button in the heading with
 * aria-expanded). The open state stays for the browser tab, also when the page is drawn again.
 */
export function fold(key, title, ...content) {
  const store = `si-open-${key}`;
  const open = sessionStorage.getItem(store) === '1';
  const panel = h('div', { id: uid('fold'), class: 'fold-body', hidden: !open }, ...content);
  const btn = h('button', { type: 'button', class: 'fold', 'aria-expanded': String(open), 'aria-controls': panel.id, onclick: () => {
    const now = btn.getAttribute('aria-expanded') !== 'true';
    btn.setAttribute('aria-expanded', String(now));
    panel.hidden = !now;
    sessionStorage.setItem(store, now ? '1' : '0');
  } }, title);
  return h('section', { class: 'card' }, h('h2', { id: `fold-${key}` }, btn), panel);
}

/** A table in a frame that scrolls sideways on small screens (WCAG 1.4.10); labelledby: id of its heading. */
export function table(labelledby, heads, rows, attrs = {}) {
  return h('div', { class: 'table-wrap', tabindex: '0', role: 'region', 'aria-labelledby': labelledby },
    h('table', { 'aria-labelledby': labelledby, ...attrs }, h('thead', {}, h('tr', {}, heads.map(x => h('th', { scope: 'col' }, x)))), h('tbody', {}, rows)));
}

/** A button in a table row; what (e.g. the name of the row) is read by screen readers only. */
export const rowButton = (text, what, onclick, cls = '') => h('button', { type: 'button', class: `btn small ${cls}`.trim(), onclick }, text, h('span', { class: 'sr-only' }, ` ${what}`));

/** Search field above a table: hides the rows whose data-q does not contain the text and says how many are left. */
export function filterRows(label, tableEl) {
  const input = h('input', { type: 'search', autocomplete: 'off' });
  const status = h('p', { role: 'status', class: 'sr-only' });
  input.addEventListener('input', () => {
    const q = input.value.trim().toLowerCase();
    let n = 0;
    for (const tr of tableEl.querySelectorAll('tbody > tr')) { const s = tr.dataset.q.includes(q); tr.hidden = !s; n += s; }
    status.textContent = t('filter.count', { n });
  });
  return [field(label, input), status];
}

/** Offers a file from the API as a download (path below /api/v1). */
export async function download(path, name) {
  const res = await fetch('/api/v1' + path, { credentials: 'same-origin' });
  if (!res.ok) throw new ApiError(res.status, 'error', (await res.json()).error.message);
  const url = URL.createObjectURL(await res.blob());
  const a = h('a', { href: url, download: name });
  document.body.append(a); a.click(); a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 10000);
}

/** Name of a role: built-in roles are translated. */
export const roleName = (r) => (r.builtin ? t('role.builtin.' + r.builtin) : r.name);
export const permLabel = (k) => tx(state.site.permissions.find(p => p.key === k)?.label) || k;

// ------------------------------------------------------------ leaving a form

// Leaving a form with changes not saved yet: first a question (save, discard or stay). Closing the
// tab or the app gets the browser's own question. A page registers its form with guardForm().
export const leave = { form: null, save: null, dirty: false, from: location.hash || '#/', next: null, asking: false };

export function guardForm(form, save) {
  Object.assign(leave, { form, save, dirty: false });
}

/** Something in the guarded form (or in its dialogs, which change it) was changed. */
export const markDirty = () => { if (leave.form?.isConnected) leave.dirty = true; };

/** After a successful save: go on to where the person wanted to go, else to target. */
export function saved(target) {
  leave.dirty = false;
  const to = leave.next || target;
  leave.next = null;
  if (location.hash === to) app.route(); else location.hash = to;
}

export function onHashChange() {
  if (leave.dirty && leave.form?.isConnected) {
    const to = location.hash || '#/';
    history.replaceState(null, '', leave.from); // stay until the person decides
    if (!leave.asking) askLeave(to);
    return;
  }
  leave.from = location.hash || '#/';
  app.route();
}

function askLeave(to) {
  leave.asking = true;
  const err = errBox();
  const go = () => { leave.dirty = false; location.hash = to; };
  const dlg = dialog(t('leave.title'), [h('p', {}, t('leave.text')), err], [
    h('button', { class: 'btn primary', onclick: async () => {
      dlg.close();
      leave.next = to;
      const ok = await leave.save?.();
      if (!ok) leave.next = null; // the form shows what is missing
    } }, t('leave.save')),
    h('button', { class: 'btn danger', onclick: () => { dlg.close(); go(); } }, t('leave.discard')),
    h('button', { class: 'btn', onclick: () => dlg.close() }, t('leave.stay'))]);
  dlg.addEventListener('close', () => { leave.asking = false; });
}
