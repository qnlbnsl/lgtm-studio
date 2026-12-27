import { expect, test } from 'vitest';
import { create } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { ActionRole, ActionRunSchema } from '@lgtm/api/actions';
import { finishedFullRun } from '../src/screens/workflow';

test('Finished prefers delivery evidence on the recorded source head', () => {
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
  const select = (head: string) => finishedFullRun(runs, 'delivery', head)?.id;
  expect([select('new'), select('missing'), select(''), select('new')])
    .toEqual(['on-head', 'earlier', 'unverified', 'on-head']);
});
