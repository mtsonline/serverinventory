// Shared by the pages about connections: rights, states, values the collector found.
import { h } from '../dom.js?v=0.26.0';
import { t, tx, lang, fmtDate, num } from '../i18n.js?v=0.26.0';
import { can, canSomewhere } from '../inventory/common.js?v=0.26.0';

export const SEE = 'connect.view', CHANGE = 'connect.edit', TRUST = 'connect.trust', CHECK = 'connect.check', SCAN = 'connect.scan';
/** The person may see all connections and credentials. */
export const seesConnections = (who) => can(SEE, who) || can(CHANGE, who);
export const mayTrust = (who) => canSomewhere(TRUST, who);
export const mayScan = (who) => canSomewhere(SCAN, who);

/** Why the way through an outpost does not work. */
export const outpostDetail = (d) => (['gone', 'not_set_up', 'offline', 'other_key', 'not_allowed', 'no_app', 'old_program'].includes(d) ? t(`check.outpost_${d}`) : d);

/** All states a check can end in, with how much they matter. The sign tells the same as the colour. */
export const STATES = {
  ok: 'good', partial: 'soft', key_changed: 'critical', key_rejected: 'hard', login_failed: 'hard', unreachable: 'hard', jump: 'hard', outpost: 'hard', conflict: 'hard',
  refused: 'hard', unsupported: 'soft', error: 'hard', no_access: 'none', no_helper: 'none', key_new: 'none', new: 'none', off: 'none', outside: 'none',
};
const SIGNS = { good: '✓', soft: '◆', hard: '▲', critical: '✕', none: '○' };

export const stateBadge = (s) => h('span', { class: `state ${STATES[s] || 'none'}` }, h('span', { 'aria-hidden': 'true' }, `${SIGNS[STATES[s] || 'none']} `), t(`check.state_${s}`));

const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB'];
/** 8589934592 -> "8 GiB" */
export function bytes(n) {
  let i = 0;
  while (n >= 1024 && i < units.length - 1) { n /= 1024; i++; }
  return `${new Intl.NumberFormat(lang, { maximumFractionDigits: n < 10 ? 1 : 0 }).format(n)} ${units[i]}`;
}

/** A value in the way its module declares it (field or column f). */
export function value(f, v) {
  if (v === undefined || v === null) return null;
  switch (f?.type) {
    case 'bytes': return bytes(v);
    case 'time': return fmtDate(new Date(v * 1000).toISOString());
    case 'seconds': return v === 0 ? t('value.exact') : t('value.seconds', { n: num(v) });
    case 'choice': return tx(f.options.find(o => o.id === v)?.label) || v;
    case 'number': return num(v);
    // a group and no landmark: a page can have many of them with the same name
    case 'table': return v.length ? h('div', { class: 'table-wrap inner', tabindex: '0', role: 'group', 'aria-label': tx(f.label) }, h('table', { 'aria-label': tx(f.label) },
      h('thead', {}, h('tr', {}, f.columns.map(c => h('th', { scope: 'col' }, tx(c.label))))),
      h('tbody', {}, v.map(r => h('tr', {}, f.columns.map((c, i) => h(i ? 'td' : 'th', i ? {} : { scope: 'row' }, value(c, r[c.id]) ?? t('empty')))))))) : t('value.no_rows');
    default: return typeof v === 'object' ? JSON.stringify(v) : String(v);
  }
}

/** A text to copy, with a button. */
export function copyBox(label, text) {
  const status = h('span', { role: 'status', class: 'muted' });
  return h('div', { class: 'copy' }, h('p', {}, h('strong', {}, label)), h('pre', { tabindex: '0', role: 'region', 'aria-label': label }, h('code', {}, text)),
    h('button', { type: 'button', class: 'btn small', onclick: async () => {
      try { await navigator.clipboard.writeText(text); status.textContent = t('copy.done'); } catch { status.textContent = t('copy.failed'); }
    } }, t('copy.button'), h('span', { class: 'sr-only' }, ` ${label}`)), ' ', status);
}
