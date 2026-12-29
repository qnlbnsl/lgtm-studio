// Title: project-message-board — no-match
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/message-board/ch-console-leads?q=unfindable-sample');
const { projectPage } = await import('../../records/project');
const { talkState } = await import('../../records/project-talk');
await projectPage('/p/console/message-board/ch-console-leads?q=unfindable-sample', server => talkState(server, 'board', 'no-match'));
