// The data protection overview: what runs where, who is responsible, with which data, and what is missing.
import { h, uid } from '../dom.js?v=0.24.0';
import { get } from '../api.js?v=0.24.0';
import { t, fmtDate } from '../i18n.js?v=0.24.0';
import { state } from '../state.js?v=0.24.0';
import { formError, errBox } from '../ui.js?v=0.24.0';
import { seesContacts } from '../inventory/common.js?v=0.24.0';
import { testBadge } from '../inventory/tests.js?v=0.24.0';
import { createList, listHref } from '../lists/list.js?v=0.24.0';
import { num } from '../lists/shares.js?v=0.24.0';
import { DATA, KINDS, LEGAL, SPECIAL, SUBJECTS, FIELDS, gapNames, gaps, manyDialog, names, privacyHref, reviewed, said, shorten } from './common.js?v=0.24.0';

const TRANSFER = ['some', 'none', 'unknown'];
const none = () => h('span', { class: 'muted' }, t('empty'));

/** What the overview and a tile with it have in common. */
export function privacyParts() {
  const value = (id) => ({ id, label: t(`privacy.field_${id}`), cell: (x) => (x.conflicts.includes(id) ? h('span', { class: 'muted' }, t('privacy.conflict')) : said(x.applies, id)) });
  const words = (by, prefix, order) => ({ by, label: t(`privacy.${by === 'missing' ? 'missing' : `field_${by}`}`), name: (v) => t(prefix + v), order });
  const area = (by, label) => ({ by, label: t(label), name: (v, x) => x });
  return { path: '/privacy', rows: d => d.items, sort: 'name', standard: ['host', 'responsible', 'personal', 'purpose', 'missing'],
    columns: [{ id: 'name', label: t('privacy.name'), sort: 'name', cell: (x) => [h('a', { href: privacyHref(x) }, x.name), testBadge(x), x.what ? h('span', { class: 'muted block normal' }, t(`web.kind_${x.what}`)) : null] },
      { id: 'host', label: t('nav.host'), sort: 'host', cell: (x) => [x.host ? h('a', { href: privacyHref({ kind: 'hosts', id: x.host.id }) }, x.host.name) : x.name, x.container ? h('span', { class: 'muted block' }, `${t('container.in')} ${x.container.name}`) : null] },
      { id: 'responsible', label: t('duty.title'), cell: (x) => (x.responsible.length ? names(x.responsible) : h('span', { class: 'muted' }, t('duty.nobody'))) },
      ...FIELDS.map(value),
      { id: 'missing', label: t('privacy.missing'), sort: 'missing', first: '-missing', cell: (x) => gaps(x.missing) },
      { id: 'lists', label: t('host.lists'), cell: (x) => x.lists.join(', ') || none() }, { id: 'networks', label: t('nav.networks'), cell: (x) => x.networks.join(', ') || none() },
      { id: 'reviewed', label: t('privacy.reviewed'), sort: 'reviewed', cell: (x) => (x.reviewed_at ? fmtDate(x.reviewed_at) : t('privacy.never')) }],
    groups: [words('missing', 'privacy.missing_', [...gapNames(), 'none']), words('personal', 'privacy.personal_', ['yes', 'unknown', 'no']), words('subjects', 'privacy.subjects_', SUBJECTS), words('data', 'privacy.data_', [...DATA, ...SPECIAL]), words('legal', 'privacy.legal_', LEGAL), words('transfer', 'privacy.transfer_is_', TRANSFER), area('network', 'host.network'), area('list', 'host.lists')] };
}

export async function privacyView(query) {
  const err = errBox(), found = h('ul', { class: 'plain' }), id = uid('gaps');
  const l = createList({
    kind: 'privacy', ...privacyParts(), filters: ['q', 'kind', 'missing', 'personal', 'subjects', 'data', 'legal', 'transfer', 'activity', 'contact', 'network', 'list', 'host', 'review', 'test'], unit: t('nav.privacy'),
    count: (n) => t('privacy.count', { n: num(n) }), none: (filtered) => t(filtered ? 'privacy.none_found' : 'privacy.none'),
    onSet: (key) => { if (key === 'kind') { l.chosen.clear(); summary(); } else if (key === 'test') { l.chosen.clear(); left(); } }, onReset: () => summary(),
    pick: { may: (x) => x.can_edit, key: (x) => x.id, name: (x) => (x.host ? `${x.name} (${x.host.name})` : x.name), text: (n) => t('key.chosen', { n }), all: t('host.select_page'), none: t('host.select_none'),
      actions: (things) => {
        const again = () => { l.chosen.clear(); l.load(); summary(); };
        return [h('button', { type: 'button', class: 'btn small', onclick: () => manyDialog(things[0].kind, things, again) }, t('privacy.change_many')),
          h('button', { type: 'button', class: 'btn small', onclick: async () => { formError(err, null); try { await reviewed(things[0].kind, things.map(x => x.id)); again(); } catch (e) { formError(err, e); } } }, t('privacy.review_many'))];
      } },
  }, query);
  // the test systems are left out: how many, and the way to them
  const tests = h('p', { class: 'muted', hidden: true }), number = h('span', {});
  tests.append(number, ' ', h('button', { type: 'button', class: 'btn small', onclick: async () => { await l.set('test', 'yes'); only.querySelector('button').focus(); } }, t('privacy.tests_show')));
  const only = l.origin('test', t('privacy.only_tests'), t('privacy.tests_back'), true);
  let marked = 0;
  const left = () => { tests.hidden = !marked || !!l.f.test; };
  // what is missing how often, each number leads to exactly these
  async function summary() {
    const kind = l.f.kind || '';
    try {
      const of = kind ? `&kind=${kind}` : '';
      const [d, marks] = await Promise.all([get(`/privacy/counts?by=missing${of}`), get(`/privacy/counts?by=personal&test=yes${of}`)]);
      if (kind !== (l.f.kind || '')) return;
      marked = marks.total; number.textContent = t('privacy.tests', { n: num(marked) }); left();
      const n = Object.fromEntries(d.items.map(x => [x.value, x.count]));
      found.replaceChildren(...[...gapNames(), 'none'].filter(g => n[g]).map(g => h('li', {}, h('a', { href: listHref('privacy', { kind, missing: g }) }, `${t(`privacy.missing_${g}`)}: ${num(n[g])}`))));
      if (!d.total) found.replaceChildren(h('li', { class: 'muted' }, t('privacy.none')));
    } catch (e) { formError(err, e); }
  }
  const [areas, contacts, host, activity] = await Promise.all([get('/privacy/areas'), seesContacts() ? get('/contacts') : [], l.f.host ? get(`/privacy/hosts/${l.f.host}`).then(x => x.name, () => t('connection.hidden')) : '',
    l.f.activity && state.register ? get('/privacy/register').then(r => r.activities.find(a => a.key === l.f.activity)?.purpose) : '', summary()]);
  const place = (list) => list.map(x => [x.id, x.name]);
  await l.open({ title: t('nav.privacy'), label: t('privacy.filter'),
    before: [h('p', { class: 'help' }, t('privacy.help')), h('div', { class: 'actions' }, l.take('serverinventar-datenschutz.csv'), state.register ? h('a', { class: 'btn', href: '#/register' }, t('nav.register')) : null), h('section', { class: 'card' }, h('h2', { id }, t('privacy.summary')), found), err,
      tests, only, l.origin('host', t('apps.only_host', { name: host }), t('apps.all_hosts')), l.origin('activity', activity ? t('register.only', { name: shorten(activity) }) : t('register.only_one'), t('register.all'))],
    fields: [l.select('kind', t('privacy.kind'), KINDS.slice(1).map(k => [k, t(`nav.${k}`)]), { any: t('nav.sites') }), l.select('missing', t('privacy.missing'), [['any', t('privacy.missing_any')], ...gapNames().map(g => [g, t(`privacy.missing_${g}`)]), ['none', t('privacy.missing_none')]]),
      l.select('personal', t('privacy.personal'), ['yes', 'no', 'unknown'].map(v => [v, t(`privacy.personal_${v}`)])), l.select('subjects', t('privacy.subjects'), SUBJECTS.map(v => [v, t(`privacy.subjects_${v}`)])), l.select('data', t('privacy.data'), [['special', t('privacy.data_special')], ...[...DATA, ...SPECIAL].map(v => [v, t(`privacy.data_${v}`)])]),
      l.select('legal', t('privacy.legal'), LEGAL.map(v => [v, t(`privacy.legal_${v}`)])), l.select('transfer', t('privacy.transfer'), TRANSFER.map(v => [v, t(`privacy.transfer_is_${v}`)])), l.select('contact', t('duty.title'), [['none', t('host.responsible_no')], ...contacts.map(c => [c.id, c.name])]),
      areas.networks.length ? l.select('network', t('host.network'), place(areas.networks)) : null, areas.lists.length ? l.select('list', t('host.lists'), place(areas.lists)) : null, l.select('review', t('privacy.reviewed'), [['old', t('privacy.review_old')]])] });
}
