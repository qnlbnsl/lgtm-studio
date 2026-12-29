// Title: Architecture · review-stale
import { prepare, website } from '../../host/runtime';
prepare('light', '/r/dockside-new/design/architecture');
const { designPlan, openPlanState } = await import('../../records/design-plan');
await website(await designPlan('review-stale'));
await openPlanState('review-stale');
