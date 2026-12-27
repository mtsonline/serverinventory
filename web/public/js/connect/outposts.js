// Outposts: the way into networks the collector does not reach itself. Add, set up, block, delete.
import { h, field, announce, dialog, uid } from '../dom.js?v=0.12.0';
import { get, post, put, del } from '../api.js?v=0.12.0';
import { t, fmtDate } from '../i18n.js?v=0.12.0';
import { app } from '../state.js?v=0.12.0';
import { page, errBox, formError, showError, confirmDialog, table, rowButton } from '../ui.js?v=0.12.0';
import { can } from '../inventory/common.js?v=0.12.0';
import { CHANGE, copyBox } from './common.js?v=0.12.0';
import { programBox } from './helpers.js?v=0.12.0';

const LEVEL = { on: 'good', off: 'hard', blocked: 'none', new: 'none' };
const SIGN = { good: '✓', none: '○', hard: '▲' };

export const outpostState = (x) => h('span', { class: `state ${LEVEL[x.state]}` }, h('span', { 'aria-hidden': 'true' }, `${SIGN[LEVEL[x.state]]} `), t(`outpost.state_${x.state}`));

/** Only what belongs into the command: the program checks it once more. */
const words = (s) => s.split(/[\s,]+/).filter(w => /^[0-9a-fA-F:./]+$/.test(w)).join(',');

/** Dialog: how the outpost is set up at the place itself. */
async function guide(x) {
  const code = await post(`/outposts/${x.id}/code`);
  const nets = h('input', { type: 'text', value: x.networks.join(', '), autocomplete: 'off', autocapitalize: 'none', spellcheck: false, maxlength: '2000' });
  const ports = h('input', { type: 'text', value: x.ports.join(', ') || '22', autocomplete: 'off', inputmode: 'numeric', maxlength: '200' });
  const programs = await programBox(() => `outpost setup --server ${location.origin} --networks ${words(nets.value) || '192.0.2.0/24'}${words(ports.value) === '22' || !words(ports.value) ? '' : ` --ports ${words(ports.value)}`}${x.state === 'new' ? '' : ' --replace'}`);
  nets.addEventListener('input', programs.draw); ports.addEventListener('input', programs.draw);
  const dlg = dialog(t('outpost.guide', { name: x.name }), [h('p', {}, t('outpost.guide_text')), field(t('outpost.networks'), nets, { help: t('outpost.networks_help') }), field(t('outpost.ports'), ports), programs.el,
    copyBox(t('helper.code'), code.code), h('p', { class: 'help' }, t('outpost.code_help', { time: fmtDate(code.expires_at) })), h('p', { class: 'help' }, t('outpost.rights_help'))],
  [h('button', { class: 'btn', onclick: () => { dlg.close(); app.route(); } }, t('close'))]);
}

function nameDialog(x) {
  const name = h('input', { type: 'text', maxlength: '200', autocomplete: 'off', value: x?.name || '' });
  const err = errBox();
  const dlg = dialog(t(x ? 'outpost.rename' : 'outpost.add'), [field(t('outpost.name'), name, { required: true, help: t('outpost.name_help') }), err], [
    h('button', { class: 'btn primary', onclick: async () => {
      try {
        if (x) await put(`/outposts/${x.id}`, { name: name.value }); else await post('/outposts', { name: name.value });
        dlg.close(); announce(t('saved')); app.route();
      } catch (e) { formError(err, e); }
    } }, t('save')), h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

const act = (x, what, run) => confirmDialog(t(`outpost.${what}_title`), t(`outpost.${what}_text`, { name: x.name }), t(`outpost.${what}`), async () => { await run(); announce(t(`outpost.${what}_done`)); app.route(); });

export async function outpostsView() {
  const list = await get('/outposts');
  const edit = can(CHANGE);
  const id = uid('outposts');
  page(t('nav.outposts'), h('p', { class: 'help' }, t('outpost.help')),
    h('section', { class: 'card' }, h('h2', { id }, t('outpost.list')),
      list.length ? table(id, [t('outpost.name'), t('outpost.state'), t('outpost.networks'), t('outpost.ports'), t('outpost.uses'), t('outpost.about'), edit ? t('key.action') : null].filter(Boolean), list.map(x => h('tr', {},
        h('th', { scope: 'row' }, x.name),
        h('td', {}, outpostState(x), x.seen_at && x.state !== 'on' ? h('span', { class: 'muted block' }, t('outpost.seen', { time: fmtDate(x.seen_at) })) : null, x.code_expires_at ? h('span', { class: 'muted block' }, t('outpost.code_open', { time: fmtDate(x.code_expires_at) })) : null),
        h('td', {}, x.networks.length ? x.networks.map(n => h('span', { class: 'block' }, n)) : t('empty')), h('td', {}, x.ports.join(', ') || t('empty')), h('td', {}, String(x.uses)),
        h('td', {}, x.hostname ? [h('span', { class: 'block' }, x.hostname), h('span', { class: 'muted block' }, [x.system, x.version, x.address].filter(Boolean).join(' · '))] : t('empty')),
        edit ? h('td', {}, h('div', { class: 'row-actions' }, rowButton(t(x.state === 'new' ? 'outpost.set_up' : 'outpost.set_up_again'), x.name, () => guide(x).catch(showError)), rowButton(t('outpost.rename'), x.name, () => nameDialog(x)),
          ['on', 'off'].includes(x.state) ? rowButton(t('outpost.block'), x.name, () => act(x, 'block', () => post(`/outposts/${x.id}/block`)), 'danger') : null,
          x.uses ? null : rowButton(t('delete'), x.name, () => act(x, 'delete', () => del(`/outposts/${x.id}`)), 'danger'))) : null))) : h('p', { class: 'muted' }, t('outpost.none')),
      edit ? h('button', { type: 'button', class: 'btn', onclick: () => nameDialog(null) }, t('outpost.add')) : null),
    h('p', { class: 'help' }, t('outpost.use_help')));
}
