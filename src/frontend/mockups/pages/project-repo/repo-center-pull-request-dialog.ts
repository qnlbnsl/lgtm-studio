// Title: repo-center — pull-request-dialog
import { prepare } from '../../host/runtime';
prepare('light', '/r/lgtm');
const { projectPage, control } = await import('../../records/project');
await projectPage('/r/lgtm');
await control('.pull-rows li:first-child a');
(await control('.pull-rows li:first-child button')).click();
