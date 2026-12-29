// Title: design-screens-request-changes
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/design');
const { mount, control, clickText } = await import('./setup.mts');
await mount('design-screens-request-changes');
await clickText('Request changes');
const text = await control('#server-feedback-text') as HTMLTextAreaElement;
text.value = 'Please make the collection filter clearer.';
text.dispatchEvent(new Event('input', { bubbles: true }));
