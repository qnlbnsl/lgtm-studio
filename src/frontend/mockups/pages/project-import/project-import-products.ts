// Title: Import products — choose
import { prepare } from '../../host/runtime';
prepare('light', '/p/importlgtm/center/products');
const { projectPage } = await import('../../records/project');
const { importState } = await import('../../records/project-import');
await projectPage('/p/importlgtm/center/products', server => importState(server, 'products', 'choose'), []);
