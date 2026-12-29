// Title: shared-chats — new-chat
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/chats/new');
const { projectPage } = await import('../../records/project');
const { talkState } = await import('../../records/project-talk');
await projectPage('/p/console/chats/new', server => talkState(server, 'chats', 'new-chat'));
