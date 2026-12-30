// Title: Machines — start-late
import { prepare, website } from '../../host/runtime';
prepare('light', '/machines');
const { startMachines } = await import('../../records/start-machines');
await website(startMachines('start-late'));
