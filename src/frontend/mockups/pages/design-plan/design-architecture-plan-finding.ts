// Title: Architecture · finding
import { prepare, website } from '../../host/runtime';
prepare('light', '/r/dockside/design/architecture?finding=cycle-approve-products');
const { designPlan, openPlanState } = await import('../../records/design-plan');
await website(await designPlan('finding'));
await openPlanState('finding');
