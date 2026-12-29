// Title: repo-tests — run-detail
import { prepare } from '../../host/runtime';
prepare('light', '/r/lgtm/tests?run=repo-failed-run');
const { projectPage, control } = await import('../../records/project');
const { repoState } = await import('../../records/project-repo');
await projectPage('/r/lgtm/tests?run=repo-failed-run', server => repoState(server, 'tests', 'run-detail'));
