import * as usage from '../../src/server/usage';

declare global { interface Window { accountRestriction: typeof usage.accountRestriction } }
window.accountRestriction = usage.accountRestriction;
