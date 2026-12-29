// What Studio knows about the run of a project beyond its records: stalled work, a pause, the teams that finished or
// are on hold, the reviews of an import, its progress and the failures that a task was allowed to keep.
//
// The screens read only this shape. The watches of the server fill it.
import type { Agent, Id, Ms, State } from './types';

/** Why a piece of work does not move. Each cause has one action that a person can take. */
export type StallCause = 'agent_stopped' | 'no_result' | 'no_reviewer' | 'lead_idle' | 'folder_held' | 'browser_offline' | 'runner_offline';
export interface Stall { id: Id; label?: string; title: string; to: string; cause: StallCause; agent?: string; machine?: string; since: Ms }

/** The pause of a whole project. `agents` are those that it stopped and that Resume starts again. */
export interface Pause { since: Ms; agents: Id[]; stopped: number; /** Machines that have not confirmed the stop. */ offline: string[] }

export interface TeamRun { finished?: Ms; hold?: { until: string; to: string; reason: string; since: Ms } }

/** A deliverable keeps its number and its short title for the whole import. */
export interface Deliverable { number: number; title: string }
export type ReviewState = 'queued' | 'running' | 'accepted' | 'rejected';
export interface Review { deliverable: Deliverable; agent: Id; state: ReviewState; round: number }

/** What a count counts. */
export type Unit = 'screens' | 'components' | 'tests' | 'documents' | 'deliverables';
export interface Count { done: number; total: number; unit: Unit }
export interface DeliverableRow extends Deliverable {
  built: Count[]; checked: Count[]; review?: { state: ReviewState; round: number }; delivered: boolean;
}
export interface WorkRow { id: Id; title: string; team: string; deliverable?: Deliverable; since?: Ms; finished?: Ms; to?: string }
export interface ImportPlan {
  /** The share of all four steps. 100 only when nothing is left. */
  pct: number;
  rows: DeliverableRow[]; running: WorkRow[]; next: WorkRow[]; last?: WorkRow;
  drawing: { now?: WorkRow; waiting: WorkRow[]; last?: WorkRow };
}

/** Tests that failed on the base commit too, for one suite on one operating system. */
export interface KeptFailures { suiteKey: string; os: string; baseCommit: string; baseRunId: string; runId: string; tests: string[] }

export interface ProjectRun {
  stalls?: Stall[]; pause?: Pause; teams?: Record<Id, TeamRun>; reviews?: Review[]; plan?: ImportPlan;
  /** By the number of the statement. A changed statement keeps the number of the deliverable that it changes. */
  deliverables?: Record<number, Deliverable>;
  keptFailures?: Record<Id, KeptFailures[]>;
}

export const runOf = (s: State, project: Id | null | undefined): ProjectRun => (project && s.runs?.[project]) || {};
export const pausedAgent = (s: State, a: Pick<Agent, 'id' | 'project' | 'state'>): boolean =>
  a.state === 'stopped' && !!runOf(s, a.project).pause?.agents.includes(a.id);
