// Title: project-message-board — thread
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/message-board/ch-console-leads?t=talk-post');
const { projectPage } = await import('../../records/project');
const { talkState } = await import('../../records/project-talk');
await projectPage('/p/console/message-board/ch-console-leads?t=talk-post', server => talkState(server, 'board', 'thread'));
