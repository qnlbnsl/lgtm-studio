// Title: project-board — roadmap
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/board/roadmap');
const { projectPage, control } = await import('../../records/project');
await projectPage('/p/console/board/roadmap');
