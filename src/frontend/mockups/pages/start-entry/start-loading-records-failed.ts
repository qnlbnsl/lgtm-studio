// Title: Loading — records-failed
import { prepare, website } from '../../host/runtime';
prepare('light', '/home');
sessionStorage.removeItem('lgtm:welcome-passed');
sessionStorage.removeItem('lgtm:welcome-path');
const { entryWorkspace } = await import('../../records/start-entry');
await website(entryWorkspace('records-failed'));
