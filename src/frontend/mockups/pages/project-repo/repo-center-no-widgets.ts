// Title: repo-center — no-widgets
import { prepare } from '../../host/runtime';
prepare('light', '/r/lgtm');
const { projectPage, control } = await import('../../records/project');
const { repoState } = await import('../../records/project-repo');
await projectPage('/r/lgtm', server => repoState(server, 'center', 'no-widgets'));
await control('.cc');
const { setPref } = await import('../../../../client/ui/src/actions');
setPref('repoCenterHidden', ['projects', 'needs', 'plan', 'merged', 'runs', 'usage', 'base', 'about', 'working', 'workers', 'progress', 'acceptance', 'sprints', 'checks', 'tasks', 'commits', 'health', 'pulls', 'recommendations', 'projects-merged']);
