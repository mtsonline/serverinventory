// A distribution: one row for each value with its number, its share and a bar. Table and chart are the same thing.
import { h, uid } from '../dom.js?v=0.13.0';
import { t, lang } from '../i18n.js?v=0.13.0';

export const num = (n) => new Intl.NumberFormat(lang).format(n);

/** What has to be said about counts: values left out, entries that count more than once or not at all. */
export function remarks(d, g) {
  const sum = d.items.reduce((n, x) => n + x.count, 0);
  return [d.more ? h('p', { class: 'notice' }, t('list.more_values', { n: num(d.more) })) : null,
    sum > d.total ? h('p', { class: 'help' }, t('list.twice', { by: g.label })) : null,
    !d.more && sum < d.total ? h('p', { class: 'help' }, t('list.left_out', { by: g.label, n: num(d.total - sum) })) : null].filter(Boolean);
}

const percent = (n) => new Intl.NumberFormat(lang, { style: 'percent', maximumFractionDigits: n < 0.1 ? 1 : 0 }).format(n);

/**
 * d: answer of /counts; g: {label, name(value, label), count: heading of the numbers, href(value), colour(value)}.
 * tile: {id: of the heading that names it, rows}: only the first ones, without a heading of its own.
 */
export function shareTable(d, g, tile) {
  const id = tile?.id || uid('shares');
  const FIRST = tile?.rows || 25;
  const top = Math.max(...d.items.map(x => x.count), 1);
  const row = (x) => {
    const bar = h('span', { class: `bar ${g.colour?.(x.value) || ''}`.trim(), 'aria-hidden': 'true' });
    bar.style.setProperty('--part', `${(x.count / top) * 100}%`);
    return h('tr', {}, h('th', { scope: 'row' }, h('a', { href: g.href(x.value) }, g.name(x.value, x.label))), h('td', { class: 'number' }, num(x.count)), h('td', { class: 'number' }, percent(x.count / d.total)), h('td', { class: 'bar-cell' }, bar));
  };
  const body = h('tbody', {}, d.items.slice(0, FIRST).map(row));
  const more = d.items.length > FIRST && !tile ? h('button', { type: 'button', class: 'btn', onclick: () => {
    const l = d.items.slice(FIRST).map(row);
    body.append(...l); more.remove(); l[0].querySelector('a').focus();
  } }, t('list.all_values', { n: d.items.length })) : null;
  return h('div', { class: 'chart' }, tile ? null : h('h2', { id }, t('list.chart_title', { by: g.label })), ...remarks(d, g),
    h('div', { class: 'table-wrap', tabindex: '0', role: 'region', 'aria-labelledby': id }, h('table', { class: 'shares', 'aria-labelledby': id },
      h('thead', {}, h('tr', {}, h('th', { scope: 'col' }, g.label), h('th', { scope: 'col', class: 'number' }, g.count), h('th', { scope: 'col', class: 'number' }, t('list.share')), h('td', { 'aria-hidden': 'true' }))), body)), more);
}
