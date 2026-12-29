// Title: repo-tests — proposals-budgets
import { prepare } from '../../host/runtime';
prepare('light', '/r/lgtm/tests');
const { projectPage, control } = await import('../../records/project');
const { repoState } = await import('../../records/project-repo');
await projectPage('/r/lgtm/tests', server => repoState(server, 'tests', 'proposals-budgets'));
