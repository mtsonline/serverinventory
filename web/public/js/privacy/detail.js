// One place: what applies to it, where that comes from, and what is entered here.
import { h } from '../dom.js?v=0.19.0';
import { get } from '../api.js?v=0.19.0';
import { t, fmtDate } from '../i18n.js?v=0.19.0';
import { app } from '../state.js?v=0.19.0';
import { page, showError } from '../ui.js?v=0.19.0';
import { VIEW, canSomewhere } from '../inventory/common.js?v=0.19.0';
import { DUTIES, contactInfo } from '../inventory/notes.js?v=0.19.0';
import { listHref } from '../lists/list.js?v=0.19.0';
import { FIELDS, gaps, origin, privacyDialog, privacyHref, reviewed, said, testNotice } from './common.js?v=0.19.0';

const row = (label, content, from) => [h('dt', {}, label), h('dd', {}, content, from ? h('span', { class: 'muted block' }, from) : null)];

export async function privacyPlaceView(kind, id) {
  const d = await get(`/privacy/${kind}/${id}`), x = d.thing;
  const button = (text, onclick, cls = 'btn') => h('button', { type: 'button', class: cls, onclick }, text);
  page(`${t('nav.privacy')}: ${d.name}`, x?.gone_at ? h('p', { class: 'notice' }, t('privacy.gone', { time: fmtDate(x.gone_at) })) : null, x?.test ? testNotice(x) : null,
    h('div', { class: 'actions' }, d.can_edit ? [button(t('privacy.edit'), () => privacyDialog(d), 'btn primary'), button(t('privacy.review'), () => reviewed(kind, [d.id]).then(() => app.route()).catch(showError))] : null,
      h('a', { class: 'btn', href: listHref('privacy', x && kind !== 'sites' ? { kind } : {}) }, t('privacy.back')), canSomewhere(VIEW) ? h('a', { class: 'btn', href: `#/${kind}/${d.id}` }, t('privacy.technical')) : null),
    x ? [
      h('section', { class: 'card' }, h('h2', {}, t('privacy.missing')), gaps(x.missing)),
      h('section', { class: 'card' }, h('h2', {}, t('privacy.applies')), h('p', { class: 'help' }, t('privacy.applies_help')), h('dl', { class: 'facts' },
        FIELDS.flatMap(n => row(t(`privacy.field_${n}`), x.conflicts.includes(n) ? h('span', { class: 'state hard' }, h('span', { 'aria-hidden': 'true' }, '▲ '), t('privacy.conflict_text')) : said(x.applies, n), x.from[n] ? origin(x.from[n], kind) : null)))),
      h('section', { class: 'card' }, h('h2', {}, t('duty.title')), h('dl', { class: 'facts' }, DUTIES.flatMap(duty => {
        const l = x.responsible.filter(p => p.duty === duty);
        return row(t(`duty.${duty}`), l.length ? h('ul', { class: 'plain' }, l.map(p => h('li', {}, p.name ? contactInfo(p) : t('duty.hidden'), h('span', { class: 'muted block' }, origin(p.from, kind))))) : h('span', { class: 'muted' }, t('duty.nobody')));
      }))),
      h('section', { class: 'card' }, h('h2', {}, t('privacy.where')), h('dl', { class: 'facts' }, x.what ? row(t('web.kind'), t(`web.kind_${x.what}`)) : null,
        x.host ? row(t('nav.host'), h('a', { href: privacyHref({ kind: 'hosts', id: x.host.id }) }, x.host.name)) : null, x.container ? row(t('container.in'), h('a', { href: privacyHref({ kind: 'containers', id: x.container.id }) }, x.container.name)) : null,
        row(t('host.lists'), x.lists.join(', ') || t('empty')), row(t('nav.networks'), x.networks.join(', ') || t('empty')))),
    ] : h('section', { class: 'card' }, h('h2', {}, t('privacy.here')), h('p', { class: 'help' }, t('privacy.here_help')), h('dl', { class: 'facts' }, FIELDS.flatMap(n => row(t(`privacy.field_${n}`), said(d.own, n))))),
    h('section', { class: 'card' }, h('h2', {}, t('privacy.note')), d.own.note ? h('p', { class: 'description' }, d.own.note) : h('p', { class: 'muted' }, t('empty')),
      h('p', { class: 'muted' }, d.reviewed_at ? t(d.reviewed_by ? 'privacy.reviewed_by' : 'privacy.entered', { time: fmtDate(d.reviewed_at), name: d.reviewed_by }) : t('privacy.nothing_here'))));
}
