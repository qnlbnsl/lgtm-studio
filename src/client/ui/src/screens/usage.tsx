import type { Id, Ms } from '../types';
import { t } from '../texts';

/** One row: what one agent used in one stage of one project, in millions of tokens. */
export interface UsageRow {
  project: Id; stage: string; team: string | null; agent: string; sub: Id; model: string; agentId: Id | null;
  t: Record<Period, number>;
}
export interface UsageLimit { label: string; pct: number; resetsAt: Ms }
export interface UsageFinding {
  id: Id; project: Id; stage: string; who: string; model: string; tokens: number; title: string;
  cause: string; guardrail: string; target: string; scope: string; state?: string | null;
}
/** The Usage page's sample: rows, the limits only one harness reports, and the usage review. */
export interface UsageState { rows: UsageRow[]; limits: Record<Id, UsageLimit[]>; review: { ranAt: Ms; findings: UsageFinding[] } }
type Period = 'day' | 'week' | 'month';
type Level = 'project' | 'stage' | 'sub' | 'agent';





// ---- accounts and their limits -----------------------------------------------------------

// ---- breakdown ---------------------------------------------------------------------------
interface UsageNode { level: Level; key: string; id: string; rows: UsageRow[]; tokens: number; cost: number; children: UsageNode[] }

// ---- what a review of the use found --------------------------------------------------------


