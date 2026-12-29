// Title: design-screens-repository-flow
import { prepare } from '../../host/runtime';
prepare('light', '/r/lgtm/design');
const { mount, control, clickText } = await import('./setup.mts');
await mount('design-screens-repository-flow');
await clickText('Collection / Empty');
