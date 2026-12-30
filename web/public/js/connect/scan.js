// Search for servers in a network, and what the searches found. A find becomes a server only when a person takes it over.
import { h, field, announce, dialog, uid } from '../dom.js?v=0.18.0';
import { get, post, put } from '../api.js?v=0.18.0';
import { t, fmtDate } from '../i18n.js?v=0.18.0';
import { app, goto } from '../state.js?v=0.18.0';
import { page, errBox, formError, table, rowButton } from '../ui.js?v=0.18.0';
import { EDIT, canSomewhere, parseTags, listBoxes } from '../inventory/common.js?v=0.18.0';
import { mayScan, outpostDetail } from './common.js?v=0.18.0';

const LEVEL = { ok: 'good', new: 'none', stopped: 'none', outside: 'none', jump: 'hard', outpost: 'hard', unreachable: 'hard', error: 'hard' };
const SIGN = { good: '✓', none: '○', hard: '▲' };

/** The part "search" on the page of a network; null without the right to search here. */
export async function scanSection(id) {
  if (!mayScan()) return null;
  const path = `/networks/${id}/scan`;
  const first = await get(path).catch(e => { if (e.status === 403) return null; throw e; });
  if (!first) return null;
  const box = h('section', { class: 'card' });
  const err = errBox();
  let timer = null;
  const busy = (s) => s.running || s.waiting;
  const again = () => {
    clearTimeout(timer);
    timer = setTimeout(async () => {
      if (!box.isConnected) return; // another page is open
      try {
        const s = await get(path);
        if (busy(s)) return show(s);
        draw(s);
        announce(t('scan.finished', { state: t(`scan.state_${s.state}`), n: s.found }));
      } catch (e) { formError(err, e); }
    }, 2000);
  };
  const act = (what, message) => async () => {
    try { await post(`${path}/${what}`); draw(await get(path)); announce(t(message)); } catch (e) { formError(err, e); }
  };
  const progress = h('p', {});
  const show = (s) => { // only the numbers, so the focus stays where it is
    progress.textContent = s.running ? t('scan.running', { done: s.done, total: s.total || '…' }) : t(s.collector ? 'scan.waiting' : 'check.no_collector');
    if (busy(s)) again();
  };
  function draw(s) {
    const had = box.contains(document.activeElement);
    const level = LEVEL[s.state];
    const button = busy(s) ? h('button', { type: 'button', class: 'btn', onclick: act('stop', 'scan.stopped') }, t('scan.stop'))
      : h('button', { type: 'button', class: 'btn', onclick: act('start', 'scan.started') }, t('scan.start'));
    box.replaceChildren(h('h2', {}, t('scan.title')), h('p', { class: 'help' }, t('scan.help')),
      ...(s.possible ? [
        busy(s) ? progress : h('p', {}, h('span', { class: `state ${level}` }, h('span', { 'aria-hidden': 'true' }, `${SIGN[level]} `), t(`scan.state_${s.state}`)), s.finished_at ? h('span', { class: 'muted' }, ` · ${fmtDate(s.finished_at)}`) : null),
        !busy(s) && level === 'hard' ? h('p', { class: 'notice' }, t(`scan.help_${s.state}`), s.detail ? ` (${s.state === 'outpost' ? outpostDetail(s.detail) : s.detail})` : null) : null,
        s.own !== 'all' ? h('p', { class: 'notice' }, t(`scan.own_${s.own}`)) : null,
        h('p', {}, s.found ? h('a', { href: `#/found?network=${id}` }, t('scan.found', { n: s.found })) : t('scan.found_none')),
        h('p', { class: 'muted' }, t('scan.settings', { ports: s.ports.join(', '), pace: s.per_second }), ' ', t(s.every_hours ? 'scan.every' : 'scan.manual', { n: s.every_hours }), s.next_at ? ` ${t('scan.next', { time: fmtDate(s.next_at) })}` : null),
        h('div', { class: 'actions' }, button, h('button', { type: 'button', class: 'btn', onclick: () => settingsDialog(path, s, async () => draw(await get(path))) }, t('scan.edit')))]
        : [h('p', { class: 'notice' }, t('scan.too_large'))]).filter(Boolean), err);
    if (had) button.focus();
    show(s);
  }
  draw(first);
  return box;
}

function settingsDialog(path, s, done) {
  const ports = h('input', { type: 'text', value: s.ports.join(', '), autocomplete: 'off', maxlength: '200' });
  const hours = h('input', { type: 'number', min: '0', max: '8760', value: String(s.every_hours) });
  const pace = h('input', { type: 'number', min: '1', max: '1000', value: String(s.per_second) });
  const err = errBox();
  const dlg = dialog(t('scan.edit'), [field(t('scan.ports'), ports, { required: true, help: t('scan.ports_help') }), field(t('scan.hours'), hours, { required: true, help: t('scan.hours_help') }),
    field(t('scan.pace'), pace, { required: true, help: t('scan.pace_help') }), err], [
    h('button', { class: 'btn primary', onclick: async () => {
      // what is no number goes to the server as 0 and is refused there
      try {
        await put(path, { ports: ports.value.split(/[\s,;]+/).filter(Boolean).map(p => (/^\d{1,5}$/.test(p) ? Number(p) : 0)), every_hours: hours.value === '' ? -1 : Number(hours.value), per_second: Number(pace.value) });
        dlg.close(); await done(); announce(t('saved'));
      } catch (e) { formError(err, e); }
    } }, t('save')), h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

/** Dialog: make servers of found addresses. */
async function adoptDialog(list) {
  const lists = await get('/lists');
  const boxes = listBoxes(lists.filter(l => l.can_edit), [], t('import.lists'));
  const tags = h('input', { type: 'text', autocomplete: 'off', maxlength: '1000' });
  const err = errBox();
  const dlg = dialog(t('found.adopt_title', { n: list.length }), [h('p', {}, t('found.adopt_text')),
    h('ul', { class: 'plain' }, list.slice(0, 20).map(f => h('li', {}, f.name ? `${f.name} (${f.ip})` : f.ip))), list.length > 20 ? h('p', { class: 'muted' }, t('import.more', { n: list.length - 20 })) : null,
    field(t('import.tags'), tags, { help: t('host.tags_help') }), boxes.el, err], [
    h('button', { class: 'btn primary', onclick: async () => {
      try {
        await post('/found/adopt', { ids: list.map(f => f.id), tags: parseTags(tags.value), lists: boxes.ids() });
        dlg.close(); announce(t('found.adopted', { n: list.length })); app.route();
      } catch (e) { formError(err, e); }
    } }, t('found.adopt')), h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

export async function foundView(query) {
  const f = Object.fromEntries(new URLSearchParams(query || ''));
  const ignored = f.ignored === 'true';
  const [d, networks] = await Promise.all([get(`/found?${new URLSearchParams(f)}`), get('/networks')]);
  const id = uid('found');
  const open = (change) => {
    const q = new URLSearchParams(Object.entries({ ...f, ...change }).filter(([, v]) => v));
    goto(`#/found${q.size ? `?${q}` : ''}`);
  };
  const net = h('select', { onchange: () => open({ network: net.value }) }, h('option', { value: '' }, t('any')), networks.map(n => h('option', { value: String(n.id), selected: String(n.id) === f.network }, `${n.name} (${n.cidr})`)));
  const hidden = h('input', { type: 'checkbox', checked: ignored, onchange: () => open({ ignored: hidden.checked ? 'true' : '' }) });
  const chosen = new Set();
  const status = h('p', { role: 'status' });
  const picked = () => d.hosts.filter(x => chosen.has(x.id));
  const err = errBox();
  const ignore = async (list, yes) => {
    try { await post('/found/ignore', { ids: list.map(x => x.id), ignored: yes }); announce(t(yes ? 'found.ignored' : 'found.restored', { n: list.length })); app.route(); } catch (e) { formError(err, e); }
  };
  const adopt = canSomewhere(EDIT);
  const start = (list) => adoptDialog(list).catch(e => formError(err, e));
  const buttons = [adopt ? h('button', { type: 'button', class: 'btn primary', onclick: () => start(picked()) }, t('found.adopt_chosen')) : null,
    h('button', { type: 'button', class: 'btn', onclick: () => ignore(picked(), !ignored) }, t(ignored ? 'found.restore_chosen' : 'found.ignore_chosen'))].filter(Boolean);
  const boxes = d.hosts.map(x => h('input', { type: 'checkbox', 'aria-label': t('host.select', { name: x.ip }), onchange: (ev) => { if (ev.target.checked) chosen.add(x.id); else chosen.delete(x.id); show(); } }));
  const show = () => { status.textContent = t('key.chosen', { n: chosen.size }); for (const b of buttons) b.disabled = !chosen.size; };
  show();
  page(t('nav.found'), h('p', { class: 'help' }, t('found.help')), h('div', { class: 'filter-grid' }, field(t('host.network'), net), field(t('found.show_ignored'), hidden)), err,
    d.total ? [h('p', { id }, t(d.total > d.hosts.length ? 'found.count_part' : 'found.count', { n: d.total, shown: d.hosts.length })),
      h('div', { class: 'actions' }, h('button', { type: 'button', class: 'btn', onclick: () => {
        const all = d.hosts.every(x => chosen.has(x.id));
        d.hosts.forEach((x, i) => { boxes[i].checked = !all; if (all) chosen.delete(x.id); else chosen.add(x.id); });
        show();
      } }, t('found.select_all')), buttons), status,
      table(id, [t('host.select_head'), t('host.ip'), t('found.name'), t('host.network'), t('found.ports'), t('found.banner'), t('found.seen'), t('key.action')], d.hosts.map((x, i) => h('tr', {}, h('td', {}, boxes[i]),
        h('th', { scope: 'row' }, x.ip, x.also ? h('span', { class: 'block muted' }, t('found.also', { name: x.also })) : null), h('td', {}, x.name || t('empty')),
        h('td', {}, h('a', { href: `#/networks/${x.network_id}` }, x.network)), h('td', {}, x.ports.join(', ')), h('td', {}, x.banner || t('empty')),
        h('td', {}, fmtDate(x.last_seen), h('span', { class: 'block muted' }, t('found.first', { time: fmtDate(x.first_seen) }))),
        h('td', {}, h('div', { class: 'row-actions' }, adopt ? rowButton(t('found.adopt'), x.ip, () => start([x])) : null, rowButton(t(ignored ? 'found.restore' : 'found.ignore'), x.ip, () => ignore([x], !ignored)))))))]
      : h('p', { class: 'muted' }, t(ignored ? 'found.none_ignored' : 'found.none')));
}
