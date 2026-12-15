import { timestampMs } from '@bufbuild/protobuf/wkt';
import { RepositoryFileDecision, type RepositoryFileApproval } from '@lgtm/api/agent_files';

/** The repository file versions that still need the owner's decision. */
export function waitingRepositoryFiles(rows: readonly RepositoryFileApproval[]): RepositoryFileApproval[] {
  return rows.filter((row) => row.name !== 'AGENTS.md' && row.decision === RepositoryFileDecision.WAITING);
}

/** Approval belongs to the repository content, so a filename change keeps the previous text. */
export function lastApproved(rows: readonly RepositoryFileApproval[]): RepositoryFileApproval | undefined {
  return rows.filter((r) => r.decision === RepositoryFileDecision.APPROVED)
    .sort((x, y) => (y.decidedAt ? timestampMs(y.decidedAt) : 0) - (x.decidedAt ? timestampMs(x.decidedAt) : 0))[0];
}
