// Test systems: the mark, and the dialog to set it for one or several.
import { h, field, announce, dialog } from '../dom.js?v=0.25.0';
import { post } from '../api.js?v=0.25.0';
import { t } from '../i18n.js?v=0.25.0';
import { app } from '../state.js?v=0.25.0';
import { errBox, formError } from '../ui.js?v=0.25.0';

/** Behind the name of a test system. */
export const testBadge = (x) => (x.test ? [' ', h('span', { class: 'state none normal' }, h('span', { 'aria-hidden': 'true' }, '□ '), t('test.badge'))] : null);

/** The values of the filter and of the groups. */
export const TESTS = ['yes', 'no'];
export const testFilter = () => TESTS.map(v => [v, t(`test.is_${v}`)]);
export const testGroup = { by: 'test', label: 'test.title', name: (v) => t(`test.is_${v}`), order: TESTS };

/** Dialog: whether these are test systems. */
export function testDialog(kind, list, done = () => app.route()) {
  const own = list.length === 1 ? (kind === 'hosts' ? list[0].test : list[0].test_own) : true;
  const is = h('select', {}, [...(kind === 'hosts' ? [] : ['inherit']), 'yes', 'no'].map(v => h('option', { value: v, selected: v === (own === null ? 'inherit' : own ? 'yes' : 'no') }, t(`test.is_${v}`))));
  const err = errBox();
  const dlg = dialog(list.length === 1 ? t('test.one', { name: list[0].name }) : t('test.many', { n: list.length }), [h('p', { class: 'help' }, t('test.help')), kind === 'hosts' ? h('p', { class: 'help' }, t('test.help_host')) : null, field(t('test.is'), is), err], [
    h('button', { class: 'btn primary', onclick: async () => {
      try {
        await post(`/${kind}/test`, { ids: list.map(x => x.id), test: is.value === 'inherit' ? null : is.value === 'yes' });
        dlg.close(); announce(t('saved')); await done();
      } catch (e) { formError(err, e); }
    } }, t('save')), h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

/** For the facts of a page: what counts, and the button to change it. */
export const testFact = (kind, x) => ['test', t('test.title'), [t(x.test ? 'yes' : 'no'), x.test_own === null ? h('span', { class: 'muted block' }, t('test.from')) : null,
  x.can_edit && !x.deleted_at ? h('div', {}, h('button', { type: 'button', class: 'btn small', onclick: () => testDialog(kind, [x]) }, t('test.change'))) : null]];
