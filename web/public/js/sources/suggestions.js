// Suggestions: what was found in sources and on websites. Nothing of it counts before a person accepts it.
import { h, field, announce, dialog, uid } from '../dom.js?v=0.20.0';
import { get, post } from '../api.js?v=0.20.0';
import { t, fmtDate } from '../i18n.js?v=0.20.0';
import { app } from '../state.js?v=0.20.0';
import { page, errBox, formError, rowButton } from '../ui.js?v=0.20.0';
import { CONTACTS_EDIT, can, joined, seesContacts } from '../inventory/common.js?v=0.20.0';
import { DUTIES } from '../inventory/notes.js?v=0.20.0';
import { LEGAL } from '../privacy/common.js?v=0.20.0';
import { listHref } from '../lists/list.js?v=0.20.0';
import { num } from '../lists/shares.js?v=0.20.0';
import { follow, mark, seesSources } from './common.js?v=0.20.0';

const WHAT = ['contact', 'purpose', 'legal', 'retention', 'processor', 'subjects', 'recipient', 'measures', 'comment', 'created', 'changed'];
const NOTES = ['comment', 'created', 'changed']; // these become a comment
const NAMES = ['processor', 'recipient']; // these are added to what is entered
const STATES = ['open', 'accepted', 'dismissed'];
const PER_PAGE = 50;

const legal = (letters) => h('ul', { class: 'plain' }, letters.map(l => h('li', {}, t(`privacy.legal_${l}`))));

/** What a suggestion says. */
function said(g) {
  const v = g.value;
  switch (g.what) {
    case 'contact': return joined([[h('strong', {}, v.name || v.email), v.unit ? ` (${t('contact.unit')})` : null], ...(v.email && v.name ? [v.email] : []), ...(v.phone ? [v.phone] : [])]);
    case 'legal': return legal(v.legal);
    case 'processor': case 'recipient': return h('strong', {}, v.name);
    default: return h('span', { class: 'description' }, v.text);
  }
}
const label = (g) => (g.what === 'contact' ? `${t('duty.title')}: ${t(`duty.${g.value.duty}`)}` : t(`suggestion.what_${g.what}`));
/** In words, for the names of its buttons. */
const about = (g) => `${label(g)}, ${g.name}`;

/** What is entered there so far. */
function now(g) {
  if (!g.now) return null;
  const text = g.what === 'legal' ? legal(g.now.split(',')) : NAMES.includes(g.what) && g.now === 'none' ? t(g.what === 'processor' ? 'privacy.processing_none' : 'privacy.recipients_none') : g.now;
  return h('div', { class: 'muted' }, h('p', {}, t('suggestion.now')), text);
}

/** Where it stands, with the text around it. */
function places(g) {
  const link = (p) => (p.source ? [h('strong', {}, p.source), ': ', h('code', {}, p.file), p.line ? `, ${t('suggestion.line', { n: p.line })}` : null]
    : [`${t('suggestion.from_visit')}: `, /^https?:\/\//.test(p.file) ? h('a', { href: p.file, target: '_blank', rel: 'noopener noreferrer' }, p.file, h('span', { class: 'sr-only' }, ` ${t('suggestion.new_tab')}`)) : p.file]);
  return h('details', {}, h('summary', {}, t(g.places.length === 1 ? 'suggestion.place' : 'suggestion.places', { n: g.places.length }), h('span', { class: 'sr-only' }, ` ${about(g)}`)),
    h('ul', { class: 'plain' }, g.places.map(p => h('li', {}, h('p', {}, link(p), h('span', { class: 'muted block' }, t('suggestion.seen', { time: fmtDate(p.seen_at) }))),
      p.model ? h('p', {}, mark('none', t('suggestion.by_model'))) : null,
      p.verified ? null : h('p', {}, mark('soft', t('suggestion.unverified'))),
      p.excerpt ? h('blockquote', { class: 'description excerpt' }, p.excerpt) : h('p', { class: 'muted' }, t('suggestion.no_excerpt'))))));
}

/**
 * Dialog to accept g with changes. left: accepting it as it is did not work, because something else is
 * entered there or several contacts fit.
 */
async function acceptDialog(g, done, left) {
  const v = g.value, contact = g.what === 'contact';
  const contacts = contact && seesContacts() ? await get('/contacts') : null;
  const input = (value, attrs) => h('input', { type: 'text', autocomplete: 'off', value: value || '', ...attrs });
  let fields, take, who = null;
  if (contact) {
    const duty = h('select', {}, DUTIES.map(d => h('option', { value: d, selected: d === v.duty }, t(`duty.${d}`))));
    const name = input(v.name, { maxlength: '200' }), email = input(v.email, { type: 'email', maxlength: '320' }), phone = input(v.phone, { inputmode: 'tel', maxlength: '50' });
    const unit = h('input', { type: 'checkbox', checked: !!v.unit });
    const same = (contacts || []).filter(c => (v.email ? c.email.toLowerCase() === v.email.toLowerCase() : c.name.toLowerCase() === v.name.toLowerCase()));
    const fresh = can(CONTACTS_EDIT);
    who = contacts && h('select', {}, fresh ? h('option', { value: '0' }, t('suggestion.new_contact')) : h('option', { value: '' }, t('choose')),
      contacts.map(c => h('option', { value: String(c.id), selected: same.length === 1 && same[0].id === c.id }, c.email ? `${c.name} (${c.email})` : c.name)));
    const own = h('div', {}, field(t('area.name'), name, { required: true }), field(t('suggestion.unit'), unit), field(t('contact.email'), email), field(t('contact.phone'), phone));
    const show = () => { own.hidden = !!who && who.value !== '0'; };
    who?.addEventListener('change', show); show();
    fields = [field(t('duty.duty'), duty), who ? field(t('duty.who'), who) : null, own];
    take = () => ({ duty: duty.value, unit: unit.checked, name: name.value.trim(), email: email.value.trim(), phone: phone.value.trim() });
  } else if (g.what === 'legal') {
    const boxes = LEGAL.map(l => h('input', { type: 'checkbox', value: l, checked: v.legal.includes(l) }));
    fields = h('fieldset', { class: 'choices' }, h('legend', {}, t('privacy.legal')), boxes.map(b => field(t(`privacy.legal_${b.value}`), b)));
    take = () => ({ legal: boxes.filter(b => b.checked).map(b => b.value) });
  } else if (NAMES.includes(g.what)) {
    const name = input(v.name, { maxlength: '200' });
    fields = field(t(`privacy.${g.what}`), name, { required: true });
    take = () => ({ name: name.value.trim() });
  } else {
    const text = h('textarea', { rows: '4', maxlength: NOTES.includes(g.what) ? '9000' : ['retention', 'subjects'].includes(g.what) ? '500' : '2000' });
    text.value = v.text;
    fields = field(t(`suggestion.what_${g.what}`), text, { required: true, help: NOTES.includes(g.what) && g.what !== 'comment' ? t('suggestion.becomes_comment') : undefined });
    take = () => ({ text: text.value.trim() });
  }
  const replaces = !contact && !NOTES.includes(g.what) && (left || !!g.now) && !(NAMES.includes(g.what) && g.now !== 'none');
  const err = errBox();
  const dlg = dialog(t('suggestion.accept_title', { name: g.name }), [left && contact ? h('p', { class: 'notice' }, t('suggestion.several')) : null,
    replaces ? h('div', { class: 'notice' }, h('p', {}, h('strong', {}, t('suggestion.replaces'))), now(g)) : null, fields, err], [
    h('button', { class: 'btn primary', onclick: async () => {
      if (who && who.value === '') { err.textContent = t('duty.many_who'); err.hidden = false; return; }
      try {
        const d = await post('/suggestions', { ids: [g.id], action: 'accept', value: take(), ...(who ? { contact_id: Number(who.value) } : {}), replace: replaces });
        if (d.left.length) { err.textContent = t(contact ? 'suggestion.several' : 'suggestion.left_one'); err.hidden = false; return; }
        dlg.close(); announce(t('suggestion.accepted')); done();
      } catch (e) { formError(err, e); }
    } }, t(replaces ? 'suggestion.replace' : 'suggestion.accept')), h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

/** One suggestion with its buttons. done(): after a decision; box: to choose it; named: say what it is about. */
function item(g, done, box, named) {
  const err = errBox();
  const run = (action) => async () => {
    formError(err, null);
    try {
      const d = await post('/suggestions', { ids: [g.id], action });
      if (d.left.length) return await acceptDialog(g, done, true);
      announce(t(`suggestion.${action === 'accept' ? 'accepted' : action === 'dismiss' ? 'dismissed' : 'reopened'}`)); done();
    } catch (e) { formError(err, e); }
  };
  const edit = async () => { formError(err, null); try { await acceptDialog(g, done, false); } catch (e) { formError(err, e); } };
  return h('li', { class: 'suggestion' }, box, h('div', {}, h('p', { class: 'muted' }, named ? [h('a', { href: `#/${g.kind}/${g.thing_id}` }, g.name), ' · '] : null, label(g)), h('div', {}, said(g)), g.state === 'open' ? now(g) : null, places(g),
    g.state === 'open' ? null : h('p', { class: 'muted' }, t(`suggestion.by_${g.state}`, { name: g.decided_by || t('comment.no_author'), time: fmtDate(g.decided_at) })),
    g.can_decide && g.state === 'open' ? h('div', { class: 'row-actions' }, rowButton(t('suggestion.accept'), about(g), run('accept'), 'primary'), rowButton(t('suggestion.edit'), about(g), edit), rowButton(t('suggestion.dismiss'), about(g), run('dismiss'))) : null,
    g.can_decide && g.state === 'dismissed' ? h('div', { class: 'row-actions' }, rowButton(t('suggestion.reopen'), about(g), run('reopen'))) : null, err));
}

/** Suggestions, those for the same thing together: [{kind, thing_id, …, all: [suggestion]}]. */
function things(list) {
  const out = [];
  for (const g of list) {
    const last = out[out.length - 1];
    if (last && last.kind === g.kind && last.thing_id === g.thing_id) last.all.push(g); else out.push({ ...g, all: [g] });
  }
  return out;
}

export async function suggestionsView(query) {
  const f = Object.fromEntries(new URLSearchParams(query || ''));
  const [sources, networks, lists, hostName, siteName] = await Promise.all([seesSources() ? get('/sources') : [], get('/networks'), get('/lists'),
    f.host ? get(`/hosts/${f.host}`).then(x => x.name, () => t('connection.hidden')) : '', f.site ? get(`/sites/${f.site}`).then(x => x.name, () => t('connection.hidden')) : '']);
  const chosen = new Set();
  const err = errBox(), out = h('div', { class: 'stack' }), count = h('p', { role: 'status', class: 'count', tabindex: '-1' });
  const bulk = h('div', { class: 'bulk card', role: 'group', 'aria-label': t('list.selection'), hidden: true });
  const pager = h('nav', { class: 'pager', 'aria-label': t('pager.label'), hidden: true });
  let timer, turn = 0, shown = [], boxes = [];

  const set = (key, value) => { if (value) f[key] = value; else delete f[key]; if (key !== 'page') delete f.page; chosen.clear(); return load(); };
  const search = h('input', { type: 'search', autocomplete: 'off', maxlength: '200', value: f.q || '' });
  search.addEventListener('input', () => { clearTimeout(timer); timer = setTimeout(() => set('q', search.value.trim()), 250); });
  const select = (key, text, options, any = t('any')) => {
    const s = h('select', { onchange: () => set(key, s.value) }, any === null ? null : h('option', { value: '' }, any), options.map(([v, l]) => h('option', { value: String(v), selected: String(v) === f[key] }, l)));
    return field(text, s);
  };
  const place = (l) => l.map(x => [x.id, x.name]);
  const only = (key, name) => {
    if (!f[key]) return null;
    const box = h('p', { class: 'notice' }, t('suggestion.only', { name }), ' ', h('button', { type: 'button', class: 'btn small', onclick: () => { box.remove(); set(key, ''); search.focus(); } }, t('suggestion.all')));
    return box;
  };

  async function load() {
    const mine = ++turn;
    history.replaceState(null, '', listHref('suggestions', f));
    try {
      const d = await get(`/suggestions?${new URLSearchParams({ ...f, limit: String(PER_PAGE) })}`);
      if (mine !== turn) return;
      if (!d.suggestions.length && d.page > 1) { await set('page', ''); return; }
      draw(d); formError(err, null);
    } catch (e) { if (mine === turn) formError(err, e); }
  }

  function draw(d) {
    shown = d.suggestions.filter(g => g.can_decide && g.state !== 'accepted');
    boxes = [];
    const pages = Math.max(1, Math.ceil(d.total / d.limit));
    count.textContent = [t(d.total === 1 ? 'suggestion.count_one' : 'suggestion.count', { n: num(d.total) }), pages > 1 ? t('pager.page', { n: d.page, of: pages }) : ''].filter(Boolean).join(' · ');
    const box = (g) => {
      if (!shown.includes(g)) return null;
      const c = h('input', { type: 'checkbox', checked: chosen.has(g.id), 'aria-label': t('host.select', { name: about(g) }), onchange: () => { if (c.checked) chosen.add(g.id); else chosen.delete(g.id); drawBulk(); } });
      boxes.push([g.id, c]);
      return c;
    };
    // after a decision the entry is gone: the focus goes to the count, which says how many are left
    const again = async () => { chosen.clear(); await load(); count.focus(); };
    out.replaceChildren(...(d.total ? things(d.suggestions).map(x => h('section', { class: 'card' }, h('h2', {}, h('a', { href: `#/${x.kind}/${x.thing_id}` }, x.name)),
      x.kind === 'sites' ? h('p', { class: 'muted' }, t('nav.host'), ': ', h('a', { href: `#/hosts/${x.host_id}` }, x.host)) : null,
      h('ul', { class: 'plain suggestions' }, x.all.map(g => item(g, again, box(g)))))) : [h('p', { class: 'muted' }, t(Object.keys(f).some(k => !['page', 'state'].includes(k)) ? 'suggestion.none_found' : `suggestion.none_${f.state || 'open'}`))]));
    pager.hidden = pages === 1;
    const go = (n, text) => h('button', { type: 'button', class: 'btn', disabled: n < 1 || n > pages, onclick: async () => { await set('page', n > 1 ? String(n) : ''); count.focus(); } }, text);
    pager.replaceChildren(go(d.page - 1, t('pager.back')), go(d.page + 1, t('pager.next')));
    drawBulk();

    async function decide(action) {
      try {
        const r = await post('/suggestions', { ids: [...chosen], action });
        await again();
        const text = t(`suggestion.many_${action}`, { n: r.done.length });
        if (r.left.length) formError(err, null);
        note.replaceChildren(...(r.left.length ? [h('p', { class: 'notice' }, `${text} ${t('suggestion.many_left', { n: r.left.length })}`)] : []));
        announce(r.left.length ? `${text} ${t('suggestion.many_left', { n: r.left.length })}` : text);
      } catch (e) { formError(err, e); }
    }
    function drawBulk() {
      bulk.hidden = !shown.length;
      const all = shown.length > 0 && shown.every(g => chosen.has(g.id));
      const button = (text, onclick, attrs = {}) => h('button', { type: 'button', class: 'btn small', onclick, ...attrs }, text);
      bulk.replaceChildren(h('p', { role: 'status' }, t('key.chosen', { n: chosen.size })), h('div', { class: 'row-actions' },
        button(t(all ? 'host.select_none' : 'host.select_page'), () => { for (const [id, c] of boxes) { c.checked = !all; if (all) chosen.delete(id); else chosen.add(id); } drawBulk(); bulk.querySelector('[data-all]').focus(); }, { dataset: { all: '1' } }),
        !chosen.size ? null : f.state === 'dismissed' ? button(t('suggestion.reopen'), () => decide('reopen')) : [button(t('suggestion.accept'), () => decide('accept')), button(t('suggestion.dismiss'), () => decide('dismiss'))]));
    }
  }

  const note = h('div', {});
  page(t('nav.suggestions'), h('p', { class: 'help' }, t('suggestion.help')), seesSources() ? h('p', {}, h('a', { href: '#/sources' }, t('suggestion.to_sources'))) : null, only('host', hostName), only('site', siteName),
    h('form', { class: 'filters', role: 'search', 'aria-label': t('suggestion.filter'), onsubmit: (ev) => { ev.preventDefault(); clearTimeout(timer); set('q', search.value.trim()); } }, field(t('host.search'), search),
      h('details', { class: 'more', open: matchMedia('(min-width: 48rem)').matches || Object.keys(f).some(k => k !== 'q') }, h('summary', {}, t('host.more_filters')), h('div', { class: 'filter-grid' },
        select('state', t('suggestion.state'), STATES.map(s => [s === 'open' ? '' : s, t(`suggestion.state_${s}`)]), null),
        select('what', t('suggestion.what'), WHAT.filter(w => w !== 'contact' || seesContacts()).map(w => [w, t(`suggestion.what_${w}`)])),
        sources.length ? select('source', t('suggestion.source'), place(sources)) : null, networks.length ? select('network', t('host.network'), place(networks)) : null, lists.length ? select('list', t('host.lists'), place(lists)) : null))),
    err, note, count, bulk, out, pager);
  await load();
}

const VISITED = { ok: 'good', off: 'none', outside: 'none', new: 'none', no_page: 'soft' };

/** The visit of a website: how it went and when. */
function visitPart(v, ask) {
  return h('div', {}, h('h3', {}, t('visit.title')), h('p', {}, v.waiting && v.ready && v.wanted ? mark('none', t('visit.waiting')) : v.wanted ? mark(VISITED[v.state] || 'hard', t(`visit.state_${v.state}`)) : mark('none', t('visit.state_off')),
    v.tried_at ? h('span', { class: 'muted block' }, t('visit.tried', { time: fmtDate(v.tried_at) })) : null, v.read_at ? h('span', { class: 'muted block' }, t('visit.read', { time: fmtDate(v.read_at), n: v.pages })) : null),
  v.wanted && !v.ready ? h('p', { class: 'notice' }, t('visit.not_ready')) : null, h('p', { class: 'help' }, t('visit.help')), v.can_ask && !v.waiting ? h('button', { type: 'button', class: 'btn', onclick: ask }, t('visit.ask')) : null);
}

/** For the page of a server or website: the newest suggestions for it, and the visit of a website; null when there is nothing. */
export async function suggestionsSection(kind, id) {
  const site = kind === 'sites', filter = { [site ? 'site' : 'host']: id };
  const load = () => Promise.all([get(`/suggestions?${new URLSearchParams({ ...filter, limit: '5' })}`), site ? get(`/sites/${id}/visit`) : null]);
  const [first, visit] = await load();
  if (!first.total && !visit?.possible) return null;
  const err = errBox(), body = h('div', { class: 'stack' }), box = h('section', { class: 'card' }, h('h2', { tabindex: '-1' }, t('nav.suggestions')), body, err);
  const ask = async () => {
    try { await post(`/sites/${id}/visit`); announce(t('visit.asked')); await redraw(); box.querySelector('h2').focus(); } catch (e) { formError(err, e); }
  };
  function draw(d, v) {
    body.replaceChildren(...[d.total ? h('ul', { class: 'plain suggestions' }, d.suggestions.map(g => item(g, () => app.route(), null, g.kind !== kind))) : h('p', { class: 'muted' }, t('suggestion.none_here')),
      d.total > d.suggestions.length ? h('p', {}, h('a', { href: listHref('suggestions', filter) }, t('suggestion.show_all', { n: num(d.total) }))) : null, v?.possible ? visitPart(v, ask) : null].filter(Boolean));
    if (v?.waiting && v.ready && v.wanted) follow(body, async () => {
      const now = await get(`/sites/${id}/visit`);
      if (now.waiting || document.querySelector('dialog[open]')) return false;
      await redraw(); announce(t('visit.done'));
      return true;
    });
  }
  const redraw = async () => draw(...await load());
  draw(first, visit);
  return box;
}
