// Title: project-agent — working
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/conversation/threads-b1');
const { projectPage, control } = await import('../../records/project');
const { workerCheckout } = await import('../../records/project-work');
await projectPage('/p/console/conversation/threads-b1', server => workerCheckout(server));
