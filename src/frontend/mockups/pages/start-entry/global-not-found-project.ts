// Title: Not found — project
import { prepare, website } from '../../host/runtime';
prepare('light', '/p/sample-missing');
sessionStorage.removeItem('lgtm:welcome-passed');
sessionStorage.removeItem('lgtm:welcome-path');
const { entryWorkspace } = await import('../../records/start-entry');
await website(entryWorkspace('project'));
