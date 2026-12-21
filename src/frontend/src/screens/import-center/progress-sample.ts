// A sample import with work in all four groups, for the Import step while the sample project is not there yet.
import type { ProgressInput } from './progress-model';

export const SAMPLE_PROGRESS: ProgressInput = {
  discovery: [
    { part: 'products', state: 'reported', detail: '4 products found.', route: '' },
    { part: 'architecture', state: 'reused', detail: '', route: '/r/sample/design/architecture' },
    { part: 'tests', state: 'working', detail: '', route: '' },
    { part: 'dependencies', state: 'failed', detail: 'The compose file could not be read.', route: '/p/sample/conversation/scout' },
  ],
  sprints: [
    { id: 'sp-api-tests', name: 'Tests · API server', stage: 'Parallel import', phaseId: 'execute', total: 12, done: 0, active: 0 },
    { id: 'sp-fe-ui', name: 'User interface · Frontend', stage: 'Parallel import', phaseId: 'execute', total: 38, done: 12, active: 6 },
    { id: 'sp-fe-tests', name: 'Tests · Frontend', stage: 'Integration', phaseId: 'collect', total: 232, done: 142, active: 20 },
    { id: 'sp-sdk-tests', name: 'Tests · SDK', stage: 'Inventory', phaseId: 'inventory', total: 0, done: 0, active: 0 },
    { id: 'sp-ui-kit', name: 'User interface · UI kit', stage: 'Verified', phaseId: 'done', total: 46, done: 46, active: 0 },
  ],
  requests: [
    { id: 'rq-db', title: 'The API server tests need a PostgreSQL database', route: '/p/sample/conversation/lead?req=rq-db', who: 'Import lead', sprint: 'sp-api-tests' },
  ],
  leftOut: [
    { title: 'Tests · UI kit', why: 'Not selected.' },
    { title: 'iOS app', why: 'Product not imported.' },
  ],
  agentsWorking: 3,
};
