// Title: global-projects — empty
import { prepare, website } from '../../host/runtime';
prepare('light', "/projects");
const { startHome } = await import('../../records/start-home');
await website(startHome("global-projects", "empty"));
