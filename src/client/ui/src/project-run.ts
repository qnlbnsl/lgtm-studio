// The run of a project beside its records: which teams are on hold, and which reviewers an import has.
import { timestampMs } from '@bufbuild/protobuf/wkt';
import type { StalledWork } from '@lgtm/api/projects';
import { projectStage, deliverableOf } from './server/work-records';
import type { Agent, Deliverable, Id, Ms, Project, Sprint, State, Team } from './types';

/** The deliverable that a statement of the end result names, for a reference in the chat or an approval. */
export const statementDeliverable = (project: Id, statement: number): Deliverable | undefined =>
  deliverableOf(projectStage(project)?.endResult?.statements.find((x) => x.number === statement));

/** The deliverable that a sprint of an import builds. It keeps its title when the sprint gets another name. */
export const sprintDeliverable = (sp: Sprint): Deliverable =>
  deliverableOf(projectStage(sp.project)?.endResult?.statements.find((x) => x.deliverableNumber === sp.number)) ?? { number: sp.number, title: sp.name };

export interface Hold { until: string; to: string; reason: string; since: Ms }

/** What a team is on hold for. A team is on hold while every one of its unfinished sprints waits for other work. */
export function teamHold(s: State, project: Project, team: Team): Hold | undefined {
  const waits = (project.waits ?? []).filter((w) => !w.taskId && team.sprintIds?.includes(w.sprintId));
  const open = team.sprintIds?.filter((id) => s.sprints.find((sp) => sp.id === id)?.phaseId !== 'done') ?? [];
  const first = waits[0];
  if (!first || !open.every((id) => waits.some((w) => w.sprintId === id))) return undefined;
  const task = first.forTaskId ? s.tasks.find((x) => x.id === first.forTaskId) : undefined;
  const sprint = s.sprints.find((x) => x.id === first.forSprintId);
  return {
    until: task ? task.label + ' ' + task.title : sprint ? sprint.label + ' ' + sprint.name : '',
    to: `/p/${project.id}/sprint/${first.forSprintId}` + (first.forTaskId ? '/tasks/' + first.forTaskId : ''),
    reason: first.reason, since: first.since ? timestampMs(first.since) : 0,
  };
}

/** Every agent that the pause of the project covers has stopped. */
export const fullyPaused = ({ pause }: Project): boolean => !!pause && pause.stopped >= pause.agents;

export type ReviewState = 'queued' | 'running' | 'blocked' | 'done';
export interface ReviewRow { sprint: Id; deliverable?: Deliverable; label: string; agent?: Agent; state?: ReviewState }

/** The independent reviewers of an import, one row for each deliverable. A later reviewer replaces an earlier one. */
export function reviewRows(s: State, project: Id, reviews: readonly { sprintId: string; number: number; title: string; reviewerId: string; state: string }[] = []): ReviewRow[] {
  const agents = new Map<Id, Agent>();
  for (const a of s.agents) {
    if (a.project !== project || !a.reviewTeamId || !a.assignmentSprintId) continue;
    const old = agents.get(a.assignmentSprintId);
    if (!old || a.startedAt >= old.startedAt) agents.set(a.assignmentSprintId, a);
  }
  if (!agents.size) return [];
  if (!reviews.length) return [...agents].map(([sprint, agent]) => ({ sprint, agent, label: agent.assignmentLabel || agent.name }))
    .sort((a, b) => a.label.localeCompare(b.label, undefined, { numeric: true }));
  return reviews.map((r) => {
    const agent = s.agents.find((a) => a.id === r.reviewerId) ?? agents.get(r.sprintId);
    return { sprint: r.sprintId, deliverable: { number: r.number, title: r.title }, label: r.title, ...(agent && { agent }), state: r.state as ReviewState };
  });
}

export const stalledSince = (work: readonly StalledWork[]): Ms => Math.min(...work.map((x) => x.since ? timestampMs(x.since) : Infinity));
