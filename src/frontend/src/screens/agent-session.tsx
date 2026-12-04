import { useEffect, useState } from 'preact/hooks';
import { AgentControl, AgentState, type Agent } from '@lgtm/api/agents';
import { ClientState } from '@lgtm/api/clients';
import { RunMode } from '@lgtm/api/harness_settings';
import * as act from '../actions';
import { byId } from '../data';
import { Icon, cx } from '../lib';
import { agentHandoffPending, giveBackAgentOnServer, takeOverAgentOnServer } from '../server/agent-actions';
import { currentChoices, currentLead, currentMachine, retainedAgent } from '../server/agent-records';
import { activeSession, canTakeAgent } from '../server/interactive';
import { captureSession, type SessionScope } from '../server/sync';
import { attachmentOf, TerminalState, type Place, type Terminal } from '../server/terminals';
import { t } from '../texts';
import type { State } from '../types';
import { Menu } from '../ui';

type Handoff = { scope: SessionScope; agentId: string; kind: 'take' | 'back'; receipt?: bigint };
const moving = (control: AgentControl) => control === AgentControl.TAKING_OVER || control === AgentControl.GIVING_BACK;
const failed = (control: AgentControl) => control === AgentControl.TAKE_OVER_FAILED || control === AgentControl.GIVE_BACK_FAILED;

/** The server's agent and terminal watches drive the controls. The calling page remembers which attachment to claim. */
export function useAgentSessions(s: State, place: Place, list: readonly Terminal[] | undefined, select: (id: string) => void) {
  const scope = captureSession();
  const [requests, setRequests] = useState(() => new Map<string, Handoff>());
  const requestFor = (agentId: string) => {
    const request = requests.get(agentId);
    return request?.scope === scope ? request : undefined;
  };
  const open = list?.filter((terminal) => terminal.agentId && terminal.state === TerminalState.OPEN) ?? [];
  const projectId = 'projectId' in place ? place.projectId : 'repositoryId' in place
    ? byId(s.agents, byId(s.repos, place.repositoryId)?.agent)?.project : undefined;
  const record = (id: string) => scope ? retainedAgent(scope, id)?.agent : undefined;
  const agents = (projectId ? s.agents.filter((agent) => agent.project === projectId) : []).flatMap((item) => record(item.id) ?? []);
  const online = (agent: Agent) => !!scope && currentMachine(scope, agent.clientId)?.state === ClientState.ONLINE;
  const busy = (agentId: string) => !!requestFor(agentId) || (!!scope && agentHandoffPending(scope, agentId));
  const mayTake = (agent: Agent) => !!scope && online(agent) && canTakeAgent(agent, currentChoices(scope) ?? []);
  const openFor = (agentId: string) => open.find((terminal) => terminal.agentId === agentId);
  const settle = (intent: Handoff, receipt?: bigint) => setRequests((current) => {
    if (current.get(intent.agentId) !== intent) return current;
    const next = new Map(current);
    if (receipt === undefined) next.delete(intent.agentId);
    else next.set(intent.agentId, { ...intent, receipt });
    return next;
  });

  useEffect(() => {
    for (const intent of requests.values()) {
      if (!scope || intent.scope !== scope) { settle(intent); continue; }
      if (intent.receipt === undefined) continue;
      const watched = currentLead(scope, intent.agentId);
      if (!watched) continue;
      const agent = watched.agent;
      if (agent && activeSession(agent)) {
        if (agent.controlRevision < intent.receipt) continue;
        if (intent.kind === 'take') {
          if (moving(agent.control)) continue;
          if (agent.control === AgentControl.OWNER) {
            const terminal = openFor(agent.id);
            const attachment = terminal && attachmentOf(terminal.id);
            if (!terminal || !attachment || attachment.state === 'attaching' || attachment.state === 'reconnecting') continue;
            if (attachment.state === 'attached') {
              select(terminal.id);
              void attachment.takeOver();
            }
          }
        }
      }
      settle(intent);
    }
  });

  const send = async (agent: Agent, runMode?: RunMode) => {
    if (!scope || !scope.isCurrent() || busy(agent.id)) return;
    const intent: Handoff = { scope, agentId: agent.id, kind: runMode === undefined ? 'take' : 'back' };
    setRequests((current) => new Map(current).set(agent.id, intent));
    const reply = runMode === undefined
      ? await takeOverAgentOnServer(scope, agent.id, agent.controlRevision)
      : await giveBackAgentOnServer(scope, agent.id, agent.controlRevision, runMode);
    settle(intent, reply?.controlRevision);
  };
  const take = (agent: Agent) => act.confirm({
    title: t('live.terminal.live_terminal_tab.take_over_agent_session'),
    action: t('live.terminal.live_terminal_tab.take_over_agent_session'),
    body: t(agent.runMode === RunMode.INTERACTIVE ? 'interactive.take_interactive' : 'interactive.take_acp', { name: agent.name }),
    lost: [
      ...(agent.runMode !== RunMode.INTERACTIVE && agent.state === AgentState.WORKING ? [t('interactive.turn_stops')] : []),
      t('interactive.agent_is_told', { name: agent.name }),
    ],
    danger: agent.runMode !== RunMode.INTERACTIVE && agent.state === AgentState.WORKING,
    onConfirm: () => void send(agent),
  });
  const give = (agent: Agent) => act.confirm({
    title: t('interactive.give_back'),
    body: t('interactive.give_back_wait', { name: agent.name }),
    action: t('interactive.resume_acp'), danger: false,
    second: { action: t('interactive.keep_interactive'), onConfirm: () => void send(agent, RunMode.INTERACTIVE) },
    onConfirm: () => void send(agent, RunMode.ACP),
  });

  const status = (agent: Agent | undefined, terminal?: Terminal) => {
    if (!agent) return terminal
      ? <div class="term-bar watch" role="status">{t('interactive.watching', { name: terminal.name })}</div> : null;
    if (!activeSession(agent)) return null;
    const names = { name: agent.name };
    const pending = requestFor(agent.id);
    const attached = terminal ? attachmentOf(terminal.id) : undefined;
    const ownsInput = attached?.acceptsInput();
    const { control } = agent;
    if (busy(agent.id) || moving(control)) {
      return <div class="term-bar" role="status"><Icon name="loader-circle" size={14} class="term-spin" />
        <span class="grow">{t(pending?.kind === 'back' || control === AgentControl.GIVING_BACK
          ? 'interactive.giving_back' : 'interactive.taking_over', names)}</span>
      </div>;
    }
    if (control === AgentControl.OWNER && !ownsInput) return null;
    const error = control === AgentControl.TAKE_OVER_FAILED ? t('interactive.take_failed', names)
      : control === AgentControl.GIVE_BACK_FAILED ? t('interactive.give_failed', names) : undefined;
    const canGive = online(agent) && (control === AgentControl.GIVE_BACK_FAILED || (control === AgentControl.OWNER && ownsInput));
    return <div class={cx('term-bar', error ? 'error' : 'watch')} role="status">
      <Icon name={error ? 'triangle-alert' : 'monitor'} size={14} />
      <span class="grow">{error ?? t(ownsInput ? 'interactive.owner_holds' : 'interactive.watching', names)}</span>
      {mayTake(agent) && <button type="button" class="btn sm" onClick={() => take(agent)}>{t('live.terminal.live_terminal_tab.take_over_agent_session')}</button>}
      {canGive && <button type="button" class="btn sm" onClick={() => give(agent)}>{t('interactive.give_back')}</button>}
    </div>;
  };

  const candidates = agents.filter((agent) => !openFor(agent.id) && !busy(agent.id) && !failed(agent.control) && mayTake(agent));
  const menu = candidates.length ? <Menu trigger={<Icon name="monitor" size={15} />} class="icon-btn"
    label={t('interactive.agent_sessions')} tip={t('interactive.agent_sessions')} width={250}
    items={candidates.map((agent) => ({
      id: agent.id, label: t('interactive.take_named', { name: agent.name }), onSelect: () => take(agent),
    }))} /> : null;
  const orphaned = agents.filter((agent) => !openFor(agent.id) && (busy(agent.id) || moving(agent.control) || failed(agent.control)))
    .map((agent) => <div key={agent.id}>{status(agent)}</div>);
  return {
    menu, orphaned,
    statusOf: (terminal: Terminal) => terminal.agentId ? status(record(terminal.agentId), terminal) : null,
    ownerControls: (terminal: Terminal) => !!scope && !!terminal.agentId && !busy(terminal.agentId) &&
      currentLead(scope, terminal.agentId)?.agent?.control === AgentControl.OWNER,
  };
}
