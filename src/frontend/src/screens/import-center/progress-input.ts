// Reads the input of the Import step from the website's state and the server's counts. See ./progress-model.ts.
import type { Project, State } from '../../types';
import { agentLabel, agentsOfProject, byId, ownerDecisions, routeForRequest, sprintsOf, tasksOfSprint } from '../../data';
import { projectBoardLoaded, sprintCounts } from '../../server/work-records';
import type { DiscoveryInput, LeftOutInput, MeasureId, MeasureInput, ProgressInput, RequestInput, SprintInput } from './progress-model';

/** The elapsed-time range of a discovery part in minutes, as the scan gave it. */
export type PartEstimates = Partial<Record<string, { low: number; high: number }>>;

/** What the server adds to the state: its counts, what the answers left out, and the scan's estimates. */
export interface ServerProgress { measures?: Record<MeasureId, MeasureInput>; leftOut: LeftOutInput[]; estimates: PartEstimates }

/** A part that the state does not hold comes out empty, and its group is not drawn. */
export function progressInputOf(s: State, project: Project, server: ServerProgress): ProgressInput {
  const requests = ownerDecisions(s, project.id).map((r): RequestInput => {
    const task = r.task ? s.tasks.find((x) => x.id === r.task) : undefined;
    const sprint = s.sprints.find((x) => x.id === (r.sprint ?? task?.sprint));
    return { id: r.id, title: r.title, route: routeForRequest(s, r), who: agentLabel(s, byId(s.agents, r.agent)), ...(sprint && { sprintName: sprint.name }) };
  });
  const discovery = (project.importDiscovery ?? []).map((d): DiscoveryInput => ({
    part: d.part, state: d.state, detail: d.detail,
    route: d.workerId ? `/p/${project.id}/conversation/${d.workerId}` : d.part === 'architecture' ? `/r/${project.repo}/design/architecture` : '',
    ...(server.estimates[d.part] && { estimate: server.estimates[d.part]! }),
  }));
  // On a server the counts are the board's own, which leave dropped tasks out. A sample workspace counts its own tasks the same way.
  const live = s.server.agentMode;
  const sprints = sprintsOf(s, project.id).map((sp): SprintInput => {
    const tasks = live ? undefined : tasksOfSprint(s, sp.id).filter((x) => x.state !== 'dropped');
    const counts = live ? sprintCounts(sp.id) : { done: tasks!.filter((x) => x.state === 'done').length, total: tasks!.length };
    return { id: sp.id, name: sp.name, stage: sp.phase, phaseId: sp.phaseId ?? '', ...(counts && { counts }) };
  });
  return {
    discovery, sprints, requests, leftOut: server.leftOut, ...(server.measures && { measures: server.measures }),
    agentsWorking: agentsOfProject(s, project.id).filter((a) => a.state === 'working').length,
    loaded: live ? projectBoardLoaded(project.id) : true,
  };
}
