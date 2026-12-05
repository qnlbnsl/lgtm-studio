import { useEffect, useState } from 'preact/hooks';
import { AgentState, type Agent } from '@lgtm/api/agents';
import { ClientState } from '@lgtm/api/clients';
import { InteractiveSupport, RunMode } from '@lgtm/api/harness_settings';
import * as act from '../actions';
import { byId } from '../data';
import { Icon } from '../lib';
import { agentRunModePending, changeAgentRunModeOnServer } from '../server/agent-actions';
import { currentChoices, currentLead, currentMachine, retainedAgent } from '../server/agent-records';
import { agentInteractiveSupport, canChangeRunMode, interactiveSupportText, modeChangeFailed, modeChanging } from '../server/interactive';
import { captureSession, type SessionScope } from '../server/sync';
import { TerminalState, type Place, type Terminal } from '../server/terminals';
import { t } from '../texts';
import type { State } from '../types';
import { Menu } from '../ui';

type ModeRequest = { scope: SessionScope; agent: Agent; target: RunMode; received?: boolean };

const modeAction = (target: RunMode) => t(target === RunMode.INTERACTIVE ? 'interactive.change_to_interactive' : 'interactive.change_to_acp');
const targetMode = (agent: Agent) => agent.runMode === RunMode.INTERACTIVE ? RunMode.ACP : RunMode.INTERACTIVE;

/** The agent watch confirms a change. The terminal watch supplies the terminal to select on success. */
export function useAgentSessions(s: State, place: Place, list: readonly Terminal[] | undefined, select: (id: string) => void) {
  const scope = captureSession();
  const [requests, setRequests] = useState(() => new Map<string, ModeRequest>());
  const projectId = 'projectId' in place ? place.projectId : 'repositoryId' in place
    ? byId(s.agents, byId(s.repos, place.repositoryId)?.agent)?.project : undefined;
  const record = (id: string) => scope ? retainedAgent(scope, id)?.agent : undefined;
  const agents = (projectId ? s.agents.filter((agent) => agent.project === projectId) : []).flatMap((item) => record(item.id) ?? []);
  const choices = scope ? currentChoices(scope) ?? [] : [];
  const canChange = (agent: Agent) => !!scope && currentMachine(scope, agent.clientId)?.state === ClientState.ONLINE &&
    canChangeRunMode(agent, choices);
  const openFor = (agentId: string) => list?.find((terminal) => terminal.agentId === agentId && terminal.state === TerminalState.OPEN);
  const updateRequest = (request: ModeRequest, keep: boolean) => setRequests((current) => {
    if (current.get(request.agent.id) !== request) return current;
    const next = new Map(current);
    if (keep) next.set(request.agent.id, { ...request, received: true });
    else next.delete(request.agent.id);
    return next;
  });
  const pending = (agent: Agent) => {
    const request = requests.get(agent.id);
    return !!scope && (agentRunModePending(scope, agent.id) || (request?.scope === scope &&
      agent.runMode !== request.target && (!modeChangeFailed(agent) || agent === request.agent)));
  };

  useEffect(() => {
    for (const request of requests.values()) {
      if (request.scope !== scope) { updateRequest(request, false); continue; }
      if (!request.received) continue;
      const watched = currentLead(scope, request.agent.id);
      if (!watched) continue;
      const agent = watched.agent;
      if (agent && !agent.stopping && agent.state !== AgentState.STOPPED && agent.state !== AgentState.FAILED) {
        if (modeChanging(agent)) continue;
        if (agent.runMode === request.target) {
          if (request.target === RunMode.INTERACTIVE) {
            const terminal = openFor(agent.id);
            if (!terminal) continue;
            select(terminal.id);
          }
        } else if (!modeChangeFailed(agent) || agent === request.agent) continue;
      }
      updateRequest(request, false);
    }
  });

  const confirmChange = (agent: Agent) => {
    const target = targetMode(agent);
    const interactive = target === RunMode.INTERACTIVE;
    const stopsTurn = interactive && agent.state === AgentState.WORKING;
    act.confirm({
      title: t('interactive.change_run_mode'),
      action: modeAction(target),
      body: t(interactive ? 'interactive.continue_in_terminal' : 'interactive.continue_in_acp'),
      lost: stopsTurn ? [t('interactive.turn_stops')] : undefined,
      danger: stopsTurn,
      onConfirm: async () => {
        if (!scope?.isCurrent() || agentRunModePending(scope, agent.id)) return;
        const request = { scope, agent, target };
        setRequests((current) => new Map(current).set(agent.id, request));
        const reply = await changeAgentRunModeOnServer(scope, agent.id, target);
        updateRequest(request, reply !== undefined);
      },
    });
  };

  const status = (agent: Agent | undefined) => {
    if (!agent) return null;
    if (modeChanging(agent) || pending(agent)) {
      return <div class="term-bar" role="status"><Icon name="loader-circle" size={14} class="term-spin" />
        <span class="grow">{t('interactive.mode_changing')}</span>
      </div>;
    }
    const errored = modeChangeFailed(agent);
    const change = canChange(agent) && <button type="button" class="btn sm" onClick={() => confirmChange(agent)}>{modeAction(targetMode(agent))}</button>;
    if (errored) return <div class="term-bar error" role="status"><Icon name="triangle-alert" size={14} />
      <span class="grow">{t('interactive.mode_errored')} {agent.runModeChangeCause}</span>
      {change}
    </div>;
    const support = agentInteractiveSupport(agent, choices);
    return <div class="term-bar" role="status">
      <span class="grow">{support === InteractiveSupport.AVAILABLE
        ? t(agent.runMode === RunMode.INTERACTIVE ? 'interactive.mode_interactive' : 'interactive.mode_acp')
        : interactiveSupportText(support)}</span>
      {change}
    </div>;
  };

  const candidates = agents.filter((agent) => !openFor(agent.id) && !pending(agent) && !modeChangeFailed(agent) && canChange(agent));
  const menu = candidates.length ? <Menu trigger={<Icon name="monitor" size={15} />} class="icon-btn"
    label={t('interactive.agent_sessions')} tip={t('interactive.agent_sessions')} width={300}
    items={candidates.map((agent) => ({
      id: agent.id, label: t('interactive.change_named', { name: agent.name, action: modeAction(targetMode(agent)) }),
      onSelect: () => confirmChange(agent),
    }))} /> : null;
  const orphaned = agents.filter((agent) => !openFor(agent.id) && (pending(agent) || modeChanging(agent) || modeChangeFailed(agent)))
    .map((agent) => <div key={agent.id}>{status(agent)}</div>);
  return { menu, orphaned, statusOf: (terminal: Terminal) => terminal.agentId ? status(record(terminal.agentId)) : null };
}
