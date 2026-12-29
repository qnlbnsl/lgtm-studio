// Title: Architecture · combined-flow
import { prepare, website } from '../../host/runtime';
prepare('light', '/r/storefront/design/architecture?with=billing,ledger&xflow=storefront%2Fcheckout%3Ebilling%2Fstore-order&xstep=3');
const { designPlan, openPlanState } = await import('../../records/design-plan');
await website(await designPlan('combined-flow'));
await openPlanState('combined-flow');
