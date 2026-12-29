// Title: project-board — table
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/board/table');
const { projectPage, control } = await import('../../records/project');
await projectPage('/p/console/board/table');
