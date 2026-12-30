// Known security flaws in the packages of a server.
import { h, uid } from '../dom.js?v=0.26.1';
import { get } from '../api.js?v=0.26.1';
import { t, fmtDate } from '../i18n.js?v=0.26.1';
import { table } from '../ui.js?v=0.26.1';
import { num } from '../lists/shares.js?v=0.26.1';
import { listHref } from '../lists/list.js?v=0.26.1';
import { badge } from './items.js?v=0.26.1';

const CVE = /^CVE-[0-9-]+$/;
/** The number of a flaw, with a way to what is known about it. */
export const flawName = (id) => (CVE.test(id) ? h('a', { href: `https://www.cve.org/CVERecord?id=${id}`, rel: 'noopener noreferrer' }, id) : id);

const fixed = (f) => {
  if (!f.fixed) return h('span', { class: 'muted' }, t('container.not_fixed'));
  return [h('code', {}, f.fixed), h('span', { class: 'block' }, f.paid ? t('flaw.paid') : f.offered ? badge('soft', t('flaw.offered')) : badge('ended', t('flaw.not_offered')))];
};

/** For the page of a server; null: it has no packages that are known. */
export async function flawsSection(host) {
  const x = await get(`/hosts/${host}/flaws`);
  if (x.state === 'unread') return null;
  const id = uid('flaws');
  const rows = x.flaws.map(f => h('tr', {}, h('th', { scope: 'row' }, flawName(f.flaw), f.advisory ? h('span', { class: 'muted block' }, f.advisory) : null,
    h('a', { class: 'block', href: listHref('hosts', { flaw: f.flaw }) }, t('flaw.others'), h('span', { class: 'sr-only' }, ` ${f.flaw}`))), h('td', {}, f.packages), h('td', {}, h('code', {}, f.version)), h('td', {}, fixed(f))));
  return h('section', { class: 'card' }, h('h2', { id }, t('container.flaw_list')),
    x.state !== 'compared' ? h('p', { class: 'muted' }, t(`flaw.${x.state}`)) : [
      h('p', {}, badge(x.fixed ? 'flaws' : 'ok', x.fixed ? t('container.flaws_n', { n: num(x.fixed) }) : t('container.flaws_none')), x.open ? ` ${t('container.flaws_open', { n: num(x.open) })}` : null,
        h('span', { class: 'muted block' }, t('web.compared', { time: fmtDate(x.compared_at) }))),
      rows.length ? h('details', {}, h('summary', {}, t('flaw.show')), h('p', { class: 'help' }, t('flaw.help')),
        table(id, [t('container.flaw'), t('container.package'), t('container.installed'), t('container.fixed')], rows), x.more ? h('p', { class: 'muted' }, t('container.flaws_more', { n: num(x.more) })) : null) : null]);
}
