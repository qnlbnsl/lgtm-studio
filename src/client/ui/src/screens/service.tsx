import { chooseCheckout } from './start-state';
import { AddonsPage } from './addons-page';
import { ExternalChrome } from './browser-tool';
import { Diagnostics, diagnosticsOffered } from './diagnostics';
import { SessionReports } from './session-reports';
import { PortableBackup } from './portable-backup';
import { WorkflowStepper } from './workflows/stepper';
import { ModelsPage } from './model-defaults';
import { FolderPickerDialog } from '../folder-picker';
import { copyText } from '../secure-context';
import { clampTerminalSize, maxTerminalSize, minTerminalSize, normalizeTerminalFontName, terminalFontStack, terminalFontSuggestions } from '../font-preferences';
// The service pages: Machines, Harnesses, Notifications and Service settings,
// plus one project's Settings tab and the Add repository dialog.
import { useState, useEffect, useLayoutEffect, useRef } from 'preact/hooks';
import {
  Icon, cx, update, store, go, swap, href, ago, clock, dayLabel, useNow, useQuery, HOUR, DAY, } from '../lib';
import {
  HARNESSES, PERMISSION_MODES, permissionModesOf, KIND_LABEL, byId, projectOf, agentsOfProject,
  agentStatus, routeForAgent, } from '../data';
import { homeTab } from '../define';
import * as act from '../actions';
import * as server from '../server/sync';
import { AddRunner, offeredName } from './add-runner';
import { ComputerRequests } from './computers';
export { offeredName } from './add-runner';
import { PermissionLevel } from '@lgtm/api/agents';
import { RequestAction, type PermissionRule } from '@lgtm/api/requests';
import { timestampDate } from '@bufbuild/protobuf/wkt';
import { RunMode } from '@lgtm/api/harness_settings';
import { RunnerIsolationKind, RunnerIsolationState, type RunnerIsolation } from '@lgtm/api/runners';
import { GithubAccountKind, GithubMode } from '@lgtm/api/connections';
import { agentChoicesPending, agentLevelPending, permissionSettingsPending, setAgentChoicesOnServer, setPermissionSettingsOnServer } from '../server/agent-actions';
import { agentChoiceMenus, currentMachine, retainedAgent } from '../server/agent-records';
import { agentActionFailure, agentActionUnresolved } from '../server/agent-copy';
import {
  authorizeGitHubApp, connectGitHub as connectAccount, connectionsOffered, disconnectGitHub, githubRepositoryOwner,
  githubWebAddress, githubWindow, listGitHubAccounts, readGitHubConnections, searchGitHub, startGitHubApp, TOKEN_BYTES,
  type GitHubAccountRow, type GitHubConnections, type GitHubRepositoryRow,
} from '../server/connections';
import { LINK_BYTES, repoTracking, setUpRepository, trackRepository, untrackRepository } from '../server/repositories';
import { MainBranch } from './main-branch';
import { currentPermissionSettings, permissionLevel, permissionMode, requestsOffered } from '../server/requests';
import { ruleText } from '../thread';
import {
  addRepository, addedFolderDialog, defaultFolderMachine, folderFailure, folderIntent, folderMachineRemoved, folderNetwork,
  folderRejected, folderRepositoryMissing, inspectFolder, type FolderIntent,
} from '../server/folders';
import { Avatar, Menu, Dialog, registerDialog, Empty, NotConnected, StateWord, SettingHelp } from '../ui';
import { CloneFailureReason, type FolderFacts } from '@lgtm/api/projects';
import { workflowOf } from '../server/work-records';
// The teams of a project, a grant of its leads and the call with a request key, for sprint I of part 9.
import { deleteTeam as deleteServerTeam, teamsOfProject, useTeams } from '../server/work-records';
import { actionOptions, requestKey } from '../server/agent-actions';
import { LeadGrantSchema, LeadGrantSetting, type LeadGrant } from '@lgtm/api/projects';
import type { ComponentChildren, ComponentType, TargetedEvent } from 'preact';
import type { Agent, DialogState, Id, JoiningRunner, Loose, Machine, Ms, Notification, Project, Repo, Route, State } from '../types';
import { t as tx } from '../texts';
import { harnessName, machineHarnessLine, machineHarnesses, rescanHarnesses } from '../harnesses';
import * as settings from '../server/settings';
import * as notify from '../server/notifications';
import { EmailCarrierSchema, NtfyCarrierSchema, QuietHoursSchema, SmtpTls, type EmailCarrier } from '@lgtm/api/notifications';
import { onServer } from '../server/api';
import { terminalsOffered } from '../server/terminals';
import { create } from '@bufbuild/protobuf';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import { StallWatchSchema } from '@lgtm/api/settings';
import * as wf from '../server/workflows';
import { MachineSignInCount, accountStateWord } from '../signins';
import { ofHarness, SIGN_IN_HARNESSES, signInsOffered, usableOn, useSignIns } from '../server/signins';
import { ApprovalRoles, DEFAULT_ROLES, MachineRolesDetail, RunnerFacts, RunnerTools, rolesChosen } from './tests';
import { runsAgents } from '../server/tests';
import { agentFilesOffered } from '../agent-files';

interface ScreenProps { s: State }
interface DialogProps { s: State; d: DialogState }
type Field = TargetedEvent<HTMLInputElement | HTMLSelectElement | HTMLTextAreaElement>;
// `null!` keeps a null the source passes where the attribute types want undefined. Preact 11
// writes title={null} as an empty attribute and leaves title={undefined} out, so the value stays.
// spellcheck="false" is passed as the string the source has. Preact sets it as the property, so
// spellcheck stays on, as it does in the mock.

// ---- small parts ---------------------------------------------------------------
const machineAgents = (s: State, mid: Id): Agent[] => s.agents.filter((a) => projectOf(s, a.project)?.machine === mid && !projectOf(s, a.project)?.archived);
const running = (a: Agent): boolean => ['working', 'waiting', 'starting'].includes(a.state);

const savedTimers = new WeakMap<State, ReturnType<typeof setTimeout>>();
export function markSaved() {
  const workspace = store.state;
  const ui = workspace.ui;
  update((s) => { s.ui.saved = Date.now(); });
  clearTimeout(savedTimers.get(workspace));
  const clear = () => {
    savedTimers.delete(workspace);
    if (store.state === workspace && workspace.ui === ui) update((s) => { s.ui.saved = null; });
  };
  const timer = setTimeout(clear, 1800);
  savedTimers.set(workspace, timer);
}
export function Saved({ s }: ScreenProps) {
  return <span class={cx('svc-saved', s.ui.saved && 'on')} role="status" aria-live="polite">
    {s.ui.saved && <><Icon name="check" size={13} />{tx('service.saved.saved')}</>}
  </span>;
}
interface SwitchProps { on: boolean | null | undefined; onChange: (on: boolean) => unknown; label: string; disabled?: boolean }
export function Switch({ on, onChange, label, disabled }: SwitchProps) {
  return <button type="button" class="switch" role="switch" aria-checked={!!on} title={null!} aria-label={label} disabled={disabled} onClick={() => onChange(!on)} />;
}
interface SegOption { id: string; label: string; icon?: string }
function Seg({ value, options, onChange, label }: { value: string; options: SegOption[]; onChange: (id: string) => unknown; label: string }) {
  return <div class="seg" role="group" aria-label={label}>
    {options.map((o) => <button key={o.id} type="button" aria-pressed={value === o.id} onClick={() => onChange(o.id)}>
    {o.icon && <Icon name={o.icon} size={13} />}
    {o.label}
  </button>)}
  </div>;
}
// A machine's processor and memory warn from 80 percent. An account's limit warns where the server's warning does.
function Meter({ pct, wide, warnAt = 80 }: { pct: number | undefined; wide?: boolean; warnAt?: number }) {
  // A machine whose figure is not known yet shows a dash, as an offline machine does.
  if (typeof pct !== 'number') return <span class="faint">—</span>;
  const tone = pct >= 100 ? 'full' : pct >= warnAt ? 'warn' : null;
  return <span class={cx('svc-meter', wide && 'wide')}>
    <span class="progress" role="img" aria-label={tx('service.meter.pct_percent_used', { pct })}>
      <i class={tone!} style={{ width: Math.min(100, pct) + '%' }} />
    </span>
    <span class={cx('num', tone === 'full' && 'error-text', tone === 'warn' && 'warn-text')}>{pct}%</span>
  </span>;
}
// One setting: its name and a short explanation on the left, the control on the right.
interface RowProps { label: string; hint?: ComponentChildren; children?: ComponentChildren; id?: string; top?: boolean }
function Row({ label, hint, children, id, top }: RowProps) {
  return <div class={cx('svc-row', top && 'top')}>
    <div class="svc-label"><label for={id}>{label}</label>{hint && <small>{hint}</small>}</div>
    <div class="svc-control">{children}</div>
  </div>;
}
export function Section({ title, sub, children, action }: { title: string; sub?: ComponentChildren; children?: ComponentChildren; action?: ComponentChildren }) {
  return <section class="svc-section">
    <div class="section-head">
      <h2>{title}</h2>
      {sub && <span class="faint" style="font-size:var(--text-sm)">{sub}</span>}
      <span class="grow" />
      {action}
    </div>
    {children}
  </section>;
}
const copy = (text: string) => { copyText(text).catch(() => {}); act.toast(tx('service.copy.copied')); };
function Command({ text }: { text: string }) {
  return <div class="svc-cmd">
    <code class="mono">{text}</code>
    <button type="button" class="icon-btn sm" aria-label={tx('service.command.copy_the_command')} data-tip={tx('service.command.copy')} data-tip-side="left" onClick={() => copy(text)}>
      <Icon name="copy" size={13} />
    </button>
  </div>;
}

// ---- machines --------------------------------------------------------------------

const ISOLATION_STATES: Partial<Record<RunnerIsolationState, string>> = {
  [RunnerIsolationState.WORKS]: tx('service.machine_detail.isolation_works'),
  [RunnerIsolationState.MISSING]: tx('service.machine_detail.isolation_missing'),
  [RunnerIsolationState.REFUSED]: tx('service.machine_detail.isolation_refused'),
};
const memoryShare = new Intl.NumberFormat('en', { maximumFractionDigits: 1 });

function MachineIsolationRows({ isolation }: { isolation: RunnerIsolation }) {
  const state = ISOLATION_STATES[isolation.state];
  if (!state) return null;
  const kind = isolation.kind === RunnerIsolationKind.SEATBELT ? tx('service.machine_detail.isolation_seatbelt')
    : isolation.kind === RunnerIsolationKind.BUBBLEWRAP ? tx('service.machine_detail.isolation_bubblewrap') : undefined;
  const implementation = kind && isolation.version && isolation.kind === RunnerIsolationKind.BUBBLEWRAP
    ? tx('service.isolation.version', { kind, version: isolation.version }) : kind;
  const bytes = isolation.limits?.memoryHigh;
  // A probe that names no private network, such as one from before sprint B, shows no row.
  const network = ISOLATION_STATES[isolation.privateNetwork];
  const limit = bytes === undefined ? tx('service.machine_detail.no_limits')
    : bytes >= 1024n ** 3n ? tx('service.machine_detail.memory_gib', { value: memoryShare.format(Number(bytes) / 1024 ** 3) })
    : tx('service.machine_detail.memory_mib', { value: memoryShare.format(Number(bytes) / 1024 ** 2) });
  return <>
    <dt>{tx('service.machine_detail.isolation')}</dt>
    <dd>{implementation ? `${implementation} · ${state}` : state}</dd>
    <dt>{tx('service.machine_detail.limits')}</dt>
    <dd>{limit}</dd>
    {network && <><dt>{tx('service.machine_detail.private_network')}</dt><dd>{network}</dd></>}
  </>;
}

function MachineDetail({ s, m, now }: { s: State; m: Machine; now: Ms }) {
  const scope = server.captureSession();
  const signIns = useSignIns(signInsOffered() ? scope : null).rows;
  const isolation = scope && currentMachine(scope, m.id)?.isolation;
  const ags = machineAgents(s, m.id);
  const linkedAgents = ags;
  const folders = s.repos.flatMap((r) => {
    return (r.folderRecords ?? []).filter((f) => f.runnerId === m.id)
      .map((f) => ({ key: f.id, repo: r, path: f.resolvedPath }));
  });
  const trees = s.projects.filter((p) => p.machine === m.id && !p.archived);
  return <div class="svc-detail">
    {m.status === 'offline' && (Number.isFinite(m.lastSeen)) && <div class="callout warn" style="grid-column:1/-1">
      <Icon name="wifi-off" size={15} />
      <span class="grow">
        {tx('service.machine_detail.name_stopped_answering_at_clock', { name: m.name, clock: clock(m.lastSeen) })}
      </span>
    </div>}
    <div>
      <h3>{tx('service.machine_detail.this_machine')}</h3>
      <dl class="dl">
        <dt>{tx('service.machine_detail.name')}</dt>
        <dd class="svc-full-name">{m.name}</dd>
        <dt>{tx('service.machine_detail.workspace')}</dt>
        <dd class="mono">{m.workspace}</dd>
        <dt>{tx('service.machine_detail.system')}</dt>
        <dd>{<>{tx('service.machine_detail.os_cores_ram_gb', { os: m.os, cores: m.cores, ram: m.ram })}</>}</dd>
        <dt>{tx('service.machine_detail.lgtm_studio')}</dt>
        <dd>
          {m.version}
          {''}
        </dd>
        {!!m.connectedFor && m.status === 'online' && <><dt>{tx('service.machine_detail.connected')}</dt><dd>{ago(now - m.connectedFor!, now)}</dd></>}
        <dt>{tx('service.machine_detail.agent_limit')}</dt>
        <dd>
          {settings.settingsOffered() ? <AgentLimit m={m} /> : <>{tx('service.machine_detail.limit_at_once', { limit: m.slots.limit })}</>}
        </dd>
        {isolation && <MachineIsolationRows isolation={isolation} />}
      </dl>
      <MachineRolesDetail m={m} />
    </div>
    <div>
      {/* A machine without the role "Agents" has no harnesses and takes no repository (stage 2, part 11, rule 5). */}
      {runsAgents(m) && <><h3>{tx('service.machine_detail.harnesses')}</h3>
      <ul class="svc-lines">
        {machineHarnesses(m).map((h) => { const line = machineHarnessLine(m, h, signIns);
        return <li key={h}>
          <Icon name={line.icon} size={14} class={line.tone} />
          <b>{harnessName(h)}</b>
          <span class="muted">{line.text}</span>
          <MachineSignInCount harness={h} machine={m} />
        </li>; })}
      </ul></>}
      <h3 style={runsAgents(m) ? 'margin-top:var(--space-4)' : undefined}>{tx('service.machine_detail.repositories')}</h3>
      <ul class="svc-lines">
        {folders.map(({ key, repo, path }) => <li key={key}>
        <Icon name="folder-git-2" size={14} class="faint" />
        <a class="link mono" href={href('/r/' + repo.id)}>{repo.name}</a>
        <span
          class={cx('mono muted', false)}
          style={{ whiteSpace: 'normal', overflowWrap: 'anywhere', overflow: 'visible', textOverflow: 'clip' }}
          title={path}
        >{path}</span>
      </li>)}
        {folders.length === 0 && <li class="muted">{tx('service.machine_detail.no_repositories')}</li>}
      </ul>
      {runsAgents(m) && <button type="button" class="btn sm" style="margin-top:6px" disabled={m.status !== 'online'} onClick={() => act.openDialog({ type: 'add-repository', machine: m.id })}>
        <Icon name="plus" size={13} />
        {tx('service.machine_detail.add_repository')}
      </button>}
    </div>
    <div>
      <h3>{tx('service.machine_detail.worktrees_and_agents')}</h3>
      {trees.length === 0 && <p class="muted">{tx('service.machine_detail.no_projects')}</p>}
      <ul class="svc-lines">
        {trees.map((p) => { const pa = agentsOfProject(s, p.id); const n = pa.filter(running).length;
        return <li key={p.id}>
          <Icon name="git-branch" size={14} class="faint" />
          <a class="link truncate" href={href(`/p/${p.id}/${homeTab()}`)} title={p.branch}>{p.name}</a>
          <span class="grow" />
          <span class="muted" style="white-space:nowrap">
            {tx('service.machine_detail.n_of_pa_running', { n, pa: pa.length })}
          </span>
        </li>; })}
      </ul>
      {linkedAgents.length > 0 && <ul class="svc-agents">
        {linkedAgents.map((a) => { const st = agentStatus(s, a);
        return <li key={a.id}>
          <a class="row" href={href(routeForAgent(s, a))}>
            <Avatar agent={a} s={s} size="sm" />
            <b>{a.name}</b>
            <span class="muted truncate">{projectOf(s, a.project).name}</span>
          </a>
          <span class="truncate" style="font-size:var(--text-sm)"><StateWord status={st} /></span>
        </li>; })}
      </ul>}
    </div>
  </div>;
}
const MAX_AGENT_LIMIT = 8192;

// Clearing the owner's override restores the machine's own limit.
function AgentLimit({ m }: { m: Machine }) {
  const [draft, setDraft] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [scope] = useState(server.captureSession);
  const send = async (limit: number) => {
    if (busy || !scope?.isCurrent()) return;
    setBusy(true);
    try {
      await settings.setAgentLimit(m.id, limit);
      if (scope.isCurrent()) act.toast(limit ? tx('settings.machine.limit_set', { name: m.name, count: limit }) : tx('settings.machine.limit_cleared', { name: m.name }));
    } catch (e) {
      if (scope.isCurrent()) act.toast(settings.failure(e), 'error');
    } finally {
      if (scope.isCurrent()) { setBusy(false); setDraft(null); }
    }
  };
  const commit = (text: string) => {
    const limit = Number(text);
    if (!Number.isInteger(limit) || limit < 1 || limit > MAX_AGENT_LIMIT || limit === m.slots.limit) { setDraft(null); return; }
    void send(limit);
  };
  return <span class="row" style="gap:6px;flex-wrap:wrap;min-width:0" aria-busy={busy}>
    <input id={'lim-' + m.id} class="input num-field" type="number" inputmode="numeric" min={1} max={MAX_AGENT_LIMIT} disabled={busy}
      aria-label={tx('settings.machine.limit_of', { name: m.name })} value={draft ?? String(m.slots.limit)}
      onInput={(e) => setDraft(e.currentTarget.value)} onChange={(e) => commit(e.currentTarget.value)}
      onKeyDown={(e) => { if (e.key === 'Escape') setDraft(null); }} />
    <span class="muted">{tx('settings.machine.at_once')}</span>
    <button type="button" class="btn sm ghost" disabled={busy} onClick={() => void send(0)}>{tx('settings.machine.use_own_limit')}</button>
  </span>;
}
/** Shows why the server refused a change. */
const said = (e: unknown) => act.toast(server.reason(e), 'error');
export function machineAction(scope: server.SessionScope | null, call: (scope: server.SessionScope) => Promise<void>, done?: () => void): void {
  if (!scope?.isCurrent()) return;
  void call(scope).then(() => { if (scope.isCurrent()) done?.(); }, (e) => { if (scope.isCurrent()) said(e); });
}
export function Machines({ s }: ScreenProps) {
  const now = useNow(10_000);
  const online = s.machines.filter((m) => m.status === 'online').length;
  const remove = (m: Pick<Machine, 'id' | 'name'>) => {

    const scope = server.captureSession();
    const facts = tx('service.machines.name_is_disconnected_and_forgotten_its', { name: m.name });
    const body = tx('service.machines.facts_agents_on_this_machine_end', { facts });
    act.confirm({ title: tx('service.machines.remove_name', { name: m.name }), body, action: tx('service.machines.remove_machine'),
      lost: [],
      onConfirm: () => machineAction(scope, (scope) => server.removeRunner(scope, m.id), () => {
        act.toast(tx('service.machines.removed_name', { name: m.name })); }) }); };
  const rename = (m: Machine) => {
    const scope = server.captureSession();
    act.openDialog({ type: 'rename', title: tx('service.machines.rename_name', { name: m.name }), value: m.name, taken: s.machines.map((x) => x.name),
      onRename: (name: string) => machineAction(scope, (scope) => server.renameRunner(scope, m.id, name), () => act.toast(tx('service.machines.machine_renamed'))) });
  };
  return <div class="view-body">
    <div class="page">
      <div class="page-head">
        <h1 class="page-title">{tx('service.machines.machines')}</h1>
        <span class="sub">{<>{tx('service.machines.online_of_machines_online', { online, machines: s.machines.length })}</>}</span>
        <span class="grow" />
        <button type="button" class="btn primary" onClick={() => act.openDialog({ type: 'pair-machine' })}>
          <Icon name="plus" size={14} />
          {tx('service.machines.add_machine')}
        </button>
      </div>
      {s.joining.length > 0 && <WaitingMachines s={s} />}
      <ComputerRequests s={s} />
      <div class="table-wrap svc-machine-list" data-main aria-busy={false}>
        <table class="table svc-machines">
          <thead>
            <tr>
              <th>{tx('service.machines.machine')}</th>
              <th class="c-mid">{tx('service.machines.role')}</th>
              <th>{tx('service.machines.status')}</th>
              <th class="c-wide">{tx('service.machines.address')}</th>
              <th class="c-wide">{tx('service.machines.harnesses')}</th>
              <th>{tx('service.machines.agents')}</th>
              <th class="c-mid">{tx('service.machines.cpu')}</th>
              <th class="c-mid">{tx('service.machines.memory')}</th>
              <th class="c-mid">{tx('service.machines.last_seen')}</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {s.machines.filter((m) => true).map((m) => { const k = 'machine:' + m.id; const open = !!s.expanded[k]; const off = m.status === 'offline';
        const n = m.slots.used;
        const full = n >= m.slots.limit;
        const removalBlocked = m.role === 'master';
        let lastSeen = '';
        if (Number.isFinite(m.lastSeen)) {
          const age = ago(m.lastSeen, now);
          lastSeen = age === 'now' ? tx('service.machines.now') : tx('service.machines.last_seen_ago', { age });
        }
        return <>
          <tr key={m.id} class={cx('click', off && 's-warn', off && 'off')} aria-expanded={open} onClick={() => act.toggleExpanded(k)}>
            <td class="state-cell">
              <span class="svc-name">
                <button type="button" class={cx('svc-twist', open && 'open')} aria-expanded={open} aria-label={open ? tx('service.machines.hide_details_for_name', { name: m.name }) : tx('service.machines.show_details_for_name', { name: m.name })} onClick={(e) => { e.stopPropagation(); act.toggleExpanded(k); }}>
                  <Icon name="chevron-right" size={13} />
                </button>
                <Icon name="server" size={14} class="faint" />
                <b class="truncate" title={m.name}>{m.name}</b>
                {(m.here || m.id === s.computer?.runnerId) && <span class="badge outline not-phone">{tx('service.machines.this_computer')}</span>}
              </span>
              <RunnerFacts m={m} />
            </td>
            <td class="muted c-mid">{m.role === 'master' ? tx('service.machines.master') : tx('service.machines.worker')}</td>
            <td>
              <span class="row" style="gap:6px">
              <i class={cx('dot', off ? 'waiting' : m.status === 'pairing' ? 'starting' : 'working')} />
              <span class={cx(off && 'warn-text')} style={off ? 'font-weight:var(--weight-medium)' : ''}>
                {off ? tx('service.machines.offline') : m.status === 'pairing' ? tx('service.machines.pairing') : tx('service.machines.online')}
              </span>
            </span>
            </td>
            <td class="mono muted c-wide">{m.address}</td>
            <td class="c-wide">
              <RunnerTools m={m} />
              {!runsAgents(m) ? null : machineHarnesses(m).map((h) => <span key={h} class="tag" style="margin-right:4px">{harnessName(h)}</span>)}
            </td>
            <td class="num" style="text-align:left">
              {/* A machine without the role "Agents" runs no agent. */}
              {!runsAgents(m) ? <span class="faint">—</span> : <>
              <span class={cx(full && 'warn-text')}>{n}</span>
              <span class="muted">{(" " + tx('service.machines.of_limit', { limit: m.slots.limit }))}</span>
              </>}
            </td>
            <td class="c-mid">{off || m.status === 'pairing' ? <span class="faint">—</span> : <Meter pct={m.cpu} />}</td>
            <td class="c-mid">{off || m.status === 'pairing' ? <span class="faint">—</span> : <Meter pct={m.mem} />}</td>
            <td class={cx('c-mid', off ? 'warn-text' : 'muted')}>{lastSeen}</td>
            <td class="svc-acts" onClick={(e) => e.stopPropagation()}>
              <Menu class="icon-btn sm" label={tx('service.machines.actions_for_name', { name: m.name })} align="end" width={230} trigger={<Icon name="ellipsis" size={15} />} items={[
                { label: tx('service.machines.rename'), icon: 'pencil', onSelect: () => rename(m) },
                { label: tx('service.machines.scan_harnesses_again'), icon: 'scan-search', disabled: off || false, why: off ? tx('service.machines.name_is_offline', { name: m.name }) : null,
                  onSelect: () => rescanHarnesses(m) },
                runsAgents(m) && { label: tx('service.machines.add_repository'), icon: 'folder-git-2', disabled: off, why: off ? tx('service.machines.name_is_offline', { name: m.name }) : null, onSelect: () => act.openDialog({ type: 'add-repository', machine: m.id }) },
                { sep: true },
                { label: tx('service.machines.remove_machine'), icon: 'trash-2', danger: true, disabled: removalBlocked, why: removalBlocked ? tx('service.machines.the_master_runs_the_service_and') : null, onSelect: () => remove(m) },
              ].filter(Boolean)} />
            </td>
          </tr>
          {open && <tr key={m.id + '-d'} class="svc-detail-row"><td colspan={10}><MachineDetail s={s} m={m} now={now} /></td></tr>}
        </>; })}
          </tbody>
        </table>
      </div>
    </div>
  </div>;
}

// Every machine that waits for approval, whatever made its token: the installer's token is not the dialog's.
/** The machines that wait for approval, each with its name, its roles, Approve and Remove. */
export function WaitingMachines({ s, joining = s.joining }: ScreenProps & { joining?: JoiningRunner[] }) {
  return <section class="svc-section" aria-labelledby="waiting-machines" style="max-width:none">
    <div class="section-head"><h2 id="waiting-machines">{tx('service.machines.waiting_for_approval')}</h2></div>
    <ul style="display:grid;gap:6px;padding-top:6px">
      {joining.map((j) => <WaitingMachine key={j.id} s={s} j={j} />)}
    </ul>
  </section>;
}

function WaitingMachine({ s, j }: ScreenProps & { j: JoiningRunner }) {
  const [typed, setTyped] = useState<string | null>(null); const [busy, setBusy] = useState(false);
  const [roles, setRoles] = useState(DEFAULT_ROLES);
  const name = (typed ?? offeredName(j.host)).trim();
  const taken = s.machines.some((m) => m.name.toLowerCase() === name.toLowerCase());
  const facts = [j.address, j.os, j.cores ? tx('service.pair_machine.cores', { cores: j.cores }) : '', j.ram ? tx('service.pair_machine.memory', { ram: j.ram }) : ''].filter(Boolean).join(' · ');
  const approve = () => {
    const scope = server.captureSession();
    if (!name || taken || busy || !rolesChosen(roles) || !scope?.isCurrent()) return;
    setBusy(true);
    void server.approveRunner(scope, j.id, name, roles).then(() => {
      if (!scope.isCurrent()) return;
      update((st) => { st.expanded['machine:' + j.id] = true; });
      act.toast(tx('service.machines.name_is_approved', { name }));
    }, (e) => { if (scope.isCurrent()) { setBusy(false); said(e); } });
  };
  const remove = () => {
    const scope = server.captureSession();
    act.confirm({ title: tx('service.machines.remove_name', { name: j.host }), body: tx('service.machines.name_is_forgotten_it_joins_again', { name: j.host }), action: tx('service.machines.remove_machine'), lost: [],
      onConfirm: () => machineAction(scope, (scope) => server.removeRunner(scope, j.id), () => act.toast(tx('service.machines.removed_name', { name: j.host }))) });
  };
  return <li class="svc-found" style="flex-wrap:wrap">
    <Icon name="server" size={16} />
    <div class="grow" style="min-width:160px">
      <b>{j.host}</b>
      {facts && <div class="mono muted" style="font-size:var(--text-sm)">{facts}</div>}
      {taken && <div class="warn-text" style="font-size:var(--text-sm)">{tx('service.pair_machine.a_machine_already_has_that_name')}</div>}
    </div>
    <form class="row" style="gap:6px;flex-wrap:wrap" onSubmit={(e) => { e.preventDefault(); approve(); }}>
      <input class="input" style="width:12em;max-width:100%" aria-label={tx('service.machines.name_for_host', { host: j.host })} value={typed ?? offeredName(j.host)} onInput={(e) => setTyped(e.currentTarget.value)} />
      <ApprovalRoles value={roles} onChange={setRoles} />
      <button type="submit" class="btn primary" disabled={!name || taken || busy || !rolesChosen(roles)}>
        {name ? tx('service.machines.approve_as_name', { name }) : tx('service.machines.approve_machine')}
      </button>
      <button type="button" class="btn" aria-label={tx('service.machines.remove_name_button', { name: j.host })} onClick={remove}>{tx('service.machines.remove')}</button>
    </form>
  </li>;
}

registerDialog('pair-machine', AddRunner);

// ---- add repository ------------------------------------------------------------
function AddRepository({ s, d }: DialogProps) {
  // DialogHost keeps the component mounted when one dialog replaces another of the same type.
  const activation = useRef({ dialog: d, key: 0 });
  if (activation.current.dialog !== d) activation.current = { dialog: d, key: activation.current.key + 1 };
  return <WatchedAddRepository key={activation.current.key} s={s} d={d} />;
}

type FolderInspection = { controller: AbortController; timer: ReturnType<typeof setTimeout>; facts?: FolderFacts };
type FolderSave = { intent: FolderIntent; firstWall: number; firstElapsed: number };
type SavedFolder = { repositoryId: string; folderId: string; receivedAt: number };
type AddProgress =
  | { phase: 'sending'; save: FolderSave; controller: AbortController }
  | { phase: 'replay'; save: FolderSave }
  | { phase: 'joining'; save: FolderSave; saved: SavedFolder; startedAt: number }
  | { phase: 'recheck'; save: FolderSave; saved: SavedFolder };

const addReplayWindow = 23 * HOUR;
const repositoryRefreshDelay = 2000;
const repositoryJoinDeadline = 6000;

function WatchedAddRepository({ s, d }: DialogProps) {
  const [scope] = useState(server.captureSession);
  const known = d.repo === undefined ? null : byId(s.repos, d.repo);
  // A machine without the role "Agents" is never offered for a repository (stage 2, part 11, rule 5).
  const agentMachines = s.machines.filter(runsAgents);
  const [input, setInput] = useState(() => {
    const runnerId = defaultFolderMachine(agentMachines, d.machine);
    const machine = byId(s.machines, runnerId);
    return { runnerId, path: machine?.workspace && known ? `${machine.workspace}/${known.name}` : '' };
  });
  const { runnerId, path } = input;
  const [browsing, setBrowsing] = useState(false);
  const m = byId(s.machines, runnerId);
  const online = m?.status === 'online';
  const valid = path.startsWith('/') || path === '~' || path.startsWith('~/');
  const [facts, setFacts] = useState<FolderFacts | null>(null);
  const [checking, setChecking] = useState(false);
  const [feedback, setFeedback] = useState('');
  const [removedRunner, setRemovedRunner] = useState('');
  const inspection = useRef<FolderInspection | null>(null);
  const addProgress = useRef<AddProgress | null>(null);
  const [progress, renderProgress] = useState<AddProgress | null>(null);

  const isCurrent = () => !!scope?.isCurrent() && store.state.dialog === d;
  const registered = (id: string) => byId(store.state.machines, id);
  const setProgress = (next: AddProgress | null) => {
    const previous = addProgress.current;
    addProgress.current = next;
    if (previous?.phase === 'sending') previous.controller.abort();
    renderProgress(next);
  };
  const cancelInspection = () => {
    const previous = inspection.current;
    inspection.current = null;
    if (previous) {
      clearTimeout(previous.timer);
      previous.controller.abort();
    }
  };
  const clearInspection = () => {
    cancelInspection();
    setFacts(null);
    setChecking(false);
  };
  const edit = (next: typeof input) => {
    if (!isCurrent() || (next.runnerId === runnerId && next.path === path)) return;
    clearInspection();
    setProgress(null);
    setFeedback('');
    setRemovedRunner('');
    setInput(next);
  };
  const settleRemoval = (id: string) => {
    setProgress(null);
    clearInspection();
    setRemovedRunner(id);
    setFeedback(folderMachineRemoved);
  };
  const close = () => {
    if (!isCurrent()) return;
    clearInspection();
    setProgress(null);
    if (d.back) act.openDialog(d.back); else act.closeDialog();
  };

  useLayoutEffect(() => () => {
    cancelInspection();
    if (addProgress.current?.phase === 'sending') addProgress.current.controller.abort();
  }, []);

  useLayoutEffect(() => {
    if (m || !isCurrent()) return;
    if (runnerId && addProgress.current) settleRemoval(runnerId);
    else if (runnerId) {
      clearInspection();
      if (!removedRunner) setFeedback('');
    }
    const fallback = defaultFolderMachine(agentMachines, d.machine);
    if (fallback !== runnerId) setInput({ runnerId: fallback, path });
  });

  useLayoutEffect(() => {
    if (!scope || !isCurrent() || !online || !valid || inspection.current || removedRunner === runnerId) return;
    const intent = folderIntent({ procedure: 'inspect', runnerId, path });
    const controller = new AbortController();
    const current = () => !controller.signal.aborted && isCurrent() && !!registered(intent.runnerId);
    setChecking(true);
    const timer = setTimeout(async () => {
      if (!current()) return;
      if (registered(intent.runnerId)?.status !== 'online') {
        cancelInspection();
        setChecking(false);
        return;
      }
      for (let attempt = 0; current(); attempt++) {
        try {
          const reply = await inspectFolder(intent, {
            client: scope.clients.projects, isCurrent: current,
            signal: AbortSignal.any([controller.signal, scope.signal]),
          });
          if (!reply || !current()) return;
          if (reply.facts) {
            started.facts = reply.facts;
            setFacts(reply.facts);
          }
          else if (!removedRunner) setFeedback(folderRejected);
        } catch (error) {
          if (!current() || server.expireSession(scope, error)) return;
          const failure = folderFailure(error);
          if (attempt === 0 && failure.retry) continue;
          if (!removedRunner) setFeedback(failure.text);
        }
        setChecking(false);
        return;
      }
    }, 700);
    const started: FolderInspection = { controller, timer };
    inspection.current = started;
  }, [input, online]);

  const reconcile = (join: Extract<AddProgress, { phase: 'joining' }>) => {
    if (!isCurrent() || addProgress.current !== join) return;
    const { save, saved, startedAt } = join;
    const machine = registered(save.intent.runnerId);
    if (!machine) return settleRemoval(save.intent.runnerId);
    if (performance.now() - startedAt >= repositoryJoinDeadline) {
      setProgress({ phase: 'recheck', save, saved });
      setFeedback(folderNetwork);
      return;
    }
    const snapshot = server.currentRepositorySnapshot();
    if (!snapshot) return;
    const repo = byId(snapshot.repos, saved.repositoryId);
    if (repo?.folderRecords?.some((folder) => folder.id === saved.folderId && folder.runnerId === machine.id)) {
      setProgress(null);
      // The machine that was just added is the checkout the repository page works on.
      chooseCheckout(repo.id, machine.id);
      update((st) => {
        st.expanded['repo:' + repo.id] = true;
        st.dialog = addedFolderDialog({ repo: repo.id, machine: machine.id, back: d.back });
      });
      act.toast(tx('service.watched_add_repository.added_name_on_name_2', { name: repo.name, name_2: machine.name }));
    } else if (snapshot.openedAt > saved.receivedAt) {
      setProgress(null);
      clearInspection();
      setFeedback(repo ? folderRejected : folderRepositoryMissing);
    }
  };

  useLayoutEffect(() => {
    if (progress?.phase === 'joining') reconcile(progress);
  });
  useLayoutEffect(() => {
    if (progress?.phase !== 'joining' || addProgress.current !== progress) return;
    const elapsed = performance.now() - progress.startedAt;
    const refresh = setTimeout(() => {
      reconcile(progress);
      if (isCurrent() && addProgress.current === progress) server.refreshRepositories();
    }, Math.max(0, Math.ceil(repositoryRefreshDelay - elapsed)));
    const deadline = setTimeout(() => reconcile(progress), Math.max(0, Math.ceil(repositoryJoinDeadline - elapsed)));
    return () => { clearTimeout(refresh); clearTimeout(deadline); };
  }, [progress]);

  const checkWatch = (save: FolderSave, saved: SavedFolder) => {
    const join = { phase: 'joining', save, saved, startedAt: performance.now() } as const;
    setProgress(join);
    reconcile(join);
  };
  const add = async () => {
    if (!scope || !isCurrent() || !registered(runnerId)) return;
    const previous = addProgress.current;
    if (previous?.phase === 'sending' || previous?.phase === 'joining') return;
    if (!previous && (!inspection.current?.facts || registered(runnerId)?.status !== 'online')) return;
    setFeedback('');
    if (previous?.phase === 'recheck') return checkWatch(previous.save, previous.saved);
    if (previous?.phase === 'replay' && Math.max(
      Date.now() - previous.save.firstWall, performance.now() - previous.save.firstElapsed,
    ) >= addReplayWindow) {
      setProgress(null);
      clearInspection();
      setInput({ runnerId, path });
      return;
    }
    setRemovedRunner('');
    const save = previous?.save ?? {
      intent: folderIntent({ procedure: 'add', runnerId, path, repositoryId: d.repo }),
      firstWall: Date.now(), firstElapsed: performance.now(),
    };
    const controller = new AbortController();
    const sending = { phase: 'sending', save, controller } as const;
    setProgress(sending);
    const current = () => isCurrent() && addProgress.current === sending && !!registered(save.intent.runnerId);
    try {
      const reply = await addRepository(save.intent, {
        client: scope.clients.projects, isCurrent: current,
        signal: AbortSignal.any([controller.signal, scope.signal]),
      });
      if (!reply || !current()) return;
      if (!reply.repository?.id || !reply.folder?.id || reply.folder.runnerId !== save.intent.runnerId) {
        setProgress({ phase: 'replay', save });
        setFeedback(folderRejected);
        return;
      }
      checkWatch(save, { repositoryId: reply.repository.id, folderId: reply.folder.id, receivedAt: performance.now() });
    } catch (error) {
      if (!current() || server.expireSession(scope, error)) return;
      const failure = folderFailure(error);
      if (failure.text === folderMachineRemoved) return settleRemoval(save.intent.runnerId);
      setProgress(failure.retry ? { phase: 'replay', save } : null);
      setFeedback(failure.text);
    }
  };

  const busy = progress?.phase === 'sending' || progress?.phase === 'joining';
  // The real agent workspace states outcomes only, so it leaves out the sentence that asks for a folder.
  const why = feedback || (m && !online ? tx('service.watched_add_repository.name_is_offline', { name: m.name }) : m && !valid ? ('')
    : checking ? tx('service.watched_add_repository.looking_at_the_folder') : '');
  const canAdd = !!m && !busy && (!!progress || (online && !!facts));
  const pendingFact = <span class="faint">{checking ? tx('service.watched_add_repository.detecting') : '—'}</span>;
  return <Dialog title={known ? tx('service.watched_add_repository.add_name_to_a_machine', { name: known.name }) : tx('service.watched_add_repository.add_repository')} onClose={close} onSubmit={add} foot={<>
      {!known && !d.back && <button type="button" class="btn ghost" style="margin-right:auto" onClick={() => act.openDialog({ type: 'track-repository' })}>
        <Icon name="link" size={14} />{tx('repositories.tracking.track_by_link')}
      </button>}
      {why && <span class="why" style="overflow-wrap:anywhere">{why}</span>}
      <button type="button" class="btn" onClick={close}>{d.back ? tx('service.watched_add_repository.back') : tx('service.watched_add_repository.cancel')}</button>
      <button type="submit" class="btn primary" disabled={!canAdd} aria-busy={busy}>{busy ? tx('service.watched_add_repository.adding') : tx('service.watched_add_repository.add_repository')}</button>
    </>}>
    <div class="field">
      <label for="ar-machine">{tx('service.watched_add_repository.machine')}</label>
      <select id="ar-machine" class="select" value={runnerId} onChange={(e) => edit({ runnerId: e.currentTarget.value, path })}>
        {!m && <option value="" />}
        {agentMachines.map((x) => <option key={x.id} value={x.id} disabled={x.status !== 'online'}>
          {x.name}
          {x.status !== 'online' ? (" " + tx('service.watched_add_repository.offline')) : x.here ? (" " + tx('service.watched_add_repository.this_computer')) : ''}
        </option>)}
      </select>
    </div>
    <div class="field">
      <label for="ar-path">{m ? tx('service.watched_add_repository.folder_on_name', { name: m.name }) : tx('service.watched_add_repository.folder')}</label>
      <input id="ar-path" class="input mono" value={path} onInput={(e) => edit({ runnerId, path: e.currentTarget.value })}
        placeholder={m ? tx('service.watched_add_repository.workspace_my_repository', { workspace: m.workspace }) : undefined} autofocus spellcheck={false} />
    </div>
    <button type="button" class="btn" onClick={() => setBrowsing(true)}>{tx('folder_picker.browse')}</button>
    {browsing && <FolderPickerDialog title={tx('folder_picker.browse')} machine={m} scope={scope} initialPath={path || m?.workspace}
      onPick={(path) => { edit({ runnerId, path }); return ''; }} onClose={() => setBrowsing(false)} />}
    <dl class="dl svc-detected">
      <dt>{tx('service.watched_add_repository.base_branch')}</dt>
      <dd class="mono" style="overflow-wrap:anywhere">{facts ? facts.mainBranch || '—' : pendingFact}</dd>
      <dt>{tx('service.watched_add_repository.commit')}</dt>
      <dd class="mono" title={facts?.currentCommit}>{facts ? facts.currentCommit?.slice(0, 7) || '—' : pendingFact}</dd>
      <dt>{tx('service.watched_add_repository.remote')}</dt>
      <dd class="mono" style="overflow-wrap:anywhere">{facts ? facts.remoteOmitted ? '—' : facts.remote ?? tx('service.watched_add_repository.no_remote') : pendingFact}</dd>
      <dt>{tx('service.watched_add_repository.status')}</dt>
      <dd>{facts ? facts.clean
        ? <span class="row success-text"><Icon name="circle-check" size={14} />{tx('service.watched_add_repository.a_git_repository_with_a_clean')}</span>
        : tx('service.watched_add_repository.this_git_repository_has_uncommitted_changes')
        : <span class="faint">—</span>}</dd>
    </dl>
  </Dialog>;
}

registerDialog('add-repository', AddRepository);

// ---- a repository the server tracks -------------------------------------------------
// The dialog has one field, after the "New project" page of Vercel: it searches the repositories
// of the connected accounts, and a pasted link becomes the first row of the list.
function TrackRepository({ s, d }: DialogProps) {
  return <RealTrackRepository s={s} d={d} />;
}
registerDialog('track-repository', TrackRepository);
/** The page of a repository that is on no machine yet. */
export function RepoSetup({ s, repo: r }: { s: State; repo: Loose & { id: Id; name: string; remote?: string | null } }) {
  return <RealRepoSetup s={s} repo={r as Repo} />;
}

// ---- tracking and set-up on a server (stage 1, part 5) ------------------------------
// The server tracks a repository by its HTTPS or SSH link, and checks the link itself. A repository of a connected
// GitHub account is tracked by its SSH link. "Set up" clones a tracked repository on one machine, and the server starts
// its repository agent there once the clone is whole.
const githubSearchDelay = 300;
const since = (ts: number, now: number): string => { const a = ago(ts, now); return a === 'now' ? a : tx('service.track_repository.ago', { ago: a }); };
const actionText = (e: unknown): string => agentActionUnresolved(e) ? agentActionFailure(e) : server.reason(e);
const sameRemote = (a: string | null | undefined, b: string) => !!a && a.toLowerCase() === b.toLowerCase();

interface GitHubFound { query: string; login: string; repositories: GitHubRepositoryRow[]; next?: string }
function RealTrackRepository({ s, d }: DialogProps) {
  const [scope] = useState(server.captureSession);
  const github = connectionsOffered();
  const [q, setQ] = useState('');
  const [accounts, setAccounts] = useState<GitHubAccountRow[] | null>(null);
  const [pick, setPick] = useState('');
  const [found, setFound] = useState<GitHubFound | null>(null);
  const [searching, setSearching] = useState(false);
  const [more, setMore] = useState<AbortController | null>(null);
  const [listError, setListError] = useState('');
  const [sending, setSending] = useState<string | null>(null);
  const [feedback, setFeedback] = useState('');
  const isCurrent = () => !!scope?.isCurrent() && store.state.dialog === d;
  const text = q.trim(); const looksLikeLink = /[:/@]/.test(text); const word = looksLikeLink ? '' : text;
  // One account is the chosen one. Several are searched together until the owner chooses one.
  const login = accounts?.length === 1 ? accounts[0]!.login : pick && accounts?.some((a) => a.login === pick) ? pick : '';
  const now = Date.now();

  useEffect(() => {
    if (!scope || !github) return;
    const controller = new AbortController();
    listGitHubAccounts(scope, controller.signal).then((list) => { if (!controller.signal.aborted) setAccounts(list); }, (e) => {
      if (!controller.signal.aborted && !server.expireSession(scope, e)) setListError(server.reason(e));
    });
    return () => controller.abort();
  }, []);
  useEffect(() => {
    if (!scope || !accounts?.length || looksLikeLink) return;
    const controller = new AbortController();
    setSearching(true); setListError('');
    const timer = setTimeout(() => {
      searchGitHub(scope, { query: word, ...(login && { login }) }, controller.signal).then((page) => {
        if (controller.signal.aborted) return;
        setFound({ query: word, login, ...page }); setSearching(false);
      }, (e) => {
        if (controller.signal.aborted) return;
        setSearching(false);
        if (!server.expireSession(scope, e)) setListError(server.reason(e));
      });
    }, githubSearchDelay);
    return () => { clearTimeout(timer); controller.abort(); };
  }, [accounts, word, login, looksLikeLink]);
  useEffect(() => () => more?.abort(), [more]);

  const loadMore = () => {
    if (!scope || !found?.next || more) return;
    const controller = new AbortController(); const shown = found;
    setMore(controller);
    searchGitHub(scope, { query: shown.query, ...(shown.login && { login: shown.login }), pageToken: shown.next! }, controller.signal).then((page) => {
      if (controller.signal.aborted) return;
      setFound((now) => now === shown ? { ...shown, repositories: [...shown.repositories, ...page.repositories], next: page.next } : now);
      setMore(null);
    }, (e) => {
      if (controller.signal.aborted) return;
      setMore(null);
      if (!server.expireSession(scope, e)) setListError(server.reason(e));
    });
  };
  const track = async (link: string) => {
    if (!scope || !isCurrent() || sending) return;
    setSending(link); setFeedback('');
    try {
      const repository = await trackRepository(scope, link);
      if (!isCurrent()) return;
      setSending(null);
      if (!repository?.id) return;
      act.closeDialog(); go('/r/' + repository.id);
    } catch (e) {
      if (!isCurrent() || server.expireSession(scope, e)) return;
      setSending(null);
      setFeedback(actionText(e));
    }
  };
  const knownOf = (r: GitHubRepositoryRow) => (r.repositoryId && byId(s.repos, r.repositoryId)) ||
    s.repos.find((x) => sameRemote(x.remote, r.httpsLink.replace(/^https:\/\//, '').replace(/\.git$/, '')));
  const list = found && found.query === word && found.login === login ? found.repositories : [];
  const settled = !!found && found.query === word && found.login === login && !searching;

  return <Dialog title={tx('service.track_repository.add_a_repository')} size="track" onClose={act.closeDialog}
    onSubmit={() => { if (looksLikeLink) void track(text); }} foot={<>
      {github && <a class="btn ghost" style="margin-right:auto" href={href('/settings?section=connections')} onClick={act.closeDialog}><Icon name="settings" size={14} />{tx('service.track_repository.connections')}</a>}
      <button type="button" class="btn ghost" style={github ? undefined : 'margin-right:auto'} onClick={() => act.openDialog({ type: 'add-repository' })}>{tx('service.track_repository.use_a_folder_on_a_machine')}</button>
      <button type="button" class="btn" onClick={act.closeDialog}>{tx('service.track_repository.close')}</button>
    </>}>
    <div class="tr-find">
      <Icon name="search" size={15} class="faint" />
      <input id="tr-link" class="input" autocomplete="off" spellcheck={false} maxLength={LINK_BYTES}
        aria-label={tx('service.track_repository.search_the_repositories_or_paste_an')} placeholder={tx('service.track_repository.search_or_paste_an_https_or')}
        value={q} onInput={(e) => { setQ(e.currentTarget.value); setFeedback(''); }} aria-invalid={!!feedback} aria-describedby={feedback ? 'tr-link-err' : undefined} />
    </div>
    {feedback && <span class="error" id="tr-link-err" role="alert" style="overflow-wrap:anywhere">{feedback}</span>}
    {looksLikeLink && <ul class="tr-list">
      <li>
        <Icon name="link" size={14} class="faint" />
        <span class="mono truncate">{text}</span>
        <span />
        <button type="submit" class="btn sm primary" disabled={!!sending} aria-busy={sending === text}>
          {sending === text ? tx('repositories.tracking.tracking') : tx('repositories.tracking.track')}
        </button>
      </li>
    </ul>}
    {!looksLikeLink && github && accounts?.length === 0 && <div class="tr-off">
      <Icon name="folder-git-2" size={20} class="faint" />
      <strong>{tx('service.track_repository.github_is_not_connected')}</strong>
      <a class="btn primary" href={href('/settings?section=connections')} onClick={act.closeDialog}>{tx('service.track_repository.connect_github')}</a>
    </div>}
    {listError && <span class="error" role="alert" style="overflow-wrap:anywhere">{listError}</span>}
    {!looksLikeLink && !!accounts?.length && <>
      <div class="tr-accounts">
        <div class="seg" role="group" aria-label={tx('service.track_repository.github_account')}>
          {accounts.length > 1 && <button type="button" aria-pressed={!login} onClick={() => setPick('')}>{tx('repositories.tracking.all_accounts')}</button>}
          {accounts.map((a) => <button type="button" key={a.login} aria-pressed={a.login === login} onClick={() => setPick(a.login)}>{a.login}</button>)}
        </div>
        <span class="grow" />
        <span class="muted num" role="status">{searching ? tx('repositories.tracking.searching') : settled ? tx('service.track_repository.count_repositories', { count: list.length }) : ''}</span>
      </div>
      <ul class="tr-list" data-main aria-busy={searching}>
        {settled && list.length === 0 && <li class="muted" data-empty>{tx('service.track_repository.no_repository_matches')}</li>}
        {list.map((r) => { const known = knownOf(r);
          return <li key={r.login + '/' + r.fullName} title={[r.httpsLink, r.sshLink].join('\n')}>
            <Icon name={r.private ? 'lock' : 'folder-git-2'} size={14} class="faint" aria-label={r.private ? tx('service.track_repository.private') : tx('service.track_repository.public')} />
            <span class="truncate"><span class="mono">{r.fullName}</span>{r.description && <span class="muted">{' · ' + r.description}</span>}</span>
            <span class="muted num">{[r.defaultBranch, r.pushedAt ? since(r.pushedAt, now) : ''].filter(Boolean).join(' · ')}</span>
            {known ? <a class="link tr-added" href={href('/r/' + known.id)} onClick={act.closeDialog}>{tx('service.track_repository.open')}</a>
              : <button type="button" class="btn sm" aria-label={tx('service.track_repository.add_name', { name: r.fullName })} disabled={!!sending}
                aria-busy={sending === r.sshLink} onClick={() => void track(r.sshLink)}>{tx('service.track_repository.add')}</button>}
          </li>; })}
        {settled && found?.next && <li><span /><button type="button" class="btn sm ghost" disabled={!!more} aria-busy={!!more} onClick={loadMore}>{tx('repositories.tracking.more')}</button></li>}
      </ul>
    </>}
  </Dialog>;
}

/** The sentence of a failed clone. */
export function cloneFailure(reason: CloneFailureReason, name: string, machine: string): string {
  switch (reason) {
    case CloneFailureReason.NAME_EXISTS: return tx('repositories.tracking.clone_name_exists', { name, machine });
    case CloneFailureReason.PATH_NOT_USABLE: return tx('repositories.tracking.clone_path_not_usable', { machine });
    case CloneFailureReason.NOT_READABLE: return tx('repositories.tracking.clone_not_readable', { machine });
    case CloneFailureReason.CLONE_FAILED: return tx('repositories.tracking.clone_failed', { machine });
    case CloneFailureReason.TIMED_OUT: return tx('repositories.tracking.clone_timed_out', { machine });
    case CloneFailureReason.UNKNOWN: return tx('repositories.tracking.clone_unknown', { machine });
    case CloneFailureReason.NOT_TAKEN: return tx('repositories.tracking.clone_not_taken', { machine });
    case CloneFailureReason.MACHINE_REMOVED: return tx('repositories.tracking.clone_machine_removed');
    case CloneFailureReason.AGENT_REFUSED: return tx('repositories.tracking.clone_agent_refused', { machine });
    case CloneFailureReason.PARENT_MISSING: return tx('repositories.tracking.clone_parent_missing', { machine });
    case CloneFailureReason.PARENT_NOT_WRITABLE: return tx('repositories.tracking.clone_parent_not_writable', { machine });
    default: return tx('repositories.tracking.clone_unspecified', { machine });
  }
}

/** "Repository setup" on a server: the set-up of a tracked repository on a machine, and the end of its tracking. */
function RealRepoSetup({ s, repo: r }: { s: State; repo: Repo }) {
  const [scope] = useState(server.captureSession);
  const { cloneLink, setup } = repoTracking(r);
  const cloning = setup?.state === 'cloning';
  // A machine without the role "Agents" takes no repository (stage 2, part 11, rule 5).
  const agentMachines = s.machines.filter(runsAgents);
  const [runnerId, setRunnerId] = useState(() => (agentMachines.find((m) => m.status === 'online') ?? agentMachines[0])?.id ?? '');
  const [phase, setPhase] = useState<'idle' | 'sending' | 'sent' | 'stopping'>('idle');
  const [feedback, setFeedback] = useState('');
  const sentFrom = useRef<typeof setup>(undefined);
  useEffect(() => { document.title = tx('service.repository.document_title', { repo: r.name }); return () => { document.title = tx('service.document_title'); }; }, [r.name]);
  // A sent set-up waits until the repositories watch shows its clone.
  useEffect(() => { if (phase === 'sent' && setup !== sentFrom.current) setPhase('idle'); }, [phase, setup]);
  // Clone first. Every import opens the same editable start form in the repository.
  const m = byId(agentMachines, runnerId);
  const busy = cloning || phase !== 'idle';
  const on = setup ? byId(s.machines, setup.runnerId) : undefined;
  const onName = on?.name ?? tx('repositories.tracking.the_machine');
  const state = cloning ? tx('service.repo_setup.cloning_on_name', { name: onName })
    : setup?.state === 'failed' ? cloneFailure(setup.failure, r.name, onName) : tx('service.repo_setup.tracked_on_no_machine');
  const folderOn = cloning ? on : m;
  // An archived project does not keep a repository (issue 1537). The server names what else refuses the removal.
  const held = s.projects.some((p) => p.repo === r.id && !p.archived);
  const why = feedback || (!agentMachines.some((x) => x.status === 'online') ? tx('repositories.tracking.no_online_machine')
    : m && m.status !== 'online' ? tx('repositories.page.machine_offline', { name: m.name }) : '');

  const start = async () => {
    if (!scope || busy || m?.status !== 'online') return;
    sentFrom.current = setup;
    setPhase('sending'); setFeedback('');
    try {
      await setUpRepository(scope, { repositoryId: r.id, runnerId });
      if (scope.isCurrent()) setPhase('sent');
    } catch (e) {
      if (!scope.isCurrent() || server.expireSession(scope, e)) return;
      setPhase('idle');
      setFeedback(actionText(e));
    }
  };
  const stop = async () => {
    if (!scope || busy) return;
    setPhase('stopping'); setFeedback('');
    try {
      await untrackRepository(scope, r.id);
      if (!scope.isCurrent()) return;
      act.toast(tx('repositories.tracking.stopped_tracking_name', { name: r.name }));
      go('/home');
    } catch (e) {
      if (!scope.isCurrent() || server.expireSession(scope, e)) return;
      setPhase('idle');
      setFeedback(actionText(e));
    }
  };
  const remove = () => act.confirm({
    title: tx('service.repo_setup.stop_tracking_name', { name: r.name }), action: tx('service.repo_setup.stop_tracking'),
    body: tx('service.repo_setup.the_repository_leaves_the_list_nothing'), lost: [], onConfirm: () => { void stop(); },
  });
  return <div class="view-body">
    <form class="page rs" data-main aria-busy={busy} onSubmit={(e) => { e.preventDefault(); void start(); }}>
      <h1 class="mono">{r.name}</h1>
      <dl class="rs-facts">
        <dt>{tx('service.repo_setup.link')}</dt><dd class="mono">{cloneLink ?? r.remote ?? '—'}</dd>
        <dt>{tx('service.repo_setup.state')}</dt><dd>{state}</dd>
        <dt>{tx('service.repo_setup.folder')}</dt><dd class="mono">{folderOn?.workspace ? `${folderOn.workspace}/${r.name}` : '—'}</dd>
        <dt>{tx('repositories.page.main_branch')}</dt><dd><MainBranch r={r} disabled={busy} /></dd>
      </dl>
      {why && <p class={feedback ? 'error-text' : 'muted'} role={feedback ? 'alert' : undefined} style="margin:0;overflow-wrap:anywhere">{why}</p>}
      <div class="rs-act">
        <select class="select" aria-label={tx('service.repo_setup.machine')} value={cloning ? setup!.runnerId : runnerId} disabled={busy}
          onChange={(e) => { const value = e.currentTarget.value; setFeedback(''); setRunnerId(value); }}>
          {agentMachines.map((x) => <option key={x.id} value={x.id} disabled={x.status !== 'online'}>{x.name}{x.status !== 'online' ? (" " + tx('service.repo_setup.offline')) : ''}</option>)}
        </select>
        <button type="submit" class="btn primary" disabled={busy || m?.status !== 'online'} aria-busy={busy && phase !== 'stopping'}>
          {busy && phase !== 'stopping' ? tx('service.repo_setup.setting_up') : m ? tx('service.repo_setup.set_up_on_name', { name: m.name }) : tx('service.repo_setup.set_up_on_a_machine')}
        </button>
        <span class="grow" />
        <button type="button" class="btn ghost" disabled={busy || held} aria-busy={phase === 'stopping'} onClick={remove}>{tx('service.repo_setup.stop_tracking')}</button>
      </div>
    </form>
  </div>;
}

// ---- subscriptions ---------------------------------------------------------------



// ---- notifications ---------------------------------------------------------
const EVENTS: [string, string, string][] = [
  ['question', tx('service.events.question_from_an_agent'), tx('service.events.sent_when_a_question_needs_your')],
  ['approval', tx('service.events.approval_waiting'), tx('service.events.sent_when_permission_needs_your_approval')],
  ['merge', tx('service.events.merge_ready'), tx('service.events.a_project_is_done_and_reviewed')],
  ['failed', tx('service.events.agent_start_failure'), tx('service.events.a_sign_in_is_missing_or')],
  ['sprint', tx('service.events.sprint_finished'), tx('service.events.sprint_alerts_stay_here_until_you')],
];
const NOTE_KIND: Record<string, string> = { ...KIND_LABEL, sprint: tx('service.note_kind.sprint_done'), test: tx('service.notifications.test') };
const DELIVERY: Record<string, [string, string]> = { sent: [tx('service.notifications.sent'), 'muted'], off: [tx('service.delivery.off_not_sent'), 'faint'], failed: [tx('service.notifications.failed'), 'error-text'], quiet: [tx('service.delivery.quiet_held_until_quiet_hours_end'), 'muted'], muted: [tx('service.delivery.muted_not_sent_turned_off'), 'faint'] };

export function Notifications({ s }: ScreenProps) {
  if (notify.notificationsOffered()) return <ServerNotifications s={s} />;
  return <div class="view-body">
    <div class="page">
      <div class="page-head"><h1 class="page-title">{tx('service.notifications.notifications')}</h1></div>
      <Empty title={tx('service.notifications.no_notifications')} icon="bell" />
    </div>
  </div>;
}

// ---- notifications on a server (sprint E of the rest of the website) ----------------------------------------------
const SERVER_EVENTS: [event: notify.NotifyEvent, label: string, hint: string][] = [
  [notify.NotifyEvent.QUESTION, EVENTS[0]![1], EVENTS[0]![2]],
  [notify.NotifyEvent.APPROVAL, EVENTS[1]![1], EVENTS[1]![2]],
  [notify.NotifyEvent.MERGE, EVENTS[2]![1], EVENTS[2]![2]],
  [notify.NotifyEvent.AGENT_FAILED, EVENTS[3]![1], EVENTS[3]![2]],
  [notify.NotifyEvent.SPRINT_DONE, EVENTS[4]![1], EVENTS[4]![2]],
  [notify.NotifyEvent.ACCOUNT_LIMIT, tx('service.extra_events.account_attention'), ''],
  [notify.NotifyEvent.POST_WAITING, tx('service.extra_events.board_post_awaiting_reply'), ''],
];
// The mock's kind of a notification, which names its chip and its colour.
const SERVER_KIND: Partial<Record<notify.NotifyEvent, string>> = {
  [notify.NotifyEvent.QUESTION]: 'question', [notify.NotifyEvent.APPROVAL]: 'approval', [notify.NotifyEvent.MERGE]: 'merge',
  [notify.NotifyEvent.AGENT_FAILED]: 'failed', [notify.NotifyEvent.SPRINT_DONE]: 'sprint',
};
const serverKindLabel = (event: notify.NotifyEvent): string =>
  event === notify.NotifyEvent.NIGHTLY_RUN ? tx('notifications.nightly_run')
    : NOTE_KIND[SERVER_KIND[event] ?? ''] ?? SERVER_EVENTS.find((x) => x[0] === event)?.[1] ?? tx('service.notification_settings.attention_needed');
const SERVER_DELIVERY: Partial<Record<notify.DeliveryState, string>> = {
  [notify.DeliveryState.SENT]: 'sent', [notify.DeliveryState.FAILED]: 'failed', [notify.DeliveryState.HELD]: 'quiet',
  [notify.DeliveryState.NO_CARRIER]: 'off', [notify.DeliveryState.PENDING]: 'pending',
  [notify.DeliveryState.UNCERTAIN]: 'uncertain',
};
const deliveryWords = (key: string): [string, string] => {
  if (key === 'pending') return [tx('notifications.pending'), 'muted'];
  if (key === 'uncertain') return [tx('notifications.uncertain'), 'error-text'];
  return DELIVERY[key] || DELIVERY.off!;
};
const carrierName = (carrier: notify.NotifyCarrier) => carrier === notify.NotifyCarrier.EMAIL
  ? tx('service.notification_settings.email') : tx('service.notification_settings.ntfy');
async function saveNotify(edit: (next: notify.NotificationSettings) => void, token?: notify.TokenChange, smtp?: notify.SmtpChange): Promise<boolean> {
  const result = await notify.saveNotificationSettings(edit, token, smtp);
  if (result.refused) act.toast(result.refused, 'error');
  return result.stored;
}

function ServerNotifications(_: ScreenProps) {
  const now = useNow();
  const set = notify.notificationSettings();
  const list = notify.notificationHistory();
  const saving = notify.notificationSettingsSaving();
  const ntfy = set?.ntfy;
  const ntfyOn = !!ntfy?.enabled && !!ntfy.server;
  const emailOn = !!set?.email?.enabled;
  const on = ntfyOn || emailOn;
  const rows = list ?? [];
  const unread = rows.filter((n) => !n.read).length;
  const failed = rows.some((n) => n.state === notify.DeliveryState.FAILED || n.state === notify.DeliveryState.UNCERTAIN);
  const [showAll, setShowAll] = useState(false);
  const shown = showAll ? rows : rows.slice(0, 12);
  const call = (run: () => Promise<unknown>) => { run().catch((error) => act.toast(notify.failure(error), 'error')); };
  const open = (n: notify.Notification) => {
    if (!n.read) call(() => notify.markNotificationsRead([n.id]));
    go(n.route);
  };
  const setEvent = (event: notify.NotifyEvent, value: boolean) => void saveNotify((next) => {
    next.events = value ? [...new Set([...next.events, event])] : next.events.filter((x) => x !== event);
  });
  const retry = (id: string, carrier?: notify.NotifyCarrier) => call(() => notify.retryNotification(id, carrier));
  let lastDay: string | null = null;
  return <div class="view-body">
    <div class="page svc-notifications">
      <div class="page-head">
        <h1 class="page-title">{tx('service.notification_settings.notifications')}</h1>
        <span class="sub row" style="gap:6px">
          <i class={cx('dot', on ? (failed ? 'failed' : 'working') : 'idle')} />
          {ntfyOn ? tx(emailOn ? 'service.notification_settings.sending_to_ntfy_topic_and_email' : 'service.notification_settings.sending_to_ntfy_topic', { ntfy_topic: <span class="mono">{ntfy!.topic}</span> })
            : tx(emailOn ? 'service.notification_settings.sending_by_email' : 'service.notification_settings.not_set_up')}
        </span>
      </div>
      <fieldset class="svc-split" disabled={!set || saving} aria-busy={!set || saving} style="border:0;padding:0;margin:0;min-width:0">
        <div class="svc-side">
          <Section title={tx('service.notification_settings.ntfy')} sub={tx('service.notification_settings.send_alerts_to_your_ntfy_topic')}>
            {notify.phoneInvitationOpen() && <div class="callout info" style="align-items:center;margin-bottom:var(--space-3)">
              <Icon name="smartphone" size={15} />
              <span class="grow">{tx('service.notification_settings.alerts_reach_your_phone_when_an')}</span>
              <button type="button" class="icon-btn sm" aria-label={tx('service.notification_settings.dismiss')} onClick={() => void notify.dismissPhoneInvitation().then((r) => r.refused && act.toast(r.refused, 'error'))}>
                <Icon name="x" size={13} />
              </button>
            </div>}
            {set && <ServerNtfyForm key={`${ntfy?.server}\n${ntfy?.topic}`} settings={set} />}
          </Section>
          {set?.email && <Section title={tx('service.notification_settings.email')}>
            <ServerEmailForm key={`${set.email.host}\n${set.email.port}\n${set.email.sender}\n${set.email.recipient}\n${set.email.tls}`} saved={set.email} />
          </Section>}
          <Section title={tx('service.notification_settings.events')}>
            <div class={cx('svc-rows', !on && 'svc-off')}>
              {SERVER_EVENTS.map(([event, label, hint]) => <Row key={event} label={label} hint={hint || undefined}>
                <Switch on={!!set?.events.includes(event)} label={label} onChange={(v) => setEvent(event, v)} />
              </Row>)}
            </div>
          </Section>
          <Section title={tx('service.notification_settings.quiet_hours')}>
            {set && <ServerQuietForm key={JSON.stringify(set.quiet ?? {})} settings={set} />}
          </Section>
        </div>
        <div class="svc-main" data-main>
          <Section title={tx('service.notification_settings.recent_notifications')} sub={unread ? tx('service.notification_settings.unread', { unread }) : tx('service.notification_settings.all_read')} action={<button type="button" class="btn sm ghost" disabled={!unread} onClick={() => call(() => notify.markNotificationsRead([], true))}>
            <Icon name="check" size={13} />
            {tx('service.notification_settings.mark_all_read')}
          </button>}>
            {list && rows.length === 0 && <Empty title={tx('service.notification_settings.no_notifications')} icon="bell" />}
            <ul class="svc-notes" aria-busy={!list}>
              {shown.map((n) => {
                const ts = notify.createdMs(n);
                const d = dayLabel(ts, now); const head = d !== lastDay ? <li class="svc-day" key={'d' + n.id}>{d}</li> : null; lastDay = d;
                const kind = SERVER_KIND[n.event] ?? 'other';
                const del = SERVER_DELIVERY[n.state] ?? 'off'; const [dw, dc] = deliveryWords(del);
                const reasons = n.deliveries.filter((x) => x.reason).map((x) => tx('service.notifications.carrier_reason', { carrier: carrierName(x.carrier), reason: x.reason })).join(' · ');
                return <>
                  {head}
                  <li key={n.id} class={cx('svc-note', !n.read && 'unread', kind === 'failed' && 'failed')}>
                    <i class="pip" aria-label={n.read ? null! : tx('service.notification_settings.unread_2')} />
                    <span class={cx('kind', kind === 'failed' ? 'failed' : n.read ? 'closed' : kind)}>{serverKindLabel(n.event)}</span>
                    {n.route ? <a class="title truncate" href={href(n.route)} onClick={(e) => { e.preventDefault(); open(n); }}>{n.title}</a>
                      : <span class="title truncate">{n.title}</span>}
                    <span class="from muted truncate">{tx('service.notification_settings.lgtm_studio')}</span>
                    {n.carrierDeliveries.length > 0 ? <span class="del" style="display:grid;gap:2px">
                      {n.carrierDeliveries.map((delivery) => {
                        const name = carrierName(delivery.carrier);
                        const [word, color] = deliveryWords(SERVER_DELIVERY[delivery.state] ?? 'off');
                        const carrierOn = delivery.carrier === notify.NotifyCarrier.EMAIL ? emailOn : ntfyOn;
                        return <span class={color} key={delivery.carrier} title={delivery.reason || undefined}>
                          {name} {word}
                          {delivery.state === notify.DeliveryState.FAILED && <button type="button" class="link" disabled={!carrierOn}
                            aria-label={tx('notifications.retry_carrier', { carrier: name })} onClick={() => retry(n.id, delivery.carrier)}>
                            {tx('service.notification_settings.retry')}
                          </button>}
                        </span>;
                      })}
                    </span> : <span class={cx('del', dc)} title={reasons || (del === 'off' ? tx('service.notification_settings.notifications_were_not_set_up') : null!)}>
                      {del === 'failed' ? <Icon name="circle-alert" size={13} /> : del === 'sent' ? <Icon name="check" size={13} /> : null}
                      {dw}
                      {del === 'failed' && <button type="button" class="link" onClick={() => retry(n.id)}>
                        {tx('service.notification_settings.retry')}
                      </button>}
                    </span>}
                    <time class="muted">{now - ts < DAY ? clock(ts) : tx('service.notification_settings.ago', { ago: ago(ts, now) })}</time>
                  </li>
                </>;
              })}
            </ul>
            {rows.length > 12 && <button type="button" class="btn sm ghost" style="margin-top:6px" onClick={() => setShowAll(!showAll)}>
              {showAll ? tx('service.notification_settings.show_fewer') : tx('service.notification_settings.show_all_list', { list: rows.length })}
            </button>}
          </Section>
        </div>
      </fieldset>
    </div>
  </div>;
}

function ServerEmailForm({ saved }: { saved: EmailCarrier }) {
  const [host, setHost] = useState(saved.host);
  const [port, setPort] = useState(String(saved.port || 465));
  const [tls, setTLS] = useState(saved.tls || SmtpTls.IMPLICIT);
  const [sender, setSender] = useState(saved.sender);
  const [recipient, setRecipient] = useState(saved.recipient);
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [testing, setTesting] = useState(false);
  const nextHost = host.trim().toLowerCase();
  const portNumber = Number(port);
  const configured = !!saved.host;
  const relayChanged = nextHost !== saved.host || portNumber !== saved.port || tls !== saved.tls;
  const replacing = !!username || !!password;
  const dirty = relayChanged || sender.trim() !== saved.sender || recipient.trim() !== saved.recipient || replacing;
  const needCredentials = !saved.credentialsSet || relayChanged || replacing;
  const canSave = dirty && !!nextHost && !!sender.trim() && !!recipient.trim() &&
    Number.isInteger(portNumber) && portNumber >= 1 && portNumber <= 65535 &&
    (!needCredentials || (!!username.trim() && !!password));
  const clearFields = () => {
    setUsername('');
    setPassword('');
  };
  const save = async () => {
    if (!canSave) return;
    const stored = await saveNotify((next) => {
      next.email = create(EmailCarrierSchema, {
        host: nextHost, port: portNumber, tls, sender: sender.trim(), recipient: recipient.trim(),
        enabled: configured ? saved.enabled : true,
      });
    }, undefined, replacing ? { username, password } : undefined);
    if (stored) {
      clearFields();
      act.toast(tx('service.email_form.email_settings_saved'), 'ok');
    }
  };
  const clear = async () => {
    if (await saveNotify((next) => { if (next.email) next.email.enabled = false; }, undefined, { clear: true })) {
      clearFields();
    }
  };
  const sendTest = async () => {
    setTesting(true);
    try {
      const result = await notify.sendTestNotification(notify.NotifyCarrier.EMAIL);
      if (result.accepted) act.toast(tx('live.git.send_test.your_mail_server_accepted_the_test'), 'ok');
      else act.toast(result.reason, result.uncertain ? undefined : 'error');
    } catch (error) {
      act.toast(notify.failure(error), 'error');
    } finally {
      setTesting(false);
    }
  };
  return <form class="svc-form" aria-label={tx('service.email_form.email_delivery')} onSubmit={(event) => { event.preventDefault(); void save(); }}>
    {configured && <Row label={tx('service.email_form.email_delivery')}>
      <Switch on={saved.enabled} label={tx('service.email_form.email_enabled')} disabled={!saved.credentialsSet}
        onChange={(enabled) => void saveNotify((next) => { if (next.email) next.email.enabled = enabled; })} />
    </Row>}
    <div class="field">
      <label for="smtp-host">{tx('service.email_form.smtp_host')}</label>
      <input id="smtp-host" class="input mono" value={host} onInput={(event) => setHost(event.currentTarget.value)} autocomplete="off" />
    </div>
    <div class="field">
      <label for="smtp-port">{tx('service.email_form.smtp_port')}</label>
      <input id="smtp-port" class="input mono" type="number" min="1" max="65535" value={port} onInput={(event) => setPort(event.currentTarget.value)} />
    </div>
    <div class="field">
      <label for="smtp-tls">{tx('service.email_form.connection_security')}</label>
      <select id="smtp-tls" class="input" value={tls} onChange={(event) => setTLS(Number(event.currentTarget.value))}>
        <option value={SmtpTls.IMPLICIT}>{tx('service.email_form.tls_from_connection_usually_465')}</option>
        <option value={SmtpTls.STARTTLS}>{tx('service.email_form.require_starttls_usually_587')}</option>
      </select>
    </div>
    <div class="field">
      <label for="smtp-username">{tx('service.email_form.mail_user_name')}</label>
      <input id="smtp-username" class="input" value={username} onInput={(event) => setUsername(event.currentTarget.value)} autocomplete="off" />
    </div>
    <div class="field">
      <label for="smtp-password">{tx('service.email_form.password_or_app_key')}</label>
      <input id="smtp-password" class="input mono" type="password" value={password} onInput={(event) => setPassword(event.currentTarget.value)} autocomplete="new-password" />
      {saved.credentialsSet && <span class="hint">{tx('notifications.smtp_credentials_stored')}</span>}
    </div>
    <div class="field">
      <label for="smtp-sender">{tx('service.email_form.sender_address')}</label>
      <input id="smtp-sender" class="input" type="email" value={sender} onInput={(event) => setSender(event.currentTarget.value)} autocomplete="off" />
    </div>
    <div class="field">
      <label for="smtp-recipient">{tx('service.email_form.recipient_address')}</label>
      <input id="smtp-recipient" class="input" type="email" value={recipient} onInput={(event) => setRecipient(event.currentTarget.value)} autocomplete="off" />
    </div>
    <div class="row" style="flex-wrap:wrap">
      <button type="submit" class="btn primary" disabled={!canSave}>{tx('service.email_form.save_email')}</button>
      <button type="button" class="btn" disabled={!saved.credentialsSet || dirty || testing} aria-busy={testing} onClick={() => void sendTest()}>
        <Icon name="send" size={13} />
        {tx('service.email_form.send_a_test')}
      </button>
      {saved.credentialsSet && <button type="button" class="btn ghost" onClick={() => void clear()}>{tx('service.email_form.clear_password')}</button>}
    </div>
  </form>;
}

function ServerNtfyForm({ settings: set }: { settings: notify.NotificationSettings }) {
  const saved = set.ntfy ?? create(NtfyCarrierSchema);
  const configured = !!saved.server;
  const [f, setF] = useState({ server: saved.server, topic: saved.topic, token: '' }); const [show, setShow] = useState(false);
  const [testing, setTesting] = useState(false);
  const dirty = f.server !== saved.server || f.topic !== saved.topic || !!f.token;
  const bad = notify.ntfyServerProblem(f.server.trim());
  const badTopic = notify.ntfyTopicProblem(f.topic.trim());
  const badToken = notify.ntfyTokenProblem(f.token);
  const can = f.server.trim() && f.topic.trim() && !bad && !badTopic && !badToken && dirty;
  const fld = (k: string) => (e: Field) => setF({ ...f, [k]: e.currentTarget.value });
  const carrier = (patch: Partial<{ enabled: boolean; server: string; topic: string }>) => (next: notify.NotificationSettings) => {
    next.ntfy = create(NtfyCarrierSchema, { enabled: saved.enabled, server: saved.server, topic: saved.topic, ...patch });
  };
  const save = async () => {
    if (!can) return;
    const token = f.token;
    const stored = await saveNotify(carrier({ server: f.server.trim(), topic: f.topic.trim(), enabled: configured ? saved.enabled : true }), token ? { set: token } : undefined);
    if (!stored) return;
    setF((x) => ({ ...x, token: '' }));
    if (!configured) act.toast(tx('service.ntfy_form.notifications_are_on'));
  };
  const test = async () => {
    setTesting(true);
    try {
      const result = await notify.sendTestNotification();
      if (result.accepted) act.toast(tx('service.send_test.test_sent_to_ntfy_topic', { ntfy_topic: saved.topic }), 'ok');
      else act.toast(result.reason || tx('service.send_test.could_not_reach_server', { server: saved.server }), 'error');
    } catch (error) {
      act.toast(notify.failure(error), 'error');
    } finally {
      setTesting(false);
    }
  };
  const off = () => act.confirm({ title: tx('service.ntfy_form.turn_off_notifications'), body: tx('service.ntfy_form.the_server_topic_and_token_are'), action: tx('service.ntfy_form.turn_off'),
    onConfirm: () => void saveNotify(carrier({ enabled: false, server: '', topic: '' }), saved.tokenSet ? { clear: true } : undefined) });
  return <form class="svc-form" aria-label={tx('service.ntfy_form.ntfy_delivery')} onSubmit={(e) => { e.preventDefault(); void save(); }}>
    {configured && <Row label={tx('service.ntfy_form.ntfy_delivery')}>
      <Switch on={saved.enabled} label={tx('service.ntfy_form.ntfy_enabled')} onChange={(enabled) => void saveNotify(carrier({ enabled }))} />
    </Row>}
    <div class="field">
      <label for="nt-server">{tx('service.ntfy_form.ntfy_server')}</label>
      <input id="nt-server" class="input mono" value={f.server} onInput={fld('server')} placeholder="https://ntfy.example.com" spellcheck={'false' as unknown as boolean} autocapitalize="off" />
      {bad && <span class="error">{bad}</span>}
    </div>
    <div class="field">
      <label for="nt-topic">{tx('service.ntfy_form.topic')}</label>
      <input id="nt-topic" class="input mono" value={f.topic} onInput={fld('topic')} placeholder={tx('service.ntfy_form.lgtm_alerts')} spellcheck={'false' as unknown as boolean} autocapitalize="off" />
      {badTopic ? <span class="error">{badTopic}</span> : <span class="hint">{tx('service.ntfy_form.subscribe_to_the_same_topic_in')}</span>}
    </div>
    <div class="field">
      <label for="nt-token">{tx('service.ntfy_form.access_token_optional', { span: (children) => <span class="faint" style="font-weight:var(--weight-body)">{children}</span> })}</label>
      <span class="row">
        <input id="nt-token" class="input mono grow" type={(show ? 'text' : 'password') as 'text'} value={f.token} onInput={fld('token')} placeholder={saved.tokenSet ? tx('service.ntfy_form.token_is_set_enter_a_replacement') : tx('service.ntfy_form.tk')} autocomplete="off" spellcheck={'false' as unknown as boolean} />
        <button type="button" class="btn icon" aria-label={show ? tx('service.ntfy_form.hide_the_token') : tx('service.ntfy_form.show_the_token')} aria-pressed={show} onClick={() => setShow(!show)}>
          <Icon name={show ? 'eye-off' : 'eye'} size={14} />
        </button>
      </span>
      {badToken && <span class="error">{badToken}</span>}
    </div>
    <div class="row" style="flex-wrap:wrap">
      <button type="submit" class="btn primary" disabled={!can}>{configured ? tx('service.ntfy_form.save_changes') : tx('service.ntfy_form.turn_on')}</button>
      <button type="button" class="btn" disabled={!configured || dirty || !saved.enabled || testing} aria-busy={testing} data-tip={!configured ? tx('service.ntfy_form.turn_notifications_on_first') : dirty ? tx('service.ntfy_form.save_your_changes_first') : null!} onClick={() => void test()}>
        <Icon name="send" size={13} />
        {tx('service.ntfy_form.send_a_test')}
      </button>
      <span class="grow" />
      {saved.tokenSet && <button type="button" class="btn ghost" onClick={() => void saveNotify(() => {}, { clear: true })}>{tx('service.ntfy_form.clear_token')}</button>}
      {configured && <button type="button" class="btn ghost" onClick={off}>{tx('service.ntfy_form.turn_off')}</button>}
    </div>
  </form>;
}

function ServerQuietForm({ settings: set }: { settings: notify.NotificationSettings }) {
  const saved = set.quiet;
  const zone = saved?.timeZone || Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';
  const initial = { on: !!saved?.on, start: saved?.start || '22:00', end: saved?.end || '07:00', timeZone: zone, urgentBypass: !!saved?.urgentBypass };
  const [f, setF] = useState(initial);
  const dirty = (Object.keys(initial) as (keyof typeof initial)[]).some((k) => f[k] !== initial[k]) || !saved;
  const patch = (p: Partial<typeof initial>) => setF({ ...f, ...p });
  const save = () => void saveNotify((next) => { next.quiet = create(QuietHoursSchema, { ...f, timeZone: f.timeZone.trim() }); });
  return <form class="svc-form" aria-label={tx('service.quiet_form.quiet_hours')} onSubmit={(e) => { e.preventDefault(); save(); }}>
    <Row label={tx('service.quiet_form.hold_alerts_at_night')} hint={tx('service.quiet_form.open_alerts_are_sent_when_quiet')}>
      <Switch on={f.on} label={tx('service.quiet_form.quiet_hours')} onChange={(on) => patch({ on })} />
    </Row>
    <div class="field">
      <label for="q-from">{tx('service.quiet_form.from')}</label>
      <input id="q-from" class="input" type="time" value={f.start} onInput={(e) => patch({ start: e.currentTarget.value })} />
    </div>
    <div class="field">
      <label for="q-to">{tx('service.quiet_form.quiet_hours_end')}</label>
      <input id="q-to" class="input" type="time" value={f.end} onInput={(e) => patch({ end: e.currentTarget.value })} />
    </div>
    <div class="field">
      <label for="q-zone">{tx('service.quiet_form.time_zone')}</label>
      <input id="q-zone" class="input" value={f.timeZone} onInput={(e) => patch({ timeZone: e.currentTarget.value })} placeholder={tx('service.quiet_form.america_chicago')} spellcheck={'false' as unknown as boolean} />
    </div>
    <Row label={tx('service.quiet_form.let_urgent_alerts_through')} hint={tx('service.quiet_form.agent_failures_account_problems_and_a')}>
      <Switch on={f.urgentBypass} label={tx('service.quiet_form.let_urgent_alerts_through')} onChange={(urgentBypass) => patch({ urgentBypass })} />
    </Row>
    <button type="submit" class="btn primary" disabled={!dirty || !f.start || !f.end || !f.timeZone.trim()}>{tx('service.quiet_form.save_quiet_hours')}</button>
  </form>;
}


// ---- service settings ------------------------------------------------------------
const PERMISSION_HINT: Record<string, string> = {
  'Read only': tx('service.permission_hint.read_only'),
  'Ask before every change': tx('service.permission_hint.ask_before_every_change'),
  'Edit files without asking': tx('service.permission_hint.edit_files_without_asking'),
  'Automatic review': tx('service.permission_hint.automatic_review'),
  'Full access': tx('service.permission_hint.full_access'),
};
function PermissionPicker({ value, onChange, name, label }: { value: string | null; onChange: (mode: string) => unknown; name: string; label?: string }) {
  return <div class="svc-radios" role="radiogroup" aria-label={label ?? tx('service.permission_picker.permission')}>
    {PERMISSION_MODES.map((p) => <label key={p} class={cx('svc-radio', value === p && 'on')}>
    <input type="radio" name={name} checked={value === p} onChange={() => onChange(p)} />
    <span><b>{p}</b><small>{PERMISSION_HINT[p]}</small></span>
  </label>)}
  </div>;
}

// ---- the permission settings of a server (stage 1, part 2) -------------------------
interface PermissionSettingsDraft { leadLevel: PermissionLevel; workerLevel: PermissionLevel; rulesAnswer: boolean }
/**
 * The owner's permission settings on a server. A change shows at once and goes to the server. The watch then
 * confirms it, and a refused change shows the server's value again.
 */
function usePermissionSettings() {
  const scope = server.captureSession();
  const saved = scope ? currentPermissionSettings(scope) : undefined;
  const [draft, setDraft] = useState<PermissionSettingsDraft>();
  const savedKey = saved ? `${saved.leadLevel}/${saved.workerLevel}/${saved.rulesAnswer}` : '';
  useEffect(() => setDraft(undefined), [savedKey]);
  const shown: PermissionSettingsDraft | undefined = draft ?? (saved && { leadLevel: saved.leadLevel, workerLevel: saved.workerLevel, rulesAnswer: saved.rulesAnswer });
  const pending = !!scope && permissionSettingsPending(scope);
  const change = async (patch: Partial<PermissionSettingsDraft>) => {
    if (!scope || !shown || pending) return;
    const next = { ...shown, ...patch };
    setDraft(next);
    const stored = await setPermissionSettingsOnServer(scope, next);
    if (!scope.isCurrent()) return;
    if (stored) markSaved();
    else setDraft(undefined);
  };
  return { shown, pending, change };
}
const settingsFieldset = 'border:0;padding:0;margin:0;min-width:0';
function ServerPermissionDefaults(_: ScreenProps) {
  const { shown, pending, change } = usePermissionSettings();
  return <fieldset disabled={!shown || pending} aria-busy={!shown || pending} style={settingsFieldset}>
    <div class="svc-rows">
      <Row label={tx('permissions.settings.lead_level')} hint={tx('permissions.settings.lead_level_hint')} top>
        <PermissionPicker name="df-lead-level" label={tx('permissions.settings.lead_level')} value={shown ? permissionMode(shown.leadLevel) : null}
          onChange={(mode) => change({ leadLevel: permissionLevel(mode) })} />
      </Row>
      <Row label={tx('permissions.settings.worker_level')} hint={tx('permissions.settings.worker_level_hint')} top>
        <PermissionPicker name="df-worker-level" label={tx('permissions.settings.worker_level')} value={shown ? permissionMode(shown.workerLevel) : null}
          onChange={(mode) => change({ workerLevel: permissionLevel(mode) })} />
      </Row>
    </div>
  </fieldset>;
}
function ServerStandingRules(_: ScreenProps) {
  const { shown, pending, change } = usePermissionSettings();
  return <div class="svc-rows" aria-busy={!shown || pending}>
    <Row label={tx('permissions.settings.rules_answer')} hint={tx('permissions.settings.rules_answer_hint')}>
      <Switch on={shown?.rulesAnswer} label={tx('permissions.settings.rules_answer')} disabled={!shown || pending} onChange={(rulesAnswer) => change({ rulesAnswer })} />
    </Row>
  </div>;
}

// ---- the settings of the service on a server (stage 2, part 9, sprint B) -----------------------
/**
 * The service's one record of settings. A change goes to the server with the revision the page read; a refusal shows
 * the server's sentence, and the watch brings the record that holds.
 */
function useServiceSettings() {
  const record = settings.serviceSettings();
  const saving = settings.settingsSaving();
  const save = async (edit: (next: settings.ServiceSettings) => void): Promise<boolean> => {
    const { stored, refused } = await settings.saveServiceSettings(edit);
    if (stored) markSaved();
    else if (refused) act.toast(refused, 'error');
    return stored;
  };
  return { record, saving, save };
}
function ServerCredits() {
  const { record, saving, save } = useServiceSettings();
  return <div class="svc-rows" aria-busy={!record || saving}>
    <Row label={tx('service.defaults.remove_agent_credits_when_merging')} hint={tx('service.defaults.strips_the_co_author_lines_agents')}>
      <Switch on={record?.settings.removeAgentCredits} label={tx('service.defaults.remove_agent_credits_when_merging')} disabled={!record || saving}
        onChange={(v) => save((next) => { next.removeAgentCredits = v; })} />
    </Row>
  </div>;
}
// The workspace folder of new repositories, and the need-to-know of new teams, in the settings of the service. Stage 2,
// part 9, sprint I. The folder is empty, absolute, or relative to the home folder of a runner.
const WORKSPACE_BYTES = 4096;
function workspaceProblem(value: string): string | null {
  if (!value) return null;
  if (!value.startsWith('/') && value !== '~' && !value.startsWith('~/')) return tx('settings.defaults.workspace_absolute');
  return new TextEncoder().encode(value).length > WORKSPACE_BYTES ? tx('settings.defaults.workspace_length') : null;
}
function ServerWorkspace() {
  const { record, saving, save } = useServiceSettings();
  const saved = record?.settings.workspaceFolder ?? '';
  const [draft, setDraft] = useState<string | null>(null);
  const [problem, setProblem] = useState<string | null>(null);
  const commit = async (value: string) => {
    const next = value.trim();
    const wrong = workspaceProblem(next);
    setProblem(wrong);
    if (wrong) return;
    if (next !== saved && !await save((n) => { n.workspaceFolder = next; })) return;
    setDraft(null);
  };
  return <div class="svc-rows" aria-busy={!record || saving}>
    <Row label={tx('service.defaults.where_is_your_workspace')} id="df-workspace" hint={tx('service.defaults.lgtm_studio_s_git_commands_work')}>
      <input id="df-workspace" class="input mono" value={draft ?? saved} disabled={!record || saving} spellcheck={false} aria-invalid={problem ? true : undefined}
        onInput={(e) => { setDraft(e.currentTarget.value); setProblem(null); }} onChange={(e) => void commit(e.currentTarget.value)} />
      {problem && <span class="svc-err">{problem}</span>}
    </Row>
  </div>;
}
function ServerNeedToKnowDefault() {
  const { record, saving, save } = useServiceSettings();
  return <div class="svc-rows" aria-busy={!record || saving}>
    <Row label={tx('service.defaults.need_to_know_messages')} hint={tx('service.defaults.new_teams_keep_direct_messages_private')}>
      <Switch on={record?.settings.needToKnow} label={tx('service.defaults.need_to_know_messages')} disabled={!record || saving}
        onChange={(v) => save((next) => { next.needToKnow = v; })} />
    </Row>
  </div>;
}
// Defaults on a server, in the mock's order: the workspace folder, the permission levels of new agents from the request
// service, then the need-to-know of new teams and the removal of credits from the settings of the service.
function ServerDefaults(props: ScreenProps) {
  const offered = settings.settingsOffered();
  return <>
    {offered && <ServerWorkspace />}
    {requestsOffered() && <ServerPermissionDefaults {...props} />}
    {offered && <ServerNeedToKnowDefault />}
    {offered && <ServerCredits />}
  </>;
}
function websiteListener(address: string, port: number) {
  if (address === '0.0.0.0' || address === '::') return tx('settings.remote.network_listener', { port });
  if (address.startsWith('127.') || address === '::1' || address === 'localhost') return tx('settings.remote.loopback_listener', { port });
  return tx('settings.remote.specific_listener', { address, port });
}

// Remote access shows the effective website listener and public address.
function ServerRemote({ s }: ScreenProps) {
  const { record, saving, save } = useServiceSettings();
  const saved = record?.settings.publicAddress ?? '';
  const [edits, setEdits] = useState<{ proxy?: boolean; address?: string; enabled?: boolean; port?: number; checkIn?: number }>({});
  const proxy = edits.proxy ?? !!saved; const address = edits.address ?? saved;
  const managesWebsite = !!record && record.siteApplyState !== settings.SiteApplyState.UNSPECIFIED;
  const savedEnabled = record?.settings.siteEnabled ?? true;
  const savedPort = record?.settings.sitePort;
  const savedCheckIn = record?.settings.siteCheckIntervalSeconds ?? 15;
  const enabled = edits.enabled ?? savedEnabled;
  const requestedPort = edits.port ?? savedPort;
  const checkIn = edits.checkIn ?? savedCheckIn;
  const next = proxy ? address.trim() : '';
  const dirty = next !== saved || proxy !== !!saved || enabled !== savedEnabled || requestedPort !== savedPort || checkIn !== savedCheckIn;
  const badAddress = proxy ? (address.trim() ? settings.publicAddressProblem(address.trim()) : tx('settings.remote.address_required')) : null;
  const badPort = edits.port !== undefined && (!Number.isInteger(edits.port) || edits.port < 1024 || edits.port > 65535);
  const badInterval = !Number.isInteger(checkIn) || checkIn < 5 || checkIn > 120;
  const invalid = !!badAddress || badPort || badInterval;
  const submit = async () => {
    if (!record || saving || invalid || !dirty) return;
    if (await save((n) => {
      n.publicAddress = next;
      if (managesWebsite) {
        if (edits.enabled !== undefined) n.siteEnabled = enabled;
        if (edits.port !== undefined) n.sitePort = requestedPort;
        if (edits.checkIn !== undefined) n.siteCheckIntervalSeconds = checkIn;
      }
    })) setEdits({});
  };
  const page = new URL(onServer('/'));
  const port = page.protocol === 'http:' && record?.sitePort ? record.sitePort : page.port || (page.protocol === 'https:' ? '443' : '80');
  const host = (s.machines.find((m) => m.here)?.name ?? page.hostname).toLowerCase();
  const applyState = record?.siteApplyState;
  return <>{terminalsOffered() && <ServerTerminalSwitch />}<form onSubmit={(e) => { e.preventDefault(); void submit(); }} aria-busy={!record || saving}>
    <fieldset disabled={!record || saving} style={settingsFieldset}>
      <div class="svc-rows">
        {managesWebsite && <>
          <Row label={tx('settings.remote.requested_availability')}>
            <Switch on={enabled} label={tx('settings.remote.requested_availability')} onChange={(v) => setEdits((d) => ({ ...d, enabled: v }))} />
          </Row>
          <Row label={tx('settings.remote.requested_port')} id="ra-port">
            <input id="ra-port" class="input num-field mono" type="number" min="1024" max="65535" aria-invalid={badPort}
              value={requestedPort || ''} onInput={(e) => setEdits((d) => ({ ...d, port: +e.currentTarget.value }))} />
            {badPort && <span class="svc-err">{tx('settings.remote.port_range')}</span>}
          </Row>
          <Row label={tx('service.remote.check_in')} id="ra-check">
            <input id="ra-check" class="input num-field" type="number" min="5" max="120" aria-invalid={badInterval}
              value={checkIn || ''} onInput={(e) => setEdits((d) => ({ ...d, checkIn: +e.currentTarget.value }))} />
            <span class="muted">{tx('service.remote.seconds')}</span>
            {badInterval && <span class="svc-err">{tx('settings.remote.interval_range')}</span>}
          </Row>
          <Row label={tx('settings.remote.effective_availability')}>
            <span>{tx(record.siteEnabled ? 'settings.remote.enabled' : 'settings.remote.disabled')}</span>
          </Row>
          <Row label={tx('settings.remote.effective_port')}><span class="mono">{record.sitePort || '—'}</span></Row>
          <Row label={tx('settings.remote.apply_status')}>
            <span role="status">{tx(applyState === settings.SiteApplyState.FAILED ? 'settings.remote.apply_failed'
              : applyState === settings.SiteApplyState.PENDING ? 'settings.remote.apply_pending' : 'settings.remote.applied')}</span>
          </Row>
        </>}
        <Row label={tx('service.remote.behind_your_https_proxy')}>
          <Switch on={proxy} label={tx('service.remote.behind_your_https_proxy')} onChange={(v) => setEdits((d) => ({ ...d, proxy: v }))} />
        </Row>
        {proxy && <Row label={tx('service.remote.public_address')} id="ra-addr">
          <input id="ra-addr" class="input mono" value={address} maxLength={512} onInput={(e) => setEdits((d) => ({ ...d, address: e.currentTarget.value }))}
            placeholder="https://lgtm.home.example" spellcheck={false} autocapitalize="off" />
          {badAddress && <span class="svc-err">{badAddress}</span>}
        </Row>}
        {!proxy && <Row label={tx('service.remote.from_another_device')} top>
          <Command text={`ssh -L ${port}:127.0.0.1:${port} ${host}`} />
        </Row>}
        {record?.siteAddress && record.sitePort > 0 && <Row label={tx('service.remote.listens_on')}>
          <span>{websiteListener(record.siteAddress, record.sitePort)}</span>
        </Row>}
        <Row label={tx('settings.remote.links_use')}><span class="mono" style="overflow-wrap:anywhere">{record?.effective || '—'}</span></Row>
      </div>
    </fieldset>
    <div class="svc-save">
      <button type="submit" class="btn primary" disabled={!record || saving || !dirty || invalid} aria-busy={saving}>{tx('service.remote.save')}</button>
      {dirty && <button type="button" class="btn ghost" disabled={saving} onClick={() => setEdits({})}>{tx('service.remote.discard')}</button>}
      {!dirty && <span class="muted" style="font-size:var(--text-sm)">{tx('service.remote.no_unsaved_changes')}</span>}
    </div>
  </form></>;
}
// The switch of the terminals on a server (sprint C). Turning it off closes every terminal.
function ServerTerminalSwitch() {
  const { record, saving, save } = useServiceSettings();
  return <div class="svc-rows" aria-busy={!record || saving}>
    <Row label={tx('service.remote.project_terminal')}>
      <Switch on={record?.settings.terminalsEnabled} label={tx('service.remote.project_terminal')} disabled={!record || saving}
        onChange={(v) => save((next) => { next.terminalsEnabled = v; })} />
    </Row>
  </div>;
}

function GitHubAs() {
  const { record, saving, save } = useServiceSettings();
  const as = record?.settings.githubAs === settings.GithubAs.OWNER ? 'me' : 'bot';
  return <Row label={tx('service.connections.pushes_and_pull_requests_appear_as')}>
    <div class="seg" role="group" aria-label={tx('service.connections.pushes_and_pull_requests_appear_as')} aria-busy={!record || saving}>
      {GITHUB_AS.map(([id, label]) => <button type="button" key={id} aria-pressed={as === id} disabled={!record || saving}
        onClick={() => { if (id !== as) void save((n) => { n.githubAs = id === 'me' ? settings.GithubAs.OWNER : settings.GithubAs.BOT; }); }}>{label}</button>)}
    </div>
  </Row>;
}
const VAULT: Record<number, () => string> = {
  [settings.VaultState.READY]: () => tx('settings.about.vault_ready'),
  [settings.VaultState.SEALED]: () => tx('settings.about.vault_sealed'),
  [settings.VaultState.UNREACHABLE]: () => tx('settings.about.vault_unreachable'),
};
// About on a server: the status that the server reports, the update check and the restart.
function ServerAbout({ s }: ScreenProps) {
  const [status, setStatus] = useState<settings.GetServerStatusResponse>();
  const [error, setError] = useState('');
  const [check, setCheck] = useState<'loading' | settings.CheckForUpdateResponse | string | null>(null);
  const [scope] = useState(server.captureSession);
  useEffect(() => {
    settings.serverStatus().then((x) => { if (scope?.isCurrent()) setStatus(x); }, (e) => { if (scope?.isCurrent()) setError(settings.failure(e)); });
  }, []);
  const runCheck = () => {
    if (check === 'loading') return;
    setCheck('loading');
    settings.checkForUpdate().then((x) => { if (scope?.isCurrent()) setCheck(x); }, (e) => { if (scope?.isCurrent()) setCheck(settings.failure(e)); });
  };
  const result = check && check !== 'loading' && typeof check !== 'string' ? check : null;
  const restart = () => act.confirm({ title: tx('service.about.restart_the_service_2'), body: tx('settings.about.restart_body'), action: tx('service.about.restart'), danger: false,
    waitForReply: true, pendingLabel: tx('settings.about.restarting'),
    onConfirm: async () => {
      try { await settings.restartServer(); act.toast(tx('settings.about.restarting')); return true; } catch (e) { act.toast(settings.failure(e), 'error'); return false; }
    } });
  const online = s.machines.filter((m) => m.status === 'online').length;
  return <div class="svc-rows" aria-busy={!status && !error}>
    {error && <p class="error-text" role="alert" style="margin:0">{error}</p>}
    <Row label={tx('service.about.version')}>
      <span class="row" style="flex-wrap:wrap">
        <b style="font-weight:var(--weight-medium)">{status ? tx('service.about.lgtm_studio_version', { version: status.version }) : ''}</b>
        <button type="button" class="btn sm" aria-busy={check === 'loading'} onClick={runCheck}>
          {check === 'loading' ? tx('service.about.checking') : tx('service.about.check_for_an_update')}
        </button>
        {typeof check === 'string' && check !== 'loading' && <span class="error-text" role="status" style="font-size:var(--text-sm)">{check}</span>}
        {result && <span role="status" class={cx('row', result.result === settings.UpdateCheck.UP_TO_DATE ? 'success-text' : result.result === settings.UpdateCheck.UNREADABLE ? 'error-text' : 'muted')} style="gap:4px;font-size:var(--text-sm)">
          {result.result === settings.UpdateCheck.UP_TO_DATE && <Icon name="check" size={13} />}
          {result.result === settings.UpdateCheck.UP_TO_DATE ? tx('service.about.up_to_date')
            : result.result === settings.UpdateCheck.NEWER ? tx('settings.about.newer', { version: result.newestVersion })
            : result.result === settings.UpdateCheck.NO_SOURCE ? tx('settings.about.no_source') : tx('settings.about.unreadable')}
        </span>}
      </span>
    </Row>
    <Row label={tx('service.about.service')}>
      <span class="row" style="gap:6px">
        <i class={cx('dot', s.conn.status === 'live' ? 'working' : 'waiting')} />
        {s.conn.status === 'live' ? tx('service.about.running') : tx('service.about.not_answering')}
        {status?.startedAt && <span class="muted">{tx('settings.about.started_at', { time: clock(timestampMs(status.startedAt)) })}</span>}
      </span>
    </Row>
    <Row label={!status ? tx('settings.about.database') : status.localStorage ? tx('settings.about.local_database') : tx('settings.about.server_database')}>
      <span class="row" style="gap:6px">{status && <><i class={cx('dot', status.databaseOk ? 'working' : 'failed')} />{status.databaseOk ? tx('settings.about.database_answers') : tx('service.about.not_answering')}</>}</span>
    </Row>
    <Row label={status?.localStorage ? tx('settings.about.local_secrets') : tx('settings.about.vault')}>
      <span class="row" style="gap:6px">{status && <><i class={cx('dot', status.vault === settings.VaultState.READY ? 'working' : 'failed')} />{VAULT[status.vault]?.() ?? ''}</>}</span>
    </Row>
    <Row label={tx('service.about.data_folder')}><span class="mono" style="overflow-wrap:anywhere">{status?.dataFolder ?? ''}</span></Row>
    <Row label={tx('service.about.machines')}>
      <a class="link" href={href('/machines')}>{tx('service.about.online_of_machines_online', status ? { online: status.machinesOnline, machines: status.machines } : { online, machines: s.machines.length })}</a>
    </Row>
    <Row label={tx('service.about.licence')}><span>{status?.licence ?? ''}</span></Row>
    <Row label={tx('service.about.restart_the_service')} hint={tx('service.about.agents_keep_their_place_web_connections')}>
      <button type="button" class="btn" onClick={restart}>
        <Icon name="rotate-ccw" size={13} />
        {tx('service.about.restart')}
      </button>
    </Row>
  </div>;
}
// The sections of Settings that a server makes real. The other sections are not connected.
const SERVER_SECTIONS: Record<string, ComponentType<ScreenProps>> = { 'stall-watch': ServerStandingRules };
const SETTINGS_SECTIONS: Record<string, ComponentType<ScreenProps>> = { models: ModelsPage, reports: SessionReports, backup: PortableBackup, remote: ServerRemote, git: GitModelLink, about: ServerAbout };
/** The section of Settings that a server draws: Connections with its connections, Defaults and the sections of sprint B with its settings, the others with its requests. */
const serverSection = (id: string): ComponentType<ScreenProps> | undefined =>
  id === 'stall-watch' && settings.settingsOffered() ? ServerStallWatch
    : id === 'workflow' ? (wf.workflowsOffered() ? ServerWorkflowDefaults : undefined)
    : id === 'connections' ? (connectionsOffered() || settings.settingsOffered() ? RealConnections : undefined)
    : id === 'defaults' ? (requestsOffered() || settings.settingsOffered() ? ServerDefaults : undefined)
    : settings.settingsOffered() && SETTINGS_SECTIONS[id] ? SETTINGS_SECTIONS[id]
    : requestsOffered() ? SERVER_SECTIONS[id] : undefined;

// ---- the stall watch and the workflow on a server (stage 2, part 9, sprint D) ------------------
// The mock's values, which a new server also holds.
const STALL_DEFAULTS = { on: true, workerMinutes: 10, leadMinutes: 20, assignedMinutes: 5, wakeOnce: true, replaceAfter: 3, usageWaitMinutes: 5, usageTries: 12, crashRestarts: 1, teamIdleMinutes: 60 };
/** A whole number that is saved when the field is left. A value outside its range is not sent, and the field shows the stored value again. */
function SavedNum({ id, value, unit, min, max, disabled, onSave }: { id: string; value: number | undefined; unit?: string; min: number; max: number; disabled?: boolean; onSave: (v: number) => unknown }) {
  const [draft, setDraft] = useState<string | null>(null);
  const commit = (text: string) => {
    setDraft(null);
    const v = Number(text);
    if (text !== '' && Number.isInteger(v) && v >= min && v <= max && v !== value) void onSave(v);
  };
  return <span class="row" style="gap:6px">
    <input id={id} class="input num-field" type="number" inputmode="numeric" min={min} max={max} disabled={disabled} value={draft ?? (value === undefined ? '' : String(value))}
      onInput={(e) => setDraft(e.currentTarget.value)} onBlur={(e) => commit(e.currentTarget.value)} />
    {unit && <span class="muted">{unit}</span>}
  </span>;
}
// Stall watch on a server: the rules of the service's settings, and the standing rules of the request service.
function ServerStallWatch(props: ScreenProps) {
  const { record, saving, save } = useServiceSettings();
  const w = record?.settings.stall ?? create(StallWatchSchema, STALL_DEFAULTS);
  const disabled = !record || saving;
  const set = (patch: Partial<typeof STALL_DEFAULTS>) => save((n) => { const next = n.stall ?? create(StallWatchSchema, STALL_DEFAULTS); Object.assign(next, patch); n.stall = next; });
  const num = (id: string, label: string, key: keyof typeof STALL_DEFAULTS, min: number, max: number, unit: string, hint?: string) => <Row label={label} id={id} hint={hint}>
    <SavedNum id={id} value={w[key] as number} min={min} max={max} unit={unit} disabled={disabled} onSave={(v) => set({ [key]: v })} />
  </Row>;
  return <div class="svc-rows" aria-busy={disabled}>
    <Row label={tx('service.stall_watch.stall_watch')} hint={tx('service.stall_watch.the_part_of_the_service_that')}>
      <Switch on={w.on} label={tx('service.stall_watch.stall_watch')} disabled={disabled} onChange={(v) => set({ on: v })} />
    </Row>
    <div class={cx('svc-group', !w.on && 'svc-off')}>
      <h3>{tx('service.stall_watch.stall_detection')}</h3>
      {num('sd-a', tx('service.stall_watch.assigned_not_started'), 'assignedMinutes', 1, 120, 'minutes')}
      {num('sd-w', tx('service.stall_watch.worker_no_output'), 'workerMinutes', 1, 240, 'minutes')}
      {num('sd-l', tx('service.stall_watch.lead_no_output'), 'leadMinutes', 1, 240, 'minutes')}
      <p class="muted">{tx('service.stall_watch.board_recovery')}</p>
      {num('sd-r', tx('service.stall_watch.replace_the_worker'), 'replaceAfter', 1, 9, 'stalls', tx('service.stall_watch.after_this_many_stalls_in_a'))}
      <h3>{tx('service.stall_watch.failure_handling')}</h3>
      {num('sd-c', tx('service.stall_watch.wait_after_a_usage_limit'), 'usageWaitMinutes', 1, 120, 'minutes')}
      {num('sd-cr', tx('service.stall_watch.try_again'), 'usageTries', 0, 99, 'times', tx('service.stall_watch.then_the_agent_stops_and_the'))}
      {num('sd-x', tx('service.stall_watch.restart_after_a_crash'), 'crashRestarts', 0, 9, 'times')}
      {num('sd-i', tx('service.stall_watch.close_an_idle_team'), 'teamIdleMinutes', 5, 1440, 'minutes', tx('service.stall_watch.a_team_with_no_work_for'))}
      {requestsOffered() && <>
        <h3>{tx('service.stall_watch.approvals')}</h3>
        <ServerStandingRules {...props} />
      </>}
    </div>
  </div>;
}
// Workflow on a server: the order of the overrides, "Check again", and the defaults of new projects, which are the
// settings of the service's override. A change clones the shipped workflow as the service's override when none exists.
function ServerWorkflowDefaults({ s }: ScreenProps) {
  const [folder, setFolder] = useState('');
  const [folderDraft, setFolderDraft] = useState<string | null>(null);
  const [entries, setEntries] = useState<wf.WorkflowEntry[] | null>(null);
  const [base, setBase] = useState<{ version: number; workflow: wf.Workflow } | null>(null);
  const [busy, setBusy] = useState(false), [error, setError] = useState('');
  const [checked, setChecked] = useState<'loading' | { at: number; same: boolean } | null>(null);
  const [scope] = useState(server.captureSession);
  const mark = (list: wf.WorkflowEntry[]) => list.map((e) => `${e.scope}:${e.repositoryId ?? ''}:${e.version}`).join(',');
  const load = async () => {
    const { entries: list, folder: activeFolder } = await wf.listWorkflowSettings();
    const own = list.find((e) => e.scope === wf.WorkflowScope.SERVICE);
    const r = await wf.readWorkflow(own ? { scope: wf.WorkflowScope.SERVICE, folder: activeFolder } : { scope: wf.WorkflowScope.SHIPPED });
    if (!scope?.isCurrent()) return list;
    setEntries(list); setFolder(activeFolder); setBase({ version: own ? r.version : 0, workflow: r.workflow! }); setError('');
    return list;
  };
  useEffect(() => { load().catch((e) => { if (scope?.isCurrent()) setError(wf.failure(e)); }); }, []);
  const service = entries?.find((e) => e.scope === wf.WorkflowScope.SERVICE);
  const values = base ? wf.settingsOf(base.workflow) : undefined;
  const change = async (edit: (n: NonNullable<typeof values>) => void) => {
    if (!base || busy) return;
    const next = wf.copyWorkflow(base.workflow);
    next.settings = wf.settingsOf(next);
    edit(next.settings);
    setBusy(true);
    try { await wf.saveWorkflow({ scope: wf.WorkflowScope.SERVICE, folder }, base.version, next); await load(); markSaved(); }
    catch (e) { act.toast(wf.failure(e), 'error'); await load().catch(() => {}); }
    finally { if (scope?.isCurrent()) setBusy(false); }
  };
  const checkAgain = async () => {
    if (busy || checked === 'loading') return;
    const before = entries ? mark(entries) : '';
    const next = folderDraft?.trim() ?? folder;
    const changed = next !== folder;
    setChecked('loading');
    try {
      if (changed) {
        await wf.setWorkflowFolder(next, folder);
        if (scope?.isCurrent()) setFolderDraft(null);
      }
      const list = await load();
      if (scope?.isCurrent()) {
        setChecked({ at: Date.now(), same: !changed && mark(list) === before });
        if (changed) markSaved();
      }
    } catch (e) { if (scope?.isCurrent()) { setChecked(null); setError(wf.failure(e)); } }
  };
  const disabled = !values || busy || checked === 'loading';
  return <div class="svc-rows" aria-busy={!entries || busy}>
    {error && <p class="error-text" role="alert" style="margin:0">{error}</p>}
    <Row label={tx('service.workflow_settings.workflow')} hint={tx('service.workflow_settings.lgtm_studio_ships_one_workflow_override')}>
      <span class="row"><a class="link" href={href('/workflows')} style="font-weight:var(--weight-medium)">{tx('service.workflow_settings.build_loop')}</a><span class="badge outline">{tx('service.workflow_settings.default')}</span></span>
    </Row>
    <Row label={tx('service.workflow_settings.your_overrides')} id="wf-path" hint={tx('service.workflow_settings.files_here_replace_the_default_workflow')} top>
      <form class="row" onSubmit={(e) => { e.preventDefault(); void checkAgain(); }}>
        <input id="wf-path" class="input mono grow" value={folderDraft ?? folder} spellcheck={false} disabled={disabled}
          onInput={(e) => setFolderDraft(e.currentTarget.value)} />
        <button type="submit" class="btn" disabled={busy || checked === 'loading'} aria-busy={checked === 'loading'}>
          {checked === 'loading' ? tx('service.workflow_settings.checking') : tx('service.workflow_settings.check_again')}
        </button>
      </form>
      <ul class="svc-lines" aria-label={tx('service.workflow_settings.your_overrides')}>
        <li>
          <Icon name={service ? 'circle-check' : 'circle'} size={14} class={service ? 'success-text' : 'faint'} />
          <span class="mono">build-loop.json</span>
          <span class="muted">{!entries ? '' : service ? tx('workflows.workflows.version', { version: service.version }) : tx('service.workflow_settings.not_found_the_default_is_used')}</span>
        </li>
      </ul>
      {checked && checked !== 'loading' && <span class="svc-hint" role="status">{checked.same ? tx('service.workflow_settings.checked_at_clock_nothing_changed', { clock: clock(checked.at) }) : tx('settings.workflow.checked_at', { clock: clock(checked.at) })}</span>}
    </Row>
    <Row label={tx('service.workflow_settings.one_repository')} hint={tx('service.workflow_settings.a_lgtm_folder_in_a_repository')} top>
      <ul class="svc-lines" aria-label={tx('service.workflow_settings.one_repository')}>
        {s.repos.map((r) => { const own = entries?.find((e) => e.scope === wf.WorkflowScope.REPOSITORY && e.repositoryId === r.id);
          return <li key={r.id}>
            <Icon name="folder-git-2" size={14} class="faint" />
            <a class="link mono" href={href('/r/' + r.id)}>{r.name}</a>
            {own ? <><span class="mono">.lgtm/build-loop.json</span><span class="muted">{tx('workflows.workflows.version', { version: own.version })}</span></>
              : <span class="muted">{entries ? tx('service.workflow_settings.no_lgtm_folder') : ''}</span>}
          </li>; })}
      </ul>
    </Row>
    <Row label={tx('service.workflow_settings.write_tests_first')} hint={tx('service.workflow_settings.new_projects_start_with_tests_on')}>
      <Switch on={values?.testsFirst} label={tx('service.workflow_settings.write_tests_first')} disabled={disabled} onChange={(v) => void change((n) => { n.testsFirst = v; })} />
    </Row>
    <Row label={tx('service.workflow_settings.agent_review')} hint={tx('service.workflow_settings.reviewers_score_each_change_in_rounds')}>
      <Switch on={values?.agentReview} label={tx('service.workflow_settings.agent_review')} disabled={disabled} onChange={(v) => void change((n) => { n.agentReview = v; })} />
    </Row>
    <Row label={tx('service.workflow_settings.review_rounds')} id="wf-r" hint={tx('service.workflow_settings.a_minor_finding_scores_1_point')}>
      <SavedNum id="wf-r" value={values?.fullRounds} min={1} max={20} unit="at most" disabled={disabled} onSave={(v) => change((n) => { n.fullRounds = v; })} />
    </Row>
  </div>;
}

function AppearanceFonts({ prefs }: { prefs: State['prefs'] }) {
  const [nameDraft, setNameDraft] = useState<string | null>(null);
  const [sizeDraft, setSizeDraft] = useState<string | null>(null);
  const previewLabel = tx('service.appearance.terminal_preview_label');
  const saveName = (value: string) => {
    const name = normalizeTerminalFontName(value);
    setNameDraft(null);
    if (name === prefs.terminalFontName) return;
    act.setPref('terminalFontName', name);
    markSaved();
  };
  const saveSize = (size: number) => {
    if (size === prefs.termFont) return;
    act.setPref('termFont', size);
    markSaved();
  };
  return <section class="svc-group svc-fonts" aria-labelledby="appearance-fonts">
    <h3 id="appearance-fonts">{tx('service.appearance.fonts')}</h3>
    <Row label={tx('service.appearance.interface_font')} id="appearance-interface-font">
      <select id="appearance-interface-font" class="select" value={prefs.interfaceFont} onChange={(e) => {
        act.setPref('interfaceFont', e.currentTarget.value === 'system' ? 'system' : 'inter');
        markSaved();
      }}>
        <option value="inter">{tx('service.appearance.inter_font')}</option>
        <option value="system">{tx('service.appearance.system_font')}</option>
      </select>
    </Row>
    <Row label={tx('service.appearance.terminal_and_code')} id="appearance-terminal-font" top>
      <input id="appearance-terminal-font" class="input mono svc-font-name" list="appearance-font-names"
        aria-describedby="appearance-font-hint" value={nameDraft ?? prefs.terminalFontName} spellcheck={false}
        onInput={(e) => setNameDraft(e.currentTarget.value)}
        onBlur={(e) => saveName(e.currentTarget.value)}
        onKeyDown={(e) => {
          if (e.key !== 'Enter' || e.isComposing) return;
          e.preventDefault();
          saveName(e.currentTarget.value);
        }} />
      <datalist id="appearance-font-names">
        {terminalFontSuggestions.map((name) => <option key={name} value={name} />)}
      </datalist>
      <small id="appearance-font-hint" class="svc-hint">{tx('service.appearance.font_name_hint')}</small>
    </Row>
    <Row label={tx('service.appearance.terminal_size')} id="appearance-terminal-size">
      <span class="row">
        <input id="appearance-terminal-size" class="input num-field" type="number" inputmode="numeric"
          min={minTerminalSize} max={maxTerminalSize} value={sizeDraft ?? prefs.termFont} aria-describedby="appearance-font-unit"
          onInput={(e) => {
            const { value, valueAsNumber } = e.currentTarget;
            setSizeDraft(value);
            if (valueAsNumber === clampTerminalSize(valueAsNumber)) saveSize(valueAsNumber);
          }}
          onBlur={(e) => {
            if (Number.isFinite(e.currentTarget.valueAsNumber)) saveSize(clampTerminalSize(e.currentTarget.valueAsNumber));
            setSizeDraft(null);
          }}
          onKeyDown={(e) => { if (e.key === 'Enter') e.currentTarget.blur(); }} />
        <span id="appearance-font-unit" class="muted">{tx('service.appearance.pixels')}</span>
      </span>
    </Row>
    <Row label={tx('service.appearance.ligatures')}>
      <Switch label={tx('service.appearance.ligatures')} on={prefs.terminalLigatures} onChange={(v) => { act.setPref('terminalLigatures', v); markSaved(); }} />
    </Row>
    <Row label={previewLabel} top>
      <pre class="svc-font-preview" role="group" aria-label={previewLabel}
        style={nameDraft === null ? undefined : { '--font-mono': terminalFontStack(nameDraft) }}>
        {tx('service.appearance.terminal_preview')}
      </pre>
    </Row>
  </section>;
}

function Appearance({ s }: ScreenProps) {
  const p = s.prefs;
  return <div class="svc-rows">
    <Row label={tx('service.appearance.theme')} hint={tx('service.appearance.field_is_the_light_palette_dusk')}>
      <Seg label={tx('service.appearance.theme')} value={p.theme} onChange={(v) => { act.setPref('theme', v); markSaved(); }} options={[{ id: 'light', label: tx('service.appearance.field'), icon: 'sun' }, { id: 'dark', label: tx('service.appearance.dusk'), icon: 'moon' }, { id: 'system', label: tx('service.appearance.match_system'), icon: 'monitor' }]} />
    </Row>
    <Row label={tx('service.appearance.density')} hint={tx('service.appearance.compact_fits_more_rows_regular_gives')}>
      <Seg label={tx('service.appearance.density')} value={p.density} onChange={(v) => { act.setPref('density', v); markSaved(); }} options={[{ id: 'compact', label: tx('service.appearance.compact') }, { id: 'regular', label: tx('service.appearance.regular') }]} />
    </Row>
    <Row label={tx('service.appearance.sidebar')} hint={tx('service.appearance.fold_it_to_a_rail_of')}>
      <Switch on={p.sidebarFolded} label={tx('service.appearance.fold_the_sidebar')} onChange={(v) => { act.setPref('sidebarFolded', v); markSaved(); }} />
    </Row>
    <AppearanceFonts prefs={p} />
    <Row label={tx('service.appearance.preview')} top>
      <div class="svc-preview" aria-hidden="true">
        <div class="list-row" aria-selected="true">
          <i class="dot waiting" />
          <b style="font-weight:var(--weight-medium)">{tx('service.appearance.build_lead')}</b>
          <span class="muted grow truncate">{tx('service.appearance.waiting_for_your_answer')}</span>
          <span class="warn-text" style="font-size:var(--text-sm)">{tx('service.appearance.18_min')}</span>
        </div>
        <div class="list-row">
          <i class="dot working" />
          <b style="font-weight:var(--weight-medium)">{tx('service.appearance.builder_1')}</b>
          <span class="muted grow truncate">{tx('service.appearance.editing_sidebar_tsx')}</span>
          <span class="tag">{tx('service.appearance.ls_a01_14')}</span>
        </div>
        <div class="list-row">
          <i class="dot idle" />
          <b style="font-weight:var(--weight-medium)">{tx('service.appearance.test_runner')}</b>
          <span class="muted grow truncate">{tx('service.appearance.idle')}</span>
        </div>
        <div class="row" style="padding:8px var(--inset) 4px">
          <button type="button" class="btn primary" tabindex={-1}>{tx('service.appearance.allow')}</button>
          <button type="button" class="btn" tabindex={-1}>{tx('service.appearance.deny')}</button>
          <input class="input" tabindex={-1} placeholder={tx('service.appearance.or_type_another_answer')} />
        </div>
      </div>
    </Row>
  </div>;
}
// The server reaches GitHub through a GitHub App. The owner decided on 2026-11-24 that agents push
// and open pull requests as the app's bot unless the owner chooses "me", here or for one project.
const GITHUB_AS: [id: string, label: string][] = [['bot', tx('service.github_as.the_bot')], ['me', tx('service.settings_actions.me')]];
const githubModeLabel = (mode: GithubMode) =>
  tx(mode === GithubMode.APP ? 'service.connections.github_app' :
    mode === GithubMode.SIGN_IN ? 'service.connections.github_sign_in' : 'service.connections.personal_token');
const githubAccountKey = (a: GitHubAccountRow) => a.connectedBy + ':' + a.login.toLowerCase();
const GITHUB_MODES = [GithubMode.APP, GithubMode.TOKEN, GithubMode.SIGN_IN];

// The sign-in answers first for the repositories that it covers in every mode, so the hint says so (issue 2095).
function GitHubConnectionMode({ mode, choices, busy }: { mode: GithubMode; choices: GithubMode[]; busy: boolean }) {
  const { record, saving, save } = useServiceSettings();
  const label = tx('service.connections.github_uses');
  const hint = mode === GithubMode.SIGN_IN ? tx('service.connections.sign_in_mode_other_repositories') :
    choices.includes(GithubMode.SIGN_IN) ? tx('service.connections.sign_in_answers_first') : undefined;
  return <Row label={label} hint={hint}>
    <div class="seg" role="group" aria-label={label} aria-busy={!record || saving}>
      {choices.map((choice) =>
        <button type="button" key={choice} aria-pressed={mode === choice} disabled={!record || saving || busy}
          onClick={() => { if (choice !== mode) void save((next) => { next.githubMode = choice; }); }}>
          {githubModeLabel(choice)}
        </button>)}
    </div>
  </Row>;
}

function ConnectGitHubDialog({ scope, signal, onClose, onConnected }: {
  scope: server.SessionScope; signal: AbortSignal; onClose: () => void; onConnected: (account: GitHubAccountRow) => void;
}) {
  const [organization, setOrganization] = useState('');
  const [forOrganization, setForOrganization] = useState(false);
  const [token, setToken] = useState('');
  const [sending, setSending] = useState<'app' | 'token' | null>(null);
  const [error, setError] = useState('');
  const manifestForm = useRef<HTMLFormElement>(null);
  const manifestField = useRef<HTMLInputElement>(null);
  const org = organization.trim();
  const current = () => scope.isCurrent() && !signal.aborted;
  const close = () => { if (!sending) onClose(); };
  const connect = async (kind: 'app' | 'token') => {
    if (sending) return;
    setSending(kind);
    setError('');
    try {
      if (kind === 'token') {
        const account = await connectAccount(scope, token.trim());
        if (current() && account) onConnected(account);
      } else {
        const { postAddress, manifest } = await startGitHubApp(scope, forOrganization ? org : undefined, signal);
        if (!current() || !manifestForm.current || !manifestField.current) return;
        const action = githubWebAddress(postAddress);
        if (!action || !manifest) throw new Error(tx('service.connections.invalid_github_address'));
        manifestForm.current.action = action;
        manifestForm.current.target = githubWindow();
        manifestField.current.value = manifest;
        manifestForm.current.submit();
      }
    } catch (e) {
      if (current()) setError(actionText(e));
    } finally {
      if (current()) setSending(null);
    }
  };
  return <Dialog title={tx('service.connections.connect_github')} onClose={close} foot={
    <button type="button" class="btn" disabled={!!sending} onClick={close}>{tx('service.watched_add_repository.cancel')}</button>
  }>
    <form class="stack" style="gap:var(--space-2)" aria-busy={sending === 'app'} onSubmit={(e) => { e.preventDefault(); void connect('app'); }}>
      <div class="row" role="radiogroup" aria-label={tx('service.connections.app_account')} style="gap:var(--space-3);flex-wrap:wrap">
        <label class="row"><input type="radio" name="app-account" checked={!forOrganization} disabled={!!sending}
          onChange={() => { setForOrganization(false); setError(''); }} /> {tx('service.connections.my_account')}</label>
        <label class="row"><input type="radio" name="app-account" checked={forOrganization} disabled={!!sending}
          onChange={() => { setForOrganization(true); setError(''); }} /> {tx('service.connections.organization')}</label>
      </div>
      {forOrganization && <div class="field" style="margin:0">
        <label for="cn-org">{tx('service.connections.organization_name')}</label>
        <input id="cn-org" class="input" value={organization} disabled={!!sending} spellcheck={false} autocapitalize="off"
          onInput={(e) => { setOrganization(e.currentTarget.value); setError(''); }} />
      </div>}
      <div><button type="submit" class="btn primary" disabled={!!sending || (forOrganization && !org)}>
        {sending === 'app' ? tx('repositories.tracking.connecting') : tx('service.connections.create_github_app')}
      </button></div>
    </form>
    <form class="stack" style="gap:var(--space-2);border-top:1px solid var(--color-line);padding-top:var(--space-3)"
      aria-busy={sending === 'token'} onSubmit={(e) => { e.preventDefault(); void connect('token'); }}>
      <h3>{tx('service.connections.use_personal_token')}</h3>
      <div class="field" style="margin:0">
        <label for="cn-token">{tx('repositories.tracking.token')}</label>
        <input id="cn-token" class="input mono" type="password" autocomplete="off" spellcheck={false} maxLength={TOKEN_BYTES}
          value={token} disabled={!!sending} onInput={(e) => { setToken(e.currentTarget.value); setError(''); }} />
      </div>
      <div><button type="submit" class="btn" disabled={!!sending || !token.trim()}>
        {sending === 'token' ? tx('repositories.tracking.connecting') : tx('repositories.tracking.connect')}
      </button></div>
    </form>
    {error && <p class="error-text" role="alert" style="margin:0;overflow-wrap:anywhere">{error}</p>}
    <form ref={manifestForm} method="post" hidden>
      <input ref={manifestField} type="hidden" name="manifest" />
    </form>
  </Dialog>;
}

// Connections on a server lists both kinds, including both rows when the same login connects twice.
function RealConnections({ s }: ScreenProps) {
  const [scope] = useState(server.captureSession);
  const [lifetime] = useState(() => new AbortController());
  const [snapshot, setSnapshot] = useState<GitHubConnections>();
  const [loadError, setLoadError] = useState('');
  const [callbackError] = useQuery('github_app_error');
  const [adding, setAdding] = useState(false);
  const [removing, setRemoving] = useState<string>();
  const [authorizing, setAuthorizing] = useState<string>();
  const now = useNow();
  const connections = connectionsOffered();
  const hasSettings = settings.settingsOffered();
  const savedMode = hasSettings ? settings.serviceSettings()?.settings.githubMode : undefined;
  useEffect(() => {
    if (scope && connections) {
      readGitHubConnections(scope, lifetime.signal).then((list) => {
        if (!lifetime.signal.aborted) setSnapshot(list);
      }, (e) => {
        if (!lifetime.signal.aborted && !server.expireSession(scope, e)) setLoadError(server.reason(e));
      });
    }
    return () => lifetime.abort();
  }, []);
  const list = snapshot?.accounts ?? [];
  const appConnected = list.some((a) => a.connectedBy === GithubMode.APP);
  const kinds = GITHUB_MODES.filter((kind) => list.some((a) => a.connectedBy === kind));
  const both = kinds.length > 1;
  const mode = both ? (savedMode && kinds.includes(savedMode) ? savedMode : snapshot?.modeInUse || GithubMode.UNSPECIFIED) :
    kinds[0] ?? GithubMode.UNSPECIFIED;
  const busy = !!removing || !!authorizing;
  const current = () => !!scope?.isCurrent() && !lifetime.signal.aborted;
  const tracked = (login: string) => s.repos.filter((r) => githubRepositoryOwner(r.remote) === login.toLowerCase()).length;
  const connected = (account: GitHubAccountRow) => {
    setSnapshot((previous) => previous && {
      ...previous, accounts: [...previous.accounts.filter((a) => githubAccountKey(a) !== githubAccountKey(account)), account],
    });
    setAdding(false);
    act.toast(tx('service.connect_git_hub.github_connected_to_next', { next: account.login }));
  };
  const disconnect = async (account: GitHubAccountRow) => {
    if (!scope || busy) return;
    const key = githubAccountKey(account);
    setRemoving(key);
    try {
      await disconnectGitHub(scope, account);
      if (!current()) return;
      setSnapshot((previous) => previous && { ...previous, accounts: previous.accounts.filter((a) => githubAccountKey(a) !== key) });
      act.toast(tx('repositories.tracking.removed_login', { login: account.login }));
    } catch (e) {
      if (current()) act.toast(actionText(e), 'error');
    } finally {
      if (current()) setRemoving(undefined);
    }
  };
  const remove = (account: GitHubAccountRow) => act.confirm({
    title: tx('service.connections.remove_a', { a: account.login }),
    body: tx(account.connectedBy === GithubMode.APP ? 'service.connections.remove_app_body' : 'repositories.tracking.remove_account_body', { login: account.login }),
    action: tx('service.connections.remove'), danger: true, onConfirm: () => { void disconnect(account); },
  });
  const authorize = async (account: GitHubAccountRow) => {
    if (!scope || busy) return;
    setAuthorizing(githubAccountKey(account));
    try {
      const address = await authorizeGitHubApp(scope, account.login, lifetime.signal);
      if (!current()) return;
      const target = githubWebAddress(address);
      if (!target) throw new Error(tx('service.connections.invalid_github_address'));
      window.open(target, githubWindow());
    } catch (e) {
      if (current()) act.toast(actionText(e), 'error');
    } finally {
      if (current()) setAuthorizing(undefined);
    }
  };
  return <div class="svc-rows">
    {connections && <div class="cn-block">
      <div class="cn-head">
        <h3>{tx('service.connections.github')}</h3>
        {snapshot && <button type="button" class="btn sm" disabled={busy} onClick={() => setAdding(true)}>
          <Icon name="plus" size={13} />{list.length ? tx('service.connections.connect_another_account') : tx('service.connections.connect_github')}
        </button>}
      </div>
      {adding && scope && <ConnectGitHubDialog scope={scope} signal={lifetime.signal} onClose={() => setAdding(false)} onConnected={connected} />}
      {(callbackError || loadError) && <p class="error-text" role="alert" style="margin:0;overflow-wrap:anywhere">{callbackError || loadError}</p>}
      {both && hasSettings && <GitHubConnectionMode mode={mode} choices={kinds} busy={busy} />}
      <div style="overflow-x:auto">
        <table class="table cn-table">
          <thead><tr>
            <th>{tx('service.connections.account')}</th>
            {appConnected && <><th>{tx('service.connections.access')}</th><th>{tx('service.connections.bot')}</th><th>{tx('service.connections.me')}</th></>}
            <th class="num">{tx('service.connections.repositories_here')}</th><th />
          </tr></thead>
          <tbody aria-busy={!snapshot && !loadError}>
            {snapshot && list.length === 0 && <tr><td colspan={3} class="muted" data-empty>{tx('service.connections.not_connected')}</td></tr>}
            {list.map((a) => {
              const app = a.connectedBy === GithubMode.APP;
              const kind = a.kind === GithubAccountKind.ORGANIZATION ? tx('service.connections.organization') :
                a.kind === GithubAccountKind.PERSONAL ? tx('service.connections.personal') : '';
              const key = githubAccountKey(a);
              const appLink = githubWebAddress(a.appLink);
              const installationLink = githubWebAddress(a.installationLink);
              return <tr key={key}>
                <td>
                  <span class="mono">{a.login}</span>
                  {kind && <> <span class="muted">{kind}</span></>}
                  <div>{githubModeLabel(a.connectedBy)}</div>
                  {a.connectedAt ? <div class="muted">{since(a.connectedAt, now)}</div> : null}
                  {a.refused && <div class="error-text">{tx('repositories.tracking.refused_by_github')}</div>}
                </td>
                {appConnected && <>
                  <td>{app ? a.allRepositories ? tx('service.connections.all_repositories') :
                    tx('service.connections.count_repositories', { count: a.repositoryCount }) : '—'}</td>
                  <td>{app ? <>
                    <div class="mono">{a.botName || '—'}</div>
                    {appLink && <div><a class="link" href={appLink} target="_blank" rel="noopener">{tx('service.connections.app_on_github')}</a></div>}
                    {installationLink && <div><a class="link" href={installationLink} target="_blank" rel="noopener">{tx('service.connections.installation_on_github')}</a></div>}
                  </> : '—'}</td>
                  <td>{app ? a.ownerAuthorized ? tx('service.connections.authorized') : <>
                    <div>{tx('service.connections.not_authorized')}</div>
                    <button type="button" class="btn sm" disabled={busy} aria-busy={authorizing === key}
                      onClick={() => void authorize(a)}>{tx('service.connections.authorize_on_github')}</button>
                  </> : '—'}</td>
                </>}
                <td class="num">{tracked(a.login) || '—'}</td>
                <td class="cn-act"><button type="button" class="btn sm ghost" aria-label={tx('service.connections.remove_a_2', { a: a.login })}
                  disabled={busy || settings.settingsSaving()} aria-busy={removing === key} onClick={() => remove(a)}>{tx('service.connections.remove')}</button></td>
              </tr>;
            })}
          </tbody>
        </table>
      </div>
    </div>}
    {hasSettings && (mode === GithubMode.APP || (!connections && savedMode !== GithubMode.TOKEN)) && <GitHubAs />}
  </div>;
}
function GitModelLink() {
  return <p>{tx('service.git_model_link.choose_one_writer_for_commit_and', { a: (children) => <a class="link" href={href('/settings?section=models')}>{children}</a> })}</p>;
}

const SECTIONS: [id: string, label: string, icon: string, body: ComponentType<ScreenProps> | undefined, sub: string][] = [
  ['appearance', tx('service.section.appearance'), 'palette', Appearance, tx('service.sections.theme_density_and_sidebar')],
  ['defaults', tx('service.section.defaults'), 'sliders-horizontal', undefined, tx('service.sections.starting_settings_for_new_agents')],
  ['remote', tx('service.sections.remote_access'), 'wifi', undefined, tx('service.sections.access_from_other_devices')],
  ['stall-watch', tx('service.sections.stall_watch'), 'timer', undefined, tx('service.sections.detection_of_stalled_agents')],
  ['workflow', tx('service.section.workflow'), 'workflow', undefined, tx('service.sections.the_build_loop_and_its_overrides')],
  ['models', tx('service.section.models'), 'sliders-horizontal', undefined, tx('service.sections.guide_and_ranked_defaults_for_each')],
  ['git', tx('service.sections.git_messages'), 'git-commit-horizontal', undefined, tx('service.sections.one_writer_for_commit_and_pull')],
  ['connections', tx('service.section.connections'), 'plug', undefined, tx('service.sections.connected_accounts_and_services')],
  ['reports', tx('reports.title'), 'file-text', undefined, tx('reports.subtitle')],
  ['backup', tx('backup.title'), 'archive-restore', undefined, tx('backup.subtitle')],
  ['chrome', tx('browser.chrome.title'), 'monitor', ExternalChrome, tx('browser.chrome.subtitle')],
  ['debug', tx('debug.title'), 'terminal', Diagnostics, tx('debug.subtitle')],
  ['about', tx('service.section.about'), 'info', undefined, tx('service.sections.version_and_service_status')],
];
const sectionAvailable = (id: string) => (id !== 'debug' || diagnosticsOffered()) && (id !== 'chrome' || !!window.studioBrowserAgent);
// The owner asked on 2026-11-24 to move Machines, Harnesses, Notifications and Workflows into Settings.
// Each keeps its own address and opens beside the same list as the sections of the service's settings.
const SETTINGS_PAGES: [id: string, label: string, icon: string][] = [['machines', tx('service.service_tabs.machines'), 'server'], ['harnesses', tx('service.service_tabs.harnesses'), 'key-round'], ['addons', tx('addons.page.title'), 'package'], ['notifications', tx('service.service_tabs.notifications'), 'smartphone'], ['workflows', tx('service.service_tabs.workflows'), 'workflow']];
/** Settings: one list of its pages and sections on the left, and the open one beside it. */
export function SettingsShell({ s, current, children }: { s: State; current: string; children: ComponentChildren }) {
  const settingsNav = useRef<HTMLElement>(null);
  useEffect(() => { settingsNav.current?.querySelector('[aria-current="page"]')?.scrollIntoView({ block: 'nearest', inline: 'nearest' }); }, [current]);
  const failed = (s.notifications || []).filter((x) => x.delivery === 'failed').length;
  return <div class="view-body svc-shell">
    <div class="svc-settings">
      <nav class="svc-nav" ref={settingsNav} aria-label={tx('service.settings_shell.settings')}>
        {[...SETTINGS_PAGES, ...(agentFilesOffered() ? [['agent-files', tx('agent_files.nav'), 'file-text'] as [string, string, string]] : [])].map(([id, label, icon]) => <a key={id} class="nav-item" href={href(id === 'addons' ? '/settings?section=addons' : '/' + id)} aria-current={current === id ? 'page' : undefined}>
          <Icon name={icon} size={15} />
          <span>{label}</span>
          {id === 'machines' && <span class="muted svc-nav-n">{tx('service.settings_shell.online_of_machines_online', { online: s.machines.filter((m) => m.status === 'online').length, machines: s.machines.length })}</span>}
          {id === 'notifications' && failed > 0 && <span class="count error">{failed}</span>}
        </a>)}
        <span class="svc-nav-sep" />
        {SECTIONS.filter(([id]) => sectionAvailable(id)).map(([id, label, icon]) => <a key={id} class="nav-item" href={href('/settings?section=' + id)} aria-current={current === id ? 'page' : undefined}>
          <Icon name={icon} size={15} />
          <span>{label}</span>
        </a>)}
      </nav>
      {children}
    </div>
  </div>;
}
export function ServiceSettings({ s, route }: { s: State; route: Route }) {
  const want = route.query.get('section');
  useEffect(() => { if (want === 'notifications') go('/notifications'); }, [want]);
  if (want === 'addons') return <SettingsShell s={s} current="addons"><AddonsPage s={s} Switch={Switch} /></SettingsShell>;
  const sections = SECTIONS.filter(([id]) => sectionAvailable(id));
  const cur = sections.find((x) => x[0] === want) || sections[0]!; const Body = cur[3];
  // The sections that only read and write the service's settings need nothing else from the server.
  const ServerBody = cur[0] === 'debug' || cur[0] === 'chrome' ? Body : serverSection(cur[0]);
  return <SettingsShell s={s} current={cur[0]}>
    <div class="svc-pane" data-main>
      {cur[0] !== 'appearance' && !ServerBody ? <NotConnected what="This page" /> : <>
        {cur[0] !== 'models' && <div class="page-head"><h1 class="page-title">{cur[1]}</h1><span class="sub">{cur[4]}</span><Saved s={s} /></div>}
        {ServerBody ? <ServerBody key={'server-' + cur[0]} s={s} /> : Body && <Body key={cur[0]} s={s} />}
      </>}
    </div>
  </SettingsShell>;
}

// ---- one project's settings --------------------------------------------------------
export const ProjectSettingRow = ({ label, hint, children, id, top }: RowProps) => <div class={cx('svc-row', top && 'top')}>
  <div class="svc-label">
    <span class="setting-label"><label for={id}>{label}</label>{hint && <SettingHelp label={label}>{hint}</SettingHelp>}</span>
  </div>
  <div class="svc-control">{children}</div>
</div>;
/** A long path or branch is cut at its start, and this mark keeps its letters in reading order. */
const ltr = (text: string | undefined) => '\u200e' + (text || '');

// ---- one project's settings on a server (stage 1, part 2) ------------------------------
/**
 * Project Settings → Agents → Permissions of a project on a server: the level of the project's lead. The server
 * stores the level and the lead's session takes it; lowering the lead also lowers its running workers above it.
 * Until the session took the level, the agent's record names it as requested.
 */
export function RealProjectSettings({ s, project: p }: { s: State; project: Project }) {
  const scope = server.captureSession();
  const lead = byId(s.agents, p.lead);
  const record = scope && lead ? retainedAgent(scope, lead.id)?.agent : undefined;
  const interactive = record?.runMode === RunMode.INTERACTIVE;
  const requested = record?.requestedLevel !== undefined ? permissionMode(record.requestedLevel) : '';
  const pending = !!scope && !!lead && agentLevelPending(scope, lead.id);
  const [draft, setDraft] = useState<string>();
  // A new stored value replaces an unsaved choice before the page is drawn, so a choice made right after stays.
  useLayoutEffect(() => setDraft(undefined), [lead?.permission, requested]);
  const value = draft ?? (requested || lead?.permission || '');
  const change = async (mode: string) => {
    if (!lead || !scope || pending || mode === value) return;
    setDraft(mode);
    const stored = await act.setAgentLevel(lead.id, mode);
    if (!scope.isCurrent()) return;
    if (stored === true) markSaved();
    else setDraft(undefined);
  };
  // The lead's model and effort, by the same call as the composer's menus. Stage 2, part 8.
  const storedMenus = scope && lead ? agentChoiceMenus(scope, lead.id) : undefined;
  const choicesBusy = !!scope && !!lead && agentChoicesPending(scope, lead.id);
  const choicesDisabled = choicesBusy || !!storedMenus?.readOnly;
  const harness = record?.harness ?? '';
  const machineId = record?.runnerId ?? '';
  const signIns = useSignIns(SIGN_IN_HARNESSES.includes(harness) ? scope : null);
  const showSignIns = signInsOffered() && SIGN_IN_HARNESSES.includes(harness);
  const subscriptions = ofHarness(signIns.rows, harness);
  const [choiceDraft, setChoiceDraft] = useState<{ model: string; effort: string | undefined; signInId?: string }>();
  useLayoutEffect(() => setChoiceDraft(undefined), [lead?.id, record?.signInId, storedMenus?.model?.id, storedMenus?.effort?.id, storedMenus?.pending]);
  const accountMenus = (id: string) => scope && lead ? agentChoiceMenus(scope, lead.id, id) : undefined;
  const menus = choiceDraft?.signInId ? accountMenus(choiceDraft.signInId) : storedMenus;
  const signInValue = choiceDraft?.signInId ?? record?.signInId ?? '';
  const harnessLabel = HARNESSES[harness]?.name ?? harness;
  const modelValue = choiceDraft?.model ?? menus?.model?.id ?? '';
  const efforts = choiceDraft ? menus?.models.find((m) => m.id === choiceDraft.model)?.efforts ?? [] : menus?.efforts ?? [];
  const effortValue = choiceDraft ? choiceDraft.effort ?? '' : menus?.effort?.id ?? '';
  const choose = async (model: string, effort: string | undefined, signInId = choiceDraft?.signInId) => {
    if (!lead || !scope || choicesDisabled) return;
    if (signInId && (!signIns.ready || !subscriptions.some((x) => x.id === signInId && x.enabled && usableOn(x, machineId)))) return;
    const offered = agentChoiceMenus(scope, lead.id, signInId)?.models.find((m) => m.id === model);
    if (!offered || (effort !== undefined && !offered.efforts.some((e) => e.id === effort))) return;
    setChoiceDraft({ model, effort, ...(signInId !== undefined && { signInId }) });
    const stored = await setAgentChoicesOnServer(scope, lead.id, {
      modelId: model, ...(effort !== undefined && { effortId: effort }), ...(signInId !== undefined && { signInId }),
    });
    if (!scope.isCurrent()) return;
    if (stored) markSaved();
    else setChoiceDraft(undefined);
  };
  const chooseModel = (model: string) => {
    const offered = menus?.models.find((m) => m.id === model)?.efforts ?? [];
    void choose(model, offered.some((e) => e.id === effortValue) ? effortValue : undefined);
  };
  return <div class="page svc-project" aria-busy={pending || choicesBusy}>
    <Section title={tx('service.project_settings.models')}>
      <div class="table-wrap svc-assign">
        <table class="table">
          <thead><tr><th>{tx('service.project_settings.work')}</th><th>{tx('service.project_settings.harness')}</th><th>{tx('service.project_settings.model')}</th><th>{tx('service.project_settings.effort')}</th></tr></thead>
          <tbody><tr>
            <td><b style="font-weight:var(--weight-medium)">{tx('service.project_settings.lead')}</b></td>
            <td><span class="table-key" aria-hidden="true" data-label={tx('service.project_settings.harness')} />{showSignIns && !interactive
              ? <select id="ps-sub" class="select" aria-label={tx('service.project_settings.lead_subscription')} value={signInValue}
                  disabled={!machineId || !signIns.ready || choicesDisabled}
                  onChange={(e) => {
                    const id = e.currentTarget.value;
                    e.currentTarget.value = signInValue;
                    if (id === record?.signInId) return setChoiceDraft(undefined);
                    const target = accountMenus(id);
                    if (!target?.models.length) return;
                    if (target.model) void choose(target.model.id, target.effort?.id, id);
                    else setChoiceDraft({ model: '', effort: undefined, signInId: id });
                  }}>
                  {!subscriptions.some((x) => x.id === signInValue) &&
                    <option value={signInValue} disabled>{tx('signins.no_account')}</option>}
                  {subscriptions.map((x) => {
                    const usable = x.enabled && usableOn(x, machineId) && !!accountMenus(x.id)?.models.length;
                    const state = x.enabled ? accountStateWord(x, machineId).word : tx('service.sub_state.turned_off');
                    return <option key={x.id} value={x.id} disabled={!usable}>{harnessLabel} · {x.name}{!usable && ' · ' + state}</option>;
                  })}
                </select>
              : harnessLabel}</td>
            <td><span class="table-key" aria-hidden="true" data-label={tx('service.project_settings.model')} />{interactive ? menus?.model?.label || record?.modelId || '—' :
              <select class="select" aria-label={tx('service.project_settings.lead_model')} value={modelValue} disabled={!menus?.models.length || choicesDisabled}
                onChange={(e) => { const model = e.currentTarget.value; e.currentTarget.value = modelValue; if (model !== modelValue) chooseModel(model); }}>
                  {!menus?.models.some((m) => m.id === modelValue) && <option value={modelValue} disabled>{menus?.model?.label ?? tx('service.project_settings.lead_model')}</option>}
                {menus?.models.map((m) => <option key={m.id} value={m.id}>{m.label}</option>)}
              </select>}
            </td>
            <td><span class="table-key" aria-hidden="true" data-label={tx('service.project_settings.effort')} />
              {interactive ? menus?.effort?.label || record?.effortId || '—' : efforts.length > 0
                ? <select class="select" aria-label={tx('service.project_settings.lead_effort')} value={effortValue} disabled={!modelValue || choicesDisabled}
                  onChange={(e) => { const effort = e.currentTarget.value; e.currentTarget.value = effortValue; if (effort !== effortValue) void choose(modelValue, effort); }}>
                  {!efforts.some((x) => x.id === effortValue) && <option value={effortValue} disabled />}
                  {efforts.map((x) => <option key={x.id} value={x.id}>{x.label}</option>)}
                </select>
                : <span class="muted">{tx('service.project_settings.none')}</span>}
            </td>
          </tr></tbody>
        </table>
      </div>
      {!interactive && menus?.pending && <span class="muted" role="status">{tx('ui.composer.model_and_effort_apply_from_the')}</span>}
    </Section>
    {settings.settingsOffered() && <a class="link" href={href(`/p/${p.id}/settings/models`)}>{tx('service.real_project_settings.models_for_this_project')}</a>}
    <Section title={tx('service.project_settings.permissions')}>
      <div class="svc-rows">
        <ProjectSettingRow label={tx('permissions.settings.project_lead')} id={interactive ? undefined : "ps-lead-level"} hint={tx('permissions.settings.project_lead_hint')}>
          {interactive ? lead?.permission : <span class="col" style="gap:4px">
            <select id="ps-lead-level" class="select" value={value} disabled={!lead || pending} onChange={(e) => { const mode = e.currentTarget.value; e.currentTarget.value = value; void change(mode); }}>
              {!value && <option value="" disabled />}
              {permissionModesOf(menus?.levels).map((mode) => <option key={mode} value={mode}>{mode}</option>)}
            </select>
            {requested && requested !== lead?.permission && <span class="muted" role="status">{tx('permissions.settings.level_requested', { level: requested })}</span>}
          </span>}
        </ProjectSettingRow>
        <ServerLeadGrants project={p} />
      </div>
      {scope && requestsOffered() && <ProjectStandingRules key={p.id} scope={scope} projectId={p.id} />}
    </Section>
    <ServerTeams s={s} project={p} />
  </div>;
}

function ProjectStandingRules({ scope, projectId }: { scope: server.SessionScope; projectId: string }) {
  const [rules, setRules] = useState<PermissionRule[]>();
  useEffect(() => {
    setRules(undefined);
    const feed = { controller: new AbortController() };
    void server.followWatch(scope, feed, (signal) => scope.clients.requests.watchRules({ projectId }, { signal }), (_, { change }) => {
      if (change.case === 'all') setRules(change.value.rules);
      else if (change.case === 'saved') {
        const saved = change.value;
        setRules((current = []) => current.some((rule) => rule.id === saved.id)
          ? current.map((rule) => rule.id === saved.id ? saved : rule)
          : [...current, saved]);
      } else if (change.case === 'removedId') {
        const removed = change.value;
        setRules((current) => current?.filter((rule) => rule.id !== removed));
      }
    });
    return () => feed.controller.abort();
  }, [scope, projectId]);
  return <section aria-labelledby="ps-standing-rules">
    <div class="section-head">
      <h3 id="ps-standing-rules">{tx('permissions.settings.standing_rules')}</h3>
      {rules?.length === 0 && <span class="faint" style="font-size:var(--text-sm)">{tx('service.project_settings.none')}</span>}
    </div>
    {!!rules?.length && <div class="table-wrap">
      <table class="table" aria-labelledby="ps-standing-rules">
        <thead><tr>
          <th>{tx('permissions.settings.rule_decision')}</th>
          <th>{tx('permissions.settings.rule_match')}</th>
          <th>{tx('permissions.settings.rule_created_at')}</th>
          <th class="c-act" aria-label={tx('permissions.settings.remove_rule')} />
        </tr></thead>
        <tbody>{rules.map((rule) => <ProjectStandingRule key={rule.id} rule={rule} scope={scope} />)}</tbody>
      </table>
    </div>}
  </section>;
}

function ProjectStandingRule({ rule, scope }: { rule: PermissionRule; scope: server.SessionScope }) {
  const [busy, setBusy] = useState(false);
  const remove = async () => {
    if (busy) return;
    setBusy(true);
    const removed = await projectChange(() => scope.clients.requests.removeRule(
      { projectId: rule.projectId, ruleId: rule.id }, actionOptions(scope, requestKey(), scope.signal),
    ));
    if (!removed) setBusy(false);
  };
  const match = rule.match?.match;
  const created = rule.createdAt && timestampDate(rule.createdAt);
  return <tr>
    <td>{rule.allow ? tx('permissions.settings.rule_allow') : tx('permissions.settings.rule_deny')}</td>
    <td class="wrap" style="overflow-wrap:anywhere">
      {match?.case === 'command' ? <code style="white-space:pre-wrap">{match.value}</code> : ruleText(rule.match)}
      {match?.case === 'folder' && <div class="muted">{rule.match?.action === RequestAction.READ
        ? tx('permissions.action.read') : tx('permissions.action.edit')}</div>}
    </td>
    <td>{created && <time dateTime={created.toISOString()}>{created.toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })}</time>}</td>
    <td class="c-act"><button type="button" class="btn sm" disabled={busy} onClick={() => void remove()}>{tx('permissions.settings.remove_rule')}</button></td>
  </tr>;
}

// ---- one project's machine for new agents, its leads' grants and its teams on a server (stage 2, part 9, sprint I) ----
/** Runs a change of a project's settings of sprint I, and marks the page saved when the server stored it. */
async function saveSprintI(edit: (n: settings.ProjectSettings) => void, projectId: string): Promise<boolean> {
  const stored = await projectChange(() => settings.setProjectSettings(projectId, edit));
  if (stored) markSaved();
  return stored;
}
/**
 * "Runs on": the machine where the project's new agents start. Running agents stay where they are. The lead's machine
 * is no setting of its own, so choosing it clears the setting.
 */
function ServerRunsOn({ s, project: p }: { s: State; project: Project }) {
  const Row = ProjectSettingRow;
  const record = settings.projectSettings(p.id);
  const chosen = record.newAgentsRunnerId ?? p.machine;
  const [busy, setBusy] = useState(false);
  const repo = s.repos.find((r) => r.id === p.repo);
  const m = s.machines.find((x) => x.id === chosen);
  const choose = async (id: string) => {
    if (busy || id === chosen) return;
    setBusy(true);
    await saveSprintI((n) => { if (id === p.machine) delete n.newAgentsRunnerId; else n.newAgentsRunnerId = id; }, p.id);
    setBusy(false);
  };
  return <div class="svc-rows">
    <Row label={tx('service.project_settings.runs_on')} id="ps-machine" hint={tx('service.project_settings.new_agents_start_here_running_agents')}>
      <select id="ps-machine" class="select" value={chosen} disabled={busy} aria-busy={busy}
        onChange={(e) => { const v = e.currentTarget.value; e.currentTarget.value = chosen; void choose(v); }}>
        {!m && <option value={chosen} disabled />}
        {s.machines.map((x) => {
          const here = !!repo?.folders[x.id];
          return <option key={x.id} value={x.id} disabled={x.id !== p.machine && (x.status !== 'online' || !here)}>
            {x.name}
            {x.status !== 'online' ? (" " + tx('service.project_settings.offline')) : !here && repo ? (" " + tx('service.project_settings.name_is_not_on_it', { name: repo.name })) : ''}
          </option>;
        })}
      </select>
      {m && m.status !== 'online' && <span class="svc-err">{tx('service.project_settings.name_is_offline', { name: m.name })}</span>}
    </Row>
  </div>;
}

const GRANT_WORD: Record<LeadGrantSetting, string> = {
  [LeadGrantSetting.UNSPECIFIED]: 'allowed', [LeadGrantSetting.ALLOWED]: 'allowed', [LeadGrantSetting.DENIED]: 'denied', [LeadGrantSetting.ASK]: 'ask',
};
const GRANT_SETTING: Record<string, LeadGrantSetting> = { allowed: LeadGrantSetting.ALLOWED, denied: LeadGrantSetting.DENIED, ask: LeadGrantSetting.ASK };
/**
 * "Lead may plan" and "Lead may start work": allowed, not allowed, or asked for. A lead's request that the owner accepts
 * shows as granted until the owner withdraws it. A new setting starts without a grant, as the mock's does.
 */
function ServerLeadGrants({ project: p }: { project: Project }) {
  const Row = ProjectSettingRow;
  const record = settings.projectSettings(p.id);
  const [busy, setBusy] = useState(false);
  const save = async (field: 'leadMayPlan' | 'leadMayStart', setting: LeadGrantSetting) => {
    if (busy) return;
    setBusy(true);
    await saveSprintI((n) => { n[field] = create(LeadGrantSchema, { setting, granted: false }); }, p.id);
    setBusy(false);
  };
  const rows: [field: 'leadMayPlan' | 'leadMayStart', name: string, label: string, help: string][] = [
    ['leadMayPlan', tx('service.project_settings.project_planning'), tx('service.project_settings.lead_may_plan'), tx('service.project_settings.the_lead_can_create_sprints_teams')],
    ['leadMayStart', tx('service.project_settings.starting_work'), tx('service.project_settings.lead_may_start_work'), tx('service.project_settings.the_lead_can_start_workers_and')],
  ];
  return <>{rows.map(([field, name, label, help]) => {
    const value: LeadGrant | undefined = record[field];
    const word = GRANT_WORD[value?.setting ?? LeadGrantSetting.UNSPECIFIED] ?? 'allowed';
    return <Row key={field} label={label} id={'ps-permission-' + field} hint={help}>
      <span class="row ps-grant" aria-busy={busy}>
        <select id={'ps-permission-' + field} class="select" aria-label={tx('service.project_settings.name_permission', { name })} value={word} disabled={busy}
          onChange={(e) => { const v = e.currentTarget.value; e.currentTarget.value = word; if (v !== word) void save(field, GRANT_SETTING[v]!); }}>
          <option value="allowed">{tx('service.project_settings.allowed')}</option>
          <option value="denied">{tx('service.project_settings.not_allowed')}</option>
          <option value="ask">{tx('service.project_settings.always_ask_for_permission')}</option>
        </select>
        {word === 'ask' && <>
          <span role="status" class="muted" aria-label={tx('service.project_settings.name_grant', { name })}>
            {value?.granted ? tx('service.project_settings.granted') : tx('service.project_settings.not_granted')}
          </span>
          {value?.granted && <button type="button" class="btn sm" aria-label={tx('service.project_settings.withdraw_name', { name })} disabled={busy}
            onClick={() => void save(field, LeadGrantSetting.ASK)}>
            {tx('service.project_settings.withdraw')}
          </button>}
        </>}
      </span>
    </Row>;
  })}</>;
}

// A change of a team's need-to-know keeps its request key while its outcome is unknown, so a second click sends the
// same request.
const needToKnowKeys = new Map<string, string>();
async function setTeamNeedToKnow(teamId: string, on: boolean): Promise<void> {
  const scope = server.captureSession();
  if (!scope) throw new Error(tx('server.sync.reason.the_server_did_not_answer'));
  const intent = `${teamId}:${on}`;
  const key = needToKnowKeys.get(intent) ?? requestKey();
  needToKnowKeys.set(intent, key);
  try {
    await scope.clients.work.setTeamNeedToKnow({ teamId, on }, actionOptions(scope, key, scope.signal));
    needToKnowKeys.delete(intent);
  } catch (error) {
    if (!agentActionUnresolved(error)) needToKnowKeys.delete(intent);
    throw error;
  }
}
/** The teams of a project with their need-to-know switches, as the mock's Teams of Project Settings. */
function ServerTeams({ s, project: p }: { s: State; project: Project }) {
  useTeams(s, p.id);
  const teams = teamsOfProject(p.id).filter((t) => !t.deleted);
  const [drafts, setDrafts] = useState<Record<string, boolean>>({});
  const [busy, setBusy] = useState<string | null>(null);
  // A switch shows the owner's choice until the teams watch brings the same value.
  const wire = teams.map((t) => `${t.id}:${t.needToKnow}`).join(',');
  useEffect(() => setDrafts((d) => Object.fromEntries(Object.entries(d).filter(([id, on]) => teams.find((t) => t.id === id)?.needToKnow !== on))), [wire]);
  const toggle = async (teamId: string, on: boolean) => {
    if (busy) return;
    setBusy(teamId);
    setDrafts((d) => ({ ...d, [teamId]: on }));
    if (await projectChange(() => setTeamNeedToKnow(teamId, on))) markSaved();
    else setDrafts((d) => { const { [teamId]: _, ...rest } = d; return rest; });
    setBusy(null);
  };
  const remove = (teamId: string, name: string) => act.confirm({ title: tx('service.project_settings.delete_team_name', { team_name: name }), waitForReply: true,
    action: tx('service.project_settings.delete_team'), danger: true, body: tx('service.project_settings.stop_its_agents_and_delete_or'),
    onConfirm: () => deleteServerTeam(teamId) });
  return <Section title={tx('service.project_settings.teams')} sub={teams.length ? null : tx('service.project_settings.none')}>
    {teams.length > 0 && <div class="table-wrap svc-teams">
      <table class="table">
        <thead><tr>
          <th>{tx('service.project_settings.team')}</th><th>{tx('service.project_settings.branch')}</th>
          <th><span class="setting-label">{tx('service.project_settings.need_to_know')}<SettingHelp label={tx('service.project_settings.need_to_know')}>{tx('service.project_settings.the_team_s_agents_see_only')}</SettingHelp></span></th>
          <th class="c-act" aria-label={tx('service.project_settings.delete')} />
        </tr></thead>
        <tbody>
          {teams.map((t) => <tr key={t.id}>
            <td>{t.name}</td>
            <td class="mono muted truncate-start" title={t.branch ?? p.branch}>{ltr(t.branch ?? p.branch)}</td>
            <td><Switch on={drafts[t.id] ?? t.needToKnow} disabled={busy === t.id} label={tx('service.project_settings.need_to_know_for_team_name', { team_name: t.name })}
              onChange={(v) => void toggle(t.id, v)} /></td>
            <td class="c-act">
              {t.branch && <button type="button" class="icon-btn sm" aria-label={tx('service.project_settings.delete_team_name_2', { team_name: t.name })} data-tip={tx('service.project_settings.delete_team')} data-tip-side="left"
                onClick={() => remove(t.id, t.name)}>
                <Icon name="trash-2" size={14} />
              </button>}
            </td>
          </tr>)}
        </tbody>
      </table>
    </div>}
  </Section>;
}

// ---- one project's General and Workflow pages on a server (stage 2, part 9, sprint B) -----------
const NAME_CHARACTERS = 80;
const GOAL_BYTES = 4096;
/** Runs a change of a project, shows its outcome, and says whether it was stored. */
async function projectChange(call: () => Promise<unknown>, done?: string): Promise<boolean> {
  const scope = server.captureSession();
  try {
    await call();
    if (!scope?.isCurrent()) return false;
    if (done) act.toast(done);
    return true;
  } catch (e) {
    if (scope?.isCurrent()) act.toast(settings.failure(e), 'error');
    return false;
  }
}

function ServerReadOnlyFolders({ projectId }: { projectId: string }) {
  const saved = server.projectRecord(projectId)?.readOnlyFolders.join('\n') ?? '';
  const [draft, setDraft] = useState<string>();
  const [busy, setBusy] = useState(false);
  const value = draft ?? saved;
  const paths = value.split('\n').filter(Boolean);
  const save = async () => {
    const scope = server.captureSession();
    if (!scope || busy) return;
    setBusy(true);
    if (await projectChange(() => server.setReadOnlyFolders(scope, projectId, paths))) {
      setDraft(undefined);
      markSaved();
    }
    setBusy(false);
  };
  return <div class="svc-rows">
    <ProjectSettingRow label={tx('service.project_settings.read_only_folders')} id="ps-read-only-folders" top>
      <textarea id="ps-read-only-folders" class="textarea mono" rows={3} value={value} disabled={busy}
        onInput={(e) => setDraft(e.currentTarget.value)} />
      {paths.join('\n') !== saved && <span class="row" style="margin-top:6px">
        <button type="button" class="btn sm primary" disabled={busy} aria-busy={busy} onClick={() => void save()}>
          {tx('service.project_settings.save_read_only_folders')}
        </button>
        <button type="button" class="btn sm ghost" disabled={busy} onClick={() => setDraft(undefined)}>
          {tx('service.project_settings.discard')}
        </button>
      </span>}
    </ProjectSettingRow>
  </div>;
}

/**
 * Project Settings → General of a project on a server: its name and goal, the account that acts for it on GitHub, its
 * code, and archiving, restoring and deleting it. `code` is the group of the project's branch, worktree and merge target.
 */
export function ServerProjectGeneral({ s, project: p, code }: { s: State; project: Project; code: ComponentChildren }) {
  const Row = ProjectSettingRow;
  const offered = settings.settingsOffered();
  const [name, setName] = useState(p.name);
  const [goal, setGoal] = useState(p.goal);
  const [busy, setBusy] = useState<string | null>(null);
  useEffect(() => setName(p.name), [p.name]);
  useEffect(() => setGoal(p.goal), [p.goal]);
  const run = async (what: string, call: () => Promise<unknown>, done?: string) => {
    if (busy) return false;
    setBusy(what);
    const stored = await projectChange(call, done);
    setBusy(null);
    return stored;
  };
  const rename = async () => {
    const next = name.trim();
    if (next === p.name) { setName(p.name); return; }
    const n = [...next].length;
    if (n < 1 || n > NAME_CHARACTERS) { act.toast(tx('settings.project.name_length'), 'error'); setName(p.name); return; }
    if (!await run('name', () => settings.renameProject(p.id, next), tx('settings.project.renamed', { name: next }))) setName(p.name);
  };
  const goalText = goal.trim();
  const goalTooLong = new TextEncoder().encode(goalText).length > GOAL_BYTES;
  const saveGoal = () => { if (goalText && !goalTooLong) void run('goal', () => settings.setProjectGoal(p.id, goalText), tx('service.project_settings.goal_saved_the_project_lead_was')); };
  const record = settings.projectSettings(p.id);
  const service = settings.serviceSettings()?.settings;
  const serviceAs = service?.githubAs;
  const as = record.githubAs === settings.GithubAs.OWNER ? 'me' : record.githubAs === settings.GithubAs.BOT ? 'bot' : '';
  const setAs = (v: string) => void run('github', () => settings.setProjectSettings(p.id, (n) => {
    if (v) n.githubAs = v === 'me' ? settings.GithubAs.OWNER : settings.GithubAs.BOT;
    else delete n.githubAs;
  })).then((stored) => { if (stored) markSaved(); });
  const repo = s.repos.find((r) => r.id === p.repo);
  const github = !!githubRepositoryOwner(repo?.remote);
  const showGitHubAs = connectionsOffered() ? github && service?.githubMode === GithubMode.APP :
    service?.githubMode !== GithubMode.TOKEN && (github || !repo?.remote);
  const archive = () => act.confirm({ title: tx('service.project_settings.archive_name', { name: p.name }), body: tx('repositories.archive.body'),
    action: tx('service.project_settings.archive_project'), pendingLabel: tx('service.project_settings.archiving'), danger: false, waitForReply: true,
    onConfirm: () => projectChange(() => server.archiveProject(server.captureSession()!, p.id), tx('repositories.archive.project_archived')) });
  const restore = () => void run('restore', () => settings.restoreProject(p.id), tx('settings.project.restored', { name: p.name }));
  const del = () => act.confirm({ title: tx('service.project_settings.delete_name', { name: p.name }), body: tx('settings.project.delete_body'),
    action: tx('service.project_settings.delete_project'), pendingLabel: tx('service.project_settings.deleting'), danger: true, waitForReply: true,
    onConfirm: async () => {
      const stored = await projectChange(() => settings.deleteProject(p.id), tx('service.project_settings.deleted_name', { name: p.name }));
      if (stored) swap(repo ? '/r/' + repo.id : '/projects');
      return stored;
    } });
  return <div class="page svc-project" aria-busy={!!busy}>
    {p.archived && <div class="callout" style="align-items:center;margin-bottom:var(--space-3);max-width:860px">
      <Icon name="archive" size={15} />
      <span class="grow">{tx('service.project_settings.this_project_is_archived_its_agents')}</span>
      {offered && <button type="button" class="btn sm" aria-busy={busy === 'restore'} disabled={!!busy} onClick={restore}>
        <Icon name="archive-restore" size={13} />
        {tx('service.project_settings.restore')}
      </button>}
    </div>}
    {offered && <Section title={tx('service.project_settings.project')}>
      <div class="svc-rows">
        <Row label={tx('service.project_settings.name')} id="ps-name" hint={tx('service.project_settings.the_branch_and_the_worktree_folder')}>
          <input id="ps-name" class="input" maxLength={NAME_CHARACTERS * 2} value={name} disabled={busy === 'name'} onInput={(e) => setName(e.currentTarget.value)} onBlur={() => void rename()}
            onKeyDown={(e) => {
              if (e.isComposing) return;
              if (e.key === 'Enter') e.currentTarget.blur();
              else if (e.key === 'Escape' && name !== p.name) { e.stopPropagation(); setName(p.name); }
            }} />
        </Row>
        <Row label={tx('service.project_settings.goal')} id="ps-goal" hint={tx('service.project_settings.the_project_lead_reads_this_at')} top>
          <textarea id="ps-goal" class="textarea" rows={3} value={goal} onInput={(e) => setGoal(e.currentTarget.value)} />
          {goalTooLong && <span class="svc-err">{tx('settings.project.goal_length')}</span>}
          {goalText !== p.goal && <span class="row" style="margin-top:6px">
            <button type="button" class="btn sm primary" disabled={!goalText || goalTooLong || !!busy} aria-busy={busy === 'goal'} onClick={saveGoal}>
              {tx('service.project_settings.save_goal')}
            </button>
            <button type="button" class="btn sm ghost" onClick={() => setGoal(p.goal)}>{tx('service.project_settings.discard')}</button>
          </span>}
        </Row>
      </div>
    </Section>}
    <Section title={tx('repositories.page.code')}>
      {code}
      {offered && showGitHubAs && <div class="svc-rows">
        <Row label={tx('service.project_settings.on_github_appear_as')} id="ps-github" hint={tx('service.project_settings.who_pushes_and_opens_pull_requests')}>
          <select id="ps-github" class="select" value={as} disabled={!!busy} onChange={(e) => { const v = e.currentTarget.value; e.currentTarget.value = as; if (v !== as) setAs(v); }}>
            <option value="">{serviceAs === settings.GithubAs.OWNER ? tx('service.project_settings.service_setting_me') : tx('service.project_settings.service_setting_the_bot')}</option>
            {GITHUB_AS.map(([id, label]) => <option key={id} value={id}>{label}</option>)}
          </select>
        </Row>
      </div>}
      <ServerRunsOn s={s} project={p} />
      <ServerReadOnlyFolders key={p.id} projectId={p.id} />
    </Section>
    <Section title={tx('service.project_settings.archive_and_delete')}>
      <div class="svc-rows svc-danger">
        {p.archived
          ? offered &&<Row label={tx('service.project_settings.restore_this_project')} hint={tx('settings.project.restore_hint')}>
            <button type="button" class="btn" aria-busy={busy === 'restore'} disabled={!!busy} onClick={restore}>
              <Icon name="archive-restore" size={13} />
              {tx('service.project_settings.restore')}
            </button>
          </Row>
          : <Row label={tx('service.project_settings.archive_this_project')} hint={tx('service.project_settings.stops_its_agents_and_hides_it')}>
            <button type="button" class="btn" disabled={!!busy} onClick={archive}><Icon name="archive" size={13} />{tx('service.project_settings.archive')}</button>
          </Row>}
        {/* Delete is always in sight. It is off until the project is archived, and its tip says so. */}
        {offered && <Row label={tx('service.project_settings.delete_this_project')} hint={tx('settings.project.delete_hint')}>
          <span data-tip={p.archived ? undefined : tx('service.project_settings.archive_the_project_first')} data-tip-side="left">
            <button type="button" class="btn danger" disabled={!!busy || !p.archived} onClick={del}>
              <Icon name="trash-2" size={13} />
              {tx('service.project_settings.delete_project')}
            </button>
          </span>
        </Row>}
      </div>
    </Section>
  </div>;
}

/**
 * Project Settings → Workflow of a project on a server: review and merging. A value that the project does not set shows
 * the effective workflow's value, and a change stores the project's own value.
 */
export function ServerWorkflowSettings({ s: _s, project: p }: { s: State; project: Project }) {
  const Row = ProjectSettingRow;
  const record = settings.projectSettings(p.id);
  const flow = workflowOf(p.id);
  const service = settings.serviceSettings();
  const [busy, setBusy] = useState(false);
  const save = async (edit: (n: settings.ProjectSettings) => void) => {
    if (busy) return;
    setBusy(true);
    if (await projectChange(() => settings.setProjectSettings(p.id, edit))) markSaved();
    setBusy(false);
  };
  const review = record.agentReview ?? flow?.settings?.agentReview;
  const rounds = record.fullRounds ?? flow?.settings?.fullRounds;
  const stuck = record.stuckPoints ?? flow?.settings?.stuckPoints;
  const credits = record.removeCredits ?? service?.settings.removeAgentCredits;
  const stepper = (value: number | undefined, lo: number, hi: number, less: string, more: string, set: (n: settings.ProjectSettings, v: number) => void, unit?: string) => <WorkflowStepper value={value} min={lo} max={hi} label={less} less={less} more={more} disabled={busy} unit={unit} onChange={(v) => save((n) => set(n, v))} />;
  return <div class="page svc-project" aria-busy={busy}>
    <dl class="ps-facts">
      <div><dt>{tx('workflow.settings.workflow')}</dt><dd><a class="link" href={href('/workflows')}>{flow?.name || tx('workflow.settings.build_loop')}</a></dd></div>
      <div><dt>{tx('workflow.settings.on')}</dt><dd class="mono truncate-start" title={p.branch}>{ltr(p.branch)}</dd></div>
    </dl>
    <Section title={tx('workflow.settings.review')}>
      <div class="svc-rows">
        <Row label={tx('workflow.settings.agent_review')} hint={tx('workflow.settings.reviewers_score_each_plan_and_each')}>
          <Switch on={review} disabled={busy} onChange={(v) => save((n) => { n.agentReview = v; })} label={tx('workflow.settings.agent_review')} />
        </Row>
        <Row label={tx('workflow.settings.most_review_rounds')}>
          {stepper(rounds, 1, 20, tx('service.server_workflow_settings.one_round_fewer'), tx('service.server_workflow_settings.one_round_more'), (n, v) => { n.fullRounds = v; })}
        </Row>
        <Row label={tx('workflow.settings.stuck_at')}>
          {stepper(stuck, 1, 100, tx('service.server_workflow_settings.fewer_points'), tx('service.server_workflow_settings.more_points'), (n, v) => { n.stuckPoints = v; }, tx('service.server_workflow_settings.points'))}
        </Row>
      </div>
    </Section>
    <Section title={tx('workflow.settings.merging')}>
      <div class="svc-rows">
        <Row label={tx('workflow.settings.fix_sprints_merge_on_their_own')} hint={tx('workflow.settings.only_a_fix_that_users_would')}>
          <Switch on={record.autoMergeFix} disabled={busy} onChange={(v) => save((n) => { n.autoMergeFix = v; })} label={tx('workflow.settings.fix_sprints_merge_on_their_own')} />
        </Row>
        <Row label={tx('workflow.settings.remove_agent_credits')} hint={tx('workflow.settings.a_merge_strips_the_co_author')}>
          <Switch on={credits} disabled={busy} label={tx('workflow.settings.remove_agent_credits')} onChange={(v) => save((n) => { n.removeCredits = v; })} />
        </Row>
      </div>
    </Section>
  </div>;
}
