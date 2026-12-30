// Shared by the pages that put the inventory together: the fields for network and list, days.
import { get } from '../api.js?v=0.27.0';
import { t, lang } from '../i18n.js?v=0.27.0';
import { areaName } from '../inventory/common.js?v=0.27.0';
import { h, field } from '../dom.js?v=0.27.0';

/** Somebody may see warnings but not the inventory: then there is nothing to choose from. */
export const orNone = (e) => { if (e.status === 403) return []; throw e; };

/** The fields "network" and "list" of a filter; select: of the list or page. */
export async function areaFields(select) {
  const [networks, lists] = await Promise.all([get('/networks').catch(orNone), get('/lists').catch(orNone)]);
  return [networks.length ? select('network', t('host.network'), networks.map(n => [n.id, areaName(n)])) : null,
    lists.length ? select('list', t('host.lists'), lists.map(x => [x.id, x.name])) : null];
}

/** Fields that choose a value of the filter f and load again; any: what no choice is called. */
export const chooser = (f, load) => (key, label, options, any = t('any')) => {
  const s = h('select', { onchange: () => { if (s.value) f[key] = s.value; else delete f[key]; load(); } }, h('option', { value: '' }, any), options.map(([v, x]) => h('option', { value: String(v), selected: f[key] === String(v) }, x)));
  return field(label, s);
};

const locale = () => (lang === 'en' ? 'en-GB' : 'de-AT');
const noon = (s) => new Date(`${s}T12:00:00Z`);
/** "2027-03-05" with the parts of Intl.DateTimeFormat, e.g. {month: 'long', year: 'numeric'}. */
export const dayText = (s, parts = { dateStyle: 'medium' }) => noon(s).toLocaleDateString(locale(), { ...parts, timeZone: 'UTC' });
/** The day n days after another one. */
export const plusDays = (s, n) => new Date(noon(s).getTime() + n * 864e5).toISOString().slice(0, 10);
/** Today in the time zone the person has chosen, or in that of the device. */
export const today = (zone) => new Intl.DateTimeFormat('en-CA', { timeZone: zone || undefined, year: 'numeric', month: '2-digit', day: '2-digit' }).format(new Date());
