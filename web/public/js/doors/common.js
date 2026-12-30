// Rights for the accounts, keys and scheduled jobs of the servers.
import { canSomewhere } from '../inventory/common.js?v=0.24.0';

export const SEE_DOORS = 'doors.view';
export const seesDoors = (who) => canSomewhere(SEE_DOORS, who);
