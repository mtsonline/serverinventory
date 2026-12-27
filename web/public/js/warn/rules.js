// From when on something is a warning: for all servers, a network, a list or one server.
import { h, field, announce, dialog, uid } from '../dom.js?v=0.11.0';
import { get, put, del } from '../api.js?v=0.11.0';
import { t } from '../i18n.js?v=0.11.0';
import { app } from '../state.js?v=0.11.0';
import { page, errBox, formError, table, rowButton } from '../ui.js?v=0.11.0';
import { can, canSomewhere } from '../inventory/common.js?v=0.11.0';
import { WARN, RULES, levelBadge, threshold } from './common.js?v=0.11.0';

const STEPS = ['soft', 'hard', 'critical'];

function ruleDialog(path, r, name) {
  const on = h('input', { type: 'checkbox', checked: r.enabled, onchange: () => { for (const s of STEPS) inputs[s].disabled = !on.checked; } });
  const yes = r.unit === 'yes', own = r.unit === 'own'; // own: the level is set elsewhere
  const inputs = Object.fromEntries(STEPS.map(s => [s, yes ? h('input', { type: 'radio', name: 'step', value: s, checked: r[s] !== null, disabled: !r.enabled })
    : h('input', { type: 'number', min: '0', max: String(r.max), step: '1', value: r[s] === null ? '' : String(r[s]), disabled: !r.enabled })]));
  const err = errBox();
  const save = (fn) => async () => { try { await fn(); dlg.close(); announce(t('saved')); app.route(); } catch (e) { formError(err, e); } };
  const read = (s) => (yes ? (inputs[s].checked ? 1 : null) : inputs[s].value === '' ? null : Number(inputs[s].value));
  const fields = STEPS.map(s => field(t(`warn.level_${s}`), inputs[s]));
  const dlg = dialog(`${t(`warn.rule_${r.id}`)}${name ? ` (${name})` : ''}`, [h('p', {}, t(`warn.about_${r.id}`)), field(t('warn.enabled'), on),
    own ? null : h('fieldset', yes ? { class: 'choices' } : {}, h('legend', {}, t(`warn.legend_${r.unit}`)), yes ? null : h('p', { class: 'help' }, t(r.unit === 'left' ? 'warn.legend_help_left' : 'warn.legend_help')), fields), err], [
    h('button', { class: 'btn primary', onclick: save(() => put(`${path}/warning-rules/${r.id}`, { enabled: on.checked, soft: read('soft'), hard: read('hard'), critical: read('critical') })) }, t('save')),
    r.own ? h('button', { class: 'btn', onclick: save(() => del(`${path}/warning-rules/${r.id}`)) }, t(path ? 'warn.rule_inherit' : 'warn.rule_default')) : null,
    h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))].filter(Boolean));
}

function rulesTable(id, path, list, name, edit) {
  return table(id, [t('warn.what'), ...STEPS.map(s => t(`warn.level_${s}`)), t('warn.from'), ...(edit ? [t('key.action')] : [])], list.map(r => h('tr', {}, h('th', { scope: 'row' }, t(`warn.rule_${r.id}`)),
    r.enabled && r.unit === 'own' ? h('td', { colspan: '3' }, t('warn.legend_own')) : r.enabled ? STEPS.map(s => h('td', {}, r[s] === null ? t('empty') : threshold(r.unit, r[s]))) : h('td', { colspan: '3' }, t('warn.disabled')),
    h('td', {}, t(`warn.from_${r.from}`)), edit ? h('td', {}, rowButton(t('edit'), t(`warn.rule_${r.id}`), () => ruleDialog(path, r, name))) : null)));
}

/** The thresholds for everywhere. */
export async function rulesView() {
  const list = await get('/warning-rules');
  const id = uid('rules');
  page(t('warn.rules'), h('p', { class: 'help', id }, t('warn.rules_help')), h('ul', { class: 'plain' }, ['ok', 'soft', 'hard', 'critical', 'unknown'].map(l => h('li', {}, levelBadge(l), `: ${t(`warn.means_${l}`)}`))),
    rulesTable(id, '', list, '', can(RULES)), h('p', {}, h('a', { class: 'btn', href: '#/warnings' }, t('warn.back'))));
}

/** The thresholds at one place; null without the right to see warnings there. */
export async function rulesSection(path, name) {
  if (!canSomewhere(WARN)) return null;
  const list = await get(`${path}/warning-rules`).catch(e => { if (e.status === 403) return null; throw e; });
  if (!list) return null;
  const id = uid('rules');
  const box = h('details', {}, h('summary', {}, t('warn.rules_show')), rulesTable(id, path, list, name, canSomewhere(RULES)));
  return h('section', { class: 'card' }, h('h2', { id }, t('warn.rules')), h('p', { class: 'help' }, t(path.startsWith('/hosts') ? 'warn.rules_help_host' : 'warn.rules_help_area')), box);
}
