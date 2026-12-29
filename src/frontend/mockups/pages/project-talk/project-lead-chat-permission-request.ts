// Title: project-lead-chat — permission-request
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/conversation');
const { projectPage } = await import('../../records/project');
const { talkState } = await import('../../records/project-talk');
await projectPage('/p/console/conversation', server => talkState(server, 'lead', 'permission-request'));
