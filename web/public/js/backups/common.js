// Shared by the pages about backups: rights and states.
import { h } from '../dom.js?v=0.28.1';
import { t } from '../i18n.js?v=0.28.1';
import { state } from '../state.js?v=0.28.1';
import { canSomewhere } from '../inventory/common.js?v=0.28.1';

export const SEE_BACKUPS = 'backups.view', EDIT_BACKUPS = 'backups.edit';
/** Only while an administrator has switched them on. */
export const seesBackups = (who) => state.backups && canSomewhere(SEE_BACKUPS, who);

/** The states of a backup, those that need somebody first. */
export const BACKUP_STATES = ['failed', 'missing', 'none', 'late', 'gone', 'unread', 'new', 'ok', 'stated'];
export const BACKUP_KINDS = ['files', 'folders', 'job', 'stated'];
const LOOK = { ok: ['good', '✓'], unread: ['none', '○'], new: ['none', '○'], stated: ['none', '○'] };

export const backupBadge = (s) => {
  const [cls, sign] = LOOK[s] || ['soft', '◆'];
  return h('span', { class: `state ${cls}` }, h('span', { 'aria-hidden': 'true' }, `${sign} `), t(`backup.state_${s}`));
};
