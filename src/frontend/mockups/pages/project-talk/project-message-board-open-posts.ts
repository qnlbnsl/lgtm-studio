// Title: project-message-board — open-posts
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/message-board/waiting');
const { projectPage } = await import('../../records/project');
const { talkState } = await import('../../records/project-talk');
await projectPage('/p/console/message-board/waiting', server => talkState(server, 'board', 'open-posts'));
