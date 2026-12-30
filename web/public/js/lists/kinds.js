// What each kind of list has: path of the API, columns, groups. For tiles and presets, which show lists outside of their page.
import { hostParts } from '../inventory/hosts.js?v=0.26.1';
import { itemParts } from '../inventory/items.js?v=0.26.1';
import { warningParts } from '../warn/list.js?v=0.26.1';
import { updateParts, changeParts } from './updates.js?v=0.26.1';
import { folderParts } from '../folders/list.js?v=0.26.1';
import { doorParts } from '../doors/list.js?v=0.26.1';
import { backupParts } from '../backups/list.js?v=0.26.1';
import { privacyParts } from '../privacy/list.js?v=0.26.1';
import { calendarParts } from './calendar.js?v=0.26.1';

/** f: the filter, for links inside of the entries; who: whose rights decide what can be grouped by. */
export async function partsOf(kind, { f = {}, who, fail = () => {} } = {}) {
  switch (kind) {
    case 'hosts': return hostParts(who);
    case 'warnings': return warningParts(fail);
    case 'updates': return updateParts(f);
    case 'changes': return changeParts();
    case 'folders': return folderParts();
    case 'doors': return doorParts();
    case 'backups': return backupParts();
    case 'privacy': return privacyParts();
    case 'calendar': return calendarParts(f);
    default: return itemParts(kind);
  }
}
