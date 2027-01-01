// Reads the input of the Import step from the website's state and the server's counts. See ./progress-model.ts.
import type { Project, State } from '../../types';
import { agentLabel, agentsOfProject, byId, ownerDecisions, routeForRequest, threadRouteForRequest, sprintsOf } from '../../data';
import { projectBoardLoaded, sprintCounts } from '../../server/work-records';
import type { DiscoveryInput, ProgressInput, RequestInput, SprintInput } from './progress-model';
import type { Scope } from './progress-scope';

/** A part that the state does not hold comes out empty, and its group is not drawn. */
export function progressInputOf(s: State, project: Project, server: Scope & { ready: boolean }): ProgressInput {
  const requests = ownerDecisions(s, project.id).map((r): RequestInput => {
    const task = r.task ? s.tasks.find((x) => x.id === r.task) : undefined;
    const sprint = s.sprints.find((x) => x.id === (r.sprint ?? task?.sprint));
    const conversation = !r.importRetry && r.proposalNumber === undefined && (r.kind === 'question' || r.kind === 'approval');
    const route = !conversation ? routeForRequest(s, r) : r.agent === project.lead
      ? '/p/' + project.id + '/center/import?' + new URLSearchParams({ req: r.id })
      : threadRouteForRequest(s, r);
    return { id: r.id, title: r.title, conversation, route,
      who: agentLabel(s, byId(s.agents, r.agent)), ...(sprint && { sprintName: sprint.name, sprintId: sprint.id }) };
  });
  const discovery = (project.importDiscovery ?? []).map((d): DiscoveryInput => ({
    part: d.part, state: d.state, waived: d.waived, detail: d.detail,
    route: d.workerId ? `/p/${project.id}/conversation/${d.workerId}` : d.part === 'architecture' ? `/r/${project.repo}/design/architecture` : '',
  }));
  const sprints = sprintsOf(s, project.id).map((sp): SprintInput => {
    const counts = sprintCounts(sp.id);
    return { id: sp.id, number: sp.number, name: sp.name, stage: sp.phase, phaseId: sp.phaseId ?? '', ...(counts && { counts }) };
  });
  return {
    discovery, sprints, requests, ...server, paused: !!project.pause,
    agentsWorking: agentsOfProject(s, project.id).filter((a) => a.state === 'working').length,
    loaded: (projectBoardLoaded(project.id) && server.ready),
  };
}
