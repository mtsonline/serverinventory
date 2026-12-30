// The own messages about warnings: the sign at the top, the list, and how they come (in the profile).
import { h, field, announce, uid } from '../dom.js?v=0.17.0';
import { get, post, put } from '../api.js?v=0.17.0';
import { t, fmtDate } from '../i18n.js?v=0.17.0';
import { state, app, goto } from '../state.js?v=0.17.0';
import { page, errBox, formError, table, rowButton, confirmDialog, fold } from '../ui.js?v=0.17.0';
import { seesConnections } from '../connect/common.js?v=0.17.0';
import { LEVELS, levelBadge, describe, seesWarnings } from './common.js?v=0.17.0';

export const seesNotices = (who) => seesWarnings(who) || seesConnections(who);

const HEADS = { raised: 'notice.what', higher: 'notice.head_higher', more: 'notice.head_more', unmuted: 'notice.head_unmuted', resolved: 'notice.head_resolved' };
const level = (n) => t(`warn.level_${LEVELS[n.level]}`);

/** A message in one line, as in the mail; the level of a new warning is beside it. */
function headline(n) {
  if (!n.warning) return t(n.kind === 'collector_down' ? 'notice.collector_down' : 'notice.collector_up');
  return t(HEADS[n.kind], { level: level(n), what: t(`warn.rule_${n.warning.rule}`), host: n.warning.host_name });
}

// ------------------------------------------------------------ the sign at the top

let known = null; // unread messages at the last look; null: not looked yet
let timer = 0;

/** Asks how many messages are unread and shows it. Says so when there are more than before. */
export async function refreshBell() {
  clearTimeout(timer);
  const bell = document.getElementById('bell');
  if (!state.me || !seesNotices()) { bell.hidden = true; known = null; return; }
  try {
    const { unread } = await get('/me/notices/count');
    const n = unread >= 100 ? t('notice.more', { n: unread }) : String(unread);
    bell.hidden = false;
    bell.setAttribute('aria-label', unread ? t('notice.bell', { n }) : t('notice.bell_none'));
    const count = document.getElementById('bell-count');
    count.textContent = unread >= 100 ? '99+' : n;
    count.hidden = !unread;
    if (known !== null && unread > known) announce(t('notice.new', { n }));
    known = unread;
  } catch { /* offline or logged out: the page itself says so */ }
  if (!document.hidden) timer = setTimeout(refreshBell, 60_000);
}
document.addEventListener('visibilitychange', () => { if (!document.hidden) refreshBell(); else clearTimeout(timer); });

// ------------------------------------------------------------ the list

const STATES = [['', 'notice.state_todo'], ['new', 'notice.state_new'], ['done', 'notice.state_done']];
const NONE = { '': 'notice.none', new: 'notice.none_new', done: 'notice.none_done' };

export async function noticesView(query) {
  const f = Object.fromEntries(new URLSearchParams(query || ''));
  const d = await get(`/me/notices?${new URLSearchParams(f)}`);
  refreshBell();
  const open = (change) => {
    const q = new URLSearchParams(Object.entries({ ...f, page: '', ...change }).filter(([, v]) => v));
    goto(`#/notices${q.size ? `?${q}` : ''}`);
  };
  const err = errBox();
  const mark = async (what, action) => {
    try { await post('/me/notices', { ...what, action }); announce(t('notice.marked')); await app.route(); } catch (e) { formError(err, e); }
  };
  const choice = h('select', { onchange: () => open({ state: choice.value }) }, STATES.map(([v, l]) => h('option', { value: v, selected: (f.state || '') === v }, t(l))));
  const id = uid('notice');
  const row = (n) => {
    const text = headline(n);
    const one = { ids: [n.id] };
    const href = n.warning ? `#/hosts/${n.warning.host_id}` : '#/connections';
    // opening it means that it has been read
    const link = h('a', { href, onclick: () => { if (!n.read_at) post('/me/notices', { ...one, action: 'read' }).then(refreshBell, () => {}); } }, text);
    return h('tr', { class: n.read_at ? null : 'unread' }, h('td', {}, levelBadge(LEVELS[n.level])),
      h('th', { scope: 'row' }, link, n.read_at ? null : h('span', { class: 'normal muted' }, ` (${t('notice.unread')})`),
        n.warning && n.kind !== 'resolved' ? h('span', { class: 'block normal' }, describe(n.warning), n.warning.resolved_at ? h('span', { class: 'block muted' }, t('notice.now_over')) : null) : null),
      h('td', {}, fmtDate(n.at)),
      h('td', {}, h('div', { class: 'row-actions' }, n.done_at ? rowButton(t('notice.undone'), text, () => mark(one, 'undone')) : [
        n.read_at ? rowButton(t('notice.unread_again'), text, () => mark(one, 'unread')) : rowButton(t('notice.read'), text, () => mark(one, 'read')),
        rowButton(t('notice.done'), text, () => mark(one, 'done'))])));
  };
  const pages = Math.max(1, Math.ceil(d.total / d.limit));
  const turn = (n, label) => h('button', { type: 'button', class: 'btn', disabled: n < 1 || n > pages, onclick: () => open({ page: String(n) }) }, label);
  page(t('nav.notices'), h('p', { class: 'help' }, t('notice.help')), h('p', {}, h('a', { class: 'btn', href: '#/profile', onclick: () => sessionStorage.setItem('si-open-notify', '1') }, t('notice.settings'))),
    field(t('notice.state'), choice), err,
    d.total ? [h('p', { id }, t('notice.count', { n: d.total }), pages > 1 ? ` · ${t('pager.page', { n: d.page, of: pages })}` : null),
      f.state === 'done' ? null : h('div', { class: 'actions' }, h('button', { type: 'button', class: 'btn', onclick: () => mark({ all: true }, 'read') }, t('notice.read_all')),
        h('button', { type: 'button', class: 'btn', onclick: () => confirmDialog(t('notice.done_all'), t('notice.done_all_text'), t('notice.done_all'), () => mark({ all: true }, 'done')) }, t('notice.done_all'))),
      table(id, [t('warn.level'), t('notice.message'), t('notice.time'), t('key.action')], d.notices.map(row)),
      pages > 1 ? h('nav', { class: 'pager', 'aria-label': t('pager.label') }, turn(d.page - 1, t('pager.back')), turn(d.page + 1, t('pager.next'))) : null]
      : h('p', { class: 'muted' }, t(NONE[f.state || ''])));
}

// ------------------------------------------------------------ how they come

const CHOICES = ['off', 'now', 'daily'];

/** The part "notifications" in the profile: per level and, below, this device. */
export async function noticeSettings(device) {
  if (!seesNotices()) return fold('notify', t('push.title'), device);
  const now = await get('/me/notice-settings');
  const err = errBox();
  const parts = {};
  const levels = LEVELS.slice(1).map((id) => {
    const c = now[id];
    const p = parts[id] = {
      app: h('input', { type: 'checkbox', checked: c.app }), push: h('input', { type: 'checkbox', checked: c.push }),
      mail: h('select', {}, CHOICES.map(v => h('option', { value: v, selected: c.mail === v }, t(`notice.mail_${v}`)))),
    };
    return h('fieldset', {}, h('legend', {}, levelBadge(id)), field(t('notice.in_app'), p.app), field(t('notice.on_devices'), p.push), field(t('notice.by_mail'), p.mail));
  });
  const hour = h('select', {}, Array.from({ length: 24 }, (_, n) => h('option', { value: String(n), selected: now.digest_hour === n }, `${String(n).padStart(2, '0')}:00`)));
  const mine = h('input', { type: 'checkbox', checked: now.only_mine });
  return fold('notify', t('push.title'), h('form', { onsubmit: async (ev) => {
    ev.preventDefault();
    const body = { digest_hour: Number(hour.value), only_mine: mine.checked };
    for (const [id, p] of Object.entries(parts)) body[id] = { app: p.app.checked, push: p.push.checked, mail: p.mail.value };
    try { await put('/me/notice-settings', body); formError(err, null); announce(t('saved')); } catch (e) { formError(err, e); }
  } }, h('h3', {}, t('notice.how')), h('p', { class: 'help' }, t('notice.how_help')), levels, h('p', { class: 'help' }, t('notice.undelivered')),
  now.devices ? null : h('p', { class: 'notice' }, t('notice.no_device')),
  field(t('notice.digest_hour'), hour, { help: t('notice.digest_help') }), field(t('notice.only_mine'), mine, { help: t('notice.only_mine_help') }), err,
  h('button', { class: 'btn primary', type: 'submit' }, t('save'))), device);
}
