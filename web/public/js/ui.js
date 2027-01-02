// Building blocks of the pages: page frame, errors, questions, tables, forms that ask before they are left.
import { h, field, dialog, uid, announce } from './dom.js?v=0.28.3';
import { ApiError } from './api.js?v=0.28.3';
import { t, tx, errText, num } from './i18n.js?v=0.28.3';
import { state, main, setTitle, app } from './state.js?v=0.28.3';

/** typed: something was typed on this page (an update of the app then waits). */
export const unsaved = { typed: false };

/** Thrown instead of drawing a page that nobody waits for any more; route() and showError() ignore it. */
export class Left extends Error {}

/** Replaces the main area, sets the title and moves the focus to the heading. A settingsForm in it is guarded. */
export function page(title, ...content) {
  if (typedMeanwhile()) throw new Left();
  state.title = title;
  setTitle();
  // the modern look (glass, gradient) for signed-in people; the login page stays as it is
  document.documentElement.classList.toggle('fancy', !!state.me);
  const h1 = h('h1', { tabindex: '-1' }, title);
  unsaved.typed = false;
  Object.assign(leave, { form: null, save: null, dirty: false, from: location.hash || '#/' });
  const parts = content.flat(Infinity).filter(c => c !== null && c !== undefined && c !== false);
  main().replaceChildren(h1, ...parts);
  const form = parts.find(c => guards.has(c));
  if (form) guardForm(form, guards.get(form));
  h1.focus();
  // no slide-in of the page: in Chromium, animating <main> right after a modal dialog closed could leave
  // the whole content inert (nothing clickable or focusable) until the next dialog
}

/** The page of an error; without a login the login page (set by views/login.js). */
export const onLogin = { view: null };
export function showError(e, again = () => app.route()) {
  if (e instanceof Left) return;
  leave.dirty = false;
  if (e instanceof ApiError && e.status === 401) return onLogin.view();
  const msg = e instanceof ApiError ? errText(e) : t('err.internal');
  if (!(e instanceof ApiError)) console.error(e);
  const retry = e.code === 'offline' || e.status >= 500 ? h('button', { type: 'button', class: 'btn primary', onclick: again }, t('error.retry')) : null;
  // back online: go on by itself, as long as nobody left the page
  if (retry) window.addEventListener('online', () => { if (retry.isConnected) again(); }, { once: true });
  page(t('error.title'), h('p', { role: 'alert' }, msg), retry && h('p', {}, retry));
}

/** Error box in a form (role=alert is read at once). */
export function formError(box, e) {
  box.textContent = e ? (e instanceof ApiError ? errText(e) : t('err.internal')) : '';
  box.hidden = !e;
  if (e && !(e instanceof ApiError)) console.error(e);
}

export const errBox = () => h('p', { class: 'form-error', role: 'alert', hidden: true });

/** To throw in the action of a dialog: something was not chosen yet; key: the text to show. */
export const missing = (key) => new ApiError(0, 'missing', key);

/**
 * A dialog with one thing to do. When action has worked, the dialog closes, said is announced and then is
 * called with the result (as a rule the page is drawn again); when not, it stays open and says why.
 * more: further buttons. It is a form, so Enter in a field saves, too; not when something is deleted.
 */
export function formDialog(title, body, action, { label = t('save'), danger = false, said = t('saved'), then = () => app.route(), more = [] } = {}) {
  const err = errBox();
  let busy = false; // a second click must not do it twice; the button keeps the focus
  const run = async (ev) => {
    ev.preventDefault();
    if (busy) return;
    busy = true;
    let result;
    try { result = await action(); } catch (e) { return formError(err, e); } finally { busy = false; }
    dlg.close();
    if (said) announce(said);
    try { await then?.(result); } catch (e) { showError(e); }
  };
  const id = uid('form'), content = [body, err];
  const dlg = dialog(title, danger ? content : h('form', { id, novalidate: true, onsubmit: run }, content), [
    danger ? h('button', { type: 'button', class: 'btn danger', onclick: run }, label) : h('button', { type: 'submit', form: id, class: 'btn primary' }, label), more,
    h('button', { type: 'button', class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
  return dlg;
}

export const confirmDialog = (title, text, label, action) => formDialog(title, h('p', {}, text), action, { label, danger: true, said: null, then: null });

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

/** The first few of a list, and how many more there are; line: what one shows. */
export const firstOf = (list, max, line) => [h('ul', { class: 'plain' }, list.slice(0, max).map(x => h('li', {}, line(x)))),
  list.length > max ? h('p', { class: 'muted' }, t('import.more', { n: num(list.length - max) })) : null];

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
export const leave = { form: null, save: null, dirty: false, edits: 0, from: location.hash || '#/', next: null, asking: null };

export function guardForm(form, save) {
  Object.assign(leave, { form, save, dirty: false });
}

/** Something in the guarded form (or in its dialogs, which change it) was changed. */
export const markDirty = () => { if (leave.form?.isConnected) { leave.dirty = true; leave.edits++; } };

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
    if (!leave.asking?.open) askLeave(to);
    return;
  }
  app.route();
}

/** A page has arrived, but meanwhile something was typed in the one shown: that stays, and the person is asked (not for an older page). */
export function typedMeanwhile() {
  if (!leave.dirty || !leave.form?.isConnected) return false;
  const to = location.hash || '#/';
  history.replaceState(null, '', leave.from);
  app.mark();
  if (to !== leave.from && !leave.asking?.open) askLeave(to);
  return true;
}

function askLeave(to) {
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
  leave.asking = dlg; // not the event "close": it can come so late that the next question is due already
}

const guards = new WeakMap();

/**
 * A form that saves in place and stays open. more(save, err): further buttons; save(said) saves first and says
 * whether that worked. page() guards it, so leaving with unsaved changes asks first.
 */
export function settingsForm(content, action, more) {
  const err = errBox();
  const store = async (said) => {
    const { edits } = leave;
    try { await action(); } catch (e) { formError(err, e); return false; }
    formError(err, null);
    if (said) announce(t('saved'));
    if (leave.form !== form) return true; // meanwhile on another page
    if (leave.edits !== edits) { // typed while it was saved: still to be saved (maybe by the save that waits)
      if (!waiting) leave.next = null;
      return true;
    }
    leave.dirty = false;
    if (leave.next) saved(); // the person was on the way to another page
    return true;
  };
  // one after the other: an older save that is still on its way must not overwrite a newer one
  let last = null, waiting = 0;
  const save = (said = true) => {
    const before = last;
    const mine = (async () => {
      if (before) {
        waiting++;
        const done = await before.finally(() => { waiting--; });
        if (done && (leave.form !== form || !leave.dirty)) return true; // that one has saved everything
      }
      return store(said);
    })();
    last = mine;
    return mine.finally(() => { if (last === mine) last = null; });
  };
  const form = h('form', { novalidate: true, onsubmit: (ev) => { ev.preventDefault(); return save(); } }, content, err,
    h('div', { class: 'row-actions' }, h('button', { class: 'btn primary', type: 'submit' }, t('save')), more?.(save, err)));
  guards.set(form, save);
  return form;
}

/**
 * The save of a form that leads on to another page. One save at a time: whoever asks again meanwhile gets the same one, and it
 * goes on until nothing typed is left. form(): the guarded form; store() saves and gives false or what to do afterwards.
 */
export function saveOnce(form, store) {
  let running = null;
  return () => running ||= (async () => {
    for (;;) {
      const { edits } = leave;
      const done = await store();
      if (!done) return false;
      const here = leave.form === form();
      if (here && leave.edits !== edits) continue;
      announce(t('saved'));
      if (here) done();
      return true;
    }
  })().finally(() => { running = null; });
}
