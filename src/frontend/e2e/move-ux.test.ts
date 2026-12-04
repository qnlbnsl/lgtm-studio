import { create } from '@bufbuild/protobuf';
import { RepositoryFileApprovalSchema, RepositoryFileDecision } from '@lgtm/api/agent_files';
import { expect, test } from '@playwright/test';
import { waitingRepositoryFiles } from '../src/repository-file-approvals';

test('only versions awaiting a decision appear in a repository approval notice', () => {
  const row = (name: string, decision: RepositoryFileDecision) => create(RepositoryFileApprovalSchema, { name, decision });
  const waiting = row('AGENTS.md', RepositoryFileDecision.WAITING);
  const alsoWaiting = row('CLAUDE.md', RepositoryFileDecision.WAITING);
  const rows = [row('AGENTS.md', RepositoryFileDecision.APPROVED), waiting,
    row('CLAUDE.md', RepositoryFileDecision.REFUSED), alsoWaiting,
    row('AGENTS.md', RepositoryFileDecision.UNSPECIFIED)];
  expect(waitingRepositoryFiles(rows)).toEqual([waiting, alsoWaiting]);
  expect(waitingRepositoryFiles([])).toEqual([]);
});
