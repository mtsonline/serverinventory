// What ends when: certificates and the support of systems and applications, as a list by month or as a sheet of one month.
import { h, field, uid } from '../dom.js?v=0.9.0';
import { get } from '../api.js?v=0.9.0';
import { t, lang, zone } from '../i18n.js?v=0.9.0';
import { page, errBox, formError } from '../ui.js?v=0.9.0';
import { listHref } from './list.js?v=0.9.0';
import { num } from './shares.js?v=0.9.0';
import { areaFields, dayText, plusDays, today } from './common.js?v=0.9.0';

const BACK = 10950, AHEAD = 730; // days shown in the list
const MOST = 2000; // entries the API gives
const month = (s) => s.slice(0, 7);
/** The month n months later: ("2027-11", 2) -> "2028-01" */
const plusMonths = (m, n) => { const [y, k] = m.split('-').map(Number); return new Date(Date.UTC(y, k - 1 + n, 1)).toISOString().slice(0, 7); };

export async function calendarView(query) {
  const f = Object.fromEntries(new URLSearchParams(query || ''));
  const now = today(zone);
  let turn = 0;
  const err = errBox(), out = h('div', {});
  const status = h('p', { role: 'status', class: 'count' });

  /** What an entry is about, as a link to exactly these. */
  function entry(x) {
    const area = { network: f.network, list: f.list };
    const [href, text] = {
      certificate: [listHref('sites', { expires: x.day, ...area }), x.count === 1 ? t('calendar.certificate', { name: x.name }) : t('calendar.certificates', { n: num(x.count) })],
      hosts: [listHref('hosts', { os: x.name || 'none', expires: x.day, ...area }), t('calendar.hosts', { name: x.name || t('host.os_none'), n: num(x.count) })],
      apps: [listHref('apps', { name: x.name, expires: x.day, ...area }), t('calendar.apps', { name: `${x.name} ${x.version}`, n: num(x.count) })],
      containers: [listHref('containers', { os: x.name, expires: x.day, ...area }), t('calendar.containers', { name: x.name, n: num(x.count) })],
    }[x.kind];
    return h('a', { href }, text);
  }

  const ask = (from, to) => {
    const q = new URLSearchParams({ from, to });
    for (const k of ['network', 'list']) if (f[k]) q.set(k, f[k]);
    return get(`/calendar?${q}`);
  };

  /** The days of one part of the list. */
  const days = (l) => h('dl', { class: 'facts' }, Object.entries(Object.groupBy(l, x => x.day)).flatMap(([d, own]) => [h('dt', {}, dayText(d, { weekday: 'short', day: 'numeric', month: 'long', year: 'numeric' })),
    h('dd', {}, h('ul', { class: 'plain' }, own.map(x => h('li', {}, entry(x)))))]));

  async function list(mine) {
    const l = await ask(plusDays(now, -BACK), plusDays(now, AHEAD));
    if (mine !== turn) return;
    const [past, ahead] = [l.filter(x => x.day < now), l.filter(x => x.day >= now)];
    status.textContent = l.length ? t('calendar.count', { past: num(past.length), ahead: num(ahead.length) }) : '';
    out.replaceChildren(...(l.length ? [l.length === MOST ? h('p', { class: 'notice' }, t('calendar.more', { n: num(MOST) })) : null, past.length ? h('section', { class: 'card' }, h('h2', {}, `⚠ ${t('calendar.past')}`), h('p', { class: 'help' }, t('calendar.past_help')), days(past)) : null,
      ...Object.entries(Object.groupBy(ahead, x => month(x.day))).map(([m, own]) => h('section', { class: 'card' }, h('h2', {}, dayText(`${m}-01`, { month: 'long', year: 'numeric' })), days(own)))].filter(Boolean) : [h('p', { class: 'muted' }, t('calendar.none'))]));
  }

  async function sheet(mine) {
    const m = f.month || month(now), first = `${m}-01`, last = plusDays(`${plusMonths(m, 1)}-01`, -1);
    const l = await ask(first, last);
    if (mine !== turn) return;
    const id = uid('month');
    const heading = h('h2', { id, tabindex: '-1' }, dayText(first, { month: 'long', year: 'numeric' }));
    const go = (n, key) => h('button', { type: 'button', class: 'btn', onclick: async () => { f.month = n ? plusMonths(m, n) : ''; await load(); out.querySelector('h2')?.focus(); } }, t(key));
    const lead = (new Date(`${first}T12:00:00Z`).getUTCDay() + 6) % 7; // the week begins on Monday
    const cells = [...Array(lead).fill(null), ...Array.from({ length: Number(last.slice(8)) }, (_, i) => plusDays(first, i))];
    while (cells.length % 7) cells.push(null);
    const weeks = Array.from({ length: cells.length / 7 }, (_, i) => cells.slice(i * 7, i * 7 + 7));
    const weekday = (i, w) => new Date(Date.UTC(2024, 0, 1 + i)).toLocaleDateString(lang, { weekday: w, timeZone: 'UTC' });
    status.textContent = t('calendar.month_count', { n: num(l.length) });
    out.replaceChildren(heading, h('div', { class: 'actions' }, go(-1, 'calendar.back'), go(0, 'calendar.now'), go(1, 'calendar.next')),
      h('div', { class: 'table-wrap', tabindex: '0', role: 'region', 'aria-labelledby': id }, h('table', { class: 'month', 'aria-labelledby': id },
        h('thead', {}, h('tr', {}, Array.from({ length: 7 }, (_, i) => h('th', { scope: 'col', abbr: weekday(i, 'long') }, weekday(i, 'short'))))),
        h('tbody', {}, weeks.map(w => h('tr', {}, w.map(d => (d ? h('td', { class: d === now ? 'today' : null }, h('p', { class: 'date' }, String(Number(d.slice(8))), d === now ? ` · ${t('calendar.today')}` : null),
          h('ul', { class: 'plain' }, l.filter(x => x.day === d).map(x => h('li', {}, entry(x))))) : h('td', { class: 'outside' })))))))));
  }

  async function load() {
    const mine = ++turn;
    if (!f.month) delete f.month;
    history.replaceState(null, '', listHref('calendar', f));
    try { await (f.view === 'month' ? sheet : list)(mine); formError(err, null); } catch (e) { if (mine === turn) formError(err, e); }
  }

  const select = (key, label, options) => {
    const s = h('select', { onchange: () => { if (s.value) f[key] = s.value; else delete f[key]; load(); } }, h('option', { value: '' }, t('any')), options.map(([v, x]) => h('option', { value: String(v), selected: f[key] === String(v) }, x)));
    return field(label, s);
  };
  const view = h('select', { onchange: () => { if (view.value) f.view = view.value; else { delete f.view; delete f.month; } load(); } }, h('option', { value: '' }, t('calendar.view_list')), h('option', { value: 'month', selected: f.view === 'month' }, t('calendar.view_month')));
  page(t('nav.calendar'), h('p', { class: 'help' }, t('calendar.help')), h('div', { class: 'actions' }, h('button', { type: 'button', class: 'btn', onclick: () => window.print() }, t('list.print'))),
    h('div', { class: 'filter-grid no-print' }, field(t('host.view'), view), await areaFields(select)), err, status, out);
  await load();
}
