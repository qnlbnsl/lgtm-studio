// Title: global-recommendations — loading
import { prepare, website } from '../../host/runtime';
prepare('light', "/home?view=recommendations");
const { startHome } = await import('../../records/start-home');
await website(startHome("global-recommendations", "loading"));
