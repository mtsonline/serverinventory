// Helpers: small programs on the servers that report on their own. Set up, confirm, block.
import { h, field, announce, dialog, uid } from '../dom.js?v=0.17.0';
import { get, post, del } from '../api.js?v=0.17.0';
import { t, fmtDate } from '../i18n.js?v=0.17.0';
import { app } from '../state.js?v=0.17.0';
import { page, errBox, formError, showError, confirmDialog, table, rowButton } from '../ui.js?v=0.17.0';
import { can, canSomewhere, hostsHref, EDIT } from '../inventory/common.js?v=0.17.0';
import { CHANGE, SEE, copyBox } from './common.js?v=0.17.0';
import { hostPicker } from './settings.js?v=0.17.0';

const NAMES = { linux: 'Linux', windows: 'Windows', darwin: 'macOS', freebsd: 'FreeBSD' };
const ARCH = { amd64: 'x86-64', arm64: 'ARM 64 Bit', arm: 'ARM 32 Bit', 386: 'x86 32 Bit', riscv64: 'RISC-V' };
const ORDER = ['linux', 'windows', 'darwin', 'freebsd'];

/** What to type on the server for a program p: fetch it, compare the checksum, run it with these arguments. */
function commands(p, args) {
  const from = `${location.origin}/api/v1/helper/program/${p.name}`;
  if (p.system === 'windows') return `Invoke-WebRequest ${from} -OutFile serverinventory-helper.exe\nif ((Get-FileHash serverinventory-helper.exe).Hash -eq '${p.sha256}') { .\\serverinventory-helper.exe ${args} }`;
  const fetch = p.system === 'freebsd' ? `fetch -o serverinventory-helper ${from}` : `curl -fLo serverinventory-helper ${from}`;
  const check = { linux: `echo "${p.sha256}  serverinventory-helper" | sha256sum -c`, darwin: `echo "${p.sha256}  serverinventory-helper" | shasum -a 256 -c`, freebsd: `sha256 -c ${p.sha256} serverinventory-helper` }[p.system];
  return `${fetch}\n${check} && chmod +x serverinventory-helper && sudo ./serverinventory-helper ${args}`;
}

/** Choice of the system, and what to type there. args() returns the arguments; draw after they have changed. */
export async function programBox(args) {
  const programs = (await get('/helper-programs')).sort((a, b) => ORDER.indexOf(a.system) - ORDER.indexOf(b.system) || a.arch.localeCompare(b.arch));
  const start = programs.find(p => p.name.endsWith('-linux-amd64')) || programs[0];
  if (!start) return { el: h('p', { class: 'notice' }, t('helper.no_programs')), draw() {} };
  const pick = h('select', {}, programs.map(p => h('option', { value: p.name, selected: p === start }, `${NAMES[p.system]} (${ARCH[p.arch] || p.arch})`)));
  const box = h('div', {});
  const draw = () => {
    const p = programs.find(x => x.name === pick.value);
    box.replaceChildren(copyBox(t(p.system === 'windows' ? 'helper.step_windows' : 'helper.step_shell'), commands(p, args())));
  };
  pick.addEventListener('change', draw);
  draw();
  return { el: h('div', {}, field(t('helper.system'), pick), box), draw };
}

/** Dialog with a new code and what to do with it on the server. */
async function guide(code, many) {
  const programs = await programBox(() => `setup --server ${location.origin}`);
  const dlg = dialog(t('helper.guide'), [programs.el,
    copyBox(t('helper.code'), code.code), h('p', { class: 'help' }, t(many ? 'helper.code_help_many' : 'helper.code_help', { time: fmtDate(code.expires_at) })),
    h('p', { class: 'help' }, t('helper.rights_help'))], [h('button', { class: 'btn', onclick: () => { dlg.close(); app.route(); } }, t('close'))]);
}

const setUp = (host) => post('/helper-codes', { host_id: host }).then(c => guide(c, false)).catch(showError);

const block = (x, name) => confirmDialog(t('helper.block_title'), t('helper.block_text', { name }), t('helper.block'),
  async () => { await del(`/helpers/${x.id}`); announce(t('helper.blocked')); app.route(); });

/** The helper on the page of a server. */
export async function helperSection(path, host) {
  if (!canSomewhere(SEE) && !can(CHANGE)) return null;
  const { helper: x } = await get(`${path}/helper`).catch(e => { if (e.status === 403 || e.status === 404) return {}; throw e; });
  if (x === undefined) return null;
  const edit = can(CHANGE) && !host.deleted_at;
  if (!x) {
    return h('section', { class: 'card' }, h('h2', {}, t('helper.title')), h('p', {}, t('helper.none')),
      edit ? h('button', { type: 'button', class: 'btn', onclick: () => setUp(host.id) }, t('helper.set_up')) : null);
  }
  return h('section', { class: 'card' }, h('h2', {}, t('helper.title')),
    h('p', {}, h('span', { class: `state ${x.silent ? 'hard' : 'good'}` }, h('span', { 'aria-hidden': 'true' }, x.silent ? '▲ ' : '✓ '), t(x.silent ? 'helper.silent' : 'helper.reports'))),
    x.used ? null : h('p', { class: 'notice' }, t('helper.unused')),
    h('dl', { class: 'facts' }, [['helper.seen', fmtDate(x.seen_at)], ['helper.joined', fmtDate(x.joined_at)], ['helper.hostname', x.hostname], ['helper.system', x.system], ['helper.version', x.version],
      ['helper.rights', t(x.root ? 'helper.rights_all' : 'helper.rights_some')], ['helper.address', x.address]].flatMap(([k, v]) => [h('dt', {}, t(k)), h('dd', {}, v || t('empty'))])),
    edit ? h('div', { class: 'row-actions' }, h('button', { type: 'button', class: 'btn', onclick: () => setUp(host.id) }, t('helper.set_up_again')),
      h('button', { type: 'button', class: 'btn danger', onclick: () => block(x, host.name) }, t('helper.block'))) : null);
}

function codeDialog() {
  const name = h('input', { type: 'text', maxlength: '200', autocomplete: 'off' });
  const uses = h('input', { type: 'number', min: '1', max: '10000', value: '50' });
  const days = h('input', { type: 'number', min: '1', max: '90', value: '7' });
  const err = errBox();
  const dlg = dialog(t('helper.new_code'), [h('p', {}, t('helper.many_help')), field(t('helper.code_name'), name, { required: true, help: t('helper.code_name_help') }),
    field(t('helper.uses'), uses, { required: true }), field(t('helper.days'), days, { required: true }), err], [
    h('button', { class: 'btn primary', onclick: async () => {
      try {
        const c = await post('/helper-codes', { host_id: 0, name: name.value, uses: Math.trunc(Number(uses.value)), hours: Math.trunc(Number(days.value) * 24) });
        dlg.close(); await guide(c, true);
      } catch (e) { formError(err, e); }
    } }, t('helper.make_code')), h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

/** Dialog: which server is this helper on? */
async function decide(x) {
  const known = x.known_host_id ? await get(`/hosts/${x.known_host_id}`).catch(() => null) : null;
  const pick = hostPicker(t('nav.host'), t('helper.search'), known?.id, known?.name);
  const mayAdd = can(EDIT);
  const where = h('select', {}, h('option', { value: 'known' }, t('helper.to_known')), mayAdd ? h('option', { value: 'new', selected: !known }, t('helper.to_new')) : null);
  const name = h('input', { type: 'text', maxlength: '200', value: x.hostname, autocomplete: 'off' });
  const address = h('input', { type: 'text', maxlength: '253', value: x.address, autocomplete: 'off', autocapitalize: 'none', spellcheck: false });
  const parts = { known: h('div', {}, known ? h('p', { class: 'help' }, t('helper.known_help')) : null, pick.el), new: h('div', {}, field(t('host.name'), name, { required: true }), field(t('host.address'), address, { required: true, help: t('helper.new_address_help') })) };
  const show = () => { parts.known.hidden = where.value !== 'known'; parts.new.hidden = where.value !== 'new'; };
  where.addEventListener('change', show); show();
  const err = errBox();
  let made = null; // the server is there already when only the second step failed
  const dlg = dialog(t('helper.confirm_title', { name: x.hostname || t('helper.nameless') }), [h('p', {}, t('helper.confirm_text')),
    h('dl', { class: 'facts' }, [['helper.address', x.address], ['helper.system', x.system], ['helper.code_name', x.code_name], ['helper.joined', fmtDate(x.joined_at)]].flatMap(([k, v]) => [h('dt', {}, t(k)), h('dd', {}, v || t('empty'))])),
    field(t('helper.where'), where), parts.known, parts.new, err], [
    h('button', { class: 'btn primary', onclick: async () => {
      try {
        let host = pick.get();
        if (where.value === 'new') host = made ??= (await post('/hosts', { name: name.value.trim(), address: address.value.trim(), description: '', tags: [], lists: [] })).id;
        if (!host) { err.textContent = t('helper.choose'); err.hidden = false; return; }
        await post(`/helpers/${x.id}/confirm`, { host_id: host });
        dlg.close(); announce(t('helper.confirmed')); app.route();
      } catch (e) { formError(err, e); }
    } }, t('helper.confirm')), h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

export async function helpersView() {
  const d = await get('/helpers');
  const edit = can(CHANGE);
  const codes = uid('codes'), waiting = uid('waiting');
  page(t('nav.helpers'), h('p', { class: 'help' }, t('helper.help')),
    h('section', { class: 'card' }, h('h2', {}, t('helper.state')), h('p', {}, t('helper.active', { n: d.active })),
      d.silent ? h('p', { class: 'notice' }, t('helper.silent_count', { n: d.silent }), ' ', h('a', { href: hostsHref({ state: 'unreachable' }) }, t('helper.silent_link'))) : null, h('p', { class: 'help' }, t('helper.one_help'))),
    h('section', { class: 'card' }, h('h2', { id: waiting }, t('helper.waiting')), h('p', { class: 'help' }, t('helper.waiting_help')),
      d.waiting.length ? [d.waiting_total > d.waiting.length ? h('p', {}, t('helper.part', { n: d.waiting_total, shown: d.waiting.length })) : null,
        table(waiting, [t('helper.hostname'), t('helper.address'), t('helper.system'), t('helper.code_name'), t('helper.joined'), edit ? t('key.action') : null].filter(Boolean), d.waiting.map(x => {
          const name = x.hostname || t('helper.nameless');
          return h('tr', {}, h('th', { scope: 'row' }, name), h('td', {}, x.address), h('td', {}, x.system), h('td', {}, x.code_name), h('td', {}, fmtDate(x.joined_at)),
            edit ? h('td', {}, h('div', { class: 'row-actions' }, rowButton(t('helper.confirm'), name, () => decide(x).catch(showError)), rowButton(t('helper.refuse'), name, () => confirmDialog(t('helper.refuse_title'), t('helper.refuse_text', { name }), t('helper.refuse'),
              async () => { await del(`/helpers/${x.id}`); announce(t('helper.refused')); app.route(); }), 'danger'))) : null);
        }))] : h('p', { class: 'muted' }, t('helper.none_waiting'))),
    h('section', { class: 'card' }, h('h2', { id: codes }, t('helper.codes')), h('p', { class: 'help' }, t('helper.many_help')),
      d.codes.length ? table(codes, [t('helper.code_name'), t('helper.uses_left'), t('helper.expires'), t('helper.by'), edit ? t('key.action') : null].filter(Boolean), d.codes.map(c => h('tr', {}, h('th', { scope: 'row' }, c.name), h('td', {}, String(c.uses_left)), h('td', {}, fmtDate(c.expires_at)), h('td', {}, c.created_by || t('empty')),
        edit ? h('td', {}, rowButton(t('delete'), c.name, () => confirmDialog(t('helper.code_delete'), t('helper.code_delete_text', { name: c.name }), t('delete'), async () => { await del(`/helper-codes/${c.id}`); announce(t('helper.code_deleted')); app.route(); }), 'danger')) : null))) : h('p', { class: 'muted' }, t('helper.no_codes')),
      edit ? h('button', { type: 'button', class: 'btn', onclick: codeDialog }, t('helper.new_code')) : null));
}
