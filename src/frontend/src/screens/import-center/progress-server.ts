import { TestRunState } from '@lgtm/api/tests';
import { useEffect, useState } from 'preact/hooks';
import { kindOf, decisionOf } from './progress-decision';
import { ImportProgressPart_TestingStage as TestingStage, type GetImportProgressResponse } from '@lgtm/api/work';
import type { Project, State } from '../../types';
import { projectSettings } from '../../server/settings';
import { captureSession } from '../../server/sync';
import { useBoard, workOffered } from '../../server/work-records';
import { pollProgress, progressReader } from './progress-poll';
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
  const [got, setGot] = useState<{ project: string; session: typeof scope; response: GetImportProgressResponse; estimates: Scope['estimates'] }>();
  useEffect(() => {
    if (!scope) return;
    return pollProgress(
      progressReader(project.id, scope.clients),
      snapshot => { if (scope.isCurrent()) setGot({ project: project.id, session: scope, ...snapshot }); },
    );
  }, [scope, project.id]);

  const current = got?.project === project.id && got.session === scope ? got : undefined;
  const { response, estimates = [] } = current ?? {};
  const settings = live ? projectSettings(project.id) : project;
  const parts = live ? response?.parts ?? [] : project.sampleImportParts ?? [];
  return { ready: !live || !!response, parts: parts.map(p => ({ ...p, testingStage: testingStages[p.testingStage],
    runState: p.runState ? TestRunState[p.runState]?.toLowerCase() : undefined, kind: kindOf(p.capability) })),
    emptyScreenSprintIds: response?.emptyScreenSprintIds, leftOut: response?.leftOut ?? [], estimates, ...decisionOf(settings) };
}
