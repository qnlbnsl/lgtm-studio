// Title: project-questions — cancelled
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/questions/q-open');
const { projectPage } = await import('../../records/project');
const { talkState } = await import('../../records/project-talk');
await projectPage('/p/console/questions/q-open', server => talkState(server, 'questions', 'cancelled'));
