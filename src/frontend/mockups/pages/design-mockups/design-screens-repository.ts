// Title: design-screens-repository
import { prepare } from '../../host/runtime';
prepare('light', '/r/lgtm/design');
const { mount, control, clickText } = await import('./setup.mts');
await mount('design-screens-repository');
