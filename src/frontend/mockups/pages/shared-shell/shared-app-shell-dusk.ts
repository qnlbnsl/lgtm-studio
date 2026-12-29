// Title: LGTM Studio sample workspace at dusk
import { prepare, website } from '../../host/runtime';
prepare('dark', '/home');
const { workspace } = await import('../../records/shared');
await website(workspace());
