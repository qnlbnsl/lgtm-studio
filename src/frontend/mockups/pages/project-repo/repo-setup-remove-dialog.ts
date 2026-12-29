// Title: repo-setup — remove-dialog
import { prepare } from '../../host/runtime';
prepare('light', '/r/lgtm/settings/import');
const { projectPage, control } = await import('../../records/project');
const { repoState } = await import('../../records/project-repo');
await projectPage('/r/lgtm/settings/import', server => repoState(server, 'setup', 'remove-dialog'));
await control('section[aria-label="Repository setup"] h3');
(await control('.af-page button.danger')).click();
