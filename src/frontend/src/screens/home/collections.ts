import { useEffect, useState } from 'preact/hooks';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import { UsageDimension } from '@lgtm/api/usage';
import { actionsOffered, RunState, useCombinedRuns } from '../../server/actions';
import { openBoard, workOffered } from '../../server/work-records';
import { captureSession, type SessionScope } from '../../server/sync';
import { readUsage, usageOffered } from '../../server/usage';
import type { View } from '../../server/addons';
import type { State } from '../../types';
import type { ScopeLike } from './layout';
import { projectRows, type Row } from './views';

type Collection = { rows: Row[]; loading?: boolean; error?: boolean; unscoped?: boolean };

const groups = new Map([
  ['project', UsageDimension.PROJECT], ['account', UsageDimension.ACCOUNT],
  ['stage', UsageDimension.STAGE], ['agent', UsageDimension.AGENT],
]);

function useUsage(s: State, view: View, scope: ScopeLike): Collection {
  const session = view.from === 'usage' && usageOffered() ? captureSession() : null;
  const groupBy = groups.get(view.groupBy ?? 'project');
  const [result, setResult] = useState<{ session: SessionScope; group: UsageDimension; rows: (Row & { projectId: string })[]; error?: boolean }>();
  useEffect(() => {
    if (!session || !groupBy) return;
    let active = true;
    let timer: ReturnType<typeof setTimeout>;
    const refresh = async () => {
      const until = Date.now(), from = until - 7 * 86400000;
      const rows: (Row & { projectId: string })[] = [];
      let pageToken = '';
      try {
        do {
          const response = await readUsage(session, { from, until, groupBy, filters: [], pageSize: 100, pageToken });
          if (!active || !session.isCurrent()) return;
          for (const group of response.groups) {
            const micros = group.amount?.estimatedUsdMicros;
            rows.push({ projectId: group.key, group: group.label, tokens: Number(group.amount?.tokens ?? 0),
              cost: micros === undefined ? undefined : Number(micros) / 1000000 });
          }
          pageToken = response.nextPageToken;
        } while (pageToken);
        setResult({ session, group: groupBy, rows });
      } catch {
        if (active && session.isCurrent()) setResult({ session, group: groupBy, rows: [], error: true });
      }
      if (active && session.isCurrent()) timer = setTimeout(refresh, 60000);
    };
    void refresh();
    return () => { active = false; clearTimeout(timer); };
  }, [session, groupBy]);
  if (!session || !groupBy) return { rows: [], error: true };
  if (result?.session !== session || result.group !== groupBy) return { rows: [], loading: true };
  if (result.error) return { rows: [], error: true };
  const unscoped = scope.repositoryIds.length > 0 && groupBy !== UsageDimension.PROJECT;
  const projects = new Set(s.projects.filter(p => scope.repositoryIds.includes(p.repo)).map(p => p.id));
  const rows = result.rows.filter(row => unscoped || !scope.repositoryIds.length || projects.has(row.projectId));
  return { rows: rows.map(({ projectId: _, ...fields }) => fields), unscoped };
}

// Acquire only the feeds used by visible, enabled widgets in this scope.
export function useCollection(s: State, view: View, scope: ScopeLike): Collection {
  const included = (id: string) => !scope.repositoryIds.length || scope.repositoryIds.includes(id);
  const repos = view.from === 'runs' ? s.repos.filter(r => included(r.id)).map(r => ({ repositoryId: r.id })) : [];
  const runSession = repos.length && actionsOffered() ? captureSession() : null;
  const { runs, ready } = useCombinedRuns(runSession, repos);
  const usage = useUsage(s, view, scope);
  const board = (view.from === 'sprints' || view.from === 'tasks') && s.server.agentMode && workOffered() ? captureSession() : null;
  const ids = board ? s.projects.filter(p => !p.archived && included(p.repo)).map(p => p.id) : [];
  useEffect(() => {
    if (!board) return;
    const release = ids.map(projectId => openBoard(board, { projectId }));
    return () => release.forEach(close => close());
  }, [board, JSON.stringify(ids)]);

  if (view.from === 'usage') return usage;
  if (view.from !== 'runs') return { rows: projectRows(s, view.from, scope) };
  if (repos.length && !runSession) return { rows: [], error: true };
  const projects = new Map(s.projects.map(p => [p.id, p.name]));
  const names = new Map(s.repos.map(r => [r.id, r.name]));
  return { loading: !!repos.length && !ready && !runs.length, rows: runs.map(run => ({
    name: run.name || run.path, repository: names.get(run.repositoryId), project: projects.get(run.projectId), branch: run.branch,
    state: RunState[run.state]?.toLowerCase(), started: run.startedAt && timestampMs(run.startedAt), ended: run.endedAt && timestampMs(run.endedAt),
    passed_tests: run.tests?.passed, failed_tests: run.tests?.failed,
  })) };
}
