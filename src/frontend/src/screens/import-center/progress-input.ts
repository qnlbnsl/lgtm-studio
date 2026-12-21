// Reads the input of the Import step from the website's state. See ./progress-model.ts.
import type { Project, State } from '../../types';
import { agentLabel, agentsOfProject, byId, ownerDecisions, routeForRequest, sprintProgress, sprintsOf } from '../../data';
import type { DiscoveryInput, LeftOutInput, ProgressInput, RequestInput, SprintInput } from './progress-model';

/** A part that the state does not hold comes out empty, and its group is not drawn. */
export function progressInputOf(s: State, project: Project): ProgressInput {
  const requests = ownerDecisions(s, project.id).map((r): RequestInput => {
    const task = r.task ? s.tasks.find((x) => x.id === r.task) : undefined;
    const sprint = r.sprint ?? task?.sprint;
    return { id: r.id, title: r.title, route: routeForRequest(s, r), who: agentLabel(s, byId(s.agents, r.agent)), ...(sprint && { sprint }) };
  });
  const discovery = (project.importDiscovery ?? []).map((d): DiscoveryInput => ({
    part: d.part, state: d.state, detail: d.detail,
    route: d.workerId ? `/p/${project.id}/conversation/${d.workerId}` : d.part === 'architecture' ? `/r/${project.repo}/design/architecture` : '',
  }));
  const sprints = sprintsOf(s, project.id).map((sp): SprintInput => {
    const n = sprintProgress(s, sp);
    return { id: sp.id, name: sp.name, stage: sp.phase, phaseId: sp.phaseId ?? '', total: n.total, done: n.done, active: n.active };
  });
  const out = project['importLeftOut'];
  const leftOut = Array.isArray(out) ? (out as LeftOutInput[]).filter((x) => x && typeof x.title === 'string') : [];
  return { discovery, sprints, requests, leftOut, agentsWorking: agentsOfProject(s, project.id).filter((a) => a.state === 'working').length };
}
