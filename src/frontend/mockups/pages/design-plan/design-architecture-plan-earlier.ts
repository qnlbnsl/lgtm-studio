// Title: Architecture · earlier
import { prepare, website } from '../../host/runtime';
prepare('light', '/r/dockside/design/architecture');
const { designPlan, openPlanState } = await import('../../records/design-plan');
await website(await designPlan('earlier'));
await openPlanState('earlier');
