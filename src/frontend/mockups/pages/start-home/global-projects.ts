// Title: global-projects — default
import { prepare, website } from '../../host/runtime';
prepare('light', "/projects");
const { startHome } = await import('../../records/start-home');
await website(startHome("global-projects", "default"));
