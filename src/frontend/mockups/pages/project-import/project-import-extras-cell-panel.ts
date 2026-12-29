// Title: Import extras — cell-panel
import { prepare } from '../../host/runtime';
prepare('light', '/p/importlgtm/center/extras');
const { projectPage } = await import('../../records/project');
const { importState } = await import('../../records/project-import');
await projectPage('/p/importlgtm/center/extras', server => importState(server, 'extras', 'cell-panel'), ['button.ex-info[aria-label="Tests of services/api"]']);
