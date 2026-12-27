// The pages of the inventory in the menu, and who may open them.
import { h } from '../dom.js?v=0.2.0';
import { t } from '../i18n.js?v=0.2.0';
import { state } from '../state.js?v=0.2.0';
import { page, onLogin } from '../ui.js?v=0.2.0';
import { VIEW, canSomewhere, seesContacts } from './common.js?v=0.2.0';
import { hostsView } from './hosts.js?v=0.2.0';
import { hostView } from './host.js?v=0.2.0';
import { areasView, areaView } from './areas.js?v=0.2.0';
import { contactsView } from './contacts.js?v=0.2.0';

const views = () => canSomewhere(VIEW);
/** Names of the pages the logged-in person may open. */
export const inventoryPages = () => [...(views() ? ['hosts', 'networks', 'lists'] : []), ...(seesContacts() ? ['contacts'] : [])];

const guard = (allowed, fn) => (...args) => {
  if (!state.me) return onLogin.view();
  if (!allowed()) return page(t('error.title'), h('p', { role: 'alert' }, t('err.forbidden')));
  return fn(...args);
};

export const inventoryRoutes = [
  [/^#\/hosts(?:\?(.*))?$/, guard(views, hostsView)],
  [/^#\/hosts\/(\d+)$/, guard(views, hostView)],
  [/^#\/(networks|lists)$/, guard(views, areasView)],
  [/^#\/(networks|lists)\/(\d+)$/, guard(views, areaView)],
  [/^#\/contacts$/, guard(seesContacts, contactsView)],
];
