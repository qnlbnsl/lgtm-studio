// Title: project-lead-chat — conversation
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/conversation');
const { projectPage } = await import('../../records/project');
const { talkState } = await import('../../records/project-talk');
await projectPage('/p/console/conversation', server => talkState(server, 'lead', 'conversation'));

// A reproducible input fixture for the managed browser's click-only observation.
if (new URLSearchParams(location.search).has('draft')) {
  const { control } = await import('../../records/project');
  await control('.msg[data-message-item]');
  const input = await control('#composer-console-lead') as HTMLTextAreaElement;
  input.value = 'Keep the navigation example beside the source.';
  input.dispatchEvent(new Event('input', { bubbles: true }));
}
