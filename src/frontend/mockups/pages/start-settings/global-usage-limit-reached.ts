// Title: global-usage — limit-reached
import { prepare, website } from '../../host/runtime';
prepare('light', '/usage');
const { settingsWorkspace } = await import('../../records/start-settings');
await website(settingsWorkspace('usage', 'limit-reached'));
