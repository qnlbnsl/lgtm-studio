// Title: shared-chats — conversation
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/chats/talk-project');
const { projectPage } = await import('../../records/project');
const { talkState } = await import('../../records/project-talk');
await projectPage('/p/console/chats/talk-project', server => talkState(server, 'chats', 'conversation'));
