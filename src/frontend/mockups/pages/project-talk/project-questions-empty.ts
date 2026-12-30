// Title: project-questions — empty
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/questions');
const { projectPage } = await import('../../records/project');
const { talkState } = await import('../../records/project-talk');
await projectPage('/p/console/questions', server => talkState(server, 'questions', 'empty'));
