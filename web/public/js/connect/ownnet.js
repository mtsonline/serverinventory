// The own network: the list of names, addresses and networks the collector stays in. Only for admins.
import { h, field, announce, dialog } from '../dom.js?v=0.22.0';
import { get, post, put } from '../api.js?v=0.22.0';
import { t } from '../i18n.js?v=0.22.0';
import { app } from '../state.js?v=0.22.0';
import { errBox, formError } from '../ui.js?v=0.22.0';

/** What a list leaves out: servers and networks. leave: called before a link opens another page. */
const left = (o, leave) => [
  o.hosts ? [h('p', {}, t('ownnet.hosts', { n: o.hosts })), h('ul', { class: 'plain' }, o.examples.map(x => h('li', {}, h('a', { href: `#/hosts/${x.id}`, onclick: leave }, x.name), x.address === x.name ? null : ` (${x.address})`))),
    o.hosts > o.examples.length ? h('p', { class: 'muted' }, t('ownnet.more', { n: o.hosts - o.examples.length })) : null] : null,
  o.networks.length ? [h('p', {}, t('ownnet.networks')), h('ul', { class: 'plain' }, o.networks.map(x => h('li', {}, h('a', { href: `#/networks/${x.id}`, onclick: leave }, x.name || x.cidr), x.name ? ` (${x.cidr})` : null, x.part ? ` – ${t('ownnet.part')}` : null)))] : null];

const leavesOut = (o) => o.hosts > 0 || o.networks.length > 0;

export function ownNetCard(o) {
  const on = o.entries.length > 0;
  return h('section', { class: 'card' }, h('h2', {}, t('ownnet.title')), h('p', { class: 'help' }, t('ownnet.help')),
    on ? h('ul', { class: 'plain' }, o.entries.map(x => h('li', {}, h('code', {}, x)))) : h('p', { class: 'notice' }, t('ownnet.none')),
    leavesOut(o) ? h('details', {}, h('summary', {}, t('ownnet.outside')), left(o)) : null,
    h('button', { type: 'button', class: 'btn', onclick: () => ownNetDialog(o) }, t('ownnet.edit')));
}

function ownNetDialog(o) {
  const list = h('textarea', { rows: '8', autocomplete: 'off', autocapitalize: 'none', spellcheck: false });
  list.value = o.entries.join('\n');
  const entries = () => list.value.split(/[\s,;]+/).filter(Boolean);
  const err = errBox();
  const effect = h('div', { class: 'notice', tabindex: '-1', role: 'group', 'aria-label': t('ownnet.outside'), hidden: true });
  let shown = null; // the list whose effect the person has seen
  const save = h('button', { class: 'btn primary', onclick: async () => {
    err.hidden = true;
    const now = entries();
    try {
      if (shown !== now.join(' ')) {
        const x = await post('/own-net/try', { entries: now });
        if (leavesOut(x)) {
          shown = now.join(' ');
          effect.replaceChildren(h('p', {}, h('strong', {}, t('ownnet.confirm'))), ...left(x, () => dlg.close()).flat().filter(Boolean));
          effect.hidden = false;
          save.textContent = t('ownnet.save');
          effect.focus();
          return;
        }
      }
      await put('/own-net', { entries: now });
      dlg.close(); announce(t('saved')); app.route();
    } catch (e) { formError(err, e); }
  } }, t('save'));
  const reset = () => { shown = null; effect.hidden = true; save.textContent = t('save'); };
  list.addEventListener('input', reset);
  const fill = h('button', { type: 'button', class: 'btn small', onclick: async () => {
    try {
      const have = entries(), add = (await get('/networks')).map(n => n.cidr).filter(c => !have.includes(c));
      list.value = [...have, ...add].join('\n');
      reset();
      announce(t('ownnet.filled', { n: add.length }));
    } catch (e) { formError(err, e); }
  } }, t('ownnet.fill'));
  const dlg = dialog(t('ownnet.edit'), [field(t('ownnet.entries'), list, { help: t('ownnet.entries_help') }), h('p', {}, fill), effect, err],
    [save, h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}
