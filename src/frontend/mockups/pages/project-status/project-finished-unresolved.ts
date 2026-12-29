// Title: Project finished — unresolved
import { prepare } from '../../host/runtime';
prepare('light', '/p/phone/status/result');
const { projectPage } = await import('../../records/project');
const { statusState } = await import('../../records/project-status');
await projectPage('/p/phone/status/result', server => statusState(server, 'finished', 'unresolved'));
