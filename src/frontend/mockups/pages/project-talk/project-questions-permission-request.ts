// Title: project-questions — permission-request
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/questions/talk-permission');
const { projectPage } = await import('../../records/project');
const { talkState } = await import('../../records/project-talk');
await projectPage('/p/console/questions/talk-permission', server => talkState(server, 'questions', 'permission-request'));
