// How the levels of the servers have developed: one small chart for each level, all with the same days, and the numbers as a table.
import { h, field, uid } from '../dom.js?v=0.19.1';
import { get } from '../api.js?v=0.19.1';
import { t } from '../i18n.js?v=0.19.1';
import { page, errBox, formError, table } from '../ui.js?v=0.19.1';
import { listHref } from './list.js?v=0.19.1';
import { num } from './shares.js?v=0.19.1';
import { areaFields, dayText } from './common.js?v=0.19.1';
import { WORST, levelBadge } from '../warn/common.js?v=0.19.1';
import { plain, viewBar } from '../layout/common.js?v=0.19.1';

const W = 600, H = 96; // of a drawing; it is as wide as the page

const svg = (tag, attrs) => { const el = document.createElementNS('http://www.w3.org/2000/svg', tag); for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, String(v)); return el; };

/** The course of one level as steps, one for each day; the line at() marks a day. */
function curve(level, days) {
  const top = Math.max(1, ...days.map(d => d[level]));
  const step = W / days.length;
  const y = (n) => H - 4 - (n / top) * (H - 12);
  const line = days.map((d, i) => `${i ? 'L' : 'M'}${(i * step).toFixed(2)} ${y(d[level]).toFixed(2)}H${((i + 1) * step).toFixed(2)}`).join('');
  const el = svg('svg', { viewBox: `0 0 ${W} ${H}`, preserveAspectRatio: 'none', class: `curve ${level}`, 'aria-hidden': 'true' });
  const mark = svg('line', { class: 'mark', y1: 0, y2: H });
  el.append(svg('line', { class: 'base', x1: 0, x2: W, y1: y(0), y2: y(0) }), svg('path', { class: 'area', d: `${line}V${y(0)}H0Z` }), svg('path', { class: 'line', d: line }), mark);
  return { el, top, at: (i) => { mark.setAttribute('x1', (i + 0.5) * step); mark.setAttribute('x2', (i + 0.5) * step); } };
}

/** The charts with one slider for the day: by mouse, finger and keyboard. days: answer of /warnings/history. */
export function historyChart(days) {
  const values = Object.fromEntries(WORST.map(l => [l, h('strong', { class: 'value' })]));
  const curves = Object.fromEntries(WORST.map(l => [l, curve(l, days)]));
  const slider = h('input', { type: 'range', min: '0', max: String(days.length - 1), step: '1', value: String(days.length - 1), oninput: () => show(Number(slider.value)) });
  const text = (d) => dayText(d.day, { weekday: 'short', day: 'numeric', month: 'long', year: 'numeric' });
  function show(i) {
    const d = days[i];
    slider.value = String(i);
    slider.setAttribute('aria-valuetext', `${text(d)}: ${WORST.map(l => `${t(`warn.level_${l}`)} ${num(d[l])}`).join(', ')}`);
    day.textContent = text(d);
    for (const l of WORST) { values[l].textContent = num(d[l]); curves[l].at(i); }
  }
  const day = h('p', { class: 'count' });
  const point = (ev) => { const r = ev.currentTarget.getBoundingClientRect(); show(Math.min(days.length - 1, Math.max(0, Math.floor(((ev.clientX - r.left) / r.width) * days.length)))); };
  const box = h('div', { class: 'history' }, field(t('history.day'), slider, { help: t('history.day_help') }), day,
    WORST.map(l => h('div', { class: 'row' }, h('p', {}, levelBadge(l), ' ', values[l], h('span', { class: 'muted' }, ` · ${t('history.highest', { n: num(curves[l].top === 1 && !days.some(d => d[l]) ? 0 : curves[l].top) })}`)),
      h('div', { class: 'plot', onpointermove: point, onpointerdown: point }, curves[l].el))),
    h('p', { class: 'muted ends' }, h('span', {}, dayText(days[0].day)), h('span', {}, dayText(days[days.length - 1].day))));
  show(days.length - 1);
  return box;
}

export async function historyView(query) {
  const f = Object.fromEntries(new URLSearchParams(query || ''));
  const err = errBox(), out = h('div', {});
  let turn = 0;
  async function load() {
    const mine = ++turn;
    history.replaceState(null, '', listHref('history', f));
    bar.show();
    try {
      const days = await get(`/warnings/history?${new URLSearchParams(plain(f))}`);
      if (mine !== turn) return;
      formError(err, null);
      const id = uid('days');
      out.replaceChildren(days.length > 1 ? h('section', { class: 'card' }, h('h2', {}, t('history.chart')), h('p', { class: 'help' }, t('history.scale')), historyChart(days)) : h('p', { class: 'notice' }, t('history.begins')),
        h('section', { class: 'card' }, h('h2', { id }, t('history.table')), table(id, [t('history.date'), ...WORST.map(l => levelBadge(l))], [...days].reverse().map(d => h('tr', {}, h('th', { scope: 'row' }, dayText(d.day)), WORST.map(l => h('td', { class: 'number' }, num(d[l]))))), { class: 'days' })));
    } catch (e) { if (mine === turn) formError(err, e); }
  }
  const choose = (key, label, options, any = t('any')) => {
    const s = h('select', { onchange: () => { if (s.value) f[key] = s.value; else delete f[key]; load(); } }, h('option', { value: '' }, any), options.map(([v, x]) => h('option', { value: String(v), selected: f[key] === String(v) }, x)));
    return field(label, s);
  };
  const bar = await viewBar('history', f);
  page(bar.title || t('nav.history'), bar.about, h('p', { class: 'help' }, t('history.help')), h('div', { class: 'actions' }, h('a', { class: 'btn', href: '#/warnings' }, t('warn.back')), h('button', { type: 'button', class: 'btn', onclick: () => window.print() }, t('list.print'))),
    h('div', { class: 'filter-grid no-print' }, choose('days', t('history.span'), [30, 180, 366].map(n => [n, t('history.days', { n })]), t('history.days', { n: 90 })), await areaFields(choose)), bar.el, err, out);
  await load();
}
