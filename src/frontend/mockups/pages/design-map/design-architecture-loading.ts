// Title: Architecture · loading
import { prepare, website } from '../../host/runtime';
prepare('light', '/r/dockside-new/design/architecture');
const { designMap, openMapState } = await import('../../records/design-map');
await website(await designMap('loading'));
await openMapState('loading');
