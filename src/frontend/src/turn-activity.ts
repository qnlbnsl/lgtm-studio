import { timestampMs } from '@bufbuild/protobuf/wkt';
import { AgentRole, AgentState, MessageOrigin, ThreadItemKind, ToolKind, ToolStatus, type ThreadItem } from '@lgtm/api/agents';
import { ago, MIN } from './lib';
import type { LeadThreadView } from './server/agent-thread';
import { serviceSettings, settingsOffered } from './server/settings';
import { t } from './texts';

export function pendingTool(item: ThreadItem): boolean {
  return item.content.case === 'tool' &&
    (item.content.value.status === ToolStatus.PENDING || item.content.value.status === ToolStatus.IN_PROGRESS);
}

interface Activity {
  progress?: string;
  tool?: bigint;
  quiet?: boolean;
  opener?: bigint;
}

// A follow-up does not open a new turn. An idle agent can still owe a tool
// result, but only the active turn has a running timer.
export function turnActivity(view: LeadThreadView, now: number, lastAnswerAt: number): Activity {
  const agent = view.eligibleAgent;
  if (!agent || agent.stopping) return {};
  if (agent.state === AgentState.IDLE) {
    // A waiting message can open a turn after a higher-numbered item.
    let last: ThreadItem | undefined;
    let latest = -1;
    for (const item of view.items) {
      if (item.number !== item.turn || item.kind !== ThreadItemKind.USER) continue;
      const start = item.turnOpenedAt ?? item.beganAt;
      const at = start ? timestampMs(start) : 0;
      if (at >= latest) { last = item; latest = at; }
    }
    if (!last) return {};
    const missing = view.items.find(item => item.turn === last.turn && pendingTool(item));
    return missing ? { tool: missing.number } : {};
  }
  if (agent.state !== AgentState.WORKING || agent.activeTurn === undefined) return {};
  const turn = agent.activeTurn;
  const pending = view.items.filter(item => item.turn === turn && pendingTool(item));
  const first = pending.find(item => item.beganAt && now - timestampMs(item.beganAt) >= MIN);
  if (first?.beganAt && first.content.case === 'tool') {
    const elapsed = ago(timestampMs(first.beganAt), now);
    const progress = pending.length > 1 ? t('mission.lead_rows.tools_wait', { count: pending.length, elapsed })
      : first.content.value.kind === ToolKind.EXECUTE ? t('mission.lead_rows.command_wait', { elapsed })
        : t('mission.lead_rows.tool_wait', { elapsed });
    return { tool: first.number, progress };
  }

  // Require the opening item. An old output timestamp alone could belong to
  // another turn, especially after a reconnect with only the newest window.
  const opener = view.items.find(item => item.number === turn && item.turn === turn);
  const began = opener?.turnOpenedAt ?? opener?.beganAt;
  if (!began || pending.length || !view.ready) return {};
  if (!agent.lastOutputAt && view.items.some(item => item.turn === turn &&
    (item.kind === ThreadItemKind.AGENT || item.kind === ThreadItemKind.TOOLS))) return {};
  const rules = settingsOffered() ? serviceSettings()?.settings.stall : undefined;
  if (rules && !rules.on) return {};
  const lead = !agent.startedByAgentId || agent.role === AgentRole.TEAM_LEAD;
  const minutes = lead ? rules?.leadMinutes ?? 20 : rules?.workerMinutes ?? 10;
  const since = Math.max(lastAnswerAt, timestampMs(began), agent.lastOutputAt ? timestampMs(agent.lastOutputAt) : 0,
    agent.startedAt ? timestampMs(agent.startedAt) : 0);
  if (!minutes || now - since < minutes * MIN) return {};
  const message = opener?.kind === ThreadItemKind.USER && opener.origin !== MessageOrigin.NOTICE;
  return { quiet: true, ...(message && { opener: turn }), progress: t('mission.lead_rows.quiet', { elapsed: ago(since, now) }) };
}
