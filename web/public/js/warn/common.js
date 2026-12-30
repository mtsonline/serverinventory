// Shared by the pages about warnings: rights, levels, the text of a warning.
import { h } from '../dom.js?v=0.24.0';
import { t, lang, fmtDate } from '../i18n.js?v=0.24.0';
import { canSomewhere } from '../inventory/common.js?v=0.24.0';
import { bytes } from '../connect/common.js?v=0.24.0';

export const WARN = 'warnings.view', HANDLE = 'warnings.handle', RULES = 'warnings.rules';
export const seesWarnings = (who) => canSomewhere(WARN, who);

/** All states of a server, the most urgent first. */
export const WORST = ['critical', 'hard', 'soft', 'unknown', 'ok'];
/** The levels 0 to 3 as the API counts them. The sign and the word tell the same as the colour. */
export const LEVELS = ['ok', 'soft', 'hard', 'critical'];
const LOOK = { ok: ['good', '✓'], soft: ['soft', '◆'], hard: ['hard', '▲'], critical: ['critical', '✕'], unknown: ['none', '○'] };

export const levelBadge = (id) => h('span', { class: `state ${LOOK[id][0]}` }, h('span', { 'aria-hidden': 'true' }, `${LOOK[id][1]} `), t(`warn.level_${id}`));
/** The level of a server: without a warning it is only in order when everything could be checked. */
export const healthOf = (level, unknown) => (level ? LEVELS[level] : unknown.length ? 'unknown' : 'ok');

const num = (n) => new Intl.NumberFormat(lang).format(n);
const days = (n) => (n < 1 ? t('warn.today') : n === 1 ? t('warn.day') : t('warn.days', { n: num(n) }));
const times = (n) => (n === 1 ? t('warn.once') : t('warn.times', { n: num(n) }));

/** What a warning says, in one line. */
export function describe(w) {
  switch (w.rule) {
    case 'security': case 'updates': return t('warn.text_packages', { n: num(w.detail.count), time: days(w.value) });
    case 'reboot': return w.detail.for ? t('warn.text_reboot_for', { what: w.detail.for, time: days(w.value) }) : t('warn.text_reboot', { time: days(w.value) });
    case 'disk': return t('warn.text_disk', { name: w.subject, n: num(w.value), free: bytes(w.detail.free) });
    case 'unreachable': case 'login': return `${t(`check.state_${w.detail.state}`)}, ${times(w.value)}`;
    case 'host_key': return t('warn.text_host_key');
    case 'list_age': return t('warn.text_list_age', { time: days(w.value) });
    case 'clock': return t('warn.text_clock', { n: num(w.value) });
    case 'certificate': case 'support': {
      const what = w.rule === 'support' ? `${w.detail.name} ${w.detail.version}${w.detail.place ? ` (${w.detail.place})` : ''}` : w.subject;
      if (!w.detail.until) return t('warn.text_support_ended', { name: what });
      return t(`warn.text_${w.rule}${w.value <= 0 ? '_over' : ''}`, { name: what, date: fmtDate(w.detail.until * 1000).replace(/,.*$/, ''), time: days(w.value) });
    }
    case 'wordpress': case 'wordpress_files': return t(`warn.text_${w.rule}`, { name: w.subject, n: num(w.detail.count), files: w.detail.files.join(', ') });
    case 'admins': case 'keys': case 'jobs': return t(`warn.text_${w.rule}`, { n: num(w.detail.count), names: w.detail.names.join(', ') });
    case 'folders': return t('warn.text_folders', { name: w.subject, n: num(w.detail.count), files: w.detail.files.join(', ') });
    case 'backup': {
      const { state, last, hours } = w.detail;
      return t(state !== 'late' ? `warn.text_backup_${state}` : last ? 'warn.text_backup_last' : 'warn.text_backup_late', { name: w.subject, n: num(hours), last: last ? fmtDate(last * 1000) : '' });
    }
    case 'backup_failed': return t(w.detail.state === 'gone' ? 'warn.text_backup_gone' : 'warn.text_backup_failed', { name: w.subject, reason: w.detail.reason });
    case 'backup_unread': return t('warn.text_backup_unread', { name: w.subject });
    case 'backup_none': return t('warn.text_backup_nothing');
    case 'container_restarts': return t('warn.text_container_restarts', { name: w.subject, n: num(w.value) });
    case 'container_health': return t('warn.text_container_health', { name: w.subject });
    case 'container_stopped': return t(w.detail.memory ? 'warn.text_container_memory' : 'warn.text_container_stopped', { name: w.subject, n: w.detail.exit });
    case 'flaws': case 'wordpress_flaws': case 'container_flaws': return t(`warn.text_${w.rule}`, { name: w.subject, n: num(w.detail.count), flaws: w.detail.flaws.join(', '), time: days(w.value) });
    case 'container_image': return t('warn.text_container_image', { name: w.subject, image: w.detail.image, time: days(w.value) });
    default: return num(w.value);
  }
}

/** A threshold with its unit: "7 days", "90 %". */
export function threshold(unit, n) {
  switch (unit) {
    case 'days': return n ? days(n) : t('warn.at_once');
    case 'left': return n ? t('warn.left', { time: days(n) }) : t('warn.left_over');
    case 'percent': return `${num(n)} %`;
    case 'seconds': return t('value.seconds', { n: num(n) });
    case 'times': return times(n);
    default: return t('warn.at_once');
  }
}
