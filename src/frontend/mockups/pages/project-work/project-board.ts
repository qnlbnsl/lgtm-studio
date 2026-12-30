// Title: project-board — board
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/board');
const { projectPage, control } = await import('../../records/project');
await projectPage('/p/console/board');
