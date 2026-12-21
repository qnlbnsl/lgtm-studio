import { TestRunState } from '@lgtm/api/tests';
import { useEffect, useState } from 'preact/hooks';
import { kindOf, decisionOf } from './progress-decision';
import { ImportProgressPart_TestingStage as TestingStage, type GetImportProgressResponse } from '@lgtm/api/work';
import type { Project, State } from '../../types';
import { projectSettings } from '../../server/settings';
import { captureSession } from '../../server/sync';
import { useBoard, workClient, workOffered } from '../../server/work-records';
import { useInventory } from '../repository-import';
import { pollProgress } from './progress-poll';
import type { Scope } from './progress-scope';

const testingStages = {
  [TestingStage.UNSPECIFIED]: undefined,
  [TestingStage.CONFIGURE]: 'configure',
  [TestingStage.BASELINE]: 'baseline',
  [TestingStage.DEFERRED]: 'deferred',
  [TestingStage.DOCUMENTATION]: 'documentation',
  [TestingStage.DOCUMENTED]: 'documented',
} as const;

export function useServerProgress(s: State, project: Project): Scope & { ready: boolean } {
  const live = s.server.agentMode && workOffered();
  useBoard(s, live ? { projectId: project.id } : null);
  const scope = live ? captureSession() : null;
  const [got, setGot] = useState<{ project: string; session: typeof scope; response: GetImportProgressResponse }>();
  useEffect(() => {
    if (!scope) return;
    return pollProgress(
      signal => workClient(scope).getImportProgress({ projectId: project.id }, { signal, timeoutMs: 15000 }),
      response => { if (scope.isCurrent()) setGot({ project: project.id, session: scope, response }); },
    );
  }, [scope, project.id]);

  const repo = s.repos.find(r => r.id === project.repo);
  const folder = repo?.folderRecords?.find(f => f.clientId === project.machine)?.id ?? '';
  const scan = useInventory(live ? folder : '');
  const estimates = (scan.data?.inventory?.estimates ?? []).flatMap(e => {
    const kind = kindOf(e.part);
    return kind && e.minutesHigh > 0 ? [{ kind, component: e.component, low: e.minutesLow, high: e.minutesHigh }] : [];
  });
  const response = got?.project === project.id && got.session === scope ? got.response : undefined;
  const settings = live ? projectSettings(project.id) : project;
  const parts = live ? response?.parts ?? [] : project.sampleImportParts ?? [];
  return { ready: !live || !!response, parts: parts.map(p => ({ ...p, testingStage: testingStages[p.testingStage],
    runState: p.runState ? TestRunState[p.runState]?.toLowerCase() : undefined, kind: kindOf(p.capability) })),
    leftOut: response?.leftOut ?? [], estimates, ...decisionOf(settings) };
}
