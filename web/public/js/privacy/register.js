// The records of processing activities (Art. 30 GDPR), made from what the overview knows: one section for each purpose.
import { h, announce } from '../dom.js?v=0.23.0';
import { get } from '../api.js?v=0.23.0';
import { t, fmtDate } from '../i18n.js?v=0.23.0';
import { state } from '../state.js?v=0.23.0';
import { page, download, errBox, formError } from '../ui.js?v=0.23.0';
import { DUTIES } from '../inventory/notes.js?v=0.23.0';
import { listHref } from '../lists/list.js?v=0.23.0';
import { num } from '../lists/shares.js?v=0.23.0';
import { list, said, shorten } from './common.js?v=0.23.0';

const muted = (key) => h('span', { class: 'muted' }, t(key));
const row = (label, content) => [h('dt', {}, label), h('dd', {}, content)];
const text = (s) => h('span', { class: 'description' }, s);

/** How many of which kind; every number leads to exactly these. */
const counts = (l, filter) => l.map((x, i) => [i ? ', ' : null, h('a', { href: listHref('privacy', { ...(x.kind !== 'sites' ? { kind: x.kind } : {}), ...filter }) }, `${t(`nav.${x.kind}`)}: ${num(x.count)}`)]);
const byKind = (l) => l.map(x => ({ kind: x.value, count: x.count }));

/** What applies to the activity, as an entry of the overview: words for several values are the same there. */
const entry = (a) => ({ ...a, subjects_other: a.subjects_other.join('\n'), data_other: a.data_other.join('\n'), measures_other: a.measures_other.join('\n') });

function activity(a) {
  const e = entry(a), title = shorten(a.purpose), filter = { activity: a.key };
  const lacks = [...new Set(a.missing.map(x => x.value))];
  return h('section', { class: 'card' }, h('h2', {}, title), h('dl', { class: 'facts' },
    title === a.purpose ? null : row(t('privacy.purpose'), text(a.purpose)),
    DUTIES.flatMap(duty => { const l = [...new Set(a.responsible.filter(p => p.duty === duty).map(p => p.name || t('privacy.hidden')))]; return row(t(`duty.${duty}`), l.length ? list(l) : muted('duty.nobody')); }),
    ['subjects', 'data', 'legal', 'processing', 'recipients', 'transfer'].flatMap(n => row(t(`privacy.field_${n}`), said(e, n))),
    row(t('privacy.field_retention'), a.retention.length ? list(a.retention) : muted('privacy.not_stated')),
    row(t('privacy.field_measures'), said(e, 'measures')),
    row(t('register.where'), counts(byKind(a.where), filter)),
    row(t('privacy.missing'), lacks.length ? list(lacks.map(g => [h('span', { class: 'state hard' }, h('span', { 'aria-hidden': 'true' }, '▲ '), t(`privacy.missing_${g}`)), ' · ', counts(a.missing.filter(x => x.value === g), { ...filter, missing: g })]))
      : h('span', { class: 'state good' }, h('span', { 'aria-hidden': 'true' }, '✓ '), t('privacy.missing_none')))));
}

export async function registerView() {
  const r = await get('/privacy/register'), err = errBox();
  const who = ['controller', 'joint', 'representative', 'officer'].filter(k => r[k] || k === 'controller' || k === 'officer');
  const take = async () => { formError(err, null); try { await download('/privacy/register.csv?sep=semicolon', 'serverinventar-verzeichnis.csv'); announce(t('export.done')); } catch (e) { formError(err, e); } };
  page(t('nav.register'), h('p', { class: 'print-only' }, t('list.printed', { time: fmtDate(new Date().toISOString()) })), h('p', { class: 'help' }, t('register.help')),
    h('p', { class: 'notice' }, t('register.limits')),
    h('div', { class: 'actions' }, h('button', { type: 'button', class: 'btn', onclick: take }, t('host.export')), h('button', { type: 'button', class: 'btn', onclick: () => window.print() }, t('list.print')),
      h('a', { class: 'btn', href: '#/privacy' }, t('privacy.back')), state.admin ? h('a', { class: 'btn', href: '#/admin/privacy' }, t('register.to_settings')) : null), err,
    h('section', { class: 'card' }, h('h2', {}, t('register.who')), h('dl', { class: 'facts' }, who.flatMap(k => row(t(`register.${k}`), r[k] ? text(r[k]) : muted('privacy.not_stated'))))),
    r.open.length || r.no_purpose.length ? h('section', { class: 'card' }, h('h2', {}, t('register.outside')), h('p', {}, t('register.outside_text')), h('dl', { class: 'facts' },
      r.open.length ? row(t('privacy.missing_personal'), counts(byKind(r.open), { personal: 'unknown' })) : null,
      r.no_purpose.length ? row(t('privacy.missing_purpose'), counts(byKind(r.no_purpose), { personal: 'yes', missing: 'purpose' })) : null)) : null,
    r.tests.length ? h('p', {}, `${t('register.tests')} (`, counts(byKind(r.tests), { test: 'yes' }), ')') : null,
    h('p', { class: 'count' }, r.activities.length ? t(r.activities.length === 1 ? 'register.count_one' : 'register.count', { n: num(r.activities.length) }) : t('register.none')),
    r.activities.map(activity));
}
