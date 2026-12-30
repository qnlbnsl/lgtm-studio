// Title: settings-reports — default
import { prepare, website } from '../../host/runtime';
prepare('light', "/settings?section=reports");
const { startHome } = await import('../../records/start-home');
await website(startHome("settings-reports", "default"));
