// Title: design-screen-repository
import { prepare } from '../../host/runtime';
prepare('light', '/r/lgtm/design/screen/collection');
const { mount, control, clickText } = await import('./setup.mts');
await mount('design-screen-repository');
