import { create } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { ActionRole, ActionRunSchema } from '@lgtm/api/actions';
import * as workflow from '../../src/screens/workflow';

declare global {
  interface Window { finishedEvidence: () => (string | undefined)[] | undefined }
}

window.finishedEvidence = () => {
  const fullRun = (id: string, branch: string, commit: string, at: number, role = ActionRole.FULL_RUN) =>
    create(ActionRunSchema, { id, branch, commit, createdAt: timestampFromMs(at), role });
  const runs = [
    fullRun('unit-only', 'delivery', 'new', 6000, ActionRole.CHECK),
    fullRun('other-branch', 'main', 'new', 5000),
    fullRun('unverified', 'delivery', '', 4000),
    fullRun('earlier', 'delivery', 'old', 3000),
    fullRun('on-head', 'delivery', 'new', 2000),
    fullRun('older-on-head', 'delivery', 'new', 1000),
  ];
  const select = (workflow as Partial<typeof workflow>).finishedFullRun;
  if (!select) return;
  return [
    select(runs, 'delivery', 'new')?.id,
    select(runs, 'delivery', 'missing')?.id,
    select(runs, 'delivery', '')?.id,
    select(runs, 'delivery', 'new')?.id,
  ];
};
