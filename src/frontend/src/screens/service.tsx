import { FolderPickerDialog } from '../folder-picker';
import { errorText } from '../live/reads';
import { copyText } from '../secure-context';
import { AddHarness, SUPPORTED, installCommands } from './harness-catalog';
import * as liveGit from '../live/git';
import * as signInUi from '../live/signin';
// The service pages: Machines, Harnesses, Notifications and Service settings,
// plus one project's Settings tab and the Add repository dialog.
import { useState, useEffect, useLayoutEffect, useRef } from 'preact/hooks';
import {
  Icon, cx, update, store, go, swap, href, ago, clock, dayLabel, useNow, useQuery, uid, MIN, HOUR, DAY, live, refuse,
} from '../lib';
import {
  usableSubscription, HARNESSES, PERMISSION_MODES, permissionModesOf, offeredLevel, KIND_LABEL, byId, projectOf, repoOf, agentOf, teamsOf, teamName, agentsOfTeam, agentsOfProject,
  machineOf, subOf, subLabel, agentStatus, routeForAgent, routeForRequest, openRequests, hasEffort, harnessOfModel, WORK_KINDS, proposeAssignment,
  sampleIdentifiers, USAGE_WARN_PERCENT,
} from '../data';
import { homeTab } from '../define';
import * as act from '../actions';
import * as board from '../live/board';
import * as mocks from '../live/mocks';
import * as server from '../server/sync';
import { clientInstallCommand, installCommand, joinCommand } from '../server/client-installer';
import { PermissionLevel } from '@lgtm/api/agents';
import { RequestAction, type PermissionRule } from '@lgtm/api/requests';
import { timestampDate } from '@bufbuild/protobuf/wkt';
import { RunMode } from '@lgtm/api/harness_settings';
import { ClientIsolationKind, ClientIsolationState, type ClientIsolation } from '@lgtm/api/clients';
import { GithubAccountKind, GithubMode } from '@lgtm/api/connections';
import { agentChoicesPending, agentLevelPending, permissionSettingsPending, setAgentChoicesOnServer, setPermissionSettingsOnServer } from '../server/agent-actions';
import { agentChoiceMenus, currentChoices, currentMachine, repositoryAgentOf, retainedAgent } from '../server/agent-records';
import { agentActionFailure, agentActionUnresolved } from '../server/agent-copy';
import { choiceSignedIn, suggestSignInName } from '../server/harness-signin';
import {
  authorizeGitHubApp, connectGitHub as connectAccount, connectionsOffered, disconnectGitHub, githubRepositoryOwner,
  githubWebAddress, listGitHubAccounts, QUERY_BYTES, readGitHubConnections, searchGitHub, startGitHubApp, TOKEN_BYTES,
  type GitHubAccountRow, type GitHubConnections, type GitHubRepositoryRow,
} from '../server/connections';
import { LINK_BYTES, repoTracking, setUpRepository, trackRepository, untrackRepository } from '../server/repositories';
import { realLeadChoiceOptions, resolveRealLeadChoice } from '../project-lead';
import { MainBranch } from './main-branch';
import { currentPermissionSettings, permissionLevel, permissionMode, requestsOffered } from '../server/requests';
import { ruleText } from '../thread';
import {
  addRepository, addedFolderDialog, defaultFolderMachine, folderFailure, folderIntent, folderMachineRemoved, folderNetwork,
  folderRejected, folderRepositoryMissing, inspectFolder, type FolderIntent,
} from '../server/folders';
import { Avatar, Menu, Dialog, registerDialog, Empty, NotConnected, StateWord, CodeBox, SettingHelp } from '../ui';
import { CloneFailureReason, type FolderFacts } from '@lgtm/api/projects';
import { workflowOf } from '../server/work-records';
// The teams of a project, a grant of its leads and the call with a request key, for sprint I of part 9.
import { deleteTeam as deleteServerTeam, teamsOfProject, useTeams } from '../server/work-records';
import { actionOptions, requestKey } from '../server/agent-actions';
import { LeadGrantSchema, LeadGrantSetting, type LeadGrant } from '@lgtm/api/projects';
import type { ComponentChildren, ComponentType, TargetedEvent } from 'preact';
import type { Agent, DialogState, Harness, HarnessRecipe, Id, JoiningClient, Loose, Machine, Ms, Notification, Project, ProjectAssignment, Repo, Route, Settings, State, Subscription, Team } from '../types';
import type { SignInCheck } from '../live/signin';
import type * as liveSettings from '../live/project-settings';
import { t as tx } from '../texts';
import { harnessName, machineHarnessLine, machineHarnesses, rescanHarnesses } from '../harnesses';
import { ModelsOfWork } from '../models';
import * as settings from '../server/settings';
import * as notify from '../server/notifications';
import { EmailCarrierSchema, NtfyCarrierSchema, QuietHoursSchema, SmtpTls, type EmailCarrier } from '@lgtm/api/notifications';
import { onServer } from '../server/api';
import { terminalsOffered } from '../server/terminals';
import { create } from '@bufbuild/protobuf';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import { GitMessagesModelSchema } from '@lgtm/api/settings';
import { StallWatchSchema } from '@lgtm/api/settings';
import * as wf from '../server/workflows';
import { MachineSignInCount, stateWord } from '../signins';
import { ofHarness, SIGN_IN_HARNESSES, signInsOffered, stateOn, usableOn, useSignIns } from '../server/signins';
import { ApprovalRoles, BOTH_ROLES, MachineRolesDetail, RunnerFacts, RunnerTools, rolesChosen } from './tests';
import { runsAgents } from '../server/tests';
import { agentFilesOffered } from '../agent-files';

interface ScreenProps { s: State }
interface DialogProps { s: State; d: DialogState }
// The source calls these three on the board module, which does not export them. The website's
// build replaces each call with live/project-settings; the mock never calls them. Kept as found.
const boardLive = board as typeof board & Pick<typeof liveSettings, 'changePermission' | 'changeApproval' | 'deleteTeam'>;
type Field = TargetedEvent<HTMLInputElement | HTMLSelectElement | HTMLTextAreaElement>;
// `null!` keeps a null the source passes where the attribute types want undefined. Preact 11
// writes title={null} as an empty attribute and leaves title={undefined} out, so the value stays.
// spellcheck="false" is passed as the string the source has. Preact sets it as the property, so
// spellcheck stays on, as it does in the mock.

// ---- seed ----------------------------------------------------------------------
export function seedService(st: State): void {
  const T = st.T;

  const subMore: Record<string, Partial<Subscription>> = {
    'sub-max': { account: 'owner@example.com', window: { pct: 34, resetsAt: T + 2 * HOUR + 10 * MIN }, model: 'Opus 5.5' },
    'sub-team': { account: 'owner@acme.example', window: { pct: 78, resetsAt: T + 48 * MIN }, model: 'Sonnet 5.5' },
    'sub-codex': { account: 'owner@example.com', window: { pct: 12, resetsAt: T + 3 * HOUR + 30 * MIN }, model: 'GPT-6.1 Sol' },
    'sub-codex-work': { account: null, window: null, model: 'GPT-6.1 Sol' },
  };
  for (const x of st.subscriptions) Object.assign(x, subMore[x.id]);
  st.subscriptions.splice(2, 0, {
    id: 'sub-pro', harness: 'claude', name: 'Pro', machine: 'studio', enabled: true, signedIn: true, useForNew: false, account: 'owner@example.com',
    usage: { pct: 67, resetsAt: T + 4 * DAY }, weekly: 67, window: { pct: 100, resetsAt: T + 1 * HOUR + 40 * MIN }, model: 'Sonnet 5.5',
  });

  for (const [id, h] of Object.entries(st.harnessCatalog)) {
    Object.assign(h, {
      installed: ['claude', 'codex'].includes(id),
      version: ({ claude: '2.4.1', codex: '0.61.0' } as Record<string, string>)[id] ?? null,
      defaultModel: h.models[0] || '',
      defaultEffort: id === 'antigravity' ? 'High' : h.efforts[1] || '',
    });
  }
  const claudePackage = '@anthropic-ai/claude-code@2.1.325';
  const pin = SUPPORTED.antigravity!;
  st.harnessCatalog.claude!.recipe = {
    automatic: false, packages: [claudePackage], commands: ['npm install -g ' + claudePackage],
    source: 'https://code.claude.com/docs/en/setup', signInCommand: 'claude auth login',
    reason: tx('service.seed_service.run_the_official_installer_in_your'),
  };
  st.harnessCatalog.codex!.recipe = {
    automatic: false, packages: [], commands: [], source: '', signInCommand: 'codex login',
    reason: tx('service.seed_service.codex_is_bundled_there_is_nothing'),
  };
  st.harnessCatalog.antigravity!.recipe = {
    automatic: true, packages: [], commands: installCommands('antigravity', pin),
    source: pin.site, signInCommand: 'agy acp --login --disable-telemetry',
  };
  st.harnessCatalog.cursor!.recipe = {
    automatic: false, packages: [], commands: ['curl https://cursor.com/install -fsS | bash'],
    source: 'https://cursor.com/docs/cli/installation', signInCommand: 'agent login',
    reason: tx('service.seed_service.run_the_official_installer_in_your'),
  };

  // What the bell has shown, newest first, and whether each one reached the phone.
  const notes: Notification[] = st.requests.map((r) => ({ id: 'n-' + r.id, ts: r.createdAt, kind: r.kind, title: r.title, request: r.id, project: r.project, agent: r.agent, read: r.status !== 'open', delivery: 'off' }));
  notes.push({ id: 'n-sp1', ts: T - 26 * HOUR, kind: 'sprint', title: 'LS-A01-1 Navigation foundation is merged', project: 'console', agent: 'console-lead', to: '/p/console/sprint/sp1', read: true, delivery: 'off' });
  st.notifications = notes.sort((a, b) => b.ts - a.ts);

  Object.assign(st.settings, {
    notifyOn: { question: true, approval: true, merge: true, failed: true, sprint: false },
    quiet: { on: false, from: '22:00', to: '07:00', timeZone: 'UTC', failed: true },
    workspaceFolder: '/home/maya/projects', terminalEnabled: false, defaultHarness: 'claude', defaultModel: 'Sonnet 5.5', defaultEffort: 'Medium', defaultPermission: 'Automatic review',
    needToKnow: false, stallAssigned: 5, stallWorker: 10, stallLead: 20, autoNudge: true, replaceAfter: 3, capacityRetries: 12,
    workflowPath: '~/.lgtm', maxRounds: 6, testsDefault: true, reviewDefault: true,
    version: '0.9.0', commit: '55e1bbd', dataFolder: '~/.local/state/lgtm',
  });
}

// ---- small parts ---------------------------------------------------------------
const until = (ts: Ms, now: Ms): string => ago(2 * now - ts, now);
const machineAgents = (s: State, mid: Id): Agent[] => s.agents.filter((a) => projectOf(s, a.project)?.machine === mid && !projectOf(s, a.project)?.archived);
const running = (a: Agent): boolean => ['working', 'waiting', 'starting'].includes(a.state);
const subAgents = (s: State, sid: Id): Agent[] => s.agents.filter((a) => a.subscription === sid && !projectOf(s, a.project)?.archived);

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
  const timer = live.on || workspace.server.repositoryMode ? setTimeout(clear, 1800) : act.sampleLater(clear, 1800);
  savedTimers.set(workspace, timer);
}
const setS = (patch: Partial<Settings>) => { if (live.on) return liveGit.saveSettings(patch); update((s) => { Object.assign(s.settings, patch); }); markSaved(); };
export function Saved({ s }: ScreenProps) {
  return <span class={cx('svc-saved', s.ui.saved && 'on')} role="status" aria-live="polite">
    {s.ui.saved && <><Icon name="check" size={13} />{tx('service.saved.saved')}</>}
  </span>;
}
interface SwitchProps { on: boolean | null | undefined; onChange: (on: boolean) => unknown; label: string; disabled?: boolean }
export function Switch({ on, onChange, label, disabled }: SwitchProps) {
  return <button type="button" class="switch" role="switch" aria-checked={!!on} title={live.on && on == null ? tx('service.switch.not_set_by_the_service') : null!} aria-label={label} disabled={disabled} onClick={() => onChange(!on)} />;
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
interface NumProps { id?: string; value: number | string | undefined; unit?: string; min?: number; max?: number; onChange: (value: number) => unknown }
function Num({ id, value, unit, min = 0, max = 999, onChange }: NumProps) {
  const editing = useRef(false), [draft, setDraft] = useState(String(value ?? ''));
  return <span class="row" style="gap:6px">
    <input id={id} class="input num-field" type="number" inputmode="numeric" min={min} max={max} value={editing.current ? draft : value ?? ''} onFocus={() => { editing.current = true; setDraft(String(value ?? '')); }} onBlur={() => { editing.current = false; setDraft(String(value ?? '')); }} onInput={(e) => { setDraft(e.currentTarget.value); const v = +e.currentTarget.value; if (e.currentTarget.value !== '' && v >= min && v <= max) onChange(v); }} />
    {unit && <span class="muted">{unit}</span>}
  </span>;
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
function reportedInstallations(m: Machine) {
  // A watched harness without a version is not installed.
  return Object.entries(m.harnesses ?? {}).filter(([, version]) => version !== null);
}

const ISOLATION_STATES: Partial<Record<ClientIsolationState, string>> = {
  [ClientIsolationState.WORKS]: tx('service.machine_detail.isolation_works'),
  [ClientIsolationState.MISSING]: tx('service.machine_detail.isolation_missing'),
  [ClientIsolationState.REFUSED]: tx('service.machine_detail.isolation_refused'),
};
const memoryShare = new Intl.NumberFormat('en', { maximumFractionDigits: 1 });

function MachineIsolationRows({ isolation }: { isolation: ClientIsolation }) {
  const state = ISOLATION_STATES[isolation.state];
  if (!state) return null;
  const kind = isolation.kind === ClientIsolationKind.SEATBELT ? tx('service.machine_detail.isolation_seatbelt')
    : isolation.kind === ClientIsolationKind.BUBBLEWRAP ? tx('service.machine_detail.isolation_bubblewrap') : undefined;
  const implementation = kind && isolation.version && isolation.kind === ClientIsolationKind.BUBBLEWRAP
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
  const repositoryMode = s.server.repositoryMode;
  const agentMode = s.server.agentMode;
  const scope = server.captureSession();
  const isolation = scope && currentMachine(scope, m.id)?.isolation;
  const ags = machineAgents(s, m.id);
  const linkedAgents = agentMode ? ags : ags.filter(running);
  const details = s.machineDetails;
  const folders = s.repos.flatMap((r) => {
    if (repositoryMode) return (r.folderRecords ?? []).filter((f) => f.clientId === m.id)
      .map((f) => ({ key: f.id, repo: r, path: f.resolvedPath }));
    const path = r.folders[m.id];
    return path ? [{ key: r.id, repo: r, path }] : [];
  });
  const trees = s.projects.filter((p) => p.machine === m.id && !p.archived);
  const subs = s.subscriptions.filter((x) => x.machine === m.id);
  return <div class="svc-detail">
    {m.status === 'offline' && (!repositoryMode || Number.isFinite(m.lastSeen)) && <div class="callout warn" style="grid-column:1/-1">
      <Icon name="wifi-off" size={15} />
      <span class="grow">
        {!repositoryMode ? tx('service.machine_detail.name_stopped_answering_at_clock_its', { name: m.name, clock: clock(m.lastSeen), code: <code>lgtm connect</code> }) : tx('service.machine_detail.name_stopped_answering_at_clock', { name: m.name, clock: clock(m.lastSeen) })}
      </span>
    </div>}
    {!repositoryMode && m.status === 'pairing' && <div class="callout info" style="grid-column:1/-1">
      <Icon name="loader-circle" size={15} class="svc-spin" />
      <span class="grow">{tx('service.machine_detail.name_is_connected_lgtm_studio_is', { name: m.name })}</span>
    </div>}
    <div>
      <h3>{tx('service.machine_detail.this_machine')}</h3>
      <dl class="dl">
        <dt>{tx('service.machine_detail.name')}</dt>
        <dd class="svc-full-name">{m.name}</dd>
        <dt>{tx('service.machine_detail.workspace')}</dt>
        <dd class="mono">{live.on ? details?.workspace : m.workspace}</dd>
        <dt>{tx('service.machine_detail.system')}</dt>
        <dd>{!live.on && <>{tx('service.machine_detail.os_cores_ram_gb', { os: m.os, cores: m.cores, ram: m.ram })}</>}</dd>
        <dt>{tx('service.machine_detail.lgtm_studio')}</dt>
        <dd>
          {!live.on && m.version}
          {!live.on && !repositoryMode && m.version !== s.settings.version ? <> <span class="warn-text">{tx('service.machine_detail.older_than_the_service_version', { version: s.settings.version })}</span></> : ''}
        </dd>
        {!!m.connectedFor && m.status === 'online' && <><dt>{tx('service.machine_detail.connected')}</dt><dd>{ago(now - m.connectedFor!, now)}</dd></>}
        <dt>{tx('service.machine_detail.agent_limit')}</dt>
        <dd>
          {repositoryMode && settings.settingsOffered() ? <AgentLimit m={m} /> : repositoryMode ? <>{tx('service.machine_detail.limit_at_once', { limit: m.slots.limit })}</> : <Num id={'lim-' + m.id} value={live.on ? '' : m.slots.limit} min={1} max={64} unit="at once" onChange={(v) => update(() => { m.slots.limit = v; })} />}
        </dd>
        {isolation && <MachineIsolationRows isolation={isolation} />}
      </dl>
      <MachineRolesDetail m={m} />
    </div>
    <div>
      {/* A machine without the role "Agents" has no harnesses and takes no repository (stage 2, part 11, rule 5). */}
      {runsAgents(m) && <><h3>{tx('service.machine_detail.harnesses')}</h3>
      <ul class="svc-lines">
        {live.on ? (details?.harnesses || []).map((h: Loose) => <li key={h.id}>
        <Icon name={h.installed ? 'circle-check' : 'circle-alert'} size={14} />
        <b>{HARNESSES[h.id]?.name || h.id}</b>
        <span class="muted">{h.installed ? tx('service.machine_detail.installed_signed_in_signed_in', { signed_in: String(h.signedIn) }) : tx('service.machine_detail.not_installed')}</span>
      </li>) : agentMode ? machineHarnesses(m).map((h) => { const line = machineHarnessLine(m, h);
        return <li key={h}>
          <Icon name={line.icon} size={14} class={line.tone} />
          <b>{harnessName(h)}</b>
          <span class="muted">{line.text}</span>
          <MachineSignInCount harness={h} machine={m} />
        </li>; }) : repositoryMode ? reportedInstallations(m).map(([h, version]) => <li key={h}>
        <Icon name="circle-check" size={14} class="success-text" />
        <b>{HARNESSES[h]?.name || h}</b>
        <span class="muted">{version}</span>
      </li>) : Object.keys(HARNESSES).map((h) => { const v = m.harnesses?.[h]; const n = subs.filter((x) => x.harness === h && x.signedIn).length;
        return <>
          <li key={h}>
            <Icon name={v ? 'circle-check' : 'circle-alert'} size={14} class={v ? 'success-text' : 'warn-text'} />
            <b>{HARNESSES[h]!.name}</b>
            {v ? <span class="muted">{n ? tx('service.machine_detail.v_n_signed_in', { v, n }) : tx('service.machine_detail.v_not_signed_in', { v })}</span> : <span class="muted">{tx('service.machine_detail.not_installed')}</span>}
          </li>
          {!v && <li><Command text={h === 'codex' ? 'npm install -g @openai/codex' : 'npm install -g @anthropic-ai/claude-code'} /></li>}
        </>; })}
      </ul></>}
      <h3 style={runsAgents(m) ? 'margin-top:var(--space-4)' : undefined}>{tx('service.machine_detail.repositories')}</h3>
      <ul class="svc-lines">
        {folders.map(({ key, repo, path }) => <li key={key}>
        <Icon name="folder-git-2" size={14} class="faint" />
        <a class="link mono" href={href('/r/' + repo.id)}>{repo.name}</a>
        <span
          class={cx('mono muted', !repositoryMode && 'truncate')}
          style={repositoryMode ? { whiteSpace: 'normal', overflowWrap: 'anywhere', overflow: 'visible', textOverflow: 'clip' } : undefined}
          title={repositoryMode ? path : undefined}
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
            {!agentMode ? tx('service.machine_detail.id_worktrees_n_of_pa_running', { id: live.on ? s.worktrees.filter((w: Loose) => w.project === p.id || w.id === p.worktreeId).length : 1 + teamsOf(s, p.id).length, n, pa: pa.length }) : tx('service.machine_detail.n_of_pa_running', { n, pa: pa.length })}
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
// A machine's agent limit on a server: the owner sets 1 to 64 or clears it, and the machine's own limit holds again.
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
    if (!Number.isInteger(limit) || limit < 1 || limit > 64 || limit === m.slots.limit) { setDraft(null); return; }
    void send(limit);
  };
  return <span class="row" style="gap:6px;flex-wrap:wrap;min-width:0" aria-busy={busy}>
    <input id={'lim-' + m.id} class="input num-field" type="number" inputmode="numeric" min={1} max={64} disabled={busy}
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
  useEffect(() => { if (live.on) void mocks.loadMachines(); }, [s.boardRevision]);
  const repositoryMode = s.server.repositoryMode;
  const online = s.machines.filter((m) => m.status === 'online').length;
  const remove = (m: Pick<Machine, 'id' | 'name'>) => {
    const ags = machineAgents(s, m.id).filter(running); const subs = s.subscriptions.filter((x) => x.machine === m.id);
    const scope = server.captureSession();
    const facts = tx('service.machines.name_is_disconnected_and_forgotten_its', { name: m.name });
    const pairingBody = tx('service.machines.facts_pair_it_again_to_bring', { facts });
    const body = s.server.agentMode ? tx('service.machines.facts_agents_on_this_machine_end', { facts }) : repositoryMode ? (state: State) => {
      const machine = state.machines.find((x) => x.id === m.id) ?? state.joining.find((x) => x.id === m.id);
      return machine ? pairingBody : facts;
    } : pairingBody;
    act.confirm({ title: tx('service.machines.remove_name', { name: m.name }), body, action: tx('service.machines.remove_machine'),
      lost: repositoryMode ? [] : [ags.length ? tx('service.machines.stop_agents', { count: ags.length }) : null, subs.length ? tx('service.machines.remove_subscriptions', { count: subs.length }) : null, s.projects.some((p) => p.machine === m.id && !p.archived) ? tx('service.machines.projects_that_run_here_need_another') : null].filter(Boolean) as string[],
      onConfirm: () => machineAction(scope, (scope) => server.removeClient(scope, m.id), () => {
        if (!store.state.server.repositoryMode) update((st) => { st.subscriptions = st.subscriptions.filter((x) => x.machine !== m.id);
          for (const a of st.agents) if (projectOf(st, a.project)?.machine === m.id && running(a)) { a.prevState = a.state; a.state = 'stopped'; a.activity = tx('service.machines.stopped_name_was_removed', { name: m.name }); } });
        act.toast(tx('service.machines.removed_name', { name: m.name })); }) }); };
  const rename = (m: Machine) => {
    const scope = server.captureSession();
    act.openDialog({ type: 'rename', title: `Rename ${m.name}`, value: m.name, taken: s.machines.map((x) => x.name),
      onRename: (name: string) => machineAction(scope, (scope) => server.renameClient(scope, m.id, name), () => act.toast('Machine renamed')) });
  };
  return <div class="view-body">
    <div class="page">
      <div class="page-head">
        <h1 class="page-title">{tx('service.machines.machines')}</h1>
        <span class="sub">{!live.on && <>{tx('service.machines.online_of_machines_online', { online, machines: s.machines.length })}</>}</span>
        <span class="grow" />
        <button type="button" class="btn primary" onClick={() => live.on ? refuse() : act.openDialog({ type: 'pair-machine' })}>
          <Icon name="plus" size={14} />
          {tx('service.machines.add_machine')}
        </button>
      </div>
      {!live.on && s.joining.length > 0 && <WaitingMachines s={s} />}
      <div class="table-wrap" data-main aria-busy={live.on && mocks.busy('read-machines')}>
        <table class="table svc-machines">
          <thead>
            <tr>
              <th>{tx('service.machines.machine')}</th>
              <th class="c-mid">{tx('service.machines.role')}</th>
              <th>{tx('service.machines.status')}</th>
              <th class="c-wide">{live.on ? tx('service.machines.web_port') : tx('service.machines.address')}</th>
              <th class="c-wide">{tx('service.machines.harnesses')}</th>
              <th>{tx('service.machines.agents')}</th>
              <th class="c-mid">{tx('service.machines.cpu')}</th>
              <th class="c-mid">{tx('service.machines.memory')}</th>
              <th class="c-mid">{tx('service.machines.last_seen')}</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {s.machines.filter((m) => !live.on || m.id === 'local').map((m) => { const k = 'machine:' + m.id; const open = !!s.expanded[k]; const off = m.status === 'offline';
        const n = s.server.agentMode ? m.slots.used : machineAgents(s, m.id).filter(running).length;
        const full = n >= m.slots.limit;
        const removalBlocked = !live.on && m.role === 'master';
        let lastSeen = '';
        if (!live.on) {
          if (!s.server.repositoryMode) lastSeen = off ? tx('service.machines.last_seen_ago', { age: ago(m.lastSeen, now) }) : tx('service.machines.now');
          else if (Number.isFinite(m.lastSeen)) {
            const age = ago(m.lastSeen, now);
            lastSeen = age === 'now' ? tx('service.machines.now') : tx('service.machines.last_seen_ago', { age });
          }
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
                {m.here && !live.on && <span class="badge outline not-phone">{tx('service.machines.this_computer')}</span>}
              </span>
              <RunnerFacts m={m} />
            </td>
            <td class="muted c-mid">{live.on ? '' : m.role === 'master' ? tx('service.machines.master') : tx('service.machines.worker')}</td>
            <td>
              {!live.on && <span class="row" style="gap:6px">
              <i class={cx('dot', off ? 'waiting' : m.status === 'pairing' ? 'starting' : 'working')} />
              <span class={cx(off && 'warn-text')} style={off ? 'font-weight:var(--weight-medium)' : ''}>
                {off ? tx('service.machines.offline') : m.status === 'pairing' ? tx('service.machines.pairing') : tx('service.machines.online')}
              </span>
            </span>}
            </td>
            <td class="mono muted c-wide">{live.on ? s.machineDetails?.port ?? '' : m.address}</td>
            <td class="c-wide">
              <RunnerTools m={m} />
              {!runsAgents(m) ? null : live.on ? (s.machineDetails?.harnesses || []).filter((h: Loose) => h.installed).map((h: Loose) => <span key={h.id} class="tag" style="margin-right:4px">{HARNESSES[h.id]?.name || h.id}</span>) : s.server.agentMode ? machineHarnesses(m).map((h) => <span key={h} class="tag" style="margin-right:4px">{harnessName(h)}</span>) : s.server.repositoryMode ? reportedInstallations(m).map(([h]) => <span key={h} class="tag" style="margin-right:4px">{HARNESSES[h]?.name || h}</span>) : <>
              {Object.keys(HARNESSES).map((h) => m.harnesses?.[h] ? <span key={h} class="tag" style="margin-right:4px">{HARNESSES[h]!.name}</span> : null)}
              {m.harnesses && !m.harnesses.codex && <span class="warn-text" style="font-size:var(--text-sm)">{tx('service.machines.codex_missing')}</span>}
              {!m.harnesses && <span class="muted">{tx('service.machines.scanning')}</span>}
            </>}
            </td>
            <td class="num" style="text-align:left">
              {/* A machine without the role "Agents" runs no agent. */}
              {!runsAgents(m) ? <span class="faint">—</span> : <>
              <span class={cx(!live.on && full && 'warn-text')}>{n}</span>
              {!live.on && <span class="muted">{(" " + tx('service.machines.of_limit', { limit: m.slots.limit }))}</span>}
              </>}
            </td>
            <td class="c-mid">{off || m.status === 'pairing' ? <span class="faint">—</span> : <Meter pct={m.cpu} />}</td>
            <td class="c-mid">{off || m.status === 'pairing' ? <span class="faint">—</span> : <Meter pct={m.mem} />}</td>
            <td class={cx('c-mid', off ? 'warn-text' : 'muted')}>{lastSeen}</td>
            <td class="svc-acts" onClick={(e) => e.stopPropagation()}>
              <Menu class="icon-btn sm" label={tx('service.machines.actions_for_name', { name: m.name })} align="end" width={230} trigger={<Icon name="ellipsis" size={15} />} items={[
                { label: tx('service.machines.rename'), icon: 'pencil', onSelect: () => rename(m) },
                { label: tx('service.machines.scan_harnesses_again'), icon: 'scan-search', disabled: off || live.on && mocks.busy('read-machines'), why: off ? `${m.name} is offline.` : null,
                  onSelect: () => live.on ? mocks.loadMachines() : rescanHarnesses(m) },
                runsAgents(m) && { label: tx('service.machines.add_repository'), icon: 'folder-git-2', disabled: off, why: off ? `${m.name} is offline.` : null, onSelect: () => act.openDialog({ type: 'add-repository', machine: m.id }) },
                off && !s.server.repositoryMode && { label: tx('service.machines.try_to_reconnect'), icon: 'refresh-cw', onSelect: () => { if (act.refused()) return; act.toast(`Calling ${m.name}…`); machineAction(server.captureSession(), (scope) => server.reconnectClient(scope, m.id)); } },
                { sep: true },
                { label: tx('service.machines.remove_machine'), icon: 'trash-2', danger: true, disabled: removalBlocked, why: removalBlocked ? 'The master runs the service and cannot be removed.' : null, onSelect: () => live.on ? refuse() : remove(m) },
              ].filter(Boolean)} />
            </td>
          </tr>
          {open && <tr key={m.id + '-d'} class="svc-detail-row"><td colspan={10}><MachineDetail s={s} m={m} now={now} /></td></tr>}
        </>; })}
          </tbody>
        </table>
      </div>
      {live.on && <p class="svc-foot-note">{tx('service.machines.the_service_accepts_only_the_local')}</p>}
    </div>
  </div>;
}

// The first part of the host's name is offered as the machine's name.
/** The name that an approval offers for a host: its first label, capitalized. */
export const offeredName = (host: string) => host.split('.')[0]!.replace(/^./, (c) => c.toUpperCase());

// Every machine that waits for approval, whatever made its token: the installer's token is not the dialog's.
/** The machines that wait for approval, each with its name, its roles, Approve and Remove. */
export function WaitingMachines({ s, joining = s.joining }: ScreenProps & { joining?: JoiningClient[] }) {
  return <section class="svc-section" aria-labelledby="waiting-machines" style="max-width:none">
    <div class="section-head"><h2 id="waiting-machines">{tx('service.machines.waiting_for_approval')}</h2></div>
    <ul style="display:grid;gap:6px;padding-top:6px">
      {joining.map((j) => <WaitingMachine key={j.id} s={s} j={j} />)}
    </ul>
  </section>;
}

function WaitingMachine({ s, j }: ScreenProps & { j: JoiningClient }) {
  const [typed, setTyped] = useState<string | null>(null); const [busy, setBusy] = useState(false);
  const [roles, setRoles] = useState(BOTH_ROLES);
  const name = (typed ?? offeredName(j.host)).trim();
  const taken = s.machines.some((m) => m.name.toLowerCase() === name.toLowerCase());
  const facts = [j.address, j.os, j.cores ? tx('service.pair_machine.cores', { cores: j.cores }) : '', j.ram ? tx('service.pair_machine.memory', { ram: j.ram }) : ''].filter(Boolean).join(' · ');
  const approve = () => {
    const scope = server.captureSession();
    if (!name || taken || busy || !rolesChosen(roles) || !scope?.isCurrent()) return;
    setBusy(true);
    void server.approveClient(scope, j.id, name, roles).then(() => {
      if (!scope.isCurrent()) return;
      update((st) => { st.expanded['machine:' + j.id] = true; });
      act.toast(tx('service.machines.name_is_approved', { name }));
    }, (e) => { if (scope.isCurrent()) { setBusy(false); said(e); } });
  };
  const remove = () => {
    const scope = server.captureSession();
    act.confirm({ title: tx('service.machines.remove_name', { name: j.host }), body: tx('service.machines.name_is_forgotten_it_joins_again', { name: j.host }), action: tx('service.machines.remove_machine'), lost: [],
      onConfirm: () => machineAction(scope, (scope) => server.removeClient(scope, j.id), () => act.toast(tx('service.machines.removed_name', { name: j.host }))) });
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

function PairMachine({ s, d }: ScreenProps & { d: DialogState }) {
  // The server makes the token. A client uses it once, and then waits here for the owner's approval.
  const [token, setToken] = useState<server.ClientToken | null>(null); const [failed, setFailed] = useState('');
  const now = useNow(1000); const [typed, setTyped] = useState<string | null>(null); const [busy, setBusy] = useState(false);
  const [roles, setRoles] = useState(BOTH_ROLES);
  const scope = server.captureSession();
  useEffect(() => {
    if (!scope?.isCurrent()) return;
    let closed = false;
    let made: string | null = null;
    setToken(null); setFailed(''); setTyped(null); setBusy(false);
    server.createClientToken(scope).then((t) => {
      if (!scope.isCurrent()) return;
      if (closed || store.state.dialog !== d) void server.revokeClientToken(scope, t.id);
      else { made = t.id; setToken(t); }
    }, (e) => { if (!closed && scope.isCurrent() && store.state.dialog === d) setFailed(server.reason(e)); });
    // A token that is still open when the dialog closes is ended. An approved client has used its token up.
    return () => { closed = true; if (made && scope.isCurrent()) void server.revokeClientToken(scope, made); };
  }, [d, scope]);
  // A server whose image carries the client hands out its installer; without it, the client is
  // built from a checkout of the repository (issue 1661). The page asks its own address whether the
  // installer is served, and both lines name the token's address, which the other machine reaches.
  const [served, setServed] = useState<boolean | undefined>(undefined);
  useEffect(() => {
    if (!scope) return;
    const stop = new AbortController();
    void clientInstallCommand(scope.url, stop.signal).then((command) => { if (!stop.signal.aborted) setServed(command !== null); });
    return () => stop.abort();
  }, [scope]);
  const installer = !served ? served === undefined ? undefined : null
    : !token ? undefined : installCommand(token.address);
  const found = token ? s.joining.find((j) => j.tokenId === token.id) : undefined;
  const step = found ? 1 : 0; const code = token?.secret || '';
  const offered = found ? offeredName(found.host) : '';
  const name = typed ?? offered; const setName = setTyped;
  const left = token ? Math.max(0, token.expiresAt - now) : 0; const mm = Math.floor(left / MIN), ss = Math.floor((left % MIN) / 1000);
  const taken = s.machines.some((m) => m.name.toLowerCase() === name.trim().toLowerCase());
  const confirm = () => {
    if (!found || !name.trim() || taken || busy || !rolesChosen(roles)) return;
    if (!scope?.isCurrent() || store.state.dialog !== d) return;
    const current = () => scope.isCurrent() && store.state.dialog === d;
    setBusy(true);
    server.approveClient(scope, found.id, name.trim(), roles).then(() => {
      if (!current()) return;
      const { machines, joining, server: selected } = store.state;
      const watched = machines.some((m) => m.id === found.id);
      if (selected.repositoryMode && !watched && !joining.some((j) => j.id === found.id)) { act.closeDialog(); return; }
      update((st) => { st.expanded['machine:' + found.id] = true; });
      act.closeDialog(); act.toast(tx('service.pair_machine.paired', { name: name.trim() }));
    }, (e) => { if (current()) { setBusy(false); setFailed(server.reason(e)); } });
  };
  return <Dialog title={tx('service.pair_machine.add_a_machine')} onClose={act.closeDialog} onSubmit={confirm} foot={<>
      <span class="why">
        {failed || (step === 0 ? tx('service.pair_machine.the_code_works_once_and_expires', { mm, pad_start: String(ss).padStart(2, '0') }) : taken ? tx('service.pair_machine.a_machine_already_has_that_name') : tx('service.pair_machine.confirm_only_a_machine_you_started'))}
      </span>
      <button type="button" class="btn" onClick={act.closeDialog}>{tx('service.pair_machine.cancel')}</button>
      <button type="submit" class="btn primary" disabled={step === 0 || !name.trim() || taken || busy || !rolesChosen(roles)}>
        {(step === 1 && name.trim()) ? tx('service.pair_machine.confirm_name', { name: name.trim() }) : tx('service.pair_machine.confirm_machine')}
      </button>
    </>}>
    <ol class="svc-steps">
      <li class="done">
        <span class="n">1</span>
        <div><b>{tx('service.pair_machine.install_lgtm_studio_on_the_other')}</b>
          {installer !== undefined && <Command text={installer ?? 'go build -o ~/.local/bin/lgtm-client ./src/client/cmd/lgtm-client'} />}</div>
      </li>
      <li class={step > 0 ? 'done' : 'now'}>
        <span class="n">2</span>
        <div>
          <b>{tx('service.pair_machine.run_this_command_there')}</b>
          {/* A sample server gives no address a client could reach, so the page shows an example. */}
          {/* The installer from the server writes the client there, which a shell's search path may lack. */}
          <Command text={joinCommand(installer ? '~/.local/bin/lgtm-client' : 'lgtm-client', token?.address || 'https://workstation.lan:8787', code)} />
        </div>
      </li>
      <li class={step > 0 ? 'now' : ''}>
        <span class="n">3</span>
        <div>
          <b>{tx('service.pair_machine.confirm_the_machine_here')}</b>
          {step === 0 ? <p class="row muted"><Icon name="loader-circle" size={14} class="svc-spin" />{tx('service.pair_machine.waiting_for_a_machine_to_use')}</p>
          : <>
            <div class="svc-found">
              <Icon name="server" size={16} />
              <div class="grow">
                <b>{found?.host}</b>
                <span class="muted">{(" " + tx('service.pair_machine.wants_to_connect'))}</span>
                <div class="mono muted" style="font-size:var(--text-sm)">{found && tx('service.pair_machine.facts', { address: found.address, os: found.os, cores: found.cores, ram: found.ram })}</div>
              </div>
              <span class="badge success">{tx('service.pair_machine.code_matched')}</span>
            </div>
            <div class="field" style="margin-top:8px">
              <label for="pair-name">{tx('service.pair_machine.name')}</label>
              <input id="pair-name" class="input" value={name} onInput={(e) => setName(e.currentTarget.value)} autofocus />
            </div>
            <div style="margin-top:8px"><ApprovalRoles value={roles} onChange={setRoles} /></div>
          </>}
        </div>
      </li>
    </ol>
  </Dialog>;
}
registerDialog('pair-machine', PairMachine);

// ---- add repository ------------------------------------------------------------
function AddRepository({ s, d }: DialogProps) {
  // DialogHost keeps the component mounted when one dialog replaces another of the same type.
  const activation = useRef({ dialog: d, key: 0 });
  if (activation.current.dialog !== d) activation.current = { dialog: d, key: activation.current.key + 1 };
  return s.server.repositoryMode
    ? <WatchedAddRepository key={activation.current.key} s={s} d={d} />
    : <CompatibilityAddRepository s={s} d={d} />;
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
    const clientId = defaultFolderMachine(agentMachines, d.machine);
    const machine = byId(s.machines, clientId);
    return { clientId, path: machine?.workspace && known ? `${machine.workspace}/${known.name}` : '' };
  });
  const { clientId, path } = input;
  const [browsing, setBrowsing] = useState(false);
  const m = byId(s.machines, clientId);
  const online = m?.status === 'online';
  const valid = path.startsWith('/') || path === '~' || path.startsWith('~/');
  const [facts, setFacts] = useState<FolderFacts | null>(null);
  const [checking, setChecking] = useState(false);
  const [feedback, setFeedback] = useState('');
  const [removedClient, setRemovedClient] = useState('');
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
    if (!isCurrent() || (next.clientId === clientId && next.path === path)) return;
    clearInspection();
    setProgress(null);
    setFeedback('');
    setRemovedClient('');
    setInput(next);
  };
  const settleRemoval = (id: string) => {
    setProgress(null);
    clearInspection();
    setRemovedClient(id);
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
    if (clientId && addProgress.current) settleRemoval(clientId);
    else if (clientId) {
      clearInspection();
      if (!removedClient) setFeedback('');
    }
    const fallback = defaultFolderMachine(agentMachines, d.machine);
    if (fallback !== clientId) setInput({ clientId: fallback, path });
  });

  useLayoutEffect(() => {
    if (!scope || !isCurrent() || !online || !valid || inspection.current || removedClient === clientId) return;
    const intent = folderIntent({ procedure: 'inspect', clientId, path });
    const controller = new AbortController();
    const current = () => !controller.signal.aborted && isCurrent() && !!registered(intent.clientId);
    setChecking(true);
    const timer = setTimeout(async () => {
      if (!current()) return;
      if (registered(intent.clientId)?.status !== 'online') {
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
          else if (!removedClient) setFeedback(folderRejected);
        } catch (error) {
          if (!current() || server.expireSession(scope, error)) return;
          const failure = folderFailure(error);
          if (attempt === 0 && failure.retry) continue;
          if (!removedClient) setFeedback(failure.text);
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
    const machine = registered(save.intent.clientId);
    if (!machine) return settleRemoval(save.intent.clientId);
    if (performance.now() - startedAt >= repositoryJoinDeadline) {
      setProgress({ phase: 'recheck', save, saved });
      setFeedback(folderNetwork);
      return;
    }
    const snapshot = server.currentRepositorySnapshot();
    if (!snapshot) return;
    const repo = byId(snapshot.repos, saved.repositoryId);
    if (repo?.folderRecords?.some((folder) => folder.id === saved.folderId && folder.clientId === machine.id)) {
      setProgress(null);
      update((st) => {
        st.expanded['repo:' + repo.id] = true;
        st.dialog = addedFolderDialog({
          repo: repo.id, machine: machine.id, back: d.back,
          offerAgent: !!st.server.agentMode && !repositoryAgentOf(st, repo.id),
        });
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
    if (!scope || !isCurrent() || !registered(clientId)) return;
    const previous = addProgress.current;
    if (previous?.phase === 'sending' || previous?.phase === 'joining') return;
    if (!previous && (!inspection.current?.facts || registered(clientId)?.status !== 'online')) return;
    setFeedback('');
    if (previous?.phase === 'recheck') return checkWatch(previous.save, previous.saved);
    if (previous?.phase === 'replay' && Math.max(
      Date.now() - previous.save.firstWall, performance.now() - previous.save.firstElapsed,
    ) >= addReplayWindow) {
      setProgress(null);
      clearInspection();
      setInput({ clientId, path });
      return;
    }
    setRemovedClient('');
    const save = previous?.save ?? {
      intent: folderIntent({ procedure: 'add', clientId, path, repositoryId: d.repo }),
      firstWall: Date.now(), firstElapsed: performance.now(),
    };
    const controller = new AbortController();
    const sending = { phase: 'sending', save, controller } as const;
    setProgress(sending);
    const current = () => isCurrent() && addProgress.current === sending && !!registered(save.intent.clientId);
    try {
      const reply = await addRepository(save.intent, {
        client: scope.clients.projects, isCurrent: current,
        signal: AbortSignal.any([controller.signal, scope.signal]),
      });
      if (!reply || !current()) return;
      if (!reply.repository?.id || !reply.folder?.id || reply.folder.clientId !== save.intent.clientId) {
        setProgress({ phase: 'replay', save });
        setFeedback(folderRejected);
        return;
      }
      checkWatch(save, { repositoryId: reply.repository.id, folderId: reply.folder.id, receivedAt: performance.now() });
    } catch (error) {
      if (!current() || server.expireSession(scope, error)) return;
      const failure = folderFailure(error);
      if (failure.text === folderMachineRemoved) return settleRemoval(save.intent.clientId);
      setProgress(failure.retry ? { phase: 'replay', save } : null);
      setFeedback(failure.text);
    }
  };

  const busy = progress?.phase === 'sending' || progress?.phase === 'joining';
  // The real agent workspace states outcomes only, so it leaves out the sentence that asks for a folder.
  const why = feedback || (m && !online ? tx('service.watched_add_repository.name_is_offline', { name: m.name }) : m && !valid ? (s.server.agentMode ? '' : 'Give the folder of a git repository.')
    : checking ? tx('service.watched_add_repository.looking_at_the_folder') : '');
  const canAdd = !!m && !busy && (!!progress || (online && !!facts));
  const pendingFact = <span class="faint">{checking ? tx('service.watched_add_repository.detecting') : '—'}</span>;
  return <Dialog title={known ? tx('service.watched_add_repository.add_name_to_a_machine', { name: known.name }) : tx('service.watched_add_repository.add_repository')} onClose={close} onSubmit={add} foot={<>
      {s.server.agentMode && !known && !d.back && <button type="button" class="btn ghost" style="margin-right:auto" onClick={() => act.openDialog({ type: 'track-repository' })}>
        <Icon name="link" size={14} />{tx('repositories.tracking.track_by_link')}
      </button>}
      {why && <span class="why" style="overflow-wrap:anywhere">{why}</span>}
      <button type="button" class="btn" onClick={close}>{d.back ? tx('service.watched_add_repository.back') : tx('service.watched_add_repository.cancel')}</button>
      <button type="submit" class="btn primary" disabled={!canAdd} aria-busy={busy}>{busy ? tx('service.watched_add_repository.adding') : tx('service.watched_add_repository.add_repository')}</button>
    </>}>
    <div class="field">
      <label for="ar-machine">{tx('service.watched_add_repository.machine')}</label>
      <select id="ar-machine" class="select" value={clientId} onChange={(e) => edit({ clientId: e.currentTarget.value, path })}>
        {!m && <option value="" />}
        {agentMachines.map((x) => <option key={x.id} value={x.id} disabled={x.status !== 'online'}>
          {x.name}
          {x.status !== 'online' ? (" " + tx('service.watched_add_repository.offline')) : x.here ? (" " + tx('service.watched_add_repository.this_computer')) : ''}
        </option>)}
      </select>
    </div>
    <div class="field">
      <label for="ar-path">{m ? tx('service.watched_add_repository.folder_on_name', { name: m.name }) : tx('service.watched_add_repository.folder')}</label>
      <input id="ar-path" class="input mono" value={path} onInput={(e) => edit({ clientId, path: e.currentTarget.value })}
        placeholder={m ? tx('service.watched_add_repository.workspace_my_repository', { workspace: m.workspace }) : undefined} autofocus spellcheck={false} />
    </div>
    <button type="button" class="btn" onClick={() => setBrowsing(true)}>{tx('folder_picker.browse')}</button>
    {browsing && <FolderPickerDialog title={tx('folder_picker.browse')} machine={m} scope={scope} initialPath={path || m?.workspace}
      onPick={(path) => { edit({ clientId, path }); return ''; }} onClose={() => setBrowsing(false)} />}
    <dl class="dl svc-detected">
      <dt>{tx('service.watched_add_repository.base_branch')}</dt>
      <dd class="mono" style="overflow-wrap:anywhere">{facts ? facts.mainBranch || '—' : pendingFact}</dd>
      <dt>{tx('service.watched_add_repository.commit')}</dt>
      <dd class="mono" title={facts?.currentCommit}>{facts ? facts.currentCommit?.slice(0, 7) || '—' : pendingFact}</dd>
      <dt>{tx('service.watched_add_repository.remote')}</dt>
      <dd class="mono" style="overflow-wrap:anywhere">{facts ? facts.remoteOmitted ? '—' : facts.remote ?? 'No remote' : pendingFact}</dd>
      <dt>{tx('service.watched_add_repository.status')}</dt>
      <dd>{facts ? facts.clean
        ? <span class="row success-text"><Icon name="circle-check" size={14} />{tx('service.watched_add_repository.a_git_repository_with_a_clean')}</span>
        : tx('service.watched_add_repository.this_git_repository_has_uncommitted_changes')
        : <span class="faint">—</span>}</dd>
    </dl>
  </Dialog>;
}

function CompatibilityAddRepository({ s, d }: DialogProps) {
  const [browsing, setBrowsing] = useState(false);
  const known = d.repo ? byId(s.repos, d.repo) : null;
  const [machine, setMachine] = useState(live.on ? 'local' : d.machine || 'studio'); const m = machineOf(s, machine);
  const [path, setPath] = useState(() => `${machineOf(s, live.on ? 'local' : d.machine || 'studio').workspace}/${known ? known.name : ''}`);
  const [found, setFound] = useState<{ main: string; remote?: string | null } | null>(null);
  useEffect(() => { if (!known) return; setPath(live.on ? known.folders[machine] || '' : `${m.workspace}/${known.name}`); }, [machine]);
  const name = path.replace(/\/+$/, '').split('/').pop() || '';
  const valid = /^(~|\/)/.test(path.trim()) && name && name !== '~' && path.trim() !== m.workspace;
  useEffect(() => {
    setFound(null); if (live.on || !valid) return;
    const t = setTimeout(() => setFound(known ? { main: known.main, remote: known.remote } : { main: 'main', remote: `github.com/acme/${name}` }), 700);
    return () => clearTimeout(t);
  }, [path, machine]);
  const id = act.slug(name); const dup = !known && s.repos.some((r) => r.id === id);
  const here = known ? known.folders[machine] : dup && byId(s.repos, id)!.folders[machine];
  const why = m.status !== 'online' ? tx('service.compatibility_add_repository.name_is_offline', { name: m.name }) : !valid ? tx('service.compatibility_add_repository.give_the_folder_of_a_git') : here ? tx('service.compatibility_add_repository.name_is_already_on_name_2', { name, name_2: m.name }) : !live.on && !found ? tx('service.compatibility_add_repository.looking_at_the_folder') : null;
  const add = () => {
    if (why) return;
    if (live.on) return board.addRepository({ path, name, repo: known?.id, back: d.back });
    update((st) => { const r = known || (dup && byId(st.repos, id));
      if (r) r.folders[machine] = path.trim();
      else st.repos.push({ id, name, prefix: sampleIdentifiers.trackRepository(name), main: found!.main, remote: found!.remote, folders: { [machine]: path.trim() } });
      st.expanded['repo:' + (r ? r.id : id)] = true; });
    act.toast(tx('service.compatibility_add_repository.added_name_on_name_2', { name, name_2: m.name }));
    if (d.back) act.openDialog({ ...d.back, machine, repo: known ? known.id : id }); else act.closeDialog();
  };
  const close = () => (d.back ? act.openDialog(d.back) : act.closeDialog());
  return <Dialog title={known ? tx('service.compatibility_add_repository.add_name_to_a_machine', { name: known.name }) : tx('service.compatibility_add_repository.add_repository')} onClose={close} onSubmit={add} foot={<>
      {why && <span class="why">{why}</span>}
      <button type="button" class="btn" onClick={close}>{d.back ? tx('service.compatibility_add_repository.back') : tx('service.compatibility_add_repository.cancel')}</button>
      <button type="submit" class="btn primary" disabled={!!why || (live.on && board.busy('add-repository'))} aria-busy={live.on && board.busy('add-repository')}>
        {live.on && board.busy('add-repository') ? tx('service.compatibility_add_repository.adding') : tx('service.compatibility_add_repository.add_repository')}
      </button>
    </>}>
    <div class="field">
      <label for="ar-machine">{tx('service.compatibility_add_repository.machine')}</label>
      <select id="ar-machine" class="select" value={machine} onChange={(e) => setMachine(e.currentTarget.value)}>
        {s.machines.filter((x) => !live.on || x.id === 'local').map((x) => <option value={x.id} disabled={x.status !== 'online'}>
          {x.name}
          {x.status !== 'online' ? (" " + tx('service.compatibility_add_repository.offline')) : x.here ? (" " + tx('service.compatibility_add_repository.this_computer')) : ''}
        </option>)}
      </select>
    </div>
    <div class="field">
      <label for="ar-path">{tx('service.compatibility_add_repository.folder_on_name', { name: m.name })}</label>
      <input id="ar-path" class="input mono" value={path} onInput={(e) => setPath(e.currentTarget.value)} placeholder={tx('service.compatibility_add_repository.workspace_my_repository', { workspace: m.workspace })} autofocus spellcheck={'false' as unknown as boolean} />
    </div>
    <button type="button" class="btn" onClick={() => setBrowsing(true)}>{tx('folder_picker.browse')}</button>
    {browsing && <FolderPickerDialog title={tx('folder_picker.browse')} machine={m} initialPath={path || m?.workspace}
      onPick={(path) => { setPath(path); return ''; }} onClose={() => setBrowsing(false)} />}
    <dl class="dl svc-detected">
      <dt>{tx('service.compatibility_add_repository.base_branch')}</dt>
      <dd class="mono">{found ? found.main : <span class="faint">{live.on ? '' : valid ? tx('service.compatibility_add_repository.detecting') : '—'}</span>}</dd>
      <dt>{tx('service.compatibility_add_repository.remote')}</dt>
      <dd class="mono" style="overflow-wrap:anywhere">
        {found ? (found.remote || tx('service.compatibility_add_repository.no_remote')) : <span class="faint">{live.on ? '' : valid ? tx('service.compatibility_add_repository.detecting') : '—'}</span>}
      </dd>
      <dt>{tx('service.compatibility_add_repository.status')}</dt>
      <dd>
        {found ? <span class="row success-text"><Icon name="circle-check" size={14} />{tx('service.compatibility_add_repository.a_git_repository_with_a_clean')}</span> : <span class="faint">—</span>}
      </dd>
    </dl>
  </Dialog>;
}
registerDialog('add-repository', AddRepository);

// ---- a repository the server tracks -------------------------------------------------
// The owner decided on 2026-11-24 that the plus beside "Repositories" adds a repository. The server
// only tracks a repository by its link. "Set up" clones it on one machine and starts its repository
// agent. The repositories of a connected GitHub account can be added from a list.
/** The host, the path and the name of an HTTPS or SSH link to a repository, or null. */
function parseLink(link: string): { remote: string; name: string } | null {
  const m = /^(?:https?:\/\/|ssh:\/\/(?:[\w.-]+@)?|[\w.-]+@)([\w.-]+)[:/]+([\w.~/-]+?)(?:\.git)?\/?$/.exec(link.trim());
  const name = m?.[2]?.split('/').pop();
  return m && name ? { remote: `${m[1]}/${m[2]}`, name } : null;
}
interface GitHubRepo { name: string; days: number; priv?: boolean }
const G = (name: string, days: number, priv = false): GitHubRepo => ({ name, days, priv });
const GITHUB: Record<string, { kind: string; all: boolean; repos: GitHubRepo[] }> = {
  mayaokafor: { kind: 'Personal', all: true, repos: [G('lgtm-studio', 0), G('field-notes', 3, true), G('recipe-box', 19, true), G('dotfiles', 41), G('advent-of-code', 340)] },
  acme: { kind: 'Organization', all: false, repos: [G('billing-api', 1, true), G('atlas-docs', 2), G('storefront', 2, true), G('payments-gateway', 6, true), G('design-tokens', 12), G('infra', 30, true), G('status-page', 75)] },
};
/** The GitHub accounts the server's GitHub App is installed on. */
const accountsOf = (s: State): string[] => (s.ui.github || []).filter((a) => GITHUB[a]);
const connectGitHub = (account?: string) => update((st) => {
  const have = (st.ui.github || []).filter((a) => GITHUB[a]); const next = account || Object.keys(GITHUB).find((a) => !have.includes(a));
  if (next && !have.includes(next)) { st.ui.github = [...have, next]; act.toast(tx('service.connect_git_hub.github_connected_to_next', { next })); }
});
// The dialog has one field, after the "New project" page of Vercel: it searches the repositories
// of the connected accounts, and a pasted link becomes the first row of the list.
function TrackRepository({ s, d }: DialogProps) {
  return s.server.agentMode ? <RealTrackRepository s={s} d={d} /> : <SampleTrackRepository s={s} d={d} />;
}
function SampleTrackRepository({ s }: DialogProps) {
  const accounts = accountsOf(s); const [q, setQ] = useState(''); const [pick, setPick] = useState<string | null>(null);
  const account = pick && accounts.includes(pick) ? pick : accounts[0]; const now = Date.now();
  const parsed = parseLink(q); const looksLikeLink = /[:/@]/.test(q.trim()); const word = looksLikeLink ? '' : q.trim().toLowerCase();
  const track = (remote: string, name: string) => {
    const id = act.slug(name); const known = s.repos.find((r) => r.id === id || r.remote === remote);
    if (!known) update((st) => { st.repos.push({ id, name, prefix: sampleIdentifiers.trackRepository(name), main: 'main', remote, folders: {} }); });
    act.closeDialog(); go('/r/' + (known ? known.id : id));
  };
  const list = account ? GITHUB[account]!.repos.filter((r) => r.name.includes(word)) : [];
  const more = Object.keys(GITHUB).some((a) => !accounts.includes(a));
  return <Dialog title={tx('service.track_repository.add_a_repository')} size="track" onClose={act.closeDialog} onSubmit={() => { if (parsed) track(parsed.remote, parsed.name); }} foot={<>
      <a class="btn ghost" style="margin-right:auto" href={href('/settings?section=connections')} onClick={act.closeDialog}><Icon name="settings" size={14} />{tx('service.track_repository.connections')}</a>
      <button type="button" class="btn ghost" onClick={() => act.openDialog({ type: 'add-repository' })}>{tx('service.track_repository.use_a_folder_on_a_machine')}</button>
      <button type="button" class="btn" onClick={act.closeDialog}>{tx('service.track_repository.close')}</button>
    </>}>
    <div class="tr-find">
      <Icon name="search" size={15} class="faint" />
      <input id="tr-link" class="input" autocomplete="off" spellcheck={false} aria-label={tx('service.track_repository.search_the_repositories_or_paste_an')} placeholder={tx('service.track_repository.search_or_paste_an_https_or')} value={q} onInput={(e) => setQ(e.currentTarget.value)} aria-invalid={looksLikeLink && !parsed} aria-describedby={looksLikeLink && !parsed ? 'tr-link-err' : undefined} />
    </div>
    {looksLikeLink && !parsed && <span class="error" id="tr-link-err">{tx('service.track_repository.this_is_not_an_https_or')}</span>}
    {parsed && <ul class="tr-list">
      <li>
        <Icon name="link" size={14} class="faint" />
        <span class="mono truncate">{parsed.remote}</span>
        <span />
        {s.repos.some((r) => r.remote === parsed.remote) ? <span class="faint tr-added">{tx('service.track_repository.added')}</span> : <button type="submit" class="btn sm primary">{tx('service.track_repository.add')}</button>}
      </li>
    </ul>}
    {!parsed && accounts.length === 0 && <div class="tr-off">
      <Icon name="folder-git-2" size={20} class="faint" />
      <strong>{tx('service.track_repository.github_is_not_connected')}</strong>
      <button type="button" class="btn primary" onClick={() => connectGitHub()}>{tx('service.track_repository.connect_github')}</button>
    </div>}
    {!parsed && accounts.length > 0 && <>
      <div class="tr-accounts">
        <div class="seg" role="group" aria-label={tx('service.track_repository.github_account')}>
          {accounts.map((a) => <button type="button" key={a} aria-pressed={a === account} onClick={() => setPick(a)}>{a}</button>)}
        </div>
        {more && <button type="button" class="icon-btn" aria-label={tx('service.track_repository.connect_another_account')} data-tip={tx('service.track_repository.connect_another_account')} onClick={() => connectGitHub()}><Icon name="plus" size={15} /></button>}
        <span class="grow" />
        <span class="muted num">{tx('service.track_repository.count_repositories', { count: list.length })}</span>
      </div>
      <ul class="tr-list" data-main>
        {list.length === 0 && <li class="muted" data-empty>{tx('service.track_repository.no_repository_matches')}</li>}
        {list.map((r) => { const remote = `github.com/${account}/${r.name}`; const known = s.repos.find((x) => x.remote === remote);
          return <li key={r.name}>
            <Icon name={r.priv ? 'lock' : 'folder-git-2'} size={14} class="faint" aria-label={r.priv ? tx('service.track_repository.private') : tx('service.track_repository.public')} />
            <span class="mono truncate">{r.name}</span>
            <span class="muted num">{r.days ? tx('service.track_repository.ago', { ago: ago(now - r.days * DAY, now) }) : tx('service.track_repository.today')}</span>
            {known ? <a class="link tr-added" href={href('/r/' + known.id)} onClick={act.closeDialog}>{tx('service.track_repository.open')}</a> : <button type="button" class="btn sm" aria-label={tx('service.track_repository.add_name', { name: r.name })} onClick={() => track(remote, r.name)}>{tx('service.track_repository.add')}</button>}
          </li>; })}
      </ul>
    </>}
  </Dialog>;
}
registerDialog('track-repository', TrackRepository);
/** The page of a repository that is on no machine yet. */
export function RepoSetup({ s, repo: r }: { s: State; repo: Loose & { id: Id; name: string; remote?: string | null } }) {
  return s.server.agentMode ? <RealRepoSetup s={s} repo={r as Repo} /> : <SampleRepoSetup s={s} repo={r} />;
}
function SampleRepoSetup({ s, repo: r }: { s: State; repo: Loose & { id: Id; name: string; remote?: string | null } }) {
  const [machine, setMachine] = useState(() => (s.machines.find((m) => m.status === 'online') || s.machines[0])?.id || '');
  const m = byId(s.machines, machine); const busy = s.ui.settingUp?.[r.id]; const on = byId(s.machines, busy || machine);
  useEffect(() => { document.title = tx('service.repository.document_title', { repo: r.name }); return () => { document.title = tx('service.document_title'); }; }, [r.name]);
  const start = () => {
    if (!m || m.status !== 'online' || busy) return;
    update((st) => { st.ui.settingUp = { ...(st.ui.settingUp || {}), [r.id]: m.id }; });
    act.sampleLater(() => update((st) => {
      const x = byId(st.repos, r.id); if (!x) return;
      const folder = `${m.workspace}/${x.name}`; const aid = x.id + '-repo';
      x.folders = { [m.id]: folder }; x.agent = aid; st.expanded['repo:' + x.id] = true;
      st.agents.push({ id: aid, project: 'repository:' + x.id, team: null, role: 'repository-agent', name: 'Repository agent', harness: 'claude', subscription: 'sub-max', model: 'Opus 5.5', effort: 'Medium', permission: 'Edit files without asking',
        state: 'working', activity: 'Reading the repository', task: null, context: 3, turns: 1, tokens: 0.1, workState: 'working', stalled: false, startedAt: Date.now() });
      st.threads[aid] = [{ id: uid('m'), type: 'agent', ts: Date.now(), text: `I cloned **${x.name}** into \`${folder}\` on ${m.name}, and I am reading it now.\n\nTell me what you want from this repository. I keep it as a plan, and I make a project for each goal.` }];
      delete st.ui.settingUp![r.id];
    }), 2600);
  };
  const remove = () => act.confirm({ title: tx('service.repo_setup.stop_tracking_name', { name: r.name }), action: tx('service.repo_setup.stop_tracking'), body: tx('service.repo_setup.the_repository_leaves_the_list_nothing'), lost: [], onConfirm: () => { update((st) => { st.repos = st.repos.filter((x) => x.id !== r.id); }); go('/home'); } });
  return <div class="view-body">
    <div class="page rs" data-main>
      <h1 class="mono">{r.name}</h1>
      <dl class="rs-facts">
        <dt>{tx('service.repo_setup.link')}</dt><dd class="mono">{r.remote}</dd>
        <dt>{tx('service.repo_setup.state')}</dt><dd>{busy ? tx('service.repo_setup.cloning_on_name', { name: String(on?.name) }) : tx('service.repo_setup.tracked_on_no_machine')}</dd>
        <dt>{tx('service.repo_setup.folder')}</dt><dd class="mono">{on ? `${on.workspace}/${r.name}` : '—'}</dd>
      </dl>
      <div class="rs-act">
        <select class="select" aria-label={tx('service.repo_setup.machine')} value={busy || machine} disabled={!!busy} onChange={(e) => setMachine(e.currentTarget.value)}>
          {s.machines.map((x) => <option key={x.id} value={x.id} disabled={x.status !== 'online'}>{x.name}{x.status !== 'online' ? (" " + tx('service.repo_setup.offline')) : ''}</option>)}
        </select>
        <button type="button" class="btn primary" disabled={!!busy || !m || m.status !== 'online'} aria-busy={!!busy} onClick={start}>{busy ? tx('service.repo_setup.setting_up') : m?.name ? tx('service.repo_setup.set_up_on_name', { name: String(m?.name) }) : tx('service.repo_setup.set_up_on_a_machine')}</button>
        <span class="grow" />
        <button type="button" class="btn ghost" disabled={!!busy} onClick={remove}>{tx('service.repo_setup.stop_tracking')}</button>
      </div>
    </div>
  </div>;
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

const SETUP_HARNESS = 'claude';
interface SetUpPick { harness?: string; modelId?: string; effortId?: string; permissionLevel: PermissionLevel }
/** "Repository setup" on a server: the set-up of a tracked repository on a machine, and the end of its tracking. */
function RealRepoSetup({ s, repo: r }: { s: State; repo: Repo }) {
  const [scope] = useState(server.captureSession);
  const { cloneLink, setup } = repoTracking(r);
  const cloning = setup?.state === 'cloning';
  // A machine without the role "Agents" takes no repository (stage 2, part 11, rule 5).
  const agentMachines = s.machines.filter(runsAgents);
  const [clientId, setClientId] = useState(() => (agentMachines.find((m) => m.status === 'online') ?? agentMachines[0])?.id ?? '');
  const [pick, setPick] = useState<SetUpPick>({ permissionLevel: PermissionLevel.AUTOMATIC_REVIEW });
  const [phase, setPhase] = useState<'idle' | 'sending' | 'sent' | 'stopping'>('idle');
  const [feedback, setFeedback] = useState('');
  const sentFrom = useRef<typeof setup>(undefined);
  useEffect(() => { document.title = tx('service.repository.document_title', { repo: r.name }); return () => { document.title = tx('service.document_title'); }; }, [r.name]);
  // A sent set-up waits until the repositories watch shows its clone.
  useEffect(() => { if (phase === 'sent' && setup !== sentFrom.current) setPhase('idle'); }, [phase, setup]);
  const edit = (apply: () => void) => { setFeedback(''); apply(); };

  const m = byId(s.machines, clientId);
  const options = scope && currentChoices(scope) ? realLeadChoiceOptions(scope, clientId) : [];
  const harness = pick.harness ?? (options.some((c) => c.harness === SETUP_HARNESS) ? SETUP_HARNESS : options[0]?.harness);
  const offered = options.find((c) => c.harness === harness)?.result;
  const description = offered?.case === 'description' ? offered.value : undefined;
  const models = description?.models ?? [];
  const efforts = !description ? [] : pick.modelId === undefined ? description.defaultModelEfforts : models.find((x) => x.id === pick.modelId)?.efforts ?? [];
  // A level that the harness does not offer gives way to Automatic review, or the next lower offered level (second review m1).
  const level = offeredLevel(description?.levels, pick.permissionLevel, PermissionLevel.AUTOMATIC_REVIEW);
  const choice = scope && harness && m?.status === 'online' ? resolveRealLeadChoice(scope, clientId, {
    harness, ...(pick.modelId !== undefined && { modelId: pick.modelId }), ...(pick.effortId !== undefined && { effortId: pick.effortId }),
    permissionLevel: pick.permissionLevel,
  }) : undefined;
  const busy = cloning || phase !== 'idle';
  const on = setup ? byId(s.machines, setup.clientId) : undefined;
  const onName = on?.name ?? tx('repositories.tracking.the_machine');
  const state = cloning ? tx('service.repo_setup.cloning_on_name', { name: onName })
    : setup?.state === 'failed' ? cloneFailure(setup.failure, r.name, onName) : tx('service.repo_setup.tracked_on_no_machine');
  const folderOn = cloning ? on : m;
  // An archived project does not keep a repository (issue 1537). The server names what else refuses the removal.
  const held = s.projects.some((p) => p.repo === r.id && !p.archived);
  const why = feedback || (!agentMachines.some((x) => x.status === 'online') ? tx('repositories.tracking.no_online_machine')
    : m && m.status !== 'online' ? tx('repositories.page.machine_offline', { name: m.name })
    : m && scope && currentChoices(scope) && !description ? tx('repositories.page.no_signed_in_harness') : '');

  const start = async () => {
    if (!scope || busy || !choice) return;
    sentFrom.current = setup;
    setPhase('sending'); setFeedback('');
    try {
      await setUpRepository(scope, { repositoryId: r.id, clientId, ...choice });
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
  const field = (id: string, label: string, control: ComponentChildren) => <div class="field">
    <label for={id}>{label}</label>
    {control}
  </div>;
  return <div class="view-body">
    <form class="page rs" data-main aria-busy={busy} onSubmit={(e) => { e.preventDefault(); void start(); }}>
      <h1 class="mono">{r.name}</h1>
      <dl class="rs-facts">
        <dt>{tx('service.repo_setup.link')}</dt><dd class="mono">{cloneLink ?? r.remote ?? '—'}</dd>
        <dt>{tx('service.repo_setup.state')}</dt><dd>{state}</dd>
        <dt>{tx('service.repo_setup.folder')}</dt><dd class="mono">{folderOn?.workspace ? `${folderOn.workspace}/${r.name}` : '—'}</dd>
        <dt>{tx('repositories.page.main_branch')}</dt><dd><MainBranch r={r} disabled={busy} /></dd>
      </dl>
      <div class="col" style="gap:var(--space-3);max-width:480px">
        {field('rs-harness', tx('repositories.page.harness'), <select id="rs-harness" class="select" value={harness ?? ''} disabled={busy || !options.length}
          onChange={(e) => { const value = e.currentTarget.value; edit(() => setPick({ harness: value, permissionLevel: pick.permissionLevel })); }}>
          {options.map((c) => <option key={c.harness} value={c.harness}>{HARNESSES[c.harness]?.name ?? c.harness}</option>)}
        </select>)}
        {field('rs-model', tx('repositories.page.model'), <select id="rs-model" class="select" value={pick.modelId ?? ''} disabled={busy || !description}
          onChange={(e) => { const value = e.currentTarget.value; edit(() => setPick({ ...pick, harness, modelId: value || undefined, effortId: undefined })); }}>
          <option value="">{tx('repositories.page.harness_default')}</option>
          {models.map((x) => <option key={x.id} value={x.id}>{x.label || x.id}</option>)}
        </select>)}
        {field('rs-effort', tx('repositories.page.effort'), <select id="rs-effort" class="select" value={pick.effortId ?? ''} disabled={busy || !efforts.length}
          onChange={(e) => { const value = e.currentTarget.value; edit(() => setPick({ ...pick, harness, effortId: value || undefined })); }}>
          <option value="">{tx('repositories.page.harness_default')}</option>
          {efforts.map((o) => <option key={o.id} value={o.id}>{o.label || o.id}</option>)}
        </select>)}
        {field('rs-level', tx('repositories.page.permission'), <select id="rs-level" class="select" value={String(level)} disabled={busy}
          onChange={(e) => { const value = Number(e.currentTarget.value) as PermissionLevel; edit(() => setPick({ ...pick, permissionLevel: value })); }}>
          {permissionModesOf(description?.levels).map((mode) => <option key={mode} value={String(PERMISSION_MODES.indexOf(mode) + 1)}>{mode}</option>)}
        </select>)}
      </div>
      {why && <p class={feedback ? 'error-text' : 'muted'} role={feedback ? 'alert' : undefined} style="margin:0;overflow-wrap:anywhere">{why}</p>}
      <div class="rs-act">
        <select class="select" aria-label={tx('service.repo_setup.machine')} value={cloning ? setup!.clientId : clientId} disabled={busy}
          onChange={(e) => { const value = e.currentTarget.value; edit(() => { setClientId(value); setPick({ permissionLevel: pick.permissionLevel }); }); }}>
          {agentMachines.map((x) => <option key={x.id} value={x.id} disabled={x.status !== 'online'}>{x.name}{x.status !== 'online' ? (" " + tx('service.repo_setup.offline')) : ''}</option>)}
        </select>
        <button type="submit" class="btn primary" disabled={busy || !choice} aria-busy={busy && phase !== 'stopping'}>
          {busy && phase !== 'stopping' ? tx('service.repo_setup.setting_up') : m ? tx('service.repo_setup.set_up_on_name', { name: m.name }) : tx('service.repo_setup.set_up_on_a_machine')}
        </button>
        <span class="grow" />
        <button type="button" class="btn ghost" disabled={busy || held} aria-busy={phase === 'stopping'} onClick={remove}>{tx('service.repo_setup.stop_tracking')}</button>
      </div>
    </form>
  </div>;
}

// ---- subscriptions ---------------------------------------------------------------
function subState(x: Subscription): { word: string; tone: string | null; dot: string } {
  if (x.status === 'out-of-usage') return { word: tx('service.sub_state.limit_reached'), tone: 'error', dot: 'failed' };
  if (!usableSubscription(x)) return { word: tx('service.sub_state.signed_out'), tone: 'warn', dot: 'waiting' };
  if (!x.enabled) return { word: tx('service.sub_state.turned_off'), tone: null, dot: 'idle' };
  if (x.window && x.window.pct >= 100) return { word: tx('service.sub_state.limit_reached'), tone: 'error', dot: 'failed' };
  if (x.usage && x.usage.pct >= 100) return { word: tx('service.sub_state.weekly_limit_reached'), tone: 'error', dot: 'failed' };
  if ((x.window && x.window.pct >= USAGE_WARN_PERCENT) || (x.usage && x.usage.pct >= USAGE_WARN_PERCENT)) return { word: tx('service.sub_state.near_its_limit'), tone: 'warn', dot: 'waiting' };
  if (x.signInKnown === false) return { word: tx('service.sub_state.not_reported'), tone: null, dot: 'idle' };
  return { word: tx('service.sub_state.signed_in'), tone: null, dot: 'working' };
}
function SubRow({ s, x, now }: { s: State; x: Subscription; now: Ms }) {
  const st = subState(x); const m = machineOf(s, x.machine) || { name: '' }; const h = HARNESSES[x.harness]; const ags = subAgents(s, x.id); const active = ags.filter(running).length;
  const k = 'sub:' + x.id; const open = !!s.expanded[k];
  const makeDefault = () => { if (live.on) return liveGit.makeDefault(x.id); update((stt) => { for (const y of stt.subscriptions) if (y.harness === x.harness && y.machine === x.machine) y.useForNew = y.id === x.id; }); act.toast(tx('service.sub_row.new_name_agents_on_name_2', { name: h.name, name_2: m.name, name_3: x.name })); };
  const signOut = () => live.on ? refuse() : act.confirm({ title: tx('service.sub_row.sign_out_of_name_2', { name: h.name, name_2: x.name }), body: tx('service.sub_row.the_sign_in_on_name_is', { name: m.name }), action: tx('service.sub_row.sign_out'),
    lost: ags.length ? [tx('service.subscriptions.pause_agents', { count: ags.length })] : [],
    onConfirm: () => { update(() => { x.signInKnown = true; x.signedIn = false; x.usage = null; x.window = null; x.useForNew = false; }); act.toast(tx('service.sub_row.signed_out_of_name_2', { name: h.name, name_2: x.name })); } });
  const remove = () => act.confirm({ title: tx('service.sub_row.remove_name_2', { name: h.name, name_2: x.name }), body: live.on ? tx('service.sub_row.the_account_is_removed_its_sign') : tx('service.sub_row.the_subscription_and_its_sign_in'), action: tx('service.sub_row.remove_subscription'),
    lost: ags.length ? [tx('service.subscriptions.reassign_agents', { count: ags.length })] : [],
    onConfirm: () => { if (live.on) return liveGit.accountAction(x.id, 'remove'); update((stt) => { stt.subscriptions = stt.subscriptions.filter((y) => y.id !== x.id); }); act.toast(tx('service.sub_row.subscription_removed')); } });
  const signIn = () => { if (live.on) return act.openDialog({ type: 'harness-signin', account: x.id }); update(() => { x.signInKnown = true; x.signedIn = true; x.account = 'owner@example.com'; }); act.toast(tx('service.sub_row.signed_in_to_name_2', { name: h.name, name_2: x.name })); };
  return <div class={cx('svc-sub', st.tone === 'warn' && 'warn', st.tone === 'error' && 'error', !x.enabled && 'dim')}>
    <div class="svc-sub-row">
      <div class="c-name">
        <button type="button" class={cx('svc-twist', open && 'open')} aria-expanded={open} aria-label={open ? tx('service.sub_row.hide_agents_on_name', { name: x.name }) : tx('service.sub_row.show_agents_on_name', { name: x.name })} onClick={() => act.toggleExpanded(k)}>
          <Icon name="chevron-right" size={13} />
        </button>
        <div class="col">
          <span class="row" style="gap:6px">
            <b>{x.name}</b>
            {x.useForNew && usableSubscription(x) && <span class="badge outline" data-tip={tx('service.sub_row.new_name_agents_on_name_2_2', { name: h.name, name_2: m.name })}>{tx('service.sub_row.default')}</span>}
          </span>
          <span class="muted truncate" style="font-size:var(--text-sm)">{live.on ? '' : tx('service.subscriptions.account_on_machine', { account: x.account || tx('service.subscriptions.no_account'), machine: m.name })}</span>
        </div>
      </div>
      <div class="c-state">
        <span class="row" style="gap:6px">
          <i class={cx('dot', st.dot)} />
          <span class={cx(st.tone === 'warn' && 'warn-text', st.tone === 'error' && 'error-text')} style={st.tone ? 'font-weight:var(--weight-medium)' : ''}>
            {st.word}
          </span>
        </span>
      </div>
      <div class="c-use" data-label="5 hours">
        {live.on && s.accountLimits?.[x.id] ? <small class="muted">{tx('service.sub_row.resets_in_until', { until: until(s.accountLimits[x.id], now) })}</small> : x.window ? <>
        <Meter pct={x.window.pct} wide warnAt={USAGE_WARN_PERCENT} />
        <small class={cx(x.window.pct >= 100 ? 'error-text' : 'muted')}>{tx('service.sub_row.resets_in_until', { until: until(x.window.resetsAt, now) })}</small>
      </> : <span class="faint">{tx('service.sub_row.not_reported')}</span>}
      </div>
      <div class="c-use" data-label="This week">
        {x.usage ? <>
        <Meter pct={x.usage.pct} wide warnAt={USAGE_WARN_PERCENT} />
        <small class="muted">
          {(x.usage.resetsAt - now < DAY) ? tx('service.sub_row.resets_in_until', { until: until(x.usage.resetsAt, now) }) : tx('service.sub_row.resets_long', { long: new Date(x.usage.resetsAt).toLocaleDateString('en-GB', { weekday: 'long' }) })}
        </small>
      </> : <span class="faint">{tx('service.sub_row.not_reported')}</span>}
      </div>
      <div class="c-agents" data-label="Agents">
        {ags.length ? <>
        <button type="button" class="link" onClick={() => act.toggleExpanded(k, true)}>{ags.length}</button>
        <span class="muted">{(" " + tx('service.sub_row.active_running', { active }))}</span>
      </> : <span class="faint">{tx('service.sub_row.none')}</span>}
      </div>
      <div class="c-model" data-label="Model for new agents">
        <select class="select" aria-label={tx('service.sub_row.model_for_new_agents_on_name', { name: x.name })} value={x.model} disabled={!usableSubscription(x)} onChange={(e) => { const v = e.currentTarget.value; if (live.on) return liveGit.accountModel(x.harness, v); update(() => { x.model = v; }); markSaved(); }}>
          {live.on && !x.model && <option value="" />}
          {h.models.map((mo) => <option value={mo}>{mo}</option>)}
        </select>
      </div>
      <div class="c-act">
        {!usableSubscription(x) ? <button type="button" class="btn sm primary" onClick={signIn}>{tx('service.sub_row.sign_in')}</button> : null}
        <Menu class="icon-btn sm" label={tx('service.sub_row.actions_for_name', { name: x.name })} align="end" width={250} trigger={<Icon name="ellipsis" size={15} />} items={[
            usableSubscription(x) && { label: live.on ? tx('service.sub_row.use_for_new_project_leads') : tx('service.sub_row.use_for_new_agents_on_name', { name: m.name }), icon: 'star', checked: x.useForNew, disabled: !x.enabled, onSelect: makeDefault },
            { label: x.enabled ? tx('service.sub_row.turn_off') : tx('service.sub_row.turn_on'), icon: x.enabled ? 'pause' : 'play', hint: x.enabled ? tx('service.sub_row.no_agent_starts_on_it_running') : null, onSelect: () => { if (live.on) return liveGit.accountAction(x.id, x.enabled ? 'disable' : 'set', { enabled: true }); update(() => { x.enabled = !x.enabled; if (!x.enabled) x.useForNew = false; }); act.toast(x.enabled ? tx('service.sub_row.subscription_turned_on') : tx('service.sub_row.subscription_turned_off')); } },
            { label: tx('service.sub_row.rename'), icon: 'pencil', onSelect: () => act.openDialog({ type: 'rename', title: tx('service.settings_actions.rename_subscription'), value: x.name, taken: s.subscriptions.filter((y) => y.harness === x.harness).map((y) => y.name), onRename: (v: string) => { if (live.on) return liveGit.accountAction(x.id, 'set', { displayName: v }); update(() => { x.name = v; }); act.toast('Subscription renamed'); } }) },
            { label: tx('service.sub_row.check_sign_in_again'), icon: 'refresh-cw', onSelect: () => act.openDialog({ type: 'harness-signin', account: x.id }) },
            live.on && { label: tx('service.sub_row.account_works_again'), icon: 'play', onSelect: () => liveGit.markAvailable(x.id) },
            { sep: true },
            usableSubscription(x) ? { label: tx('service.sub_row.sign_out'), icon: 'log-out', onSelect: signOut } : { label: tx('service.sub_row.sign_in'), icon: 'log-in', onSelect: signIn },
            { label: tx('service.sub_row.remove'), icon: 'trash-2', danger: true, onSelect: remove },
          ].filter(Boolean)} />
      </div>
    </div>
    {!live.on && st.word === tx('service.subscriptions.limit_reached') && <div class="svc-sub-note error-text">
      <Icon name="circle-alert" size={14} />
      <span>
        {tx('service.sub_row.the_five_hour_limit_is_used', { capacity_backoff: s.settings.capacityBackoff, clock: clock(x.window!.resetsAt) })}
      </span>
    </div>}
    {!x.signedIn && x.signInKnown !== false && <div class="svc-sub-note warn-text">
      <Icon name="triangle-alert" size={14} />
      <span>
        {(tx('service.sub_row.no_sign_in_on_name', { name: m.name }) + " ")}
        {ags.length ? tx('service.sub_row.count_agents_cannot_start_until_you', { count: ags.length }) : tx('service.sub_row.no_agent_can_start_on_it')}
      </span>
    </div>}
    {open && <div class="svc-sub-agents">
      {ags.length === 0 ? <span class="muted">{tx('service.sub_row.no_agent_uses_this_subscription')}</span> : ags.map((a) => { const as = agentStatus(s, a);
      return <a key={a.id} class="list-row" href={href(routeForAgent(s, a))}>
        <Avatar agent={a} s={s} size="sm" />
        <b style="font-weight:var(--weight-medium)">{a.name}</b>
        <span class="muted truncate grow">{projectOf(s, a.project).name}</span>
        <span class="muted not-phone">{a.model} · {a.effort}</span>
        <span style="min-width:110px;text-align:right;font-size:var(--text-sm)"><StateWord status={as} /></span>
      </a>; })}
    </div>}
  </div>;
}
// This page keeps the account rows and the harness defaults together.
function watchedHarnesses(s: State): [string, Harness][] {
  const harnesses = new Map<string, Harness>();
  for (const machine of s.machines) {
    for (const [id, version] of Object.entries(machine.harnesses ?? {})) {
      const existing = harnesses.get(id);
      if (existing) {
        existing.version ??= version;
        continue;
      }
      harnesses.set(id, {
        name: s.harnessCatalog[id]?.name || SUPPORTED[id]?.name || id,
        installed: true, version, models: [], efforts: [], noEffort: [], runMode: '',
      });
    }
  }
  return [...harnesses];
}

export function Harnesses({ s }: ScreenProps) {
  useEffect(() => liveGit.openScreen('harnesses'), []);
  const now = useNow(30_000);
  const ready = !live.on || s.ui.serviceReady;
  const harnesses = ready ? s.server.repositoryMode ? watchedHarnesses(s) : Object.entries(s.harnessCatalog) : [];
  const unknown = s.subscriptions.filter((x) => x.signInKnown === false).length;
  const signed = s.subscriptions.filter((x) => x.signedIn).length, limited = s.subscriptions.filter((x) => /limit reached/i.test(subState(x).word)).length;
  return <div class="view-body">
    <div class="page">
      <div class="page-head">
        <h1 class="page-title">{tx('service.harnesses.harnesses')}</h1>
        <Saved s={s} />
        <span class="grow" />
        <AddHarness s={s} />
        <button type="button" class="btn" disabled={s.server.repositoryMode || live.on && liveGit.busy('read-service')} onClick={() => live.on ? liveGit.checkHarnesses() : act.toast(tx('service.harnesses.sample_harnesses_checked'))}>
          <Icon name="refresh-cw" size={14} />
          {tx('service.harnesses.check_again')}
        </button>
      </div>
      <p class="muted">
        {s.subscriptions.length === unknown ? limited ? tx('service.harnesses.unknown_not_reported_limited_at_its', { unknown, limited }) : tx('service.harnesses.unknown_not_reported', { unknown }) : unknown ? tx('service.harnesses.signed_of_unknown_signed_in_unknown', { signed, unknown: s.subscriptions.length - unknown, unknown_2: unknown, limited }) : tx('service.harnesses.signed_of_unknown_signed_in_limited', { signed, unknown: s.subscriptions.length - unknown, limited })}
      </p>
      {ready && <nav class="svc-jump" aria-label={tx('service.harnesses.harnesses_on_this_page')}>
      {harnesses.map(([hid, h]) => { const n = s.subscriptions.filter((x) => x.harness === hid).length;
      return <a key={hid} class="svc-jump-item" href={'#harness-' + hid} onClick={(e) => { e.preventDefault(); document.getElementById('harness-' + hid)?.scrollIntoView({ behavior: 'smooth', block: 'start' }); }}>
        <i class={cx('dot', !h.installed ? 'waiting' : n ? 'working' : 'idle')} />
        <b>{h.name}</b>
        <span class="muted">{!h.installed ? tx('service.harnesses.not_installed') : n ? tx('service.harnesses.count_accounts', { count: n }) : tx('service.harnesses.no_account')}</span>
      </a>; })}
    </nav>}
      {live.on && (liveGit.busy('subscriptions') || liveGit.busy('settings')) && <span role="status">{tx('service.harnesses.saving')}</span>}
      <fieldset disabled={s.server.repositoryMode || live.on && liveGit.busy('subscriptions')} style="border:0;padding:0;margin:0;min-width:0" aria-busy={live.on && liveGit.busy('read-service')}>
        <div data-main>
          {ready && <div class="svc-card svc-card-defaults"><Section title={tx('service.harnesses.defaults_for_new_project_leads')}><HarnessDefaults s={s} /></Section></div>}
          {harnesses.map(([hid, h]) => { const list = s.subscriptions.filter((x) => x.harness === hid);
      const save = (patch: Partial<Harness>) => { if (live.on) return liveGit.harnessSetting(hid, patch); update(() => Object.assign(h, patch)); markSaved(); };
      return <section key={hid} id={'harness-' + hid} class="svc-harness svc-card" aria-label={h.name}>
        <div class="section-head svc-card-head">
          <h2>{h.name}</h2>
          <span class={cx('badge outline', !h.installed && 'warn')}>
            {h.installed ? h.version ? tx('service.harnesses.installed_version', { version: h.version }) : tx('service.harnesses.installed') : tx('service.harnesses.not_installed')}
          </span>
          <span class="grow" />
          <button type="button" class="btn sm" onClick={() => act.openDialog({ type: 'add-subscription', harness: hid })}>
            <Icon name="plus" size={13} />
            {tx('service.harnesses.add_account')}
          </button>
        </div>
        <div class="svc-seg">
          <h3 class="svc-seg-title">{tx('service.harnesses.program')}</h3>
          {h.installationReason ? <p>{h.installationReason}</p> : <p class="muted">{h.installed ? tx('service.harnesses.installed_on_this_machine') : tx('service.harnesses.not_installed_on_this_machine')}</p>}
          {h.autoPermissionReason && <p class="muted">{h.autoPermissionReason}</p>}
          {h.path && <details class="svc-path"><summary>{tx('service.harnesses.install_location')}</summary><p class="mono muted">{h.path}</p></details>}
        </div>
        <div class="svc-seg">
          <h3 class="svc-seg-title">{tx('service.harnesses.defaults_for_this_harness')}</h3>
          <div class="svc-rows svc-trio">
            <Row label={tx('service.harnesses.run_mode')} id={'hm-' + hid}>
              <select id={'hm-' + hid} class="select" value={h.runMode?.toLowerCase()} onChange={(e) => save({ runMode: e.currentTarget.value })}>
                <option value="acp">{tx('service.harnesses.agent_client_protocol_acp')}</option>
                <option value="interactive">{tx('service.harnesses.interactive')}</option>
              </select>
            </Row>
            <Row label={tx('service.harnesses.default_model')} id={'hmodel-' + hid}>
              {h.models.length ? <select id={'hmodel-' + hid} class="select" value={h.defaultModel || ''} onChange={(e) => save({ defaultModel: e.currentTarget.value })}>
            <option value="">{tx('service.harnesses.harness_default')}</option>
            {h.models.map((m) => <option value={m}>{h.modelLabels?.[m] || m}</option>)}
          </select> : <span class="muted">{h.reason || tx('service.harnesses.this_harness_did_not_report_model')}</span>}
            </Row>
            <Row label={tx('service.harnesses.default_effort')} id={'heffort-' + hid}>
              {h.efforts.length ? <select id={'heffort-' + hid} class="select" value={h.defaultEffort || ''} onChange={(e) => save({ defaultEffort: e.currentTarget.value })}>
            <option value="">{tx('service.harnesses.harness_default')}</option>
            {h.efforts.map((e) => <option value={e}>{h.effortLabels?.[e] || e}</option>)}
          </select> : <span class="muted">{h.effortReason || tx('service.harnesses.this_harness_did_not_report_effort')}</span>}
            </Row>
          </div>
        </div>
        <div class="svc-seg">
          <h3 class="svc-seg-title">{tx('service.harnesses.accounts')}</h3>
          <div class="svc-subs">
            <div class="svc-sub-row svc-sub-head" aria-hidden="true">
              <div class="c-name">{tx('service.harnesses.account')}</div>
              <div>{tx('service.harnesses.status')}</div>
              <div>{tx('service.harnesses.5_hours')}</div>
              <div>{tx('service.harnesses.this_week')}</div>
              <div>{tx('service.harnesses.agents')}</div>
              <div>{tx('service.harnesses.model_for_new_agents')}</div>
              <div />
            </div>
            {list.map((x) => <SubRow key={x.id} s={s} x={x} now={now} />)}
            {list.length === 0 && <Empty title={tx('service.harnesses.no_name_account', { name: h.name })} />}
          </div>
        </div>
      </section>; })}
        </div>
      </fieldset>
      <p class="svc-foot-note">
        {tx('service.harnesses.sign_in_through_the_harness_s')}
      </p>
    </div>
  </div>;
}
// Old bookmarks keep opening the combined page.
export const Subscriptions = Harnesses;
/** What installing a harness returned. */
interface InstallResult { state: string; installation?: { installed?: boolean; version?: string }; output?: string; reason?: string }
function AddSubscription({ s, d }: DialogProps) {
  const harness: string = d.harness || Object.keys(HARNESSES)[0], h = HARNESSES[harness]!;
  const [name, setName] = useState(() => suggestSignInName(harness, s.subscriptions)), [home, setHome] = useState(''), [machine, setMachine] = useState('studio');
  const [recipe, setRecipe] = useState<HarnessRecipe | null | undefined>(live.on ? null : h.recipe), [result, setResult] = useState<InstallResult | null>(null), [step, setStep] = useState(h.installed ? 'account' : 'install');
  const [pending, setPending] = useState(false), [error, setError] = useState(''), [account, setAccount] = useState<Subscription | null>(null);
  const antigravity = harness === 'antigravity';
  const separateSupported = ['claude', 'codex'].includes(harness);
  const [folder, setFolder] = useState(harness === 'claude' || separateSupported && s.subscriptions.some(x => x.harness === harness && !x.home) ? 'separate' : 'existing');
  const terminal = signInUi.useSignIn();
  const close = () => { terminal.stop(); act.closeDialog(); };
  useEffect(() => { if (live.on && step === 'install') liveGit.harnessRecipe(harness).then(setRecipe).catch((e) => setError(errorText(e))); }, [harness]);
  const install = async () => { setPending(true); setError(''); try {
    if (live.on) setResult(await liveGit.installHarness(harness));
    else {
      const version = antigravity ? SUPPORTED.antigravity!.version : tx('service.add_subscription.sample_installation');
      const installation = { installed: true, version };
      update(() => {
        Object.assign(h, installation);
        const m = machineOf(s, machine);
        if (m?.status === 'online') { m.harnesses ||= {}; m.harnesses[harness] = version; }
      });
      setResult({ state: 'installed', installation, output: '' });
    }
  } catch (e) { setError(errorText(e)); } finally { setPending(false); } };
  const check = async () => { setPending(true); try { if (live.on) await liveGit.checkHarnesses(); if (h.installed || HARNESSES[harness]?.installed) { setStep('account'); setResult(null); } } finally { setPending(false); } };
  const dup = s.subscriptions.some((x) => x.id !== account?.id && x.harness === harness && (live.on || x.machine === machine) && x.name.toLowerCase() === name.trim().toLowerCase());
  const selectedMachine = machineOf(s, machine);
  const why = !live.on && selectedMachine?.status !== 'online' ? selectedMachine?.name ? tx('service.add_subscription.name_is_offline', { name: selectedMachine?.name }) : tx('service.add_subscription.this_machine_is_offline') : !live.on && !selectedMachine?.harnesses?.[harness] ? selectedMachine?.name ? tx('service.add_subscription.name_is_not_installed_on_name', { name: h.name, name_2: selectedMachine?.name }) : tx('service.add_subscription.name_is_not_installed_on_this', { name: h.name }) : !name.trim() ? tx('service.add_subscription.give_the_account_a_name') : dup ? tx('service.add_subscription.this_harness_already_has_an_account') : folder === 'advanced' && !home.startsWith('/') ? tx('service.add_subscription.use_an_absolute_login_folder') : '';
  const terminalWhy = why || (pending || terminal.pending ? tx('signins.saving') : terminal.running ? tx('signins.attempt_in_progress') : '');
  const submitWhy = why || (pending ? tx('signins.saving') : account ? tx('signins.account_added') : '');
  const add = async (run = false) => { if (why || step !== 'account' || pending) return; setPending(true); setError('');
    const scope = server.captureSession();
    const current = () => store.state === s && s.dialog === d && (scope?.isCurrent() ?? true);
    try {
      const added = account || await signInUi.addAccount(harness, name.trim(), folder, home.trim(), machine);
      if (!current()) return;
      setAccount(added);
      if (run) await terminal.start(added);
      else close();
    } catch (e) { if (current()) setError(errorText(e)); } finally { if (current()) setPending(false); } };
  return <Dialog title={tx('service.add_subscription.add_account_name', { name: h.name })} size={terminal.session || terminal.error || terminal.pending ? 'signin-wide' : ''} onClose={pending ? () => {} : close} onSubmit={step === 'account' ? () => add(false) : () => {}} foot={<>
      <button type="button" class="btn" disabled={pending} onClick={close}>{account ? tx('service.add_subscription.done') : tx('service.add_subscription.cancel')}</button>
      {step === 'install' ? result?.state === 'installed' ? <button type="button" class="btn primary" onClick={() => setStep('account')}>{tx('service.add_subscription.continue')}</button> : <>
        <button type="button" class="btn" disabled={pending} onClick={check}>{tx('service.add_subscription.check_again')}</button>
        <button type="button" class="btn primary" disabled={pending || !recipe?.automatic} onClick={install}>
          {pending ? tx('service.add_subscription.installing') : tx('service.add_subscription.install')}
        </button>
      </> : !terminal.session && !terminal.error && <>
        {submitWhy && <span id="as-submit-why">{submitWhy}</span>}
        <button type="submit" class="btn primary" disabled={!!submitWhy} aria-describedby={submitWhy ? 'as-submit-why' : undefined}>{tx('service.add_subscription.add_account')}</button>
      </>}
    </>}>
    {step === 'install' ? <>
      {antigravity ? <p>{tx('harness_catalog.install_harness.version')} <span class="num">{SUPPORTED.antigravity!.version}</span></p>
        : <p>{tx('service.add_subscription.name_must_be_installed_before_adding', { name: h.name })}</p>}
      {recipe && <>
        <CodeBox text={recipe.commands.join('\n')} label={tx('service.add_subscription.install_recipe')} />
        {recipe.packages.length > 0 && <p class="muted">{recipe.packages.join(', ')}</p>}
        <p><a class="link" href={recipe.source} target="_blank" rel="noreferrer">{tx('service.add_subscription.official_installation_documentation')}</a></p>
        {recipe.reason && <p>{recipe.reason}</p>}
      </>}
      {result && <>
        <p role="status" class={result.state === 'installed' ? 'success-text' : 'error-text'}>
          {result.state === 'installed' ? result.installation!.version ? tx('service.add_subscription.installed_version', { version: String(result.installation!.version) }) : tx('service.add_subscription.installed_version_not_reported') : result.reason}
        </p>
        {result.output && <CodeBox text={result.output} label={tx('service.add_subscription.install_output')} />}
      </>}
    </> : !terminal.session && !terminal.error && !terminal.pending && <>
        <div class="field">
          <label for="as-name">{tx('service.add_subscription.name')}</label>
          <input id="as-name" class="input" disabled={!!account} value={name} onInput={(e) => setName(e.currentTarget.value)} autofocus />
          {why && <span class="error">{why}</span>}
        </div>
        {!live.on && <div class="field">
        <label for="as-machine">{tx('service.add_subscription.machine')}</label>
        <select id="as-machine" class="select" value={machine} onChange={(e) => setMachine(e.currentTarget.value)}>
          {s.machines.map((x) => <option value={x.id} disabled={x.status !== 'online'}>{x.name}{x.status !== 'online' ? (" " + tx('service.add_subscription.offline')) : ''}</option>)}
        </select>
      </div>}
        {!antigravity && harness !== 'claude' && <fieldset class="signin-folders" disabled={!!account || pending}>
          <legend>{tx('service.add_subscription.login_folder')}</legend>
          <label>
            <input type="radio" name="as-folder" value="existing" checked={folder === 'existing'} onChange={() => setFolder('existing')} />
            {tx('service.add_subscription.use_my_existing_sign_in')}
          </label>
          <label>
            <input type="radio" name="as-folder" value="separate" disabled={!separateSupported} checked={folder === 'separate'} onChange={() => setFolder('separate')} />
            {tx('service.add_subscription.a_separate_sign_in')}
          </label>
          <details>
            <summary>{tx('service.add_subscription.advanced_login_folder')}</summary>
            <label>
              <input type="radio" name="as-folder" checked={folder === 'advanced'} onChange={() => setFolder('advanced')} />
              {tx('service.add_subscription.use_an_absolute_folder')}
            </label>
            <input id="as-home" aria-label={tx('service.add_subscription.absolute_login_folder')} class="input mono" value={home} onInput={(e) => { setFolder('advanced'); setHome(e.currentTarget.value); }} />
          </details>
        </fieldset>}
        {harness === 'claude' && <p>{tx('signins.claude_terminal_required')}</p>}
        <CodeBox text={h.signInCommand || h.recipe?.signInCommand || 'Use the harness’s own sign-in command.'} label={tx('service.add_subscription.sign_in_command')} />
        <button type="button" class="btn primary" disabled={!!terminalWhy} aria-describedby={terminalWhy ? 'as-terminal-why' : undefined} onClick={() => add(true)}>
          {tx(harness === 'claude' ? 'setup.agents.signin.terminal' : 'service.add_subscription.sign_in_here')}
        </button>
        {terminalWhy && <span id="as-terminal-why">{terminalWhy}</span>}
        {h.recipe?.signInSource && <p><a class="link" href={h.recipe.signInSource} target="_blank" rel="noreferrer">{tx('service.add_subscription.official_sign_in_documentation')}</a></p>}
      </>}
    <signInUi.LocalSignInPanel terminal={terminal} harness={harness} account={account?.name || name.trim()} retry={() => void add(true)} />
    {error && <p role="alert" class="error-text">{error}</p>}
  </Dialog>;
}
registerDialog('add-subscription', AddSubscription);

function HarnessSignIn({ s, d }: DialogProps) {
  const account = s.subscriptions.find((x) => x.id === d.account), h: Harness | undefined = HARNESSES[account?.harness as string];
  const antigravity = account?.harness === 'antigravity';
  const [check, setCheck] = useState<SignInCheck | null>(null), [error, setError] = useState(''), [pending, setPending] = useState(false);
  const terminal = signInUi.useSignIn();
  const inTerminal = !!(terminal.session || terminal.error || terminal.pending);
  const start = () => { if (account) void terminal.start(account); };
  const close = () => { terminal.stop(); act.closeDialog(); };
  const again = async () => { setPending(true); setError(''); try { setCheck(live.on ? await liveGit.checkAccount(account!.id) : { state: account!.signedIn ? 'local-credential' : 'signed-out', signInCommand: h!.recipe?.signInCommand }); } catch (e) { setError(errorText(e)); } finally { setPending(false); } };
  useEffect(() => { void again(); }, [d.account]);
  return <Dialog title={tx('service.harness_sign_in.sign_in_name', { name: account?.name || '' })} size={terminal.session || terminal.error || terminal.pending ? 'signin-wide' : ''} onClose={close} foot={<>
    <button type="button" class="btn" onClick={close}>{tx('service.harness_sign_in.done')}</button>
    {!inTerminal && <button type="button" class="btn" disabled={pending || terminal.running} onClick={again}>{tx('service.harness_sign_in.check_again')}</button>}
  </>}>
    {!inTerminal && <>
    <CodeBox text={check?.signInCommand || h?.signInCommand || h?.recipe?.signInCommand || ''} label={tx('service.harness_sign_in.sign_in_command')} />
    {!antigravity && <p class="hint">{(tx('service.harness_sign_in.login_folder') + " ")}{signInUi.folderLabel(account)}.</p>}
    <button type="button" class="btn primary" disabled={pending || terminal.pending || terminal.running || !account} onClick={start}>
      {tx('service.harness_sign_in.sign_in_here')}
    </button>
    {h?.recipe?.signInSource && <p><a class="link" href={h.recipe.signInSource} target="_blank" rel="noreferrer">{tx('service.harness_sign_in.official_sign_in_documentation')}</a></p>}
    {check && <p role="status">{signInUi.checkWords(check)}</p>}
    </>}
    {inTerminal && account && <signInUi.LocalSignInPanel terminal={terminal} harness={account.harness} account={account.name} retry={start} />}
    {error && !inTerminal && <p role="alert" class="error-text">{error}</p>}
  </Dialog>;
}
registerDialog('harness-signin', HarnessSignIn);

// ---- notifications ---------------------------------------------------------
const EVENTS: [string, string, string][] = [
  ['question', tx('service.events.question_from_an_agent'), tx('service.events.sent_when_a_question_needs_your')],
  ['approval', tx('service.events.approval_waiting'), tx('service.events.sent_when_permission_needs_your_approval')],
  ['merge', tx('service.events.merge_ready'), tx('service.events.a_project_is_done_and_reviewed')],
  ['failed', tx('service.events.agent_start_failure'), tx('service.events.a_sign_in_is_missing_or')],
  ['sprint', tx('service.events.sprint_finished'), tx('service.events.sprint_alerts_stay_here_until_you')],
];
const EXTRA_EVENTS: [string, string][] = [
  ['account', tx('service.extra_events.account_attention')],
  ['other', tx('service.extra_events.other_attention')],
  ['client.web-down', tx('service.extra_events.web_server_down')],
  ['board.post', tx('service.extra_events.board_post_awaiting_reply')],
  ['board.no-answer', tx('service.extra_events.unanswered_board_post')],
  ['roles.stall', tx('service.extra_events.stalled_agent')],
  ['roles.replace', tx('service.extra_events.worker_replacement')],
  ['roles.runaway', tx('service.extra_events.overdue_work')],
  ['roles.rule-first-use', tx('service.extra_events.first_use_of_a_permission_rule')],
];
const NOTE_KIND: Record<string, string> = { ...KIND_LABEL, sprint: tx('service.note_kind.sprint_done'), test: tx('service.notifications.test') };
const DELIVERY: Record<string, [string, string]> = { sent: [tx('service.notifications.sent'), 'muted'], off: [tx('service.delivery.off_not_sent'), 'faint'], failed: [tx('service.notifications.failed'), 'error-text'], quiet: [tx('service.delivery.quiet_held_until_quiet_hours_end'), 'muted'], muted: [tx('service.delivery.muted_not_sent_turned_off'), 'faint'] };
function sendTest(name = "ntfy") { if (live.on) return liveGit.sendTest(name);
  if (name === "email") { act.toast(tx('service.send_test.sample_email_accepted_no_email_was')); return; }
  const s = store.state; const server = s.settings.ntfyServer;
  const ok = /\./.test(server) && !/localhost/.test(server);
  update((st) => { st.notifications.unshift({ id: uid('n'), ts: Date.now(), kind: 'test', title: 'Test notification from LGTM Studio', read: true, delivery: ok ? 'sent' : 'failed', error: ok ? null : `Could not reach ${server}` }); });
  act.toast(ok ? tx('service.send_test.test_sent_to_ntfy_topic', { ntfy_topic: s.settings.ntfyTopic }) : tx('service.send_test.could_not_reach_server', { server }), ok ? 'ok' : 'error');
}
function NtfyForm({ s }: ScreenProps) {
  const set = s.settings; const on = !!set.ntfyServer;
  const [f, setF] = useState({ server: set.ntfyServer, topic: set.ntfyTopic, token: '' }); const [show, setShow] = useState(false);
  const dirty = f.server !== set.ntfyServer || f.topic !== set.ntfyTopic || !!f.token;
  const bad = f.server.trim() && !/^https?:\/\/\S+$/.test(f.server.trim()) ? tx('service.ntfy_form.start_the_address_with_https') : null;
  const badTopic = f.topic && !/^[\w-]+$/.test(f.topic) ? tx('service.ntfy_form.a_topic_has_letters_digits_hyphens') : null;
  const can = f.server.trim() && f.topic.trim() && !bad && !badTopic && dirty;
  const save = async () => { if (!can) return; if (live.on) { const token = f.token; setF({ ...f, token: '' }); await liveGit.saveCarrier({ ...f, token }); return; } setS({ ntfyServer: f.server.trim(), ntfyTopic: f.topic.trim(), ntfyToken: '', tokenSet: !!f.token || set.tokenSet, ntfyEnabled: true }); setF({ ...f, token: '' }); act.toast(tx('service.ntfy_form.notifications_are_on')); };
  const off = () => act.confirm({ title: tx('service.ntfy_form.turn_off_notifications'), body: tx('service.ntfy_form.the_server_topic_and_token_are'), action: tx('service.ntfy_form.turn_off'), onConfirm: () => { if (live.on) return liveGit.saveCarrier({ server: '', topic: '', token: '' }); setS({ ntfyServer: '', ntfyTopic: '', ntfyToken: '' }); setF({ server: '', topic: '', token: '' }); } });
  const fld = (k: string) => (e: Field) => setF({ ...f, [k]: e.currentTarget.value });
  return <form class="svc-form" aria-label={tx('service.ntfy_form.ntfy_delivery')} onSubmit={(e) => { e.preventDefault(); save(); }}>
    {on && <Row label={tx('service.ntfy_form.ntfy_delivery')}>
      <Switch on={set.ntfyEnabled !== false} label={tx('service.ntfy_form.ntfy_enabled')} onChange={(enabled) => live.on ? liveGit.carrierEnabled('ntfy', enabled) : setS({ ntfyEnabled: enabled })} />
    </Row>}
    <div class="field">
      <label for="nt-server">{tx('service.ntfy_form.ntfy_server')}</label>
      <input id="nt-server" class="input mono" value={f.server} onInput={fld('server')} placeholder="https://ntfy.example.com" spellcheck={'false' as unknown as boolean} autocapitalize="off" />
      {bad && <span class="error">{bad}</span>}
    </div>
    <div class="field">
      <label for="nt-topic">{tx('service.ntfy_form.topic')}</label>
      <input id="nt-topic" class="input mono" value={f.topic} onInput={fld('topic')} placeholder={tx('service.ntfy_form.lgtm_alerts')} spellcheck={'false' as unknown as boolean} autocapitalize="off" />
      {badTopic ? <span class="error">{badTopic}</span> : <span class="hint">
        {tx('service.ntfy_form.subscribe_to_the_same_topic_in')}
      </span>}
    </div>
    <div class="field">
      <label for="nt-token">{tx('service.ntfy_form.access_token_optional', { span: (children) => <span class="faint" style="font-weight:var(--weight-body)">{children}</span> })}</label>
      <span class="row">
        <input id="nt-token" class="input mono grow" type={(show ? 'text' : 'password') as 'text'} value={f.token} onInput={fld('token')} placeholder={set.tokenSet ? tx('service.ntfy_form.token_is_set_enter_a_replacement') : tx('service.ntfy_form.tk')} autocomplete="off" spellcheck={'false' as unknown as boolean} />
        <button type="button" class="btn icon" aria-label={show ? tx('service.ntfy_form.hide_the_token') : tx('service.ntfy_form.show_the_token')} aria-pressed={show} onClick={() => setShow(!show)}>
          <Icon name={show ? 'eye-off' : 'eye'} size={14} />
        </button>
      </span>
    </div>
    <div class="row" style="flex-wrap:wrap">
      <button type="submit" class="btn primary" disabled={!can || (live.on && liveGit.busy('notifications'))}>
        {live.on && liveGit.busy('notifications') ? tx('service.ntfy_form.saving') : on ? tx('service.ntfy_form.save_changes') : tx('service.ntfy_form.turn_on')}
      </button>
      <button type="button" class="btn" disabled={!on || dirty || ((!set.tokenSet || set.ntfyEnabled === false || (live.on && liveGit.busy('notifications'))))} data-tip={!on ? tx('service.ntfy_form.turn_notifications_on_first') : dirty ? tx('service.ntfy_form.save_your_changes_first') : null!} onClick={() => sendTest('ntfy')}>
        <Icon name="send" size={13} />
        {tx('service.ntfy_form.send_a_test')}
      </button>
      <span class="grow" />
      {set.tokenSet && <button type="button" class="btn ghost" onClick={() => live.on ? liveGit.clearToken() : setS({ tokenSet: false })}>
        {tx('service.ntfy_form.clear_token')}
      </button>}
      {on && <button type="button" class="btn ghost" onClick={off}>{tx('service.ntfy_form.turn_off')}</button>}
    </div>
  </form>;
}
function EmailForm({ s }: ScreenProps) {
  const saved: Settings['email'] = s.settings.email || {};
  const values = { host: saved.host || '', port: saved.port || 465, security: saved.security || 'tls', username: saved.username || '', from: saved.from || '', to: saved.to || '' };
  const [f, setF] = useState({ ...values, secret: '' });
  const dirty = (Object.keys(values) as (keyof typeof values)[]).some((k) => String(f[k]) !== String(values[k])) || !!f.secret;
  const credentialChanged = !!saved.host && (['host', 'port', 'security', 'username'] as const).some((k) => String(f[k]).trim() !== String(values[k]));
  const passwordRequired = !saved.tokenSet || credentialChanged;
  const can = (['host', 'username', 'from', 'to'] as const).every((k) => f[k].trim()) && Number(f.port) > 0 && Number(f.port) <= 65535 && (dirty || !saved.host) && (!passwordRequired || !!f.secret);
  const fld = (k: string) => (e: Field) => setF({ ...f, [k]: e.currentTarget.value });
  const save = async () => {
    if (!can) return;
    const form = { ...f }; setF({ ...f, secret: '' });
    if (live.on) return liveGit.saveEmail(form);
    setS({ email: { ...values, ...form, port: Number(form.port), secret: undefined, tokenSet: !!form.secret || saved.tokenSet, enabled: saved.host ? saved.enabled : true } });
    act.toast(tx('service.email_form.email_settings_saved'));
  };
  const enabled = (v: boolean) => live.on ? liveGit.carrierEnabled('email', v) : setS({ email: { ...saved, enabled: v } });
  const clear = () => live.on ? liveGit.clearEmailSecret() : setS({ email: { ...saved, tokenSet: false, enabled: false } });
  const remove = () => act.confirm({ title: tx('service.email_form.remove_email_settings'), body: tx('service.email_form.the_mail_server_settings_and_stored'), action: tx('service.email_form.remove_email'), onConfirm: () => live.on ? liveGit.removeEmail() : setS({ email: {} as Settings['email'] }) });
  return <form class="svc-form" aria-label={tx('service.email_form.email_delivery')} onSubmit={(e) => { e.preventDefault(); save(); }}>
    {saved.host && <Row label={tx('service.email_form.email_delivery')}><Switch on={saved.enabled} label={tx('service.email_form.email_enabled')} onChange={enabled} /></Row>}
    <div class="field">
      <label for="em-host">{tx('service.email_form.smtp_host')}</label>
      <input id="em-host" class="input mono" value={f.host} onInput={fld('host')} placeholder={tx('service.email_form.smtp_example_com')} autocomplete="off" spellcheck={'false' as unknown as boolean} />
    </div>
    <div class="field">
      <label for="em-port">{tx('service.email_form.smtp_port')}</label>
      <input id="em-port" class="input mono" type="number" min="1" max="65535" value={f.port} onInput={fld('port')} />
    </div>
    <div class="field">
      <label for="em-security">{tx('service.email_form.connection_security')}</label>
      <select id="em-security" class="input" value={f.security} onChange={fld('security')}>
        <option value="tls">{tx('service.email_form.tls_from_connection_usually_465')}</option>
        <option value="starttls">{tx('service.email_form.require_starttls_usually_587')}</option>
        <option value="plain">{tx('service.email_form.plain_connection_on_127_0_1')}</option>
      </select>
    </div>
    <div class="field">
      <label for="em-username">{tx('service.email_form.mail_user_name')}</label>
      <input id="em-username" class="input" value={f.username} onInput={fld('username')} autocomplete="off" spellcheck={'false' as unknown as boolean} />
    </div>
    <div class="field">
      <label for="em-secret">{tx('service.email_form.password_or_app_key')}</label>
      <input id="em-secret" class="input mono" type="password" required={passwordRequired} value={f.secret} onInput={fld('secret')} placeholder={saved.tokenSet ? tx('service.email_form.password_is_set_enter_a_replacement') : tx('service.email_form.enter_a_password_or_app_key')} autocomplete="new-password" spellcheck={'false' as unknown as boolean} />
      <span class="hint">
        {credentialChanged && saved.tokenSet ? tx('service.email_form.changing_the_mail_server_or_user') : tx('service.email_form.a_stored_password_is_never_shown')}
      </span>
    </div>
    <div class="field">
      <label for="em-from">{tx('service.email_form.sender_address')}</label>
      <input id="em-from" class="input" type="email" value={f.from} onInput={fld('from')} autocomplete="off" />
    </div>
    <div class="field">
      <label for="em-to">{tx('service.email_form.recipient_address')}</label>
      <input id="em-to" class="input" type="email" value={f.to} onInput={fld('to')} autocomplete="off" />
    </div>
    <div class="row" style="flex-wrap:wrap">
      <button type="submit" class="btn primary" disabled={!can}>{tx('service.email_form.save_email')}</button>
      <button type="button" class="btn" disabled={!saved.enabled || !saved.tokenSet || dirty} onClick={() => sendTest('email')}>
        <Icon name="send" size={13} />
        {tx('service.email_form.send_a_test')}
      </button>
      {saved.tokenSet && <button type="button" class="btn ghost" onClick={clear}>{tx('service.email_form.clear_password')}</button>}
      {saved.host && <button type="button" class="btn ghost" onClick={remove}>{tx('service.email_form.remove_email')}</button>}
    </div>
  </form>;
}
function QuietForm({ s }: ScreenProps) {
  const saved = s.settings.quiet;
  const [f, setF] = useState({ ...saved });
  const dirty = (['on', 'from', 'to', 'timeZone', 'failed'] as const).some((k) => f[k] !== saved[k]);
  const patch = (p: Partial<Settings['quiet']>) => setF({ ...f, ...p });
  const save = () => live.on ? liveGit.saveQuiet(f) : setS({ quiet: { ...f } });
  return <form class="svc-form" aria-label={tx('service.quiet_form.quiet_hours')} onSubmit={(e) => { e.preventDefault(); save(); }}>
    <Row label={tx('service.quiet_form.hold_alerts_at_night')} hint={tx('service.quiet_form.open_alerts_are_sent_when_quiet')}>
      <Switch on={f.on} label={tx('service.quiet_form.quiet_hours')} onChange={(on) => patch({ on })} />
    </Row>
    <div class="field">
      <label for="q-from">{tx('service.quiet_form.from')}</label>
      <input id="q-from" class="input" type="time" value={f.from} onInput={(e) => patch({ from: e.currentTarget.value })} />
    </div>
    <div class="field">
      <label for="q-to">{tx('service.quiet_form.quiet_hours_end')}</label>
      <input id="q-to" class="input" type="time" value={f.to} onInput={(e) => patch({ to: e.currentTarget.value })} />
    </div>
    <div class="field">
      <label for="q-zone">{tx('service.quiet_form.time_zone')}</label>
      <input id="q-zone" class="input" value={f.timeZone || ''} onInput={(e) => patch({ timeZone: e.currentTarget.value })} placeholder={tx('service.quiet_form.america_chicago')} spellcheck={'false' as unknown as boolean} />
    </div>
    <Row label={tx('service.quiet_form.let_urgent_alerts_through')} hint={tx('service.quiet_form.agent_failures_account_problems_and_a')}>
      <Switch on={f.failed} label={tx('service.quiet_form.let_urgent_alerts_through')} onChange={(failed) => patch({ failed })} />
    </Row>
    <button type="submit" class="btn primary" disabled={!dirty || !f.from || !f.to || !f.timeZone}>{tx('service.quiet_form.save_quiet_hours')}</button>
  </form>;
}

export function Notifications({ s }: ScreenProps) {
  if (s.server.repositoryMode && notify.notificationsOffered()) return <ServerNotifications s={s} />;
  if (s.server.repositoryMode) return <div class="view-body">
    <div class="page">
      <div class="page-head"><h1 class="page-title">{tx('service.notifications.notifications')}</h1></div>
      <Empty title={tx('service.notifications.no_notifications')} icon="bell" />
    </div>
  </div>;
  return <NotificationSettings s={s} />;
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
    <div class="page">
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

function NotificationSettings({ s }: ScreenProps) {
  useEffect(() => liveGit.openScreen('notifications'), []);
  const now = useNow(); const set = s.settings; const on = (!!set.ntfyServer && set.ntfyEnabled !== false) || !!set.email?.enabled;
  const list = s.notifications; const unread = list.filter((n) => !n.read).length; const failed = list.filter((n) => n.delivery === 'failed').length;
  const [showAll, setShowAll] = useState(false); const shown = showAll ? list : list.slice(0, 12);
  const open = (n: Notification) => { if (live.on) { const r = n.request && byId(s.requests, n.request); if (r) go(routeForRequest(s, r)); else if (n.to) go(n.to); return; } update(() => { n.read = true; }); const r = n.request && byId(s.requests, n.request); if (r) go(routeForRequest(s, r)); else if (n.to) go(n.to); };
  const retry = (n: Notification) => { if (live.on) return liveGit.retryAlert(n); act.toast(tx('service.notification_settings.sending_again')); act.sampleLater(() => { const ok = /\./.test(set.ntfyServer) && !/localhost/.test(set.ntfyServer); update(() => { n.delivery = ok ? 'sent' : 'failed'; }); act.toast(ok ? tx('service.notification_settings.sent_to_phone') : n.error, ok ? 'ok' : 'error'); }, 700); };
  const setOn = (k: string, v: boolean) => live.on ? liveGit.notifyKind(k, v) : setS({ notifyOn: { ...set.notifyOn, [k]: v } });
  let lastDay: string | null = null;
  return <div class="view-body">
    <div class="page">
      <div class="page-head">
        <h1 class="page-title">{tx('service.notification_settings.notifications')}</h1>
        <span class="sub row" style="gap:6px">
          <i class={cx('dot', on ? (failed ? 'failed' : 'working') : 'idle')} />
          {on ? (set.ntfyServer && set.ntfyEnabled !== false ? <>{set.email?.enabled ? tx('service.notification_settings.sending_to_ntfy_topic_and_email', { ntfy_topic: <span class="mono">{set.ntfyTopic}</span> }) : tx('service.notification_settings.sending_to_ntfy_topic', { ntfy_topic: <span class="mono">{set.ntfyTopic}</span> })}</> : tx('service.notification_settings.sending_by_email')) : tx('service.notification_settings.not_set_up')}
        </span>
        <Saved s={s} />
      </div>
      <fieldset class="svc-split" disabled={live.on && liveGit.busy('notifications')} aria-busy={live.on && liveGit.busy('notifications')} style="border:0;padding:0;margin:0;min-width:0">
        <div class="svc-side">
          <Section title={tx('service.notification_settings.ntfy')} sub={tx('service.notification_settings.send_alerts_to_your_ntfy_topic')}>
            {!on && s.phoneOffer === 'open' && <div class="callout info" style="align-items:center;margin-bottom:var(--space-3)">
            <Icon name="smartphone" size={15} />
            <span class="grow">
              {tx('service.notification_settings.alerts_reach_your_phone_when_an')}
            </span>
            <button type="button" class="icon-btn sm" aria-label={tx('service.notification_settings.dismiss')} onClick={act.declinePhoneOffer}>
              <Icon name="x" size={13} />
            </button>
          </div>}
            {(!live.on || s.settings.notifyOn && Object.keys(s.settings.notifyOn).length > 0) && <NtfyForm key={live.on ? set.ntfyServer + set.ntfyTopic : 'mock'} s={s} />}
          </Section>
          <Section title={tx('service.notification_settings.email')} sub={tx('service.notification_settings.send_through_your_own_mail_server')}>
            {(!live.on || Object.keys(set.notifyOn || {}).length > 0) && <EmailForm key={JSON.stringify(set.email || {})} s={s} />}
          </Section>
          <Section title={tx('service.notification_settings.events')}>
            <div class={cx('svc-rows', !on && 'svc-off')}>
              {(live.on ? Object.keys(set.notifyOn).map((k) => [k, [...EVENTS, ...EXTRA_EVENTS].find((x) => x[0] === k)?.[1] || tx('service.notification_settings.attention_needed'), EVENTS.find((x) => x[0] === k)?.[2] || '']) : EVENTS).map(([k, label, hint]) => <Row key={k} label={label} hint={hint}><Switch on={set.notifyOn[k]} label={label} onChange={(v) => setOn(k, v)} /></Row>)}
            </div>
          </Section>
          <Section title={tx('service.notification_settings.quiet_hours')}>
            {(!live.on || Object.keys(set.notifyOn || {}).length > 0) && <QuietForm key={JSON.stringify(set.quiet)} s={s} />}
          </Section>
        </div>
        <div class="svc-main" data-main>
          <Section title={tx('service.notification_settings.recent_notifications')} sub={unread ? live.on ? tx('service.notification_settings.unread_open', { unread }) : tx('service.notification_settings.unread', { unread }) : live.on ? tx('service.notification_settings.all_cleared') : tx('service.notification_settings.all_read')} action={<button type="button" class="btn sm ghost" disabled={!unread} onClick={() => live.on ? liveGit.dismissAlerts() : update((st) => { for (const n of st.notifications) n.read = true; })}>
            <Icon name="check" size={13} />
            {live.on ? tx('service.notification_settings.dismiss_all') : tx('service.notification_settings.mark_all_read')}
          </button>}>
            {list.length === 0 && <Empty title={tx('service.notification_settings.no_notifications')} icon="bell" />}
            <ul class="svc-notes">
              {shown.map((n) => { const d = dayLabel(n.ts, now); const head = d !== lastDay ? <li class="svc-day" key={'d' + n.id}>{d}</li> : null; lastDay = d;
            const a = n.agent && agentOf(s, n.agent); const p = n.project && projectOf(s, n.project); const r = n.request && byId(s.requests, n.request);
            const del = n.delivery === 'off' && on ? (set.notifyOn[n.kind] === false ? 'muted' : 'off') : n.delivery; const [dw, dc] = DELIVERY[del] || DELIVERY.off;
            const clickable = !!(r || n.to);
            return <>
              {head}
              <li key={n.id} class={cx('svc-note', !n.read && 'unread', n.kind === 'failed' && 'failed')}>
                <i class="pip" aria-label={n.read ? null! : live.on ? tx('service.notification_settings.open') : tx('service.notification_settings.unread_2')} />
                <span class={cx('kind', n.kind === 'failed' ? 'failed' : r && r.status === 'open' ? n.kind : 'closed')}>
                  {NOTE_KIND[n.kind] || n.kind}
                </span>
                {clickable ? <a class="title truncate" href={href(r ? routeForRequest(s, r) : n.to!)} onClick={(e) => { e.preventDefault(); open(n); }}>
                {n.title}
              </a> : <span class="title truncate">{n.title}</span>}
                <span class="from muted truncate">
                  {a ? a.name : tx('service.notification_settings.lgtm_studio')}
                  {p ? ' · ' + p.name : ''}
                  {r && r.status !== 'open' ? ' · ' + r.answer : n.answer ? ' · ' + n.answer : ''}
                </span>
                <span class={cx('del', dc)} title={n.deliveries?.length ? n.deliveries.map((d) => tx('service.notifications.delivery_result', { carrier: d.carrier, status: d.status === 'delivered' ? tx('service.notifications.sent') : d.reason })).join(' · ') : n.error || (del === 'off' ? tx('service.notification_settings.notifications_were_not_set_up') : null!)}>
                  {del === 'failed' ? <Icon name="circle-alert" size={13} /> : del === 'sent' ? <Icon name="check" size={13} /> : null}
                  {dw}
                  {del === 'failed' && <button type="button" class="link" onClick={() => retry(n)}>{tx('service.notification_settings.retry')}</button>}
                </span>
                <time class="muted">{now - n.ts < DAY ? clock(n.ts) : tx('service.notification_settings.ago', { ago: ago(n.ts, now) })}</time>
              </li>
            </>; })}
            </ul>
            {list.length > 12 && <button type="button" class="btn sm ghost" style="margin-top:6px" onClick={() => setShowAll(!showAll)}>
            {showAll ? tx('service.notification_settings.show_fewer') : tx('service.notification_settings.show_all_list', { list: list.length })}
          </button>}
          </Section>
        </div>
      </fieldset>
    </div>
  </div>;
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
// part 9, sprint I. The folder is empty, absolute, or relative to the home folder of a client.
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
// The models that the machines describe, by harness, for the model of Git messages. A model that two machines describe
// is listed once, with the efforts of its latest description.
function describedModels(): { harness: string; signedIn: boolean; models: { id: string; label: string; efforts: { id: string; label: string }[] }[] }[] {
  const scope = server.captureSession();
  const byHarness = new Map<string, { harness: string; signedIn: boolean; models: Map<string, { id: string; label: string; efforts: { id: string; label: string }[] }> }>();
  for (const choice of (scope && currentChoices(scope)) || []) {
    if (choice.result.case !== 'description') continue;
    const d = choice.result.value;
    const entry = byHarness.get(choice.harness) ?? { harness: choice.harness, signedIn: false, models: new Map() };
    entry.signedIn ||= choiceSignedIn(choice);
    for (const m of d.models) entry.models.set(m.id, { id: m.id, label: m.label || m.id, efforts: m.efforts.map((e) => ({ id: e.id, label: e.label || e.id })) });
    byHarness.set(choice.harness, entry);
  }
  return [...byHarness.values()].map((x) => ({ ...x, models: [...x.models.values()] }));
}
function GitMessageExample() {
  return <Row label={tx('service.git_messages.example')} top>
    <pre class="code svc-example">{act.commitMessage(['packages/web/src/shell/Sidebar.tsx', 'packages/web/src/shell/NavRail.tsx'])}</pre>
  </Row>;
}
const gitModelKey = (harness: string, model: string) => harness + '\n' + model;
function ServerGitMessages(_: ScreenProps) {
  const { record, saving, save } = useServiceSettings();
  const chosen = record?.settings.gitMessages;
  const groups = describedModels();
  const value = chosen ? gitModelKey(chosen.harness, chosen.modelId) : '';
  const offered = groups.find((g) => g.harness === chosen?.harness)?.models.find((m) => m.id === chosen?.modelId);
  const choose = (v: string) => {
    const [harness = '', modelId = ''] = v.split('\n');
    void save((n) => { n.gitMessages = harness && modelId ? create(GitMessagesModelSchema, { harness, modelId }) : undefined; });
  };
  const chooseEffort = (effortId: string) => {
    if (!chosen) return;
    void save((n) => { n.gitMessages = create(GitMessagesModelSchema, { harness: chosen.harness, modelId: chosen.modelId, ...(effortId && { effortId }) }); });
  };
  return <fieldset disabled={!record || saving} aria-busy={!record || saving} style={settingsFieldset}>
    <div class="svc-rows">
      <Row label={tx('service.git_messages.model')} id="gm-model" hint={tx('service.git_messages.writes_commit_messages_from_the_staged')}>
        <select id="gm-model" class="select" style="width:240px" value={value} onChange={(e) => { const v = e.currentTarget.value; e.currentTarget.value = value; if (v !== value) choose(v); }}>
          <option value="">{tx('settings.git.not_chosen')}</option>
          {chosen && !offered && <option value={value} disabled>{chosen.modelId}</option>}
          {groups.map((g) => <optgroup key={g.harness} label={g.signedIn ? harnessName(g.harness) : tx('settings.git.signed_out', { harness: harnessName(g.harness) })}>
            {g.models.map((m) => <option key={m.id} value={gitModelKey(g.harness, m.id)} disabled={!g.signedIn}>{m.label}</option>)}
          </optgroup>)}
        </select>
      </Row>
      {chosen && (offered?.efforts.length ?? 0) > 0 && <Row label={tx('service.harness_defaults.effort')} id="gm-effort">
        <select id="gm-effort" class="select" style="width:240px" value={chosen.effortId ?? ''} onChange={(e) => { const v = e.currentTarget.value; e.currentTarget.value = chosen.effortId ?? ''; chooseEffort(v); }}>
          <option value="">{tx('settings.git.default_effort')}</option>
          {offered!.efforts.map((x) => <option key={x.id} value={x.id}>{x.label}</option>)}
        </select>
      </Row>}
      <Row label={tx('service.git_messages.runs_on')}><span>{chosen ? harnessName(chosen.harness) : ''}</span></Row>
      <Row label={tx('service.git_messages.commit_message')}>
        <span class="row" style="gap:6px">
          <span class="badge outline">{tx('service.git_messages.one_line')}</span>
          <span class="badge outline">{tx('service.git_messages.no_attribution')}</span>
        </span>
      </Row>
      <Row label={tx('service.git_messages.pull_request_title')} id="gm-limit">
        <span class="row" style="gap:6px"><span class="num">{act.PR_TITLE_LIMIT}</span><span class="muted">{tx('service.git_messages.characters_at_most')}</span></span>
      </Row>
      <GitMessageExample />
    </div>
  </fieldset>;
}
// Connections on a server: whose account pushes and opens pull requests, the bot or the owner.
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
    <Row label={tx('settings.about.database')}>
      <span class="row" style="gap:6px">{status && <><i class={cx('dot', status.databaseOk ? 'working' : 'failed')} />{status.databaseOk ? tx('settings.about.database_answers') : tx('service.about.not_answering')}</>}</span>
    </Row>
    <Row label={tx('settings.about.vault')}>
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
const SETTINGS_SECTIONS: Record<string, ComponentType<ScreenProps>> = { remote: ServerRemote, git: ServerGitMessages, about: ServerAbout };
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
      onInput={(e) => setDraft(e.currentTarget.value)} onChange={(e) => commit(e.currentTarget.value)} />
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
      <Row label={tx('service.stall_watch.wake_it_once_first')} hint={tx('service.stall_watch.a_stuck_agent_gets_one_wake')}>
        <Switch on={w.wakeOnce} label={tx('service.stall_watch.wake_it_once_first')} disabled={disabled} onChange={(v) => set({ wakeOnce: v })} />
      </Row>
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
function HarnessDefaults({ s }: ScreenProps) {
  const set = s.settings; const h = HARNESSES[set.defaultHarness] || { models: [], efforts: [] };
  return <div class="svc-rows">
    <Row label={tx('service.harness_defaults.harness')} hint={tx('service.harness_defaults.the_program_a_new_agent_runs')}>
      <Seg label={tx('service.harness_defaults.harness')} value={set.defaultHarness} onChange={(v) => setS({ defaultHarness: v, defaultModel: live.on ? undefined : HARNESSES[v]!.models[HARNESSES[v]!.models.length > 2 ? 2 : 0], defaultEffort: 'Medium' })} options={Object.entries(HARNESSES).map(([id, x]) => ({ id, label: x.name }))} />
    </Row>
    <Row label={tx('service.harness_defaults.model')} id="df-model" hint={live.on ? tx('service.harness_defaults.defaults_for_new_project_leads') : tx('service.harness_defaults.leads_start_one_step_above_this')}>
      <select id="df-model" class="select" style="width:200px" value={set.defaultModel} onChange={(e) => setS({ defaultModel: e.currentTarget.value })}>
        {live.on && !set.defaultModel && <option value="" />}
        {h.models.map((m: string) => <option value={m}>{m}</option>)}
      </select>
    </Row>
    <Row label={tx('service.harness_defaults.effort')}>
      <Seg label={tx('service.harness_defaults.effort')} value={set.defaultEffort} onChange={(v) => setS({ defaultEffort: v })} options={h.efforts.map((e: string) => ({ id: e, label: e }))} />
    </Row>
  </div>;
}
function Defaults({ s }: ScreenProps) {
  const set = s.settings;
  const workspaceEditing = useRef(false), [workspaceDraft, setWorkspaceDraft] = useState('');
  return <div class="svc-rows">
    <Row label={tx('service.defaults.where_is_your_workspace')} id="df-workspace" hint={tx('service.defaults.lgtm_studio_s_git_commands_work')}>
      <input id="df-workspace" class="input mono" value={workspaceEditing.current ? workspaceDraft : set.workspaceFolder}
        onFocus={() => { workspaceEditing.current = true; setWorkspaceDraft(set.workspaceFolder || ''); }}
        onInput={(e) => setWorkspaceDraft(e.currentTarget.value)}
        onBlur={() => { workspaceEditing.current = false; setWorkspaceDraft(''); }}
        onChange={(e) => { workspaceEditing.current = false; setWorkspaceDraft(''); setS({ workspaceFolder: e.currentTarget.value.trim() }); }} />
    </Row>
    <Row label={tx('service.defaults.permission')} hint={tx('service.defaults.what_a_new_agent_may_do')} top>
      <PermissionPicker name="df-perm" value={set.defaultPermission} onChange={(v) => setS({ defaultPermission: v })} />
    </Row>
    <Row label={tx('service.defaults.need_to_know_messages')} hint={tx('service.defaults.new_teams_keep_direct_messages_private')}>
      <Switch on={set.needToKnow} label={tx('service.defaults.need_to_know_messages')} onChange={(v) => setS({ needToKnow: v })} />
    </Row>
    <Row label={tx('service.defaults.remove_agent_credits_when_merging')} hint={tx('service.defaults.strips_the_co_author_lines_agents')}>
      <Switch on={set.removeCredits} label={tx('service.defaults.remove_agent_credits_when_merging')} onChange={(v) => setS({ removeCredits: v })} />
    </Row>
  </div>;
}
function Remote({ s }: ScreenProps) {
  const set = s.settings;
  const sampleListener = s.server.sample && settings.settingsOffered() ? settings.serviceSettings() : undefined;
  // Only fields edited here override refreshed store values.
  const [edits, setEdits] = useState<Partial<Settings>>({});
  const f = { webEnabled: set.webEnabled, port: set.port, checkIn: set.checkIn, proxyMode: set.proxyMode, publicAddress: set.publicAddress, ...edits };
  const pending = (draft: Partial<Settings>) => Object.fromEntries(Object.entries(draft).filter(([key, value]) => value !== set[key])) as Partial<Settings>;
  const setF = (patch: Partial<Settings>) => setEdits((draft) => pending({ ...draft, ...patch }));
  useEffect(() => setEdits((draft) => pending(draft)), [set.webEnabled, set.port, set.checkIn, set.proxyMode, set.publicAddress]);
  const dirty = (Object.keys(f) as (keyof typeof f)[]).some((k) => f[k] !== set[k]);
  const bad = f.proxyMode && !/^https?:\/\/\S+\.\S+/.test(f.publicAddress.trim()) ? (f.publicAddress.trim() ? tx('service.remote.the_public_address_must_start_with') : tx('service.remote.give_the_address_your_proxy_serves')) : null;
  const badPort = !(f.port >= (live.on ? 1 : 1024) && f.port <= 65535) ? tx('service.remote.use_a_port_from_1024_to') : null;
  const save = () => { if (bad || badPort || !dirty) return; if (live.on) return setS({ ...f, publicAddress: f.publicAddress.trim() }); const portChanged = f.port !== set.port; setS({ ...f, publicAddress: f.publicAddress.trim() }); act.toast(portChanged ? tx('service.remote.saved_the_new_port_applies_at') : tx('service.remote.saved_web_connections_were_closed_and')); };
  const master = s.machines.find((m) => m.role === 'master');
  const fwd = live.on ? '' : `ssh -L ${f.port}:127.0.0.1:${f.port} ${master?.name.toLowerCase()}`;
  return <form onSubmit={(e) => { e.preventDefault(); save(); }}>
    <div class="svc-rows">
      <Row label={tx('service.remote.project_terminal')} hint={tx('service.remote.turning_it_on_lets_signed_in')}>
        <Switch on={set.terminalEnabled === true} label={tx('service.remote.project_terminal')} onChange={(value) => setS({ terminalEnabled: value })} />
      </Row>
      <Row label={tx('service.remote.web_page')} hint={tx('service.remote.turn_it_off_to_use_lgtm')}>
        <Switch on={f.webEnabled} label={tx('service.remote.web_page')} onChange={(v) => setF({ webEnabled: v })} />
      </Row>
      <Row label={tx(sampleListener ? 'service.remote.port' : 'service.remote.listens_on')}
        hint={sampleListener ? undefined : tx('service.remote.this_computer_only_the_service_never')}>
        <span class="row" style="gap:6px">
          <span class="svc-fixed mono">http://127.0.0.1:</span>
          <input class="input num-field mono" type="number" aria-label={tx('service.remote.port')} value={f.port} onInput={(e) => setF({ port: +e.currentTarget.value })} />
        </span>
        {badPort && <span class="svc-err">{badPort}</span>}
      </Row>
      <Row label={tx('service.remote.check_in')} id="ra-check" hint={tx('service.remote.how_often_the_page_asks_the')}>
        <span class="row" style="gap:6px">
          <input id="ra-check" class="input num-field" type="number" min="5" max="120" value={f.checkIn} onInput={(e) => setF({ checkIn: +e.currentTarget.value })} />
          <span class="muted">{tx('service.remote.seconds')}</span>
        </span>
      </Row>
      <Row label={tx('service.remote.behind_your_https_proxy')} hint={tx('service.remote.turn_on_when_a_proxy_such')}>
        <Switch on={f.proxyMode} label={tx('service.remote.behind_your_https_proxy')} onChange={(v) => setF({ proxyMode: v })} />
      </Row>
      {f.proxyMode && <Row label={tx('service.remote.public_address')} id="ra-addr" hint={tx('service.remote.phone_alerts_link_to_a_thread')}>
        <input id="ra-addr" class="input mono" value={f.publicAddress} onInput={(e) => setF({ publicAddress: e.currentTarget.value })} placeholder="https://lgtm.home.example" spellcheck={'false' as unknown as boolean} autocapitalize="off" />
        {bad && f.publicAddress.trim() && <span class="svc-err">{bad}</span>}
      </Row>}
      {!f.proxyMode && <Row label={tx('service.remote.from_another_device')} hint={tx('service.remote.until_a_proxy_is_set_up')} top>
        <Command text={fwd} />
        <span class="svc-hint">{tx('service.remote.then_open_code_on_that_device', { code: <span class="mono">http://127.0.0.1:{f.port}</span> })}</span>
      </Row>}
      {sampleListener && <>
        <Row label={tx('service.remote.listens_on')}><span>{websiteListener(sampleListener.siteAddress, sampleListener.sitePort)}</span></Row>
        <Row label={tx('settings.remote.links_use')}><span class="mono" style="overflow-wrap:anywhere">{set.proxyMode ? set.publicAddress : sampleListener.effective}</span></Row>
      </>}
    </div>
    <div class="svc-save">
      <button type="submit" class="btn primary" disabled={!dirty || !!bad || !!badPort}>{tx('service.remote.save')}</button>
      {dirty && <button type="button" class="btn ghost" onClick={() => setEdits({})}>{tx('service.remote.discard')}</button>}
      <span class="muted" style="font-size:var(--text-sm)">
        {!dirty ? tx('service.remote.no_unsaved_changes') : bad || badPort ? tx('service.remote.fix_the_marked_field_to_save') : tx('service.remote.saving_closes_open_web_connections_they')}
      </span>
    </div>
  </form>;
}
function StallWatch({ s }: ScreenProps) {
  const set = s.settings; const off = live.on ? set.stallWatch === false : !set.stallWatch;
  return <div class="svc-rows">
    <Row label={tx('service.stall_watch.stall_watch')} hint={tx('service.stall_watch.the_part_of_the_service_that')}>
      <Switch on={set.stallWatch} label={tx('service.stall_watch.stall_watch')} onChange={(v) => setS({ stallWatch: v })} />
    </Row>
    <div class={cx('svc-group', off && 'svc-off')}>
      <h3>{tx('service.stall_watch.stall_detection')}</h3>
      <Row label={tx('service.stall_watch.assigned_not_started')} id="sd-a">
        <Num id="sd-a" value={set.stallAssigned} min={1} max={120} unit="minutes" onChange={(v) => setS({ stallAssigned: v })} />
      </Row>
      <Row label={tx('service.stall_watch.worker_no_output')} hint={live.on ? tx('service.stall_watch.the_service_stall_time_role_files') : null} id="sd-w">
        <Num id="sd-w" value={set.stallWorker} min={live.on ? 5 : 1} max={live.on ? 240 : 120} unit="minutes" onChange={(v) => setS({ stallWorker: v })} />
      </Row>
      <Row label={tx('service.stall_watch.lead_no_output')} id="sd-l">
        <Num id="sd-l" value={set.stallLead} min={1} max={240} unit="minutes" onChange={(v) => setS({ stallLead: v })} />
      </Row>
      <Row label={tx('service.stall_watch.wake_it_once_first')} hint={tx('service.stall_watch.a_stuck_agent_gets_one_wake')}>
        <Switch on={set.autoNudge} label={tx('service.stall_watch.wake_it_once_first')} onChange={(v) => setS({ autoNudge: v })} />
      </Row>
      <Row label={tx('service.stall_watch.replace_the_worker')} id="sd-r" hint={tx('service.stall_watch.after_this_many_stalls_in_a')}>
        <Num id="sd-r" value={set.replaceAfter} min={1} max={9} unit="stalls" onChange={(v) => setS({ replaceAfter: v })} />
      </Row>
      <h3>{tx('service.stall_watch.failure_handling')}</h3>
      <Row label={tx('service.stall_watch.wait_after_a_usage_limit')} id="sd-c">
        <Num id="sd-c" value={set.capacityBackoff} min={1} max={live.on ? 60 : 120} unit="minutes" onChange={(v) => setS({ capacityBackoff: v })} />
      </Row>
      <Row label={tx('service.stall_watch.try_again')} id="sd-cr" hint={tx('service.stall_watch.then_the_agent_stops_and_the')}>
        <Num id="sd-cr" value={set.capacityRetries} min={0} max={live.on ? 12 : 99} unit="times" onChange={(v) => setS({ capacityRetries: v })} />
      </Row>
      <Row label={tx('service.stall_watch.restart_after_a_crash')} id="sd-x">
        <Num id="sd-x" value={set.crashRetries} min={0} max={live.on ? 1 : 9} unit="times" onChange={(v) => setS({ crashRetries: v })} />
      </Row>
      <Row label={tx('service.stall_watch.close_an_idle_team')} id="sd-i" hint={tx('service.stall_watch.a_team_with_no_work_for')}>
        <Num id="sd-i" value={set.teamIdle} min={live.on ? 15 : 5} max={1440} unit="minutes" onChange={(v) => setS({ teamIdle: v })} />
      </Row>
      <h3>{tx('service.stall_watch.approvals')}</h3>
      <Row label={tx('service.stall_watch.standing_permission_rules')} hint={tx('service.stall_watch.always_allow_stores_a_rule_later')}>
        <Switch on={set.standingRules} label={tx('service.stall_watch.standing_permission_rules')} onChange={(v) => setS({ standingRules: v })} />
      </Row>
    </div>
  </div>;
}
function WorkflowSettings({ s }: ScreenProps) {
  const set = s.settings; const [checked, setChecked] = useState<string | number | null>(null);
  return <div class="svc-rows">
    <Row label={tx('service.workflow_settings.workflow')} hint={tx('service.workflow_settings.lgtm_studio_ships_one_workflow_override')}>
      <span class="row"><b style="font-weight:var(--weight-medium)">{tx('service.workflow_settings.build_loop')}</b><span class="badge outline">{tx('service.workflow_settings.default')}</span></span>
    </Row>
    <Row label={tx('service.workflow_settings.your_overrides')} id="wf-path" hint={tx('service.workflow_settings.files_here_replace_the_default_workflow')} top>
      <span class="row">
        <input id="wf-path" class="input mono grow" value={set.workflowPath} onInput={(e) => setS({ workflowPath: e.currentTarget.value })} spellcheck={'false' as unknown as boolean} />
        <button type="button" class="btn" onClick={() => { if (live.on) return refuse(); setChecked('loading'); setTimeout(() => setChecked(Date.now()), 600); }}>
          {checked === 'loading' ? tx('service.workflow_settings.checking') : tx('service.workflow_settings.check_again')}
        </button>
      </span>
      {live.on ? <pre class="code">{set.roleFile ? JSON.stringify(set.roleFile, null, 2) : ''}</pre> : <>
        <ul class="svc-lines" style="margin-top:8px">
          <li>
            <Icon name="circle" size={14} class="faint" />
            <span class="mono">{set.workflowPath}/workflow.md</span>
            <span class="muted">{tx('service.workflow_settings.not_found_the_default_is_used')}</span>
          </li>
          <li>
            <Icon name="circle-check" size={14} class="success-text" />
            <span class="mono">{set.workflowPath}/roles/reviewer.md</span>
            <span class="muted">{tx('service.workflow_settings.replaces_the_reviewer_s_instructions')}</span>
          </li>
        </ul>
        {checked && checked !== 'loading' && <span class="svc-hint">{tx('service.workflow_settings.checked_at_clock_nothing_changed', { clock: clock(checked as number) })}</span>}
      </>}
    </Row>
    <Row label={tx('service.workflow_settings.one_repository')} hint={tx('service.workflow_settings.a_lgtm_folder_in_a_repository')} top>
      <ul class="svc-lines">
        {s.repos.map((r) => <li key={r.id}>
        <Icon name="folder-git-2" size={14} class="faint" />
        <a class="link mono" href={href('/r/' + r.id)}>{r.name}</a>
        <span class="muted">{live.on ? '' : r.id === 'billing-api' ? tx('service.workflow_settings.lgtm_workflow_md_turns_agent_review') : tx('service.workflow_settings.no_lgtm_folder')}</span>
      </li>)}
      </ul>
    </Row>
    <Row label={tx('service.workflow_settings.write_tests_first')} hint={tx('service.workflow_settings.new_projects_start_with_tests_on')}>
      <Switch on={set.testsDefault} label={tx('service.workflow_settings.write_tests_first')} onChange={(v) => setS({ testsDefault: v })} />
    </Row>
    <Row label={tx('service.workflow_settings.agent_review')} hint={tx('service.workflow_settings.reviewers_score_each_change_in_rounds')}>
      <Switch on={set.reviewDefault} label={tx('service.workflow_settings.agent_review')} onChange={(v) => setS({ reviewDefault: v })} />
    </Row>
    <Row label={tx('service.workflow_settings.review_rounds')} id="wf-r" hint={tx('service.workflow_settings.a_minor_finding_scores_1_point')}>
      <Num id="wf-r" value={set.maxRounds} min={1} max={12} unit="at most" onChange={(v) => setS({ maxRounds: v })} />
    </Row>
  </div>;
}
// The server reaches GitHub through a GitHub App. The owner decided on 2026-11-24 that agents push
// and open pull requests as the app's bot unless the owner chooses "me", here or for one project.
const GITHUB_AS: [id: string, label: string][] = [['bot', tx('service.github_as.the_bot')], ['me', tx('service.settings_actions.me')]];
// Connections lists what the server is connected to, after the Connections pages of Linear and
// Lindy: one row for each account, with what uses it and a way to remove it.
function Connections({ s }: ScreenProps) {
  const as = (s.settings.githubAs as string) || 'bot'; const accounts = accountsOf(s);
  const more = Object.keys(GITHUB).some((a) => !accounts.includes(a));
  const tracked = (a: string) => s.repos.filter((r) => r.remote?.startsWith(`github.com/${a}/`));
  const remove = (a: string) => { const n = tracked(a).length;
    act.confirm({ title: tx('service.connections.remove_a', { a }), body: n ? tx('service.connections.count_repositories_of_a_stay_on', { count: n, a }) : tx('service.connections.the_server_can_no_longer_read', { a }), action: tx('service.settings_actions.remove'), danger: true,
      onConfirm: () => update((st) => { st.ui.github = (st.ui.github || []).filter((x) => x !== a); }) }); };
  return <div class="svc-rows">
    <div class="cn-block">
      <div class="cn-head">
        <h3>{tx('service.connections.github')}</h3>
        {(more || !accounts.length) && <button type="button" class="btn sm" onClick={() => connectGitHub()}><Icon name="plus" size={13} />{accounts.length ? tx('service.connections.connect_another_account') : tx('service.connections.connect_github')}</button>}
      </div>
      <table class="table cn-table">
        <thead><tr><th>{tx('service.connections.account')}</th><th>{tx('service.connections.access')}</th><th class="num">{tx('service.connections.repositories_here')}</th><th /></tr></thead>
        <tbody>
          {accounts.length === 0 && <tr><td colspan={4} class="muted" data-empty>{tx('service.connections.not_connected')}</td></tr>}
          {accounts.map((a) => { const g = GITHUB[a]!; const n = tracked(a).length;
            return <tr key={a}>
              <td><span class="mono">{a}</span> <span class="muted">{g.kind}</span></td>
              <td>{g.all ? tx('service.connections.all_repositories') : tx('service.connections.count_repositories', { count: g.repos.length })}</td>
              <td class="num">{n || '—'}</td>
              <td class="cn-act"><button type="button" class="btn sm ghost" aria-label={tx('service.connections.remove_a_2', { a })} onClick={() => remove(a)}>{tx('service.connections.remove')}</button></td>
            </tr>; })}
        </tbody>
      </table>
    </div>
    <Row label={tx('service.connections.bot')}><span class="mono">{accounts.length ? 'lgtm-studio-mayaokafor[bot]' : '—'}</span></Row>
    <Row label={tx('service.connections.pushes_and_pull_requests_appear_as')}>
      <div class="seg" role="group" aria-label={tx('service.connections.pushes_and_pull_requests_appear_as')}>
        {GITHUB_AS.map(([id, label]) => <button type="button" key={id} aria-pressed={as === id} onClick={() => setS({ githubAs: id })}>{label}</button>)}
      </div>
    </Row>
  </div>;
}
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
      window.location.assign(target);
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
function GitMessages({ s }: ScreenProps) {
  const set = s.settings; const m = set.gitModel || (live.on ? '' : 'Haiku 5.5'); const h = harnessOfModel(m) || (live.on ? '' : 'claude');
  const usable = new Set(s.subscriptions.filter(usableSubscription).map((x) => x.harness));
  const signed = new Set(s.subscriptions.filter((x) => x.signedIn).map((x) => x.harness));
  return <div class="svc-rows">
    <Row label={tx('service.git_messages.model')} id="gm-model" hint={tx('service.git_messages.writes_commit_messages_from_the_staged')}>
      <select id="gm-model" class="select" style="width:240px" value={m} onChange={(e) => setS({ gitModel: e.currentTarget.value })}>
        {live.on && <option value="" />}
        {Object.entries(HARNESSES).map(([id, x]) => <optgroup label={x.name + (signed.has(id) ? '' : usable.has(id) ? ' (Not reported)' : ' (signed out)')}>
          {x.models.map((mo) => <option value={mo} disabled={!usable.has(id)}>{mo}</option>)}
        </optgroup>)}
      </select>
    </Row>
    <Row label={tx('service.git_messages.runs_on')}><span>{HARNESSES[h]?.name || ''}</span></Row>
    <Row label={tx('service.git_messages.commit_message')}>
      <span class="row" style="gap:6px">
        <span class="badge outline">{tx('service.git_messages.conventional_commit')}</span>
        <span class="badge outline">{tx('service.git_messages.one_line')}</span>
        <span class="badge outline">{tx('service.git_messages.no_attribution')}</span>
      </span>
    </Row>
    <Row label={tx('service.git_messages.pull_request_title')} id="gm-limit">
      <span class="row" style="gap:6px"><span class="num">{act.PR_TITLE_LIMIT}</span><span class="muted">{tx('service.git_messages.characters_at_most')}</span></span>
    </Row>
    <GitMessageExample />
  </div>;
}
function About({ s }: ScreenProps) {
  const set = s.settings; const [chk, setChk] = useState<string | null>(null); const master = s.machines.find((m) => m.role === 'master');
  return <div class="svc-rows">
    <Row label={tx('service.about.version')}>
      <span class="row">
        <b style="font-weight:var(--weight-medium)">{tx('service.about.lgtm_studio_version', { version: set.version })}</b>
        <span class="tag">{set.commit}</span>
        <button type="button" class="btn sm" onClick={() => { if (act.refused()) return; setChk('loading'); setTimeout(() => setChk('done'), 900); }}>
          {chk === 'loading' ? tx('service.about.checking') : tx('service.about.check_for_an_update')}
        </button>
        {chk === 'done' && <span class="row success-text" style="gap:4px;font-size:var(--text-sm)"><Icon name="check" size={13} />{tx('service.about.up_to_date')}</span>}
      </span>
    </Row>
    <Row label={tx('service.about.service')}>
      <span class="row" style="gap:6px">
        <i class={cx('dot', s.conn.status === 'live' ? 'working' : 'waiting')} />
        {s.conn.status === 'live' ? (live.on ? tx('service.about.running') : tx('service.about.running_on_name', { name: master!.name })) : tx('service.about.not_answering')}
        <span class="muted">{tx('service.about.node_js_26')}</span>
      </span>
    </Row>
    <Row label={tx('service.about.data_folder')}><span class="mono">{set.dataFolder}</span></Row>
    <Row label={tx('service.about.machines')}>
      <a class="link" href={href('/machines')}>{tx('service.about.online_of_machines_online', { online: s.machines.filter((m) => m.status === 'online').length, machines: s.machines.length })}</a>
    </Row>
    <Row label={tx('service.about.licence')}><span>{live.on ? '' : tx('service.about.apache_license_2_0')}</span></Row>
    <Row label={tx('service.about.restart_the_service')} hint={tx('service.about.agents_keep_their_place_web_connections')}>
      <button type="button" class="btn" onClick={() => act.confirm({ title: tx('service.about.restart_the_service_2'), body: tx('service.about.agents_stop_at_the_end_of'), action: tx('service.settings_actions.restart'), danger: false,
        onConfirm: () => { if (act.refused()) return; act.setConnection('reconnecting'); act.sampleLater(() => { act.setConnection('live'); act.toast(tx('service.about.the_service_restarted')); }, 2400); } })}>
        <Icon name="rotate-ccw" size={13} />
        {tx('service.about.restart')}
      </button>
    </Row>
  </div>;
}
const SECTIONS: [id: string, label: string, icon: string, body: ComponentType<ScreenProps>, sub: string][] = [
  ['appearance', 'Appearance', 'palette', Appearance, 'Theme, density and sidebar.'],
  ['defaults', 'Defaults', 'sliders-horizontal', Defaults, 'Starting settings for new agents.'],
  ['remote', 'Remote access', 'wifi', Remote, 'Access from other devices.'],
  ['stall-watch', 'Stall watch', 'timer', StallWatch, 'Detection of stalled agents.'],
  ['workflow', 'Workflow', 'workflow', WorkflowSettings, 'The build loop and its overrides.'],
  ['git', 'Git messages', 'git-commit-horizontal', GitMessages, 'Model for commit and pull request messages.'],
  ['connections', 'Connections', 'plug', Connections, 'Connected accounts and services.'],
  ['about', 'About', 'info', About, 'Version and service status.'],
];
// The owner asked on 2026-11-24 to move Machines, Harnesses, Notifications and Workflows into Settings.
// Each keeps its own address and opens beside the same list as the sections of the service's settings.
const SETTINGS_PAGES: [id: string, label: string, icon: string][] = [['machines', tx('service.service_tabs.machines'), 'server'], ['harnesses', tx('service.service_tabs.harnesses'), 'key-round'], ['notifications', tx('service.service_tabs.notifications'), 'smartphone'], ['workflows', tx('service.service_tabs.workflows'), 'workflow']];
/** Settings: one list of its pages and sections on the left, and the open one beside it. */
export function SettingsShell({ s, current, children }: { s: State; current: string; children: ComponentChildren }) {
  const failed = (s.notifications || []).filter((x) => x.delivery === 'failed').length;
  return <div class="view-body">
    <div class="svc-settings">
      <nav class="svc-nav" aria-label={tx('service.settings_shell.settings')}>
        {[...SETTINGS_PAGES, ...(agentFilesOffered() ? [['agent-files', tx('agent_files.nav'), 'file-text'] as [string, string, string]] : [])].map(([id, label, icon]) => <a key={id} class="nav-item" href={href('/' + id)} aria-current={current === id ? 'page' : undefined}>
          <Icon name={icon} size={15} />
          <span>{label}</span>
          {id === 'machines' && <span class="muted svc-nav-n">{tx('service.settings_shell.online_of_machines_online', { online: s.machines.filter((m) => m.status === 'online').length, machines: s.machines.length })}</span>}
          {id === 'notifications' && failed > 0 && <span class="count error">{failed}</span>}
        </a>)}
        <span class="svc-nav-sep" />
        {SECTIONS.map(([id, label, icon]) => <a key={id} class="nav-item" href={href('/settings?section=' + id)} aria-current={current === id ? 'page' : undefined}>
          <Icon name={icon} size={15} />
          <span>{label}</span>
        </a>)}
      </nav>
      {children}
    </div>
  </div>;
}
export function ServiceSettings({ s, route }: { s: State; route: Route }) {
  useEffect(() => liveGit.openScreen('settings'), []);
  const want = route.query.get('section');
  useEffect(() => { if (want === 'notifications') go('/notifications'); }, [want]);
  // The GitHub section is drawn on sample data only. The service has no GitHub connection yet.
  const sections = SECTIONS.filter((x) => !live.on || x[0] !== 'github');
  const cur = sections.find((x) => x[0] === want) || sections[0]!; const Body = cur[3];
  // The sections that only read and write the service's settings need nothing else from the server.
  const ServerBody = s.server.agentMode ? serverSection(cur[0])
    : s.server.repositoryMode && settings.settingsOffered() ? SETTINGS_SECTIONS[cur[0]] : undefined;
  if (!live.on) return <SettingsShell s={s} current={cur[0]}>
    <div class="svc-pane" data-main>
      {s.server.repositoryMode && cur[0] !== 'appearance' && !ServerBody ? <NotConnected what="This page" /> : <>
        <div class="page-head"><h1 class="page-title">{cur[1]}</h1><span class="sub">{cur[4]}</span><Saved s={s} /></div>
        {ServerBody ? <ServerBody key={'server-' + cur[0]} s={s} /> : <Body key={cur[0]} s={s} />}
      </>}
    </div>
  </SettingsShell>;
  return <div class="view-body">
    <div class="svc-settings">
      <nav class="svc-nav" aria-label={tx('service.service_settings.settings_sections')}>
        {sections.map(([id, label, icon]) => <a key={id} class="nav-item" href={href('/settings?section=' + id)} aria-current={cur[0] === id ? 'page' : null!}>
      <Icon name={icon} size={15} />
      <span>{label}</span>
    </a>)}
        <span class="svc-nav-sep" />
        <a class="nav-item" href={href('/notifications')}>
          <Icon name="smartphone" size={15} />
          <span>{tx('service.service_settings.notifications')}</span>
          <Icon name="arrow-up-right" size={12} class="faint" />
        </a>
      </nav>
      <div class="svc-pane" data-main>
        <div class="page-head"><h1 class="page-title">{cur[1]}</h1><span class="sub">{cur[4]}</span><Saved s={s} /></div>
        <fieldset aria-busy={live.on && (liveGit.busy('settings') || liveGit.busy('read-service'))} style="border:0;padding:0;margin:0;min-width:0">
          {live.on && liveGit.busy('settings') && <span role="status">{tx('service.service_settings.saving')}</span>}
          {(!live.on || s.ui.serviceReady || cur[0] === 'appearance') && <Body key={cur[0]} s={s} />}
        </fieldset>
      </div>
    </div>
  </div>;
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
/**
 * The settings of one project. `page` shows one of its two pages: 'general' is the project itself
 * and where its code is, 'agents' is who works on it and what they may do. With no page, every
 * section shows on one page, which is what the older live layout uses.
 */
export function ProjectSettings({ s, project: p, page }: { s: State; project: Project; page?: 'general' | 'agents' }) {
  const general = !page || page === 'general'; const agentsPage = !page || page === 'agents';
  const Row = ProjectSettingRow;
  const r = repoOf(s, p); const m = machineOf(s, p.machine); const lead = agentOf(s, p.lead); const ags = agentsOfProject(s, p.id); const teams = teamsOf(s, p.id);
  const [goal, setGoal] = useState(p.goal);
  const [name, setName] = useState(p.name);
  useEffect(() => setName(p.name), [p.id, p.name]);
  useEffect(() => { if (live.on) void board.loadAgents([p.lead]); }, [p.id, p.lead]);
  const choices = s.boardAgents?.[p.lead];
  const projectBusy = live.on && board.busy('project:' + p.id);
  const configBusy = live.on && board.busy('configure:' + p.lead);
  useEffect(() => setGoal(p.goal), [p.id]);
  const perms = [...new Set(ags.map((a) => a.permission))]; const perm = perms.length === 1 ? perms[0] : null;
  const set = (patch: Partial<Project>) => { if (live.on) { refuse(); return; } update(() => { Object.assign(p, patch); }); markSaved(); };
  const branches = live.on ? [] : [...new Set([r.main, 'develop', 'release/next'])];
  const subs = s.subscriptions.filter((x) => x.machine === p.machine || x.id === lead.subscription);
  const running_ = ags.filter(running).length;
  // The name saves when the field loses the cursor, or on Enter. An empty or unchanged name is put back.
  const rename = () => { const value = name.trim(); if (!value || value === p.name) { setName(p.name); return; } if (live.on) return board.renameProject(p.id, value); if (!value || s.projects.some((x) => x.id !== p.id && x.repo === p.repo && x.name.toLowerCase() === value.toLowerCase())) return act.toast(tx('service.project_settings.choose_a_unique_project_name'), 'error'); update(() => { p.name = value; }); act.toast(tx('service.project_settings.project_renamed')); };
  const changePermission = (permission: string, setting: string) => {
    if (live.on) return boardLive.changePermission(p.id, permission, setting);
    update(() => { p.permissions = { ...p.permissions, [permission]: { setting, granted: false } }; });
    act.toast(tx('service.project_settings.lead_permission_saved'));
  };
  const changeApproval = (approval: string, approved: boolean) => {
    if (live.on) return boardLive.changeApproval(p.id, approval, approved);
    const permission = approval === 'build' ? 'starting-work' : 'planning';
    update(() => { p.permissions = { ...p.permissions, [permission]: { ...p.permissions?.[permission], granted: approved } }; });
    act.toast(approved ? tx('service.project_settings.permission_granted') : tx('service.project_settings.permission_withdrawn'));
  };
  const deleteTeam = (team: Team) => act.confirm({ title: tx('service.project_settings.delete_team_name', { team_name: teamName(team) }), waitForReply: live.on, action: tx('service.project_settings.delete_team'), danger: true,
    body: tx('service.project_settings.stop_its_agents_and_delete_or'),
    onConfirm: () => { if (live.on) return boardLive.deleteTeam(p.id, team.id); if (agentsOfTeam(s, team.id).some(running)) return act.toast(tx('service.project_settings.stop_the_team_s_agents_before'), 'error'); if (s.tasks.some((x) => x.team === team.id)) return act.toast(tx('service.project_settings.delete_or_move_the_team_s'), 'error'); update((st) => { st.teams = st.teams.filter((x) => x.id !== team.id); for (const c of st.channels.filter((x) => x.team === team.id)) c.archived = true; }); act.toast(tx('service.project_settings.team_deleted')); return true; } });
  const archive = () => act.confirm({ title: tx('service.project_settings.archive_name', { name: p.name }), waitForReply: live.on, pendingLabel: tx('service.project_settings.archiving'), body: tx('service.project_settings.the_project_leaves_the_sidebar_and'), action: tx('service.project_settings.archive_project'), danger: false,
    lost: [running_ ? tx('service.project_settings.stop_agents', { count: running_ }) : null, openRequests(s, { project: p.id }).length ? tx('service.project_settings.hide_requests', { count: openRequests(s, { project: p.id }).length }) : null].filter(Boolean) as string[],
    onConfirm: async () => {
      const scope = server.captureSession();
      const reply = await act.archiveProject(p.id);
      if (store.state !== s || (scope && !scope.isCurrent())) return false;
      if (!live.on || reply) go('/r/' + r.id);
      return reply;
    } });
  const del = () => act.confirm({ title: tx('service.project_settings.delete_name', { name: p.name }), waitForReply: live.on, pendingLabel: tx('service.project_settings.deleting'), danger: true,
    body: tx('service.project_settings.the_project_its_stopped_agents_threads'), action: tx('service.project_settings.delete_project'),
    onConfirm: async () => { if (live.on) return; if (!p.archived) return false;
      const id = p.id;
      update((st) => { const ch = new Set(st.channels.filter((c) => c.project === id).map((c) => c.id));
        st.projects = st.projects.filter((x) => x.id !== id);
        const lists = st as unknown as Record<string, { project: Id }[]>;
        for (const k of ['agents', 'teams', 'sprints', 'tasks', 'requests', 'channels']) lists[k] = lists[k]!.filter((x) => x.project !== id);
        st.posts = st.posts.filter((x) => !ch.has(x.channel)); st.notifications = st.notifications.filter((n) => n.project !== id); });
      go('/r/' + r.id); act.toast(tx('service.project_settings.deleted_name', { name: p.name })); return true; } });
  const signed = new Set(s.subscriptions.filter((x) => usableSubscription(x) && x.enabled).map((x) => x.harness));
  const asg: ProjectAssignment = p.assignment || { state: 'proposed', rows: proposeAssignment(s), changed: [] };
  const saveAsg = (next: ProjectAssignment) => { if (live.on) { refuse(); return; } update(() => { p.assignment = next; }); markSaved(); };
  const setRow = (k: string, patch: Partial<ProjectAssignment['rows'][string]>) => { const row = { ...asg.rows[k]!, ...patch };
    if (patch.harness) { row.model = HARNESSES[patch.harness]!.models[0]!; }
    row.effort = hasEffort(row.harness, row.model) ? row.effort || 'Medium' : null;
    saveAsg({ ...asg, rows: { ...asg.rows, [k]: row }, changed: [...new Set([...(asg.changed || []), k])] }); };
  const [allModel, setAllModel] = useState(() => live.on ? '' : asg.rows.Plan!.model);
  const applyAll = () => { if (live.on) { refuse(); return; } const h = harnessOfModel(allModel)!; const rows: ProjectAssignment['rows'] = {}; for (const k of WORK_KINDS) rows[k] = { harness: h, model: allModel, effort: hasEffort(h, allModel) ? asg.rows[k]!.effort || 'Medium' : null };
    saveAsg({ ...asg, rows, changed: [...WORK_KINDS] }); act.toast(tx('service.project_settings.every_row_uses_all_model', { all_model: allModel })); };
  const approve = () => { saveAsg({ ...asg, state: 'approved' }); act.toast(tx('service.project_settings.assignment_approved_the_project_lead_was')); };
  const applyPerm = (v: string) => { update((st) => { for (const a of st.agents) if (a.project === p.id) a.permission = v; }); markSaved(); };
  // Full access lets every agent run commands unasked, so it is confirmed. Every other mode is set at once.
  const setPerm = (v: string) => { if (live.on) { refuse(); return; } if (v !== 'Full access') { applyPerm(v); return; }
    act.confirm({ title: tx('service.project_settings.give_full_access_to_count_agents', { count: ags.length }), body: PERMISSION_HINT[v]!, action: tx('service.project_settings.give_full_access'), danger: true, onConfirm: () => { applyPerm(v); } }); };
  const setTeam = (t: Team, patch: { harness?: string; model?: string; needToKnow?: boolean }) => { if (live.on) { refuse(); return; } update((st) => { for (const a of agentsOfTeam(st, t.id)) { if (patch.harness && patch.harness !== a.harness) { const hs = HARNESSES[patch.harness]!; const sub = st.subscriptions.find((x) => x.harness === patch.harness && usableSubscription(x) && x.machine === p.machine) || st.subscriptions.find((x) => x.harness === patch.harness && usableSubscription(x)); a.harness = patch.harness; a.subscription = sub ? sub.id : a.subscription; a.model = hs.models[0]!; a.effort = 'Medium'; } if (patch.model) a.model = patch.model; } if ('needToKnow' in patch) byId(st.teams, t.id)!.needToKnow = patch.needToKnow; }); markSaved(); };
  const leadRow = <tr key="lead">
    <td><b style="font-weight:var(--weight-medium)">{tx('service.project_settings.lead')}</b></td>
    <td>
      <select id="ps-sub" class="select" aria-label={tx('service.project_settings.lead_subscription')} value={lead.subscription!} onChange={(e) => { if (live.on) { refuse(); return; } const x = subOf(s, e.currentTarget.value)!; update(() => { lead.subscription = x.id; if (lead.harness !== x.harness) { lead.harness = x.harness; lead.model = HARNESSES[x.harness]!.models[0]!; lead.effort = hasEffort(x.harness, lead.model) ? lead.effort || 'High' : null; } }); markSaved(); }}>
        {subs.map((x) => <option value={x.id} disabled={!usableSubscription(x)}>
          {subLabel(s, x.id)}
          {x.signInKnown === false ? (" " + tx('service.project_settings.not_reported')) : !x.signedIn ? (" " + tx('service.project_settings.signed_out')) : x.usage ? (" " + tx('service.project_settings.pct_used', { pct: x.usage.pct })) : ''}
        </option>)}
      </select>
    </td>
    <td>
      <select class="select" aria-label={tx('service.project_settings.lead_model')} disabled={configBusy} value={lead.model} onChange={(e) => { const v = e.currentTarget.value; if (live.on) return board.configureLead(p.lead, { model: v }); update(() => { lead.model = v; lead.effort = hasEffort(lead.harness, v) ? lead.effort || 'High' : null; }); markSaved(); }}>
        {(live.on ? choices?.models || [] : HARNESSES[lead.harness]!.models.map((id) => ({ id, label: id }))).map((mo: { id: string; label: string }) => <option value={mo.id}>{mo.label}</option>)}
      </select>
    </td>
    <td>
      {(live.on ? choices?.efforts.length > 0 : hasEffort(lead.harness, lead.model))
        ? <select class="select" aria-label={tx('service.project_settings.lead_effort')} disabled={configBusy} value={lead.effort || 'High'} onChange={(e) => { const v = e.currentTarget.value; if (live.on) return board.configureLead(p.lead, { effort: v }); update(() => { lead.effort = v; }); markSaved(); }}>
          {(live.on ? choices?.efforts || [] : HARNESSES[lead.harness]!.efforts.map((id) => ({ id, label: id }))).map((x: { id: string; label: string }) => <option value={x.id}>{x.label}</option>)}
        </select>
        : <span class="muted">{tx('service.project_settings.none')}</span>}
    </td>
  </tr>;
  const modes = <dl class="ps-modes">{PERMISSION_MODES.map((mode) => <div key={mode}><dt>{mode}</dt><dd>{PERMISSION_HINT[mode]}</dd></div>)}</dl>;
  return <div class="page svc-project" aria-busy={projectBusy || configBusy}>
    {p.archived && <div class="callout" style="align-items:center;margin-bottom:var(--space-3);max-width:860px">
      <Icon name="archive" size={15} />
      <span class="grow">{tx('service.project_settings.this_project_is_archived_its_agents')}</span>
      <button type="button" class="btn sm" aria-busy={projectBusy} disabled={projectBusy} onClick={() => act.archiveProject(p.id, false)}>
        <Icon name="archive-restore" size={13} />
        {tx('service.project_settings.restore')}
      </button>
    </div>}
    {general && <Section title={tx('service.project_settings.project')}>
      <div class="svc-rows">
        <Row label={tx('service.project_settings.name')} id="ps-name" hint={tx('service.project_settings.the_branch_and_the_worktree_folder')}>
          <input id="ps-name" class="input" maxlength={128} value={name} disabled={projectBusy} onInput={(e) => setName(e.currentTarget.value)} onBlur={rename}
            onKeyDown={(e) => { if (e.key === 'Enter') e.currentTarget.blur(); else if (e.key === 'Escape' && name !== p.name) { e.stopPropagation(); setName(p.name); } }} />
        </Row>
        <Row label={tx('service.project_settings.goal')} id="ps-goal" hint={tx('service.project_settings.the_project_lead_reads_this_at')} top>
          <textarea id="ps-goal" class="textarea" rows={3} value={goal} onInput={(e) => setGoal(e.currentTarget.value)} />
          {goal.trim() !== p.goal && <span class="row" style="margin-top:6px">
            <button type="button" class="btn sm primary" disabled={!goal.trim() || projectBusy} aria-busy={projectBusy} onClick={() => { if (live.on) return board.saveGoal(p.id, goal.trim()); set({ goal: goal.trim() }); act.toast(tx('service.project_settings.goal_saved_the_project_lead_was')); }}>
              {tx('service.project_settings.save_goal')}
            </button>
            <button type="button" class="btn sm ghost" onClick={() => setGoal(p.goal)}>{tx('service.project_settings.discard')}</button>
          </span>}
        </Row>
      </div>
    </Section>}
    {general && <Section title={tx('service.project_settings.code')}>
      {/* What cannot be changed here is one line of facts, not four rows. */}
      <dl class="ps-facts">
        <div><dt>{tx('service.project_settings.repository')}</dt><dd><a class="link mono" href={href('/r/' + r.id)}>{r.name}</a></dd></div>
        <div><dt>{tx('service.project_settings.branch')}</dt><dd class="mono truncate-start" title={p.branch}>{ltr(p.branch)}</dd></div>
        <div><dt>{tx('service.project_settings.folder')}</dt><dd class="mono truncate-start" title={p.folder}>{ltr(p.folder)}</dd></div>
        <div><dt>{tx('service.project_settings.identifiers')}</dt><dd class="mono">{r.prefix}-{p.prefix}</dd></div>
      </dl>
      <div class="svc-rows">
        <Row label={tx('service.project_settings.merges_into')} id="ps-base" hint={tx('service.project_settings.finished_work_merges_into_this_branch')}>
          <select id="ps-base" class="select mono" value={p.base || r.main} onChange={(e) => set({ base: e.currentTarget.value })}>
            {branches.map((b) => <option value={b}>{b}{b === r.main ? (" " + tx('service.project_settings.repository_default')) : ''}</option>)}
          </select>
        </Row>
        {!live.on && <Row label={tx('service.project_settings.on_github_appear_as')} id="ps-github" hint={tx('service.project_settings.who_pushes_and_opens_pull_requests')}>
          <select id="ps-github" class="select" value={(p.githubAs as string) || ''} onChange={(e) => set({ githubAs: e.currentTarget.value || undefined })}>
            <option value="">{((s.settings.githubAs as string) === 'me') ? tx('service.project_settings.service_setting_me') : tx('service.project_settings.service_setting_the_bot')}</option>
            {GITHUB_AS.map(([id, label]) => <option key={id} value={id}>{label}</option>)}
          </select>
        </Row>}
        <Row label={tx('service.project_settings.runs_on')} id="ps-machine" hint={tx('service.project_settings.new_agents_start_here_running_agents')}>
          <select id="ps-machine" class="select" value={p.machine} onChange={(e) => { const v = e.currentTarget.value; set({ machine: v, folder: `${r.folders[v]}/.worktrees/${p.branch.split('/').pop()}` }); }}>
            {s.machines.filter((x) => !live.on || x.id === 'local').map((x) => <option value={x.id} disabled={x.status !== 'online' || !r.folders[x.id]}>
              {x.name}
              {x.status !== 'online' ? (" " + tx('service.project_settings.offline')) : !r.folders[x.id] ? (" " + tx('service.project_settings.name_is_not_on_it', { name: r.name })) : ''}
            </option>)}
          </select>
          {m.status !== 'online' && <span class="svc-err">{tx('service.project_settings.name_is_offline', { name: m.name })}</span>}
        </Row>
      </div>
    </Section>}
    {agentsPage && <Section title={tx('service.project_settings.models')} sub={live.on ? null : asg.state === 'approved' ? tx('service.project_settings.approved_by_you') : <span class="warn-text">{tx('service.project_settings.proposed_by_the_project_lead')}</span>} action={asg.state !== 'approved' && <button type="button" class="btn sm primary" onClick={approve}><Icon name="check" size={13} />{tx('service.project_settings.approve_assignment')}</button>}>
      <div class="table-wrap svc-assign">
        <table class="table">
          <thead><tr><th>{tx('service.project_settings.work')}</th><th>{tx('service.project_settings.harness')}</th><th>{tx('service.project_settings.model')}</th><th>{tx('service.project_settings.effort')}</th></tr></thead>
          <tbody>
            {leadRow}
            {(live.on ? [] : WORK_KINDS).map((k) => { const row = asg.rows[k]!; const h = HARNESSES[row.harness]!;
          return <tr key={k} class={cx(asg.changed?.includes(k) && 'changed')}>
            <td><b style="font-weight:var(--weight-medium)">{k}</b></td>
            <td>
              <select class="select" aria-label={tx('service.project_settings.k_harness', { k })} value={row.harness} onChange={(e) => setRow(k, { harness: e.currentTarget.value })}>
                {Object.entries(HARNESSES).map(([id, x]) => <option value={id} disabled={!signed.has(id)}>{x.name}{signed.has(id) ? '' : (" " + tx('service.project_settings.signed_out'))}</option>)}
              </select>
            </td>
            <td>
              <select class="select" aria-label={tx('service.project_settings.k_model', { k })} value={row.model} onChange={(e) => setRow(k, { model: e.currentTarget.value })}>
                {h.models.map((mo) => <option value={mo}>{mo}</option>)}
              </select>
            </td>
            <td>
              {hasEffort(row.harness, row.model)
              ? <select class="select" aria-label={tx('service.project_settings.k_effort', { k })} value={row.effort || 'Medium'} onChange={(e) => setRow(k, { effort: e.currentTarget.value })}>
                {h.efforts.map((x) => <option value={x}>{x}</option>)}
              </select>
              : <span class="muted">{tx('service.project_settings.none')}</span>}
            </td>
          </tr>; })}
          </tbody>
        </table>
      </div>
      {!live.on && <div class="svc-assign-all row" style={{ flexWrap: 'wrap' }}>
        <label class="label" for="ps-all">{tx('service.project_settings.a_model_for_every_kind_of')}</label>
        <select id="ps-all" class="select" value={allModel} onChange={(e) => setAllModel(e.currentTarget.value)}>
          {Object.entries(HARNESSES).filter(([id]) => signed.has(id)).map(([id, x]) => <optgroup label={x.name}>{x.models.map((mo) => <option value={mo}>{mo}</option>)}</optgroup>)}
        </select>
        <button type="button" class="btn sm" onClick={applyAll}>{tx('service.project_settings.use_for_plan_build_review_and')}</button>
      </div>}
    </Section>}
    {agentsPage && <Section title={tx('service.project_settings.permissions')}>
      <div class="svc-rows">
        <Row label={tx('service.project_settings.agents_may')} id="ps-perm" hint={modes}>
          <select id="ps-perm" class="select" value={perm || ''} onChange={(e) => { const v = e.currentTarget.value; e.currentTarget.value = perm || ''; setPerm(v); }}>
            {!perm && <option value="" disabled>{tx('service.project_settings.differs_between_agents')}</option>}
            {PERMISSION_MODES.map((mode) => <option value={mode}>{mode}</option>)}
          </select>
        </Row>
        {[
          ['planning', tx('service.project_settings.project_planning'), tx('service.project_settings.lead_may_plan'), tx('service.project_settings.the_lead_can_create_sprints_teams')],
          ['starting-work', tx('service.project_settings.starting_work'), tx('service.project_settings.lead_may_start_work'), tx('service.project_settings.the_lead_can_start_workers_and')]
        ].map(([permission, name_, label, help]) => {
          const value = p.permissions?.[permission!] || { setting: 'allowed', granted: false };
          return <Row key={permission} label={label!} id={'ps-permission-' + permission} hint={help}>
            <span class="row ps-grant">
              <select id={'ps-permission-' + permission} class="select" aria-label={tx('service.project_settings.name_permission', { name: name_ })} value={value.setting} disabled={projectBusy} onChange={(e) => changePermission(permission!, e.currentTarget.value)}>
                <option value="allowed">{tx('service.project_settings.allowed')}</option>
                <option value="denied">{tx('service.project_settings.not_allowed')}</option>
                <option value="ask">{tx('service.project_settings.always_ask_for_permission')}</option>
              </select>
              {value.setting === 'ask' && <>
                <span role="status" class="muted" aria-label={tx('service.project_settings.name_grant', { name: name_ })}>{value.granted ? tx('service.project_settings.granted') : tx('service.project_settings.not_granted')}</span>
                {value.granted && <button type="button" class="btn sm" aria-label={tx('service.project_settings.withdraw_name', { name: name_ })} disabled={projectBusy} onClick={() => changeApproval(permission === 'planning' ? 'end-result' : 'build', false)}>
                  {tx('service.project_settings.withdraw')}
                </button>}
              </>}
            </span>
          </Row>;
        })}
      </div>
    </Section>}
    {agentsPage && <Section title={tx('service.project_settings.teams')} sub={teams.length ? null : tx('service.project_settings.none')}>
      {teams.length > 0 && <div class="table-wrap svc-teams">
        <table class="table">
          <thead><tr>
            <th>{tx('service.project_settings.team')}</th><th>{tx('service.project_settings.branch')}</th>
            <th><span class="setting-label">{tx('service.project_settings.need_to_know')}<SettingHelp label={tx('service.project_settings.need_to_know')}>{tx('service.project_settings.the_team_s_agents_see_only')}</SettingHelp></span></th>
            <th class="c-act" aria-label={tx('service.project_settings.delete')} />
          </tr></thead>
          <tbody>
            {teams.map((t) => <tr key={t.id}>
            <td><a class="link" href={href(`/p/${p.id}/team/${t.id}`)}>{teamName(t)}</a></td>
            <td class="mono muted truncate-start" title={t.branch}>{ltr(t.branch)}</td>
            <td><Switch on={t.needToKnow} label={tx('service.project_settings.need_to_know_for_team_name', { team_name: teamName(t) })} onChange={(v) => setTeam(t, { needToKnow: v })} /></td>
            <td class="c-act">
              <button type="button" class="icon-btn sm" aria-label={tx('service.project_settings.delete_team_name_2', { team_name: teamName(t) })} data-tip={tx('service.project_settings.delete_team')} data-tip-side="left" disabled={projectBusy} onClick={() => deleteTeam(t)}>
                <Icon name="trash-2" size={14} />
              </button>
            </td>
          </tr>)}
          </tbody>
        </table>
      </div>}
    </Section>}
    {general && <Section title={tx('service.project_settings.archive_and_delete')}>
      <div class="svc-rows svc-danger">
        {p.archived
          ? <Row label={tx('service.project_settings.restore_this_project')} hint={tx('service.project_settings.it_returns_to_the_sidebar_its')}>
            <button type="button" class="btn" aria-busy={projectBusy} disabled={projectBusy} onClick={() => act.archiveProject(p.id, false)}>
              <Icon name="archive-restore" size={13} />
              {tx('service.project_settings.restore')}
            </button>
          </Row>
          : <Row label={tx('service.project_settings.archive_this_project')} hint={tx('service.project_settings.stops_its_agents_and_hides_it')}>
            <button type="button" class="btn" disabled={projectBusy} onClick={archive}><Icon name="archive" size={13} />{tx('service.project_settings.archive')}</button>
          </Row>}
        {/* Delete is always in sight. It is off until the project is archived, and its tip says so. */}
        <Row label={tx('service.project_settings.delete_this_project')} hint={tx('service.project_settings.hides_the_project_and_its_history')}>
          <span data-tip={p.archived ? undefined : tx('service.project_settings.archive_the_project_first')} data-tip-side="left">
            <button type="button" class="btn danger" disabled={projectBusy || !p.archived} onClick={del}>
              <Icon name="trash-2" size={13} />
              {tx('service.project_settings.delete_project')}
            </button>
          </span>
        </Row>
      </div>
    </Section>}
  </div>;
}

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
  useEffect(() => setDraft(undefined), [lead?.permission, requested]);
  const value = draft ?? (requested || lead?.permission || '');
  const change = async (mode: string) => {
    if (!lead || !scope || pending || mode === value) return;
    setDraft(mode);
    const stored = await act.setAgentConfig(lead.id, { permission: mode });
    if (!scope.isCurrent()) return;
    if (stored === true) markSaved();
    else setDraft(undefined);
  };
  // The lead's model and effort, by the same call as the composer's menus. Stage 2, part 8.
  const menus = scope && lead ? agentChoiceMenus(scope, lead.id) : undefined;
  const choicesBusy = !!scope && !!lead && agentChoicesPending(scope, lead.id);
  const harness = record?.harness ?? '';
  const machineId = record?.clientId ?? '';
  const signIns = useSignIns(SIGN_IN_HARNESSES.includes(harness) ? scope : null);
  const showSignIns = signInsOffered() && SIGN_IN_HARNESSES.includes(harness);
  const subscriptions = ofHarness(signIns.rows, harness);
  const [choiceDraft, setChoiceDraft] = useState<{ model: string; effort: string | undefined; signInId?: string }>();
  useEffect(() => setChoiceDraft(undefined), [lead?.id, record?.signInId, menus?.model?.id, menus?.effort?.id, menus?.pending]);
  const signInValue = choiceDraft?.signInId ?? record?.signInId ?? '';
  const harnessLabel = HARNESSES[harness]?.name ?? harness;
  const modelValue = choiceDraft?.model ?? menus?.model?.id ?? '';
  const efforts = choiceDraft ? menus?.models.find((m) => m.id === choiceDraft.model)?.efforts ?? [] : menus?.efforts ?? [];
  const effortValue = choiceDraft ? choiceDraft.effort ?? '' : menus?.effort?.id ?? '';
  const choose = async (model: string, effort: string | undefined, signInId?: string) => {
    if (!lead || !scope || choicesBusy) return;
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
            <td>{showSignIns && !interactive
              ? <select id="ps-sub" class="select" aria-label={tx('service.project_settings.lead_subscription')} value={signInValue}
                  disabled={!machineId || !modelValue || !signIns.ready || choicesBusy}
                  onChange={(e) => {
                    const id = e.currentTarget.value;
                    e.currentTarget.value = signInValue;
                    if (id !== signInValue) void choose(modelValue, effortValue || undefined, id);
                  }}>
                  {!subscriptions.some((x) => x.id === signInValue) &&
                    <option value={signInValue} disabled>{tx('signins.no_account')}</option>}
                  {subscriptions.map((x) => {
                    const usable = x.enabled && usableOn(x, machineId);
                    const state = x.enabled ? stateWord(stateOn(x, machineId)).word : tx('service.sub_state.turned_off');
                    return <option key={x.id} value={x.id} disabled={!usable}>{harnessLabel} · {x.name}{!usable && ' · ' + state}</option>;
                  })}
                </select>
              : harnessLabel}</td>
            <td>{interactive ? menus?.model?.label || record?.modelId || '—' :
              <select class="select" aria-label={tx('service.project_settings.lead_model')} value={modelValue} disabled={!menus?.models.length || choicesBusy}
                onChange={(e) => { const model = e.currentTarget.value; e.currentTarget.value = modelValue; if (model !== modelValue) chooseModel(model); }}>
                {!menus?.models.some((m) => m.id === modelValue) && <option value={modelValue} disabled>{menus?.model?.label ?? ''}</option>}
                {menus?.models.map((m) => <option key={m.id} value={m.id}>{m.label}</option>)}
              </select>}
            </td>
            <td>
              {interactive ? menus?.effort?.label || record?.effortId || '—' : efforts.length > 0
                ? <select class="select" aria-label={tx('service.project_settings.lead_effort')} value={effortValue} disabled={!modelValue || choicesBusy}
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
    <ModelsOfWork key={p.id} projectId={p.id} />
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
  const chosen = record.newAgentsClientId ?? p.machine;
  const [busy, setBusy] = useState(false);
  const repo = s.repos.find((r) => r.id === p.repo);
  const m = s.machines.find((x) => x.id === chosen);
  const choose = async (id: string) => {
    if (busy || id === chosen) return;
    setBusy(true);
    await saveSprintI((n) => { if (id === p.machine) delete n.newAgentsClientId; else n.newAgentsClientId = id; }, p.id);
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
            onKeyDown={(e) => { if (e.key === 'Enter') e.currentTarget.blur(); else if (e.key === 'Escape' && name !== p.name) { e.stopPropagation(); setName(p.name); } }} />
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
  const stepper = (value: number | undefined, lo: number, hi: number, less: string, more: string, set: (n: settings.ProjectSettings, v: number) => void, unit?: string) => <div class="wf-step">
    <button type="button" class="btn icon sm" aria-label={less} disabled={busy || value === undefined || value <= lo} onClick={() => save((n) => set(n, Math.max(lo, value! - 1)))}><Icon name="minus" size={13} /></button>
    <b class="num">{value ?? '—'}</b>
    <button type="button" class="btn icon sm" aria-label={more} disabled={busy || value === undefined || value >= hi} onClick={() => save((n) => set(n, Math.min(hi, value! + 1)))}><Icon name="plus" size={13} /></button>
    {unit && <span class="muted">{unit}</span>}
  </div>;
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
