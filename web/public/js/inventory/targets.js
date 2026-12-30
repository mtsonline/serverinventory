// Where a website leads to (proxy, redirect) and what is there, and the other way round for the page of a server.
import { h, announce } from '../dom.js?v=0.19.0';
import { get, post } from '../api.js?v=0.19.0';
import { t, fmtDate } from '../i18n.js?v=0.19.0';
import { errBox, formError } from '../ui.js?v=0.19.0';
import { follow, mark } from '../sources/common.js?v=0.19.0';
import { kindName } from './items.js?v=0.19.0';

const LOOK = { ok: 'good', local: 'good', no_name: 'hard', unreachable: 'hard', error: 'hard' };

function target(x) {
  const fact = (label, value) => (value ? [h('dt', {}, t(label)), h('dd', {}, value)] : null);
  return h('li', {}, h('p', {}, x.address.startsWith(':') ? t('target.port', { port: x.address.slice(1) }) : h('code', {}, x.address), ' ', mark(LOOK[x.state] || 'none', t(`target.state_${x.state}`))),
    h('dl', { class: 'facts' }, fact('nav.host', x.host ? h('a', { href: `#/hosts/${x.host.id}` }, x.host.name) : null), x.ip && !x.address.includes(x.ip) ? fact('host.ip', x.ip) : null,
      fact('target.behind', x.behind.length ? h('ul', { class: 'plain' }, x.behind.map(b => h('li', {}, h('a', { href: `#/${b.kind}/${b.id}` }, b.name), ` ${[b.kind === 'sites' ? kindName(b.what) : t('target.container'), b.version].filter(Boolean).join(' ')}`))) : null),
      fact('target.process', x.process), x.read_at ? [fact('target.title', x.title), fact('target.product', x.product), fact('target.server', x.server), fact('target.status', x.status ? String(x.status) : null), fact('target.location', x.location ? h('code', {}, x.location) : null),
        fact('target.read', fmtDate(x.read_at))] : null, x.tried_at && x.tried_at !== x.read_at ? fact('target.tried', fmtDate(x.tried_at)) : null));
}

/** For the page of a website: its targets with what answers there; null when it leads nowhere else. */
export async function targetsSection(id) {
  const path = `/sites/${id}/targets`;
  const first = await get(path);
  if (!first.targets.length && !first.waiting) return null;
  const err = errBox(), body = h('div', { class: 'stack' }), box = h('section', { class: 'card' }, h('h2', { tabindex: '-1' }, t('target.heading')), h('p', { class: 'help' }, t('target.help')), body, err);
  const ask = async () => {
    try { await post(path); announce(t('target.asked')); draw(await get(path)); box.querySelector('h2').focus(); } catch (e) { formError(err, e); }
  };
  const draw = (d) => {
    body.replaceChildren(...[d.targets.length ? h('ul', { class: 'plain targets' }, d.targets.map(target)) : h('p', { class: 'muted' }, t(d.waiting ? 'target.waiting' : 'target.none')),
      d.limited || !d.targets.length ? null : h('p', { class: 'notice' }, t('target.no_list')), d.waiting && d.targets.length ? h('p', { class: 'muted' }, t('target.waiting')) : null,
      d.can_ask && d.limited && d.targets.length && !d.waiting ? h('p', {}, h('button', { type: 'button', class: 'btn', onclick: ask }, t('target.ask'))) : null].filter(Boolean));
    if (d.waiting) follow(body, async () => {
      const now = await get(path);
      if (now.waiting) return false;
      draw(now);
      announce(t('target.answered'));
      return true;
    });
  };
  draw(first);
  return box;
}

/** For the page of a server: the websites on other servers that lead here. */
export async function leadingSection(id) {
  const list = await get(`/hosts/${id}/leading`);
  return list.length ? h('section', { class: 'card' }, h('h2', {}, t('leading.title')), h('p', { class: 'help' }, t('leading.help')),
    h('ul', { class: 'plain' }, list.map(x => h('li', {}, h('a', { href: `#/sites/${x.id}` }, x.name), ` ${t(x.kind === 'redirect' ? 'leading.redirect' : 'leading.proxy', { port: x.port })} `, h('a', { href: `#/hosts/${x.host.id}` }, x.host.name))))) : null;
}
