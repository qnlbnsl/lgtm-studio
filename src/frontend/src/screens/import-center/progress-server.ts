import { useEffect, useState } from 'preact/hooks';
import { ImportPart } from '@lgtm/api/checkouts';
import type { GetImportProgressResponse } from '@lgtm/api/work';
import type { Project, State } from '../../types';
import { projectSettings } from '../../server/settings';
import { captureSession } from '../../server/sync';
import { useBoard, workClient, workOffered } from '../../server/work-records';
import { useInventory } from '../repository-import';
import { pollProgress } from './progress-poll';
import type { Capability, Cell, Scope } from './progress-scope';

const kindOf = (part: number): Capability | undefined =>
  part === ImportPart.TESTS ? 'tests' : part === ImportPart.INTERFACE ? 'interface' : undefined;

// Unit 7 adds these fields to both ProjectSettings and the sample project.
interface Extras {
  importExtras?: { component: string; part: number; selected: boolean }[];
  importTestsAsYouGo?: boolean; importScreensAsYouGo?: boolean;
}

function cellsOf(settings: Extras): Cell[] {
  return (settings.importExtras ?? []).flatMap(c => {
    const kind = kindOf(c.part);
    return kind ? [{ component: c.component, kind, selected: c.selected,
      asYouGo: kind === 'tests' ? settings.importTestsAsYouGo : settings.importScreensAsYouGo }] : [];
  });
}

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
  return { ready: !live || !!response, parts: response?.parts ?? [], leftOut: response?.leftOut ?? [], estimates, cells: cellsOf(settings as Extras) };
}
