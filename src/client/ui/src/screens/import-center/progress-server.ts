import { TestRunState } from '@lgtm/api/tests';
import { useEffect, useState } from 'preact/hooks';
import { kindOf, decisionOf } from './progress-decision';
import { ImportProgressPart_TestingStage as TestingStage, type GetImportProgressResponse } from '@lgtm/api/work';
import type { Project, State } from '../../types';
import { projectSettings } from '../../server/settings';
import { captureSession, type SessionScope } from '../../server/sync';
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

type Snapshot = { project: string; session: SessionScope; response: GetImportProgressResponse; estimates: Scope['estimates'] };
type Watch = { last?: Snapshot; listeners: Set<(value: Snapshot) => void>; stop: () => void };

// The tree and the open Import step share one poll per project and session.
const watches = new WeakMap<SessionScope, Map<string, Watch>>();

function watchProgress(session: SessionScope, project: string, accept: (value: Snapshot) => void) {
  const projects = watches.get(session) ?? new Map<string, Watch>();
  watches.set(session, projects);
  let watch = projects.get(project);
  if (!watch) {
    const shared: Watch = {
      listeners: new Set(),
      stop: pollProgress(progressReader(project, session.clients), snapshot => {
        if (!session.isCurrent()) return;
        const value = { project, session, ...snapshot };
        shared.last = value;
        shared.listeners.forEach(listener => listener(value));
      }),
    };
    projects.set(project, shared);
    watch = shared;
  }
  watch.listeners.add(accept);
  if (watch.last) accept(watch.last);
  return () => {
    watch.listeners.delete(accept);
    if (!watch.listeners.size) {
      watch.stop();
      projects.delete(project);
    }
  };
}

export function useServerProgress(s: State, project: Project): Scope & { ready: boolean } {
  const live = workOffered();
  useBoard(s, live ? { projectId: project.id } : null);
  const scope = live ? captureSession() : null;
  const [got, setGot] = useState<Snapshot>();
  useEffect(() => scope ? watchProgress(scope, project.id, setGot) : undefined, [scope, project.id]);

  const current = got?.project === project.id && got.session === scope ? got : undefined;
  const { response, estimates = [] } = current ?? {};
  const settings = live ? projectSettings(project.id) : project;
  const parts = response?.parts ?? [];
  // Only show zeroes once the runner has reported a drawing.
  const recorded = parts.some(p => p.componentsRecorded?.count || p.screensRecorded?.count);
  const reuse = response && (recorded || response.linkedOccurrences || response.localOverrides || response.unresolvedFamilies.length)
    ? { linkedOccurrences: response.linkedOccurrences, localOverrides: response.localOverrides, unresolvedFamilies: response.unresolvedFamilies }
    : undefined;
  return { ready: !live || !!response, parts: parts.map(p => ({ ...p, testingStage: testingStages[p.testingStage],
    runState: p.runState ? TestRunState[p.runState]?.toLowerCase() : undefined, kind: kindOf(p.capability) })),
    reuse, reviewRetryable: response?.reviewRetryable, reviewBlocked: response?.reviewBlocked, reviewProblem: response?.reviewProblem,
    reviewManifest: response?.reviewManifest, findingOverrides: response?.findingOverrides,
    reviews: response?.reviews, repairs: response?.repairs, delivery: response?.delivery, drawing: response?.drawing,
    buildWork: response?.buildWork, emptyScreenSprintIds: response?.emptyScreenSprintIds, leftOut: response?.leftOut ?? [], estimates, ...decisionOf(settings) };
}
