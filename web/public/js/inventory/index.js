// The pages of the inventory in the menu, and who may open them.
import { h } from '../dom.js?v=0.28.0';
import { t } from '../i18n.js?v=0.28.0';
import { state } from '../state.js?v=0.28.0';
import { page, onLogin } from '../ui.js?v=0.28.0';
import { VIEW, canSomewhere, seesContacts } from './common.js?v=0.28.0';
import { hostsView } from './hosts.js?v=0.28.0';
import { hostView } from './host.js?v=0.28.0';
import { sitesView, siteView, appsView, appView, containersView, containerView } from './items.js?v=0.28.0';
import { areasView, areaView } from './areas.js?v=0.28.0';
import { seesConnections, mayTrust, mayScan } from '../connect/common.js?v=0.28.0';
import { connectionsView, modulesView } from '../connect/connections.js?v=0.28.0';
import { helpersView } from '../connect/helpers.js?v=0.28.0';
import { outpostsView } from '../connect/outposts.js?v=0.28.0';
import { foundView } from '../connect/scan.js?v=0.28.0';
import { keysView } from '../connect/keys.js?v=0.28.0';
import { seesWarnings } from '../warn/common.js?v=0.28.0';
import { warningsView } from '../warn/list.js?v=0.28.0';
import { seesNotices, noticesView } from '../warn/notices.js?v=0.28.0';
import { maintenanceView } from '../warn/maintenance.js?v=0.28.0';
import { rulesView } from '../warn/rules.js?v=0.28.0';
import { updatesView, changesView } from '../lists/updates.js?v=0.28.0';
import { calendarView } from '../lists/calendar.js?v=0.28.0';
import { searchView } from '../lists/search.js?v=0.28.0';
import { historyView } from '../lists/history.js?v=0.28.0';
import { seesFolders } from '../folders/common.js?v=0.28.0';
import { seesDoors } from '../doors/common.js?v=0.28.0';
import { doorsView } from '../doors/list.js?v=0.28.0';
import { seesBackups } from '../backups/common.js?v=0.28.0';
import { backupsView } from '../backups/list.js?v=0.28.0';
import { placesView } from '../backups/places.js?v=0.28.0';
import { foldersView } from '../folders/list.js?v=0.28.0';
import { folderView } from '../folders/folder.js?v=0.28.0';
import { watchesView } from '../folders/watches.js?v=0.28.0';
import { seesPrivacy } from '../privacy/common.js?v=0.28.0';
import { privacyView } from '../privacy/list.js?v=0.28.0';
import { registerView } from '../privacy/register.js?v=0.28.0';
import { privacyPlaceView } from '../privacy/detail.js?v=0.28.0';
import { seesSources } from '../sources/common.js?v=0.28.0';
import { sourcesView } from '../sources/sources.js?v=0.28.0';
import { suggestionsView } from '../sources/suggestions.js?v=0.28.0';
import { contactsView } from './contacts.js?v=0.28.0';

const views = (who) => canSomewhere(VIEW, who);
/** Names of the pages the logged-in person (or who) may open. */
export const inventoryPages = (who) => [...(views(who) ? ['search'] : []), ...(seesNotices(who) ? ['notices'] : []), ...(seesWarnings(who) ? ['warnings', 'maintenance', 'history'] : []), ...(views(who) ? ['hosts', 'sites', 'apps', 'containers', 'updates', 'changes', 'calendar'] : []), ...(seesFolders(who) && views(who) ? ['folders'] : []), ...(seesDoors(who) && views(who) ? ['doors'] : []), ...(seesBackups(who) && views(who) ? ['backups'] : []), ...(seesPrivacy(who) ? ['privacy', ...(state.register ? ['register'] : [])] : []), ...(views(who) ? ['suggestions', 'networks', 'lists'] : []), ...(seesContacts(who) ? ['contacts'] : []),
  ...(mayScan(who) ? ['found'] : []), ...(seesConnections(who) ? ['connections', 'helpers', 'outposts'] : []), ...(mayTrust(who) ? ['hostkeys'] : []), ...(seesSources(who) ? ['sources'] : [])];

const guard = (allowed, fn) => (...args) => {
  if (!state.me) return onLogin.view();
  if (!allowed()) return page(t('error.title'), h('p', { role: 'alert' }, t('err.forbidden')));
  return fn(...args);
};

export const inventoryRoutes = [
  [/^#\/hosts(?:\?(.*))?$/, guard(views, hostsView)],
  [/^#\/hosts\/(\d+)$/, guard(views, hostView)],
  [/^#\/sites(?:\?(.*))?$/, guard(views, sitesView)],
  [/^#\/sites\/(\d+)$/, guard(views, siteView)],
  [/^#\/apps(?:\?(.*))?$/, guard(views, appsView)],
  [/^#\/apps\/(\d+)$/, guard(views, appView)],
  [/^#\/containers(?:\?(.*))?$/, guard(views, containersView)],
  [/^#\/containers\/(\d+)$/, guard(views, containerView)],
  [/^#\/(networks|lists)$/, guard(views, areasView)],
  [/^#\/(networks|lists)\/(\d+)$/, guard(views, areaView)],
  [/^#\/updates(?:\?(.*))?$/, guard(views, updatesView)],
  [/^#\/changes(?:\?(.*))?$/, guard(views, changesView)],
  [/^#\/calendar(?:\?(.*))?$/, guard(views, calendarView)],
  [/^#\/doors(?:\?(.*))?$/, guard(seesDoors, doorsView)],
  [/^#\/backups(?:\?(.*))?$/, guard(seesBackups, backupsView)],
  [/^#\/backup-places$/, guard(seesBackups, placesView)],
  [/^#\/folders(?:\?(.*))?$/, guard(seesFolders, foldersView)],
  [/^#\/folders\/(\d+)$/, guard(seesFolders, folderView)],
  [/^#\/watches$/, guard(seesFolders, watchesView)],
  [/^#\/privacy(?:\?(.*))?$/, guard(seesPrivacy, privacyView)],
  [/^#\/register$/, guard(seesPrivacy, registerView)],
  [/^#\/privacy\/(sites|apps|containers|hosts|lists|networks)\/(\d+)$/, guard(seesPrivacy, privacyPlaceView)],
  [/^#\/search(?:\?(.*))?$/, guard(views, searchView)],
  [/^#\/history(?:\?(.*))?$/, guard(seesWarnings, historyView)],
  [/^#\/connections$/, guard(seesConnections, connectionsView)],
  [/^#\/helpers$/, guard(seesConnections, helpersView)],
  [/^#\/outposts$/, guard(seesConnections, outpostsView)],
  [/^#\/found(?:\?(.*))?$/, guard(mayScan, foundView)],
  [/^#\/hostkeys$/, guard(mayTrust, keysView)],
  [/^#\/notices(?:\?(.*))?$/, guard(seesNotices, noticesView)],
  [/^#\/warnings(?:\?(.*))?$/, guard(seesWarnings, warningsView)],
  [/^#\/maintenance$/, guard(seesWarnings, maintenanceView)],
  [/^#\/warning-rules$/, guard(seesWarnings, rulesView)],
  [/^#\/modules$/, guard(views, modulesView)],
  [/^#\/suggestions(?:\?(.*))?$/, guard(views, suggestionsView)],
  [/^#\/sources$/, guard(seesSources, sourcesView)],
  [/^#\/contacts$/, guard(seesContacts, contactsView)],
];
