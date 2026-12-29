// Title: Harnesses — registry-error
import { prepare, website } from '../../host/runtime';
prepare('light', '/harnesses');
const { startMachines } = await import('../../records/start-machines');
await website(startMachines('registry-error'));
