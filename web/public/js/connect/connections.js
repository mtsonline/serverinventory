// Connections: the collector, the settings for everywhere, the credentials, and what runs on the servers.
import { h, field, announce, dialog, uid } from '../dom.js?v=0.26.1';
import { get, post, put, del } from '../api.js?v=0.26.1';
import { t, tx, fmtDate } from '../i18n.js?v=0.26.1';
import { app, state } from '../state.js?v=0.26.1';
import { page, errBox, formError, confirmDialog, table, rowButton } from '../ui.js?v=0.26.1';
import { can, areaName, hostsHref } from '../inventory/common.js?v=0.26.1';
import { CHANGE, STATES, mayTrust, stateBadge, copyBox } from './common.js?v=0.26.1';
import { connectionSection } from './settings.js?v=0.26.1';
import { loadModules } from './status.js?v=0.26.1';
import { ownNetCard } from './ownnet.js?v=0.26.1';

const PRIVILEGES = ['none', 'sudo', 'sudo_password', 'doas', 'root'];

export async function connectionsView() {
  const [c, list, everywhere, online, outposts, own] = await Promise.all([get('/collector'), get('/credentials'), connectionSection(''), get('/online'), get('/outposts'), state.admin ? get('/own-net') : null]);
  const edit = can(CHANGE);
  page(t('nav.connections'), h('p', { class: 'help' }, t('connections.help')),
    collectorCard(c, edit), own ? ownNetCard(own) : null, everywhere, credentialsCard(c, list, outposts, edit), onlineCard(online, edit),
    h('section', { class: 'card' }, h('h2', {}, t('modules.title')), h('p', {}, t('modules.short')), h('p', {}, h('a', { href: '#/modules' }, t('modules.link')))));
}

const ONLINE = ['versions', 'plugins', 'images', 'flaws'];
/** What the app gets from the internet. */
function onlineCard(o, edit) {
  const line = (on, at, failed) => [t(on ? 'online.on' : 'online.off'), on && at ? h('span', { class: 'muted block' }, t('online.last', { time: fmtDate(at) })) : null, on && failed ? h('span', { class: 'block error' }, `▲ ${t('online.failed')}`) : null];
  return h('section', { class: 'card' }, h('h2', {}, t('online.title')), h('p', { class: 'help' }, t('online.help')),
    h('dl', { class: 'facts' }, ONLINE.map(k => [h('dt', {}, t(`online.${k}`)), h('dd', {}, line(o[k], o[`${k}_at`], o[`${k}_failed`]))])),
    edit ? h('button', { type: 'button', class: 'btn', onclick: () => onlineDialog(o) }, t('online.edit')) : null);
}

function onlineDialog(o) {
  const boxes = Object.fromEntries(ONLINE.map(k => [k, h('input', { type: 'checkbox', checked: o[k] })]));
  const err = errBox();
  const dlg = dialog(t('online.edit'), [ONLINE.map(k => field(t(`online.${k}`), boxes[k], { help: t(`online.${k}_help`) })), err], [
    h('button', { class: 'btn primary', onclick: async () => {
      try { await put('/online', Object.fromEntries(ONLINE.map(k => [k, boxes[k].checked]))); dlg.close(); announce(t('saved')); app.route(); } catch (e) { formError(err, e); }
    } }, t('save')), h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

function collectorCard(c, edit) {
  const states = Object.keys(STATES).filter(s => c.states[s]);
  return h('section', { class: 'card' }, h('h2', {}, t('collector.title')),
    h('p', {}, h('span', { class: `state ${c.running ? 'good' : 'hard'}` }, h('span', { 'aria-hidden': 'true' }, c.running ? '✓ ' : '▲ '), t(c.running ? 'collector.running' : 'collector.stopped')),
      c.seen_at && !c.running ? h('span', { class: 'muted' }, ` · ${t('collector.seen', { time: fmtDate(c.seen_at) })}`) : null),
    c.running ? null : h('p', { class: 'notice' }, t(c.seen_at ? 'collector.stopped_help' : 'collector.never')),
    c.unreadable ? h('p', { class: 'notice' }, t('collector.unreadable', { n: c.unreadable })) : null,
    c.new_keys ? h('p', { class: 'notice' }, t('collector.new_keys', { n: c.new_keys }), ' ', mayTrust() ? h('a', { href: '#/hostkeys' }, t('nav.hostkeys')) : null) : null,
    states.length ? h('dl', { class: 'facts states' }, states.flatMap(s => [h('dt', {}, stateBadge(s)), h('dd', {}, h('a', { href: hostsHref({ state: s }) }, String(c.states[s]), h('span', { class: 'sr-only' }, ` ${t('nav.hosts')}: ${t(`check.state_${s}`)}`)))])) : null,
    h('p', {}, t('collector.queue', { waiting: c.waiting, checking: c.checking })),
    h('p', {}, t('collector.pace', { minutes: c.check_minutes, parallel: c.check_parallel })),
    c.fingerprint ? h('p', { class: 'muted' }, t('collector.key'), ' ', h('code', {}, c.fingerprint)) : null,
    edit ? h('button', { type: 'button', class: 'btn', onclick: () => paceDialog(c) }, t('collector.edit')) : null);
}

function paceDialog(c) {
  const minutes = h('input', { type: 'number', min: '5', max: '10080', value: String(c.check_minutes) });
  const parallel = h('input', { type: 'number', min: '1', max: '500', value: String(c.check_parallel) });
  const err = errBox();
  const dlg = dialog(t('collector.edit'), [field(t('collector.minutes'), minutes, { required: true, help: t('collector.minutes_help') }),
    field(t('collector.parallel'), parallel, { required: true, help: t('collector.parallel_help') }), err], [
    h('button', { class: 'btn primary', onclick: async () => {
      try { await put('/collector', { check_minutes: Number(minutes.value), check_parallel: Number(parallel.value) }); dlg.close(); announce(t('saved')); app.route(); } catch (e) { formError(err, e); }
    } }, t('save')), h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

const placeLink = (p) => (p.kind === 'global' ? t('connection.everywhere') : h('a', { href: `#/${p.kind}s/${p.id}` }, areaName(p)));

function credentialsCard(c, list, outposts, edit) {
  const id = uid('cred');
  const ready = !!c.fingerprint;
  return h('section', { class: 'card' }, h('h2', { id }, t('credential.title')), h('p', { class: 'help' }, t('credential.help')),
    list.length ? table(id, [t('credential.name'), t('credential.username'), t('credential.kind'), t('credential.privilege'), t('credential.places'), t('credential.used'), edit ? t('key.action') : null].filter(Boolean), list.map(x => h('tr', {},
      h('th', { scope: 'row' }, x.name, x.enabled ? null : h('span', { class: 'block muted' }, t('credential.disabled')), x.readable ? null : h('span', { class: 'block error' }, `▲ ${t('credential.unreadable')}`),
        x.outpost_id ? h('span', { class: 'block muted' }, t('credential.for_outpost', { name: x.outpost })) : null, x.description ? h('span', { class: 'block muted description' }, x.description) : null),
      h('td', {}, x.username), h('td', {}, t(`credential.kind_${x.kind}`), x.networks.length ? h('span', { class: 'block muted' }, t('credential.only', { networks: x.networks.join(', ') })) : null), h('td', {}, t(`credential.privilege_${x.privilege}`)),
      h('td', {}, x.places.length ? h('ul', { class: 'plain' }, x.places.map(p => h('li', {}, placeLink(p)))) : t('credential.nowhere')),
      h('td', {}, x.used_at ? [fmtDate(x.used_at), h('span', { class: 'block muted' }, t('credential.hosts', { n: x.hosts }))] : t('credential.never')),
      edit ? h('td', {}, h('div', { class: 'row-actions' }, x.kind === 'key' ? rowButton(t('credential.install'), x.name, () => installDialog(x)) : null, rowButton(t('edit'), x.name, () => credentialDialog(x, outposts)),
        rowButton(t('delete'), x.name, () => confirmDialog(t('credential.delete_title'), t('credential.delete_text', { name: x.name }), t('delete'),
          async () => { await del(`/credentials/${x.id}`); announce(t('credential.deleted')); app.route(); }), 'danger'))) : null))) : h('p', { class: 'muted' }, t('credential.none')),
    edit ? (ready ? h('button', { type: 'button', class: 'btn primary', onclick: () => credentialDialog(null, outposts) }, t('credential.new')) : h('p', { class: 'notice' }, t('err.no_collector'))) : null);
}

/** Dialog: what has to be set up on the servers for a key. */
function installDialog(x) {
  const root = x.privilege === 'none' ? null : x.privilege;
  const dlg = dialog(t('credential.install_title', { name: x.name }), [h('p', {}, t('credential.install_text', { user: x.username })),
    copyBox(t('credential.line'), `restrict ${x.public_key} serverinventar`), h('p', { class: 'help' }, t('credential.line_help')),
    copyBox(t('credential.line_jump'), `restrict,port-forwarding ${x.public_key} serverinventar`),
    root === 'sudo' || root === 'sudo_password' ? h('p', {}, h('a', { href: '#/modules', onclick: () => dlg.close() }, t('credential.sudo_link'))) : null], [
    h('button', { class: 'btn', onclick: () => dlg.close() }, t('close'))]);
}

/** Dialog to add (x null) or change a credential. */
function credentialDialog(x, outposts) {
  const text = (value, attrs = {}) => h('input', { type: 'text', value: value || '', autocomplete: 'off', autocapitalize: 'none', spellcheck: false, ...attrs });
  const secret = () => h('input', { type: 'password', autocomplete: 'new-password', maxlength: '1000' });
  const choose = (values, prefix, now) => h('select', {}, values.map(v => h('option', { value: v, selected: v === now }, t(`${prefix}${v}`))));
  const name = text(x?.name, { maxlength: '200' }), username = text(x?.username, { maxlength: '100' });
  const kind = choose(['key', 'password'], 'credential.kind_', x?.kind || 'key');
  const source = choose([...(x?.kind === 'key' ? ['keep'] : []), 'ed25519', 'rsa', 'own'], 'credential.source_', x?.kind === 'key' ? 'keep' : 'ed25519');
  const key = h('textarea', { rows: '6', autocomplete: 'off', autocapitalize: 'none', spellcheck: false });
  const passphrase = secret(), password = secret(), sudo = secret();
  const able = outposts.filter(o => o.can_log_in || o.id === x?.outpost_id);
  const who = h('select', {}, h('option', { value: '' }, t('credential.for_collector')), able.map(o => h('option', { value: String(o.id), selected: o.id === x?.outpost_id }, t('credential.for_outpost', { name: o.name }))));
  const privilege = choose(PRIVILEGES, 'credential.privilege_', x?.privilege || 'none');
  const networks = h('textarea', { rows: '3', autocomplete: 'off', autocapitalize: 'none', spellcheck: false });
  networks.value = x?.networks.join('\n') || '';
  const description = h('textarea', { rows: '2', maxlength: '2000' });
  description.value = x?.description || '';
  const enabled = h('input', { type: 'checkbox', checked: x?.enabled ?? true });
  const kept = t('credential.secret_kept');
  const parts = {
    source: field(t('credential.source'), source), key: field(t('credential.private_key'), key, { required: true, help: t('credential.private_key_help') }), passphrase: field(t('credential.passphrase'), passphrase, { help: t('credential.passphrase_help') }),
    password: field(t('credential.password'), password, { help: x?.kind === 'password' ? kept : null }), sudo: field(t('credential.sudo_password'), sudo, { help: x?.sudo_secret ? kept : t('credential.sudo_help') }),
    root: h('p', { class: 'notice' }, t('credential.root_note')),
  };
  const show = () => {
    const k = kind.value === 'key';
    parts.source.hidden = !k; parts.key.hidden = parts.passphrase.hidden = !k || source.value !== 'own';
    parts.password.hidden = k; parts.sudo.hidden = privilege.value !== 'sudo_password'; parts.root.hidden = privilege.value !== 'root';
  };
  for (const el of [kind, source, privilege]) el.addEventListener('change', show);
  show();
  const err = errBox();
  const save = h('button', { class: 'btn primary', onclick: async () => {
    const k = kind.value === 'key';
    const own = k && source.value === 'own';
    if (own && !key.value.trim()) { formError(err, null); err.textContent = t('err.credential_key'); err.hidden = false; return; }
    save.disabled = true; // an RSA key takes a moment
    try {
      const c = await (x ? put : post)(x ? `/credentials/${x.id}` : '/credentials', {
        name: name.value, username: username.value, kind: kind.value, privilege: privilege.value, description: description.value, enabled: enabled.checked, outpost_id: who.value ? Number(who.value) : null,
        networks: networks.value.split(/[\s,;]+/).filter(Boolean), generate: k && ['ed25519', 'rsa'].includes(source.value) ? source.value : '',
        private_key: own ? key.value : '', passphrase: own ? passphrase.value : '', password: k ? '' : password.value, sudo_password: privilege.value === 'sudo_password' ? sudo.value : '',
      });
      dlg.close(); announce(t('saved')); await app.route();
      if (c.kind === 'key' && c.public_key !== x?.public_key) installDialog(c);
    } catch (e) { formError(err, e); } finally { save.disabled = false; }
  } }, t('save'));
  const dlg = dialog(x ? t('credential.edit_title', { name: x.name }) : t('credential.new'), [
    field(t('credential.name'), name, { required: true }), field(t('credential.username'), username, { required: true, help: t('credential.username_help') }), able.length ? field(t('credential.for'), who, { help: t('credential.for_help') }) : null, field(t('credential.kind'), kind),
    parts.source, parts.key, parts.passphrase, parts.password, field(t('credential.privilege'), privilege, { help: t('credential.privilege_help') }), parts.root, parts.sudo,
    field(t('credential.networks'), networks, { help: t('credential.networks_help') }), field(t('host.description'), description), field(t('credential.enabled'), enabled), err],
  [save, h('button', { class: 'btn', onclick: () => dlg.close() }, t('cancel'))]);
}

/** nice and find start other programs by their name: as root only those of the system may be found. */
const SECURE_PATH = 'Defaults:serverinventar secure_path="/usr/sbin:/usr/bin:/sbin:/bin"';

/** Every command that is ever executed on a server, straight from the manifests of the modules. */
export async function modulesView() {
  const mods = await loadModules();
  const root = mods.flatMap(m => m.commands).filter(c => c.root && c.system !== 'Windows');
  const rule = list => `serverinventar ALL=(root) NOPASSWD: ${list.join(', ')}`;
  page(t('modules.title'), h('p', { class: 'help' }, t('modules.help')), mods.map(m => {
    const id = uid('mod');
    return h('section', { class: 'card' }, h('h2', { id }, `${tx(m.name)} ${m.version}`),
      h('p', {}, m.fields.length ? `${t('modules.fields')} ${m.fields.map(f => tx(f.label)).join(', ')}` : t('modules.folders')),
      table(id, [t('modules.command'), t('modules.rights'), t('modules.when')], m.commands.map(c => h('tr', {}, h('th', { scope: 'row' }, h('code', {}, c.run)), h('td', {}, t(c.root ? 'modules.root' : 'modules.normal')),
        h('td', {}, [c.extra ? t('modules.extra') : null, m.hours ? t('modules.hours', { n: m.hours }) : null, c.each ? t(c.single ? 'modules.each_single' : 'modules.each') : null, c.system ? t('modules.system', { name: c.system }) : null, c.after ? t('modules.after', { command: m.commands.find(o => o.id === c.after).run }) : null, c.with ? t('modules.with', { command: m.commands.find(o => o.id === c.with).run }) : null].filter(Boolean).join(', ') || t('modules.always'))))));
  }), h('section', { class: 'card' }, h('h2', {}, t('modules.sudo_title')), h('p', {}, t('modules.sudo_help')),
    copyBox(t('modules.sudo_rule'), rule(root.filter(c => !c.each).flatMap(c => c.sudo))),
    h('h3', {}, t('modules.sudo_each_title')), h('p', {}, t('modules.sudo_each_help')),
    copyBox(t('modules.sudo_each_rule'), [SECURE_PATH, ...root.filter(c => c.each && !c.extra).map(c => rule(c.sudo))].join('\n')),
    h('h3', {}, t('modules.sudo_extra_title')), h('p', {}, t('modules.sudo_extra_help')),
    copyBox(t('modules.sudo_extra_rule'), root.filter(c => c.extra).map(c => rule(c.sudo)).join('\n')),
    h('p', {}, t('modules.docker_group'))),
  h('p', {}, h('a', { class: 'btn', href: '#/hosts' }, t('host.back'))));
}
