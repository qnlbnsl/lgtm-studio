// Title: global-usage — no-accounts
import { prepare, website } from '../../host/runtime';
prepare('light', '/usage');
const { settingsWorkspace } = await import('../../records/start-settings');
await website(settingsWorkspace('usage', 'no-accounts'));
