// Title: Architecture · change-form
import { prepare, website } from '../../host/runtime';
prepare('light', '/r/dockside-new/design/architecture');
const { designPlan, openPlanState } = await import('../../records/design-plan');
await website(await designPlan('change-form'));
await openPlanState('change-form');
