import { archivedWorker } from './worker-history';
import { routeForAgent, taskPath } from './data';
import { href } from './lib';
import { t } from './texts';
import type { Agent, State, Task } from './types';

interface Work {
  title: string;
  number?: string;
  to?: string;
}

interface Assignment extends Work {
  task?: Task;
}

/** A sample agent can name a task by its number. A server agent's opening message is never a task number. */
export function heldTask(s: State, agent: Agent): Task | undefined {
  const held = s.tasks.filter((task) => task.project === agent.project && task.owner === agent.id &&
    (task.state === 'active' || task.state === 'blocked' || task.state === 'review'));
  return held.find((task) => task.id === agent.assignmentTaskId || (!s.server.agentMode && task.label === agent.task))
    ?? held.find((task) => task.state === 'active') ?? held.find((task) => task.state === 'blocked') ?? held[0];
}

function leadSprint(s: State, agent: Agent): string | undefined {
  if (!agent.team) return;
  const team = s.teams.find((team) => team.project === agent.project && team.id === agent.team);
  if (team?.forSprint) return team.forSprint;
  // Older servers only describe the team's sprints. A partial board cannot disambiguate a team with several.
  const ids = team?.sprintIds ?? s.sprints.filter((sp) => sp.project === agent.project && sp.team === agent.team).map((sp) => sp.id);
  return ids.length === 1 ? ids[0] : undefined;
}

const fallback: Record<string, string> = {
  'team-lead': t('board.assignment.lead'),
  builder: t('board.assignment.build'),
  reviewer: t('board.assignment.review'),
  'test-writer': t('board.assignment.tests'),
};

/** Resolve references on every render so renames and changes of holder follow the current board. */
export function currentAssignment(s: State, agent: Agent): Assignment | undefined {
  const task = heldTask(s, agent);
  if (task) return { task, number: task.label, title: task.title, to: taskPath(task) };

  if (archivedWorker(agent) && agent.assignmentTaskId) {
    const prior = s.tasks.find((x) => x.project === agent.project && x.id === agent.assignmentTaskId);
    if (prior) return { number: prior.label, title: prior.title, to: taskPath(prior) };
  }

  // A launch can outlive its board task. Its saved subject must not replace the next assignment.
  const role = agent.state === 'working' || agent.state === 'starting' ? fallback[agent.role] : undefined;
  if (agent.assignmentTaskId) return role ? { title: role } : undefined;
  const review = agent.role === 'reviewer';
  if (review && agent.reviewedSubjectId) {
    const subject = s.tasks.find((x) => x.project === agent.project && x.id === agent.reviewedSubjectId && x.state !== 'dropped');
    if (subject) return { number: subject.label, title: t('board.assignment.subject', { title: subject.title }), to: taskPath(subject) };
  }
  const id = agent.assignmentSprintId ?? (agent.role === 'team-lead' ? leadSprint(s, agent) : review ? agent.reviewedSubjectId : undefined);
  const sprint = id ? s.sprints.find((sp) => sp.project === agent.project && sp.id === id) : undefined;
  if (sprint?.name) return {
    title: review ? t('board.assignment.subject', { title: sprint.name }) : sprint.name,
    to: `/p/${agent.project}/sprint/${sprint.id}`,
  };

  const title = agent.assignmentLabel?.trim() || role;
  return title ? { title } : undefined;
}

/** Keep the number visible when the subject needs to be clipped. Only pass a human title here. */
export function WorkLabel({ title, number, to }: Work) {
  const content = <>{number && <><span class="tag">{number}</span>{' '}</>}<span class="truncate">{title}</span></>;
  return to
    ? <a class="work-label link" title={title} href={href(to)} onClick={(e) => e.stopPropagation()}>{content}</a>
    : <span class="work-label" title={title}>{content}</span>;
}

export function AssignmentLabel({ s, agent, empty = '—' }: { s: State; agent: Agent; empty?: string }) {
  const work = currentAssignment(s, agent);
  return work ? <WorkLabel {...work} to={work.to ?? routeForAgent(s, agent)} /> : <span class="faint">{empty}</span>;
}
