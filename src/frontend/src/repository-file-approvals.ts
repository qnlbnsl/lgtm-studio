import { timestampMs } from '@bufbuild/protobuf/wkt';
import { RepositoryFileDecision, type RepositoryFileApproval } from '@lgtm/api/agent_files';

/** The repository file versions that still need the owner's decision. */
export function waitingRepositoryFiles(rows: readonly RepositoryFileApproval[]): RepositoryFileApproval[] {
  return rows.filter((row) => row.decision === RepositoryFileDecision.WAITING);
}

/** The last approved version supplies the previous text for the review's difference. */
export function lastApproved(rows: readonly RepositoryFileApproval[], name: string): RepositoryFileApproval | undefined {
  return rows.filter((r) => r.decision === RepositoryFileDecision.APPROVED && r.name === name)
    .sort((x, y) => (y.decidedAt ? timestampMs(y.decidedAt) : 0) - (x.decidedAt ? timestampMs(x.decidedAt) : 0))[0];
}
