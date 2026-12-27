// Shared by the pages about watched folders: rights, states, what a change says.
import { h } from '../dom.js?v=0.14.0';
import { t, lang, fmtDate } from '../i18n.js?v=0.14.0';
import { canSomewhere } from '../inventory/common.js?v=0.14.0';
import { bytes } from '../connect/common.js?v=0.14.0';

export const SEE_FOLDERS = 'folders.view', EDIT_FOLDERS = 'folders.edit';
export const seesFolders = (who) => canSomewhere(SEE_FOLDERS, who);

/** The states of a folder, those that need somebody first. */
export const FOLDER_STATES = ['changed', 'partly', 'unread', 'missing', 'new', 'ok'];
const LOOK = { changed: ['soft', '◆'], ok: ['good', '✓'] };

export const folderBadge = (s) => {
  const [cls, sign] = LOOK[s] || ['none', '○'];
  return h('span', { class: `state ${cls}` }, h('span', { 'aria-hidden': 'true' }, `${sign} `), t(`folder.state_${s}`));
};
export const folderHref = (f) => `#/folders/${f.id}`;

const num = (n) => new Intl.NumberFormat(lang).format(n);

/** "2 new, 1 changed": the changes nobody has accepted yet; null without any. */
export function openText(f) {
  const parts = [['added', 'folder.n_new'], ['changed', 'folder.n_changed'], ['gone', 'folder.n_gone']].filter(([k]) => f[k]).map(([k, key]) => t(key, { n: num(f[k]) }));
  return parts.length ? parts.join(', ') : null;
}

const WHAT = { kind: 'folder.what_kind', content: 'folder.what_content', mode: 'folder.what_mode', owner: 'folder.what_owner' };
const KIND = { file: 'folder.kind_file', dir: 'folder.kind_dir', link: 'folder.kind_link', other: 'folder.kind_other', unclear: 'folder.kind_unclear' };

/** "changed: content, rights" */
export function changeText(c) {
  if (c.kind !== 'changed') return t(c.kind === 'new' ? 'folder.is_new' : 'folder.is_gone');
  return t('folder.is_changed', { what: c.what.map(w => t(WHAT[w])).join(', ') });
}

/** One side of a change. what: only these properties, as only they differ; empty: all. */
export function entryText(e, what) {
  if (!e) return h('span', { class: 'muted' }, t('folder.not_there'));
  const all = !what.length;
  const rows = [
    all || what.includes('kind') ? [t('folder.what_kind'), t(KIND[e.kind])] : null,
    (all || what.includes('content')) && e.kind === 'file' ? [t('folder.size'), bytes(e.size)] : null,
    (all || what.includes('content')) && e.time ? [t('folder.time'), fmtDate(e.time * 1000)] : null,
    (all || what.includes('content')) && e.sum ? [t('folder.sum'), h('code', {}, e.sum)] : null,
    (all || what.includes('mode')) && e.mode ? [t('folder.what_mode'), h('code', {}, e.mode)] : null,
    (all || what.includes('owner')) && e.owner ? [t('folder.what_owner'), h('code', {}, e.owner)] : null].filter(Boolean);
  return h('dl', { class: 'brief' }, rows.map(([k, v]) => h('div', {}, h('dt', {}, `${k}:`), h('dd', {}, v))));
}
