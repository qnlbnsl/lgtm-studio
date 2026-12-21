// The counts and the left-out choices that the server derives for the Import step, and the scan's estimates.
// See ./progress-input.ts. A sample workspace, or a server without the service, gives none of them.
import { useEffect, useMemo, useState } from 'preact/hooks';
import { ImportPart } from '@lgtm/api/checkouts';
import type { GetImportProgressResponse } from '@lgtm/api/work';
import type { Project, State } from '../../types';
import { captureSession } from '../../server/sync';
import { useBoard, workClient, workOffered } from '../../server/work-records';
import { useInventory } from '../repository-import';
import type { LeftOutInput, MeasureId, MeasureInput } from './progress-model';
import type { PartEstimates, ServerProgress } from './progress-input';

const measureOf = (m?: { count: number; total: number; totalKnown: boolean }): MeasureInput => ({ count: m?.count ?? 0, total: m?.total ?? 0, totalKnown: !!m?.totalKnown });

/** The discovery part that each part of the scan's estimate belongs to. The other parts of the scan are not discovery parts. */
const PART_OF: Partial<Record<number, string>> = { [ImportPart.TESTS]: 'tests', [ImportPart.INTERFACE]: 'interface' };

/** The elapsed-time range of each discovery part, summed over the components that the scan estimated, once per part. */
export function estimatesOf(estimates: readonly { part: number; minutesLow: number; minutesHigh: number }[]): PartEstimates {
  const out: PartEstimates = {};
  for (const e of estimates) {
    const part = PART_OF[e.part];
    if (!part || e.minutesHigh <= 0) continue;
    const have = out[part];
    out[part] = { low: (have?.low ?? 0) + e.minutesLow, high: (have?.high ?? 0) + e.minutesHigh };
  }
  return out;
}

/**
 * Keeps the project board open while the Import step is shown, asks the server for its counts, and asks again when
 * the board changes. The estimates come from a full scan of the project's folder on its machine.
 */
export function useServerProgress(s: State, project: Project, boardKey: string): ServerProgress {
  useBoard(s, s.server.agentMode && workOffered() ? { projectId: project.id } : null);
  const scope = s.server.agentMode && workOffered() ? captureSession() : null;
  const [got, setGot] = useState<{ project: string; response: GetImportProgressResponse }>();
  useEffect(() => {
    if (!scope) return;
    const controller = new AbortController();
    workClient(scope).getImportProgress({ projectId: project.id }, { signal: controller.signal })
      .then((response) => { if (!controller.signal.aborted && scope.isCurrent()) setGot({ project: project.id, response }); })
      // A server that does not offer the counts, or does not answer, leaves the part out.
      .catch(() => { if (!controller.signal.aborted) setGot(undefined); });
    return () => controller.abort();
  }, [scope, project.id, boardKey]);

  const repo = s.repos.find((r) => r.id === project.repo);
  const folder = repo?.folderRecords?.find((f) => f.clientId === project.machine)?.id ?? '';
  const scan = useInventory(folder);
  const estimates = useMemo(() => estimatesOf(scan.data?.inventory?.estimates ?? []), [scan.data]);

  const response = got?.project === project.id ? got.response : undefined;
  const measures = response && {
    screens_recorded: measureOf(response.screensRecorded), screens_verified: measureOf(response.screensVerified),
    tests_mapped: measureOf(response.testsMapped), tests_run: measureOf(response.testsRun),
  } satisfies Record<MeasureId, MeasureInput>;
  const leftOut = useMemo((): LeftOutInput[] => (response?.leftOut ?? []).map((x) => ({ kind: x.kind, label: x.label, answer: x.answer })), [response]);
  return { ...(measures && { measures }), leftOut, estimates };
}
