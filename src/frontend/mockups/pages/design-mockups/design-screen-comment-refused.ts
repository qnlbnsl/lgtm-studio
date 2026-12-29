// Title: design-screen-comment-refused
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/design/screen/collection');
const { mount, control, clickText } = await import('./setup.mts');
await mount('design-screen-comment-refused');
const input = await control('.mk-say input') as HTMLInputElement; input.value = 'Please simplify the filter.'; input.dispatchEvent(new Event('input', { bubbles: true })); await new Promise(r => setTimeout(r, 100)); (await control('.mk-say button')).click();
await control('.mk-aside [role="alert"]');
