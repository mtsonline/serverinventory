// Sources and suggestions: rights and the states of reading, shared by their pages.
import { h } from '../dom.js?v=0.18.0';
import { t } from '../i18n.js?v=0.18.0';
import { can } from '../inventory/common.js?v=0.18.0';

export const seesSources = (who) => can('sources.edit', who);

const SIGNS = { good: '✓', soft: '◆', hard: '▲', critical: '✕', none: '○' };
/** A state as sign and words, not only as a colour. */
export const mark = (look, text) => h('span', { class: `state ${look}` }, h('span', { 'aria-hidden': 'true' }, `${SIGNS[look]} `), text);

/** Calls work every few seconds until it says that it is done, the element is gone or a quarter of an hour went by. */
export function follow(el, work) {
  const until = Date.now() + 15 * 60000;
  let wait = 1000;
  const next = () => setTimeout(async () => {
    if (!el.isConnected || Date.now() > until) return;
    try { if (await work()) return; } catch { /* offline for a moment: once more */ }
    wait = Math.min(wait * 1.5, 10000);
    next();
  }, wait);
  next();
}
