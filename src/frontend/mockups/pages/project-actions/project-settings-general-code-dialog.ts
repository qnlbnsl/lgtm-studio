// Title: Project settings — Code dialog
import { prepare } from '../../host/runtime';
prepare('light', '/projects');
const { projectPage, control } = await import('../../records/project');
await projectPage('/projects');
await control('tbody a[href^="#/p/console/"]');
(await control('button[aria-label="Code of Agent console"]')).click();
