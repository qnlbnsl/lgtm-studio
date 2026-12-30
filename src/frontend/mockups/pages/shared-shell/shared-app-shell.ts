// Title: LGTM Studio sample workspace
import { prepare, website } from '../../host/runtime';
prepare('light', '/home');
const { workspace } = await import('../../records/shared');
await website(workspace());
