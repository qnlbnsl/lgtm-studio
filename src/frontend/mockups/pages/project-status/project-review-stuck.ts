// Title: Project review — stuck
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/status/review');
const { projectPage } = await import('../../records/project');
const { statusState } = await import('../../records/project-status');
await projectPage('/p/console/status/review', server => statusState(server, 'review', 'stuck'));
