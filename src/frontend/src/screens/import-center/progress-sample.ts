// A sample import with work in every group, for the model test only.
import type { ProgressInput } from './progress-model';

export const SAMPLE_PROGRESS: ProgressInput = {
  loaded: true,
  discovery: [
    { part: 'products', state: 'reported', detail: '4 products found.', route: '' },
    { part: 'architecture', state: 'partial', detail: 'Two packages were not read.', route: '/r/sample/design/architecture' },
    { part: 'tests', state: 'working', detail: '', route: '', estimate: { low: 8, high: 14 } },
    { part: 'dependencies', state: 'failed', detail: 'The compose file could not be read.', route: '/p/sample/conversation/scout' },
  ],
  sprints: [
    { id: 'sp-api-tests', name: 'Tests · API server', stage: 'Parallel import', phaseId: 'execute', counts: { done: 0, total: 12 } },
    { id: 'sp-fe-ui', name: 'User interface · Frontend', stage: 'Parallel import', phaseId: 'execute', counts: { done: 12, total: 38 } },
    { id: 'sp-fe-tests', name: 'Tests · Frontend', stage: 'Integration', phaseId: 'collect', counts: { done: 142, total: 232 } },
    { id: 'sp-sdk-tests', name: 'Tests · SDK', stage: 'Inventory', phaseId: 'inventory', counts: { done: 0, total: 0 } },
    { id: 'sp-ui-kit', name: 'User interface · UI kit', stage: 'Verified', phaseId: 'done', counts: { done: 46, total: 46 } },
  ],
  requests: [
    { id: 'rq-db', title: 'The API server tests need a PostgreSQL database', route: '/p/sample/conversation/lead?req=rq-db', who: 'Import lead', sprintName: 'Tests · API server' },
    { id: 'rq-db2', title: 'Which port does the API server use', route: '/p/sample/conversation/lead?req=rq-db2', who: 'Import lead', sprintName: 'Tests · API server' },
    { id: 'rq-ui', title: 'The UI kit needs a font licence', route: '/p/sample/conversation/lead?req=rq-ui', who: 'Import lead', sprintName: 'User interface · UI kit' },
  ],
  leftOut: [
    { kind: 'product', label: 'iOS app', answer: '' },
    { kind: 'tests', label: 'tests', answer: 'Discover only' },
  ],
  measures: {
    screens_recorded: { count: 20, total: 31, totalKnown: true }, screens_verified: { count: 5, total: 20, totalKnown: true },
    tests_mapped: { count: 410, total: 0, totalKnown: false }, tests_run: { count: 0, total: 0, totalKnown: false },
  },
  agentsWorking: 3,
};
