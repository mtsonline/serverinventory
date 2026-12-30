// Maintenance windows: while work is planned, the messages about warnings wait.
import { h, field, announce, dialog, uid } from '../dom.js?v=0.26.0';
import { get, post, put, del } from '../api.js?v=0.26.0';
import { t, lang, fmtDate, fmtDay, zone, deviceZone, toZoneInput } from '../i18n.js?v=0.26.0';
import { app } from '../state.js?v=0.26.0';
import { page, errBox, formError, table, rowButton, confirmDialog, showError } from '../ui.js?v=0.26.0';
import { can, canSomewhere, areaName } from '../inventory/common.js?v=0.26.0';
import { hostPicker } from '../connect/settings.js?v=0.26.0';
import { num } from '../lists/shares.js?v=0.26.0';
import { WARN, HANDLE } from './common.js?v=0.26.0';

const EVERY = ['', 'day', 'week', 'month'];
const wall = (w) => new Date(`${w.starts}:00Z`); // the time as written, read as UTC
const inUTC = (d, options) => d.toLocaleString(lang === 'en' ? 'en-GB' : 'de-AT', { ...options, timeZone: 'UTC' });

/** When it is, in words: "every Tuesday at 03:00, for 2 hours". */
function when(w) {
  const d = wall(w), time = inUTC(d, { timeStyle: 'short' }), day = inUTC(d, { weekday: 'long' }), nth = Math.ceil(d.getUTCDate() / 7);
  const text = w.every === '' ? t('maintenance.when_once', { date: fmtDay(d), time }) : w.every === 'day' ? t('maintenance.when_day', { time })
    : w.every === 'week' ? t('maintenance.when_week', { day, time }) : nth === 5 ? t('maintenance.when_last', { day, time }) : t('maintenance.when_month', { n: nth, day, time });
  const long = w.minutes % 60 ? t('maintenance.for_minutes', { n: num(w.minutes) }) : w.minutes === 60 ? t('maintenance.for_hour') : t('maintenance.for_hours', { n: num(w.minutes / 60) });
  return [text, long, w.zone === (zone || deviceZone()) ? '' : t('maintenance.in_zone', { zone: w.zone }), w.every && wall(w) > new Date() ? t('maintenance.from', { date: fmtDay(d) }) : '', w.until ? t('maintenance.last', { date: fmtDay(`${w.until}T00:00:00Z`) }) : ''].filter(Boolean).join(', ');
}

const place = (w) => (w.kind === '' ? t('maintenance.at_all') : w.kind === 'hidden' ? t('connection.hidden') : h('a', { href: `#/${w.kind}/${w.at}` }, w.name));
const titleOf = (w) => w.title || t('connection.hidden');
const stand = (w) => (w.running_until ? h('span', { class: 'state soft' }, h('span', { 'aria-hidden': 'true' }, '◆ '), t('maintenance.running', { time: fmtDate(w.running_until) }))
  : w.next ? t('maintenance.next', { time: fmtDate(w.next) }) : h('span', { class: 'muted' }, t('maintenance.over')));

/** Dialog to plan (w missing) or change a window. at: {kind, id, name} where it holds; missing: the person chooses. */
async function windowDialog(w, at) {
  const now = new Date(Math.ceil(Date.now() / 3e5) * 3e5).toISOString();
  const zoneName = w?.zone || zone || deviceZone();
  const title = h('input', { type: 'text', maxlength: '200', value: w?.title || '', autocomplete: 'off' });
  const starts = h('input', { type: 'datetime-local', value: w?.starts || toZoneInput(now) });
  const hours = h('input', { type: 'number', min: '0', step: 'any', value: String(w ? w.minutes / 60 : 2) });
  const every = h('select', {}, EVERY.map(x => h('option', { value: x, selected: x === w?.every }, t(`maintenance.every_${x || 'once'}`))));
  const until = h('input', { type: 'date', value: w?.until || '' });
  const critical = h('input', { type: 'checkbox', checked: !!w?.critical });
  const untilField = field(t('maintenance.until'), until, { help: t('maintenance.until_help') });
  let where = null, chosen = () => at;
  if (!w && !at) {
    const [networks, lists] = await Promise.all([get('/networks'), get('/lists')]);
    const kinds = [...(can(HANDLE) ? [''] : []), 'hosts', ...(networks.length ? ['networks'] : []), ...(lists.length ? ['lists'] : [])];
    const kind = h('select', {}, kinds.map(k => h('option', { value: k }, t(`maintenance.kind_${k || 'all'}`))));
    const pick = (list, name) => h('select', {}, h('option', { value: '' }, t('choose')), list.map(x => h('option', { value: String(x.id) }, name(x))));
    const net = pick(networks, areaName), list = pick(lists, x => x.name), host = hostPicker(t('nav.host'), t('connection.jump_search'));
    const parts = { hosts: host.el, networks: field(t('host.network'), net, { required: true }), lists: field(t('maintenance.kind_lists'), list, { required: true }) };
    const show = () => { for (const k of Object.keys(parts)) parts[k].hidden = kind.value !== k; };
    kind.addEventListener('change', show); show();
    where = [field(t('maintenance.where'), kind), ...Object.values(parts)];
    chosen = () => {
      const id = { '': 0, hosts: host.get(), networks: Number(net.value), lists: Number(list.value) }[kind.value];
      return kind.value && !id ? null : { kind: kind.value, id };
    };
  }
  const showUntil = () => { untilField.hidden = every.value === ''; };
  every.addEventListener('change', showUntil); showUntil();
  const err = errBox();
  const save = h('button', { class: 'btn primary', onclick: async () => {
    const to = w ? { kind: w.kind, id: w.at } : chosen();
    if (!to) { err.textContent = t('err.maintenance_place'); err.hidden = false; return; }
    save.disabled = true;
    try {
      await (w ? put : post)(`/maintenance${w ? `/${w.id}` : ''}`, { kind: to.kind, at: to.id, title: title.value, starts: starts.value.slice(0, 16), zone: zoneName, minutes: Math.round(Number(hours.value) * 60),
        every: every.value, until: every.value ? until.value : '', critical: critical.checked });
      dlg.close(); announce(t('saved')); app.route();
    } catch (e) { formError(err, e); } finally { save.disabled = false; }
  } }, t('save'));
  const dlg = dialog(`${t(w ? 'maintenance.edit' : 'maintenance.new')}${at?.name ? ` (${at.name})` : ''}`, [field(t('maintenance.title'), title, { required: true, help: t('maintenance.title_help') }), where,
    field(t('maintenance.starts'), starts, { required: true, help: t('maintenance.starts_help', { zone: zoneName }) }), field(t('maintenance.hours'), hours, { required: true }), field(t('maintenance.every'), every, { help: t('maintenance.every_help') }), untilField,
    field(t('maintenance.critical'), critical, { help: t('maintenance.critical_help') }), err], [save, h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

function remove(w) {
  const on = !!w.running_until;
  confirmDialog(t(on ? 'maintenance.end_title' : 'maintenance.delete_title', { name: w.title }), t(on ? w.every ? 'maintenance.end_text_all' : 'maintenance.end_text' : 'maintenance.delete_text'), t(on ? 'maintenance.end' : 'delete'),
    async () => { await del(`/maintenance/${w.id}`); announce(t(on ? 'maintenance.ended' : 'maintenance.deleted')); app.route(); });
}

function windowTable(label, list, withPlace, at) {
  const edit = list.some(w => w.can_edit);
  return table(label, [t('maintenance.title'), ...(withPlace ? [t('maintenance.where')] : []), t('maintenance.when'), t('maintenance.state'), ...(edit ? [t('key.action')] : [])], list.map(w => h('tr', {},
    h('th', { scope: 'row' }, titleOf(w)), withPlace ? h('td', {}, place(w)) : null, h('td', {}, when(w), w.critical ? h('span', { class: 'block muted' }, t('maintenance.critical')) : null), h('td', {}, stand(w)),
    edit ? h('td', {}, w.can_edit ? h('div', { class: 'row-actions' }, rowButton(t('edit'), titleOf(w), () => windowDialog(w, w.kind ? { kind: w.kind, id: w.at, name: w.name } : at).catch(showError)),
      rowButton(t(w.running_until ? 'maintenance.end' : 'delete'), titleOf(w), () => remove(w), 'danger')) : null) : null)));
}

const newButton = (at, cls = 'btn') => h('p', {}, h('button', { type: 'button', class: cls, onclick: () => windowDialog(null, at).catch(showError) }, t('maintenance.new')));

/** All windows the person may see. */
export async function maintenanceView() {
  const list = await get('/maintenance');
  const id = uid('maintenance');
  page(t('nav.maintenance'), h('p', { class: 'help', id }, t('maintenance.help')), canSomewhere(HANDLE) ? newButton(undefined, 'btn primary') : null,
    list.length ? windowTable(id, list, true) : h('p', { class: 'muted' }, t('maintenance.none')), h('p', {}, h('a', { class: 'btn', href: '#/warnings' }, t('warn.back'))));
}

/** The windows on the page of a server (also those of its lists and networks), a network or a list; null without the right to see warnings there. */
export async function maintenanceSection(kind, id, name) {
  if (!canSomewhere(WARN)) return null;
  const host = kind === 'hosts';
  const all = await get(`/maintenance${host ? `?host=${id}` : ''}`).catch(e => { if (e.status === 403) return null; throw e; });
  if (!all) return null;
  const list = host ? all : all.filter(w => w.kind === kind && w.at === Number(id));
  const label = uid('maintenance');
  const section = h('section', { class: 'card' }, h('h2', { id: label }, t('nav.maintenance')), h('p', { class: 'help' }, t('maintenance.help')), list.length ? windowTable(label, list, host) : h('p', { class: 'muted' }, t('maintenance.none_here')),
    canSomewhere(HANDLE) ? newButton({ kind, id: Number(id), name }) : null);
  const on = list.find(w => w.running_until);
  // on the page of a server right at the top: why nobody is told at the moment
  section.notice = on ? h('p', { class: 'notice' }, t('maintenance.notice', { time: fmtDate(on.running_until), what: titleOf(on) })) : null;
  return section;
}
