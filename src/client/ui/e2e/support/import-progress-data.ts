import { ImportExtraChoice_Timing as Timing } from '@lgtm/api/projects';
// A sample import with work in every group, for the model test only.
import type { ProgressInput } from '../../src/screens/import-center/progress-model';

export const SAMPLE_PROGRESS: ProgressInput = {
  loaded: true,
  discovery: [
    { part: 'products', state: 'reported', detail: '4 products found.', route: '' },
    { part: 'architecture', state: 'partial', detail: 'Two packages were not read.', route: '/r/sample/design/architecture' },
    { part: 'tests', state: 'working', detail: '', route: '' },
    { part: 'dependencies', state: 'failed', detail: 'The compose file could not be read.', route: '/p/sample/conversation/scout' },
  ],
  sprints: [
    { id: 'sp-api-tests', name: 'Tests · API server', stage: 'Parallel import', phaseId: 'paused', counts: { done: 12, total: 12 } },
    { id: 'sp-fe-ui', name: 'User interface · Frontend', stage: 'Parallel import', phaseId: 'execute', counts: { done: 5, total: 5 } },
    { id: 'sp-fe-tests', name: 'Tests · Frontend', stage: 'Integration', phaseId: 'collect', counts: { done: 142, total: 232 } },
    { id: 'sp-sdk-tests', name: 'Tests · SDK', stage: 'Inventory', phaseId: 'inventory', counts: { done: 0, total: 0 } },
    { id: 'sp-ui-kit', name: 'User interface · UI kit', stage: 'Verified', phaseId: 'done', counts: { done: 46, total: 46 } },
  ],
  requests: [
    { id: 'rq-db', title: 'The API server tests need a PostgreSQL database', route: '/p/sample/conversation/lead?req=rq-db', who: 'Import lead', sprintId: 'sp-api-tests', sprintName: 'Tests · API server' },
    { id: 'rq-db2', title: 'Which port does the API server use', route: '/p/sample/conversation/lead?req=rq-db2', who: 'Import lead', sprintId: 'sp-api-tests', sprintName: 'Tests · API server' },
    { id: 'rq-ui', title: 'The UI kit needs a font licence', route: '/p/sample/conversation/lead?req=rq-ui', who: 'Import lead', sprintId: 'sp-ui-kit', sprintName: 'User interface · UI kit' },
  ],
  leftOut: [
    { kind: 'product', label: 'iOS app', answer: '' },
    { kind: 'tests', label: 'tests', answer: 'Discover only' },
  ],
  cells: [
    { kind: 'tests', component: 'api-server', timing: Timing.NOW },
    { kind: 'interface', component: 'apps/frontend', timing: Timing.NOW },
    { kind: 'tests', component: 'apps/frontend', timing: Timing.NOW },
    { kind: 'interface', component: 'ui-kit', timing: Timing.NOW },
    { kind: 'tests', component: 'SDK', timing: Timing.SKIP },
  ],
  estimates: [
    { kind: 'tests', component: 'api-server', low: 8, high: 12 },
    { kind: 'interface', component: 'apps/frontend', low: 60, high: 120 },
    { kind: 'tests', component: 'apps/frontend', low: 10, high: 30 },
    { kind: 'interface', component: 'ui-kit', low: 30, high: 50 },
    { kind: 'tests', component: 'SDK', low: 1000, high: 2000 },
  ],
  parts: [
    { sprintId: 'sp-api-tests', suite: 'server', directory: 'api-server/test', testsMapped: { count: 162, total: 0, totalKnown: false }, testsRun: { count: 0, total: 162, totalKnown: true } },
    { sprintId: 'sp-fe-ui', component: 'apps/frontend', suite: '', directory: '', screensRecorded: { count: 38, total: 38, totalKnown: true }, screensVerified: { count: 12, total: 38, totalKnown: true } },
    { sprintId: 'sp-fe-tests', suite: 'web', directory: 'apps/frontend/tests', testsMapped: { count: 232, total: 0, totalKnown: false }, testsRun: { count: 142, total: 232, totalKnown: true } },
    { sprintId: 'sp-ui-kit', component: 'ui-kit', suite: '', directory: '', componentsRecorded: { count: 46, total: 46, totalKnown: true }, componentsVerified: { count: 46, total: 46, totalKnown: true } },
    { sprintId: '', suite: 'sdk', directory: 'SDK/tests', testsMapped: { count: 900, total: 0, totalKnown: false }, testsRun: { count: 900, total: 900, totalKnown: true } },
  ],
  agentsWorking: 3,
};
