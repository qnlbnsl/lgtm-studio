// Title: Architecture · findings
import { prepare, website } from '../../host/runtime';
prepare('light', '/r/dockside/design/architecture?list=findings');
const { designMap, openMapState } = await import('../../records/design-map');
await website(await designMap('findings'));
await openMapState('findings');
