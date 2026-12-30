// Check boxes to give roles to an account or a group.
import { h, field } from '../dom.js?v=0.17.0';
import { t } from '../i18n.js?v=0.17.0';
import { roleName } from '../ui.js?v=0.17.0';

/** The roles that can be given: "everyone" applies to each account by itself. */
const given = (roles) => roles.filter(r => r.builtin !== 'everyone');

export const roleBoxes = (roles, have) => given(roles).map(r => h('input', { type: 'checkbox', value: String(r.id), checked: (have || []).includes(r.id) }));
export const roleFieldset = (roles, boxes) => h('fieldset', {}, h('legend', {}, t('admin.roles')), given(roles).map((r, i) => field(roleName(r), boxes[i])));
