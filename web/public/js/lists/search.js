// One field for everything: servers, addresses, domains, applications, containers, packages, networks, lists, people.
import { h, field } from '../dom.js?v=0.24.0';
import { get } from '../api.js?v=0.24.0';
import { t } from '../i18n.js?v=0.24.0';
import { goto } from '../state.js?v=0.24.0';
import { page, errBox, formError } from '../ui.js?v=0.24.0';
import { listHref } from './list.js?v=0.24.0';
import { num } from './shares.js?v=0.24.0';

const SHORTEST = 2; // letters the API wants

/** The field with its button; also on the start page. */
export function searchForm(value = '', go = (q) => goto(listHref('search', { q }))) {
  const input = h('input', { type: 'search', autocomplete: 'off', maxlength: '200', value });
  const err = errBox();
  const form = h('form', { class: 'search', role: 'search', 'aria-label': t('search.label'), onsubmit: (ev) => {
    ev.preventDefault();
    const q = input.value.trim(), short = q.length < SHORTEST;
    err.textContent = short ? t('err.search_short') : ''; err.hidden = !short;
    if (short) input.focus(); else go(q);
  } }, field(t('search.field'), input, { help: t('search.help') }), h('button', { class: 'btn primary' }, t('search.button')), err);
  return Object.assign(form, { input });
}

const one = (x) => ({ updates: listHref('hosts', { update: x.name }), contacts: listHref('hosts', { contact: x.id }) })[x.kind] || `#/${x.kind}/${x.id}`;
/** Where all of them are; networks and lists have a page without a filter. */
const all = (kind, q) => (['networks', 'lists', 'contacts'].includes(kind) ? `#/${kind}` : listHref(kind, { q }));

export async function searchView(query) {
  const first = new URLSearchParams(query || '').get('q') || '';
  const err = errBox(), out = h('div', {});
  const status = h('p', { role: 'status', class: 'count' });
  let turn = 0;

  async function load(q) {
    const mine = ++turn;
    history.replaceState(null, '', listHref('search', { q }));
    try {
      const l = await get(`/search?${new URLSearchParams({ q })}`);
      if (mine !== turn) return;
      formError(err, null);
      status.textContent = l.length ? t('search.count', { n: num(l.reduce((n, x) => n + x.total, 0)), q }) : t('search.none', { q });
      out.replaceChildren(...l.map(x => h('section', { class: 'card' }, h('h2', {}, t(`nav.${x.kind}`), ' ', h('span', { class: 'normal' }, `(${num(x.total)})`)),
        h('ul', { class: 'plain hits' }, x.items.map(i => h('li', {}, h('a', { href: one(i) }, i.name), i.detail ? h('span', { class: 'muted' }, ` · ${i.kind === 'updates' ? t('search.missing_on', { n: num(Number(i.detail)) }) : i.detail}`) : null))),
        x.total > x.items.length ? h('p', {}, h('a', { href: all(x.kind, q) }, t('search.all', { kind: t(`nav.${x.kind}`) }))) : null)));
    } catch (e) { if (mine === turn) formError(err, e); }
  }

  const form = searchForm(first, load);
  page(t('nav.search'), form, err, status, out);
  if (first) await load(first); else form.input.focus();
}
