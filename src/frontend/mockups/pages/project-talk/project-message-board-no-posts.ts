// Title: project-message-board — no-posts
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/message-board/ch-console-leads');
const { projectPage } = await import('../../records/project');
const { talkState } = await import('../../records/project-talk');
await projectPage('/p/console/message-board/ch-console-leads', server => talkState(server, 'board', 'no-posts'));
