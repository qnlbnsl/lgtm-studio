// Title: shared-chats — loading
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/chats');
const { projectPage } = await import('../../records/project');
const { talkState } = await import('../../records/project-talk');
await projectPage('/p/console/chats', server => talkState(server, 'chats', 'loading'));
