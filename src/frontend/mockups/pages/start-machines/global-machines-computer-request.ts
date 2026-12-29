// Title: Machines — computer-request
import { prepare, website } from '../../host/runtime';
prepare('light', '/machines');
const { startMachines } = await import('../../records/start-machines');
await website(startMachines('computer-request'));
