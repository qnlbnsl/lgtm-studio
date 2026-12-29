// Title: Diagnostics — records
import { prepare, website } from '../../host/runtime';
prepare('light', '/settings?section=debug');
const { startWorkspace } = await import('../../records/start');
await website(startWorkspace({ diagnostics: 'records' }));
