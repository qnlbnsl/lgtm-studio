// Title: Architecture · combined
import { prepare, website } from '../../host/runtime';
prepare('light', '/r/storefront/design/architecture?with=billing,ledger');
const { designPlan, openPlanState } = await import('../../records/design-plan');
await website(await designPlan('combined'));
await openPlanState('combined');
