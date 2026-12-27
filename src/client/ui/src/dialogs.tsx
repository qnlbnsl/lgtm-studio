import { modelOptions } from './model-options';
// Dialogs that belong to no single screen: the quick switcher, New project,
// the merge review, and provider sign-in.
import { useState, useEffect, useLayoutEffect, useMemo, useRef } from 'preact/hooks';
import type { ComponentChildren } from 'preact';
import { Icon, ago, cx, followed, go, store } from './lib';
import {
  projectOf, repoOf, teamOf, teamName, byId, HARNESSES, agentStatus, projectStatus, routeForAgent,
  HARNESS_ORDER, PERMISSION_MODES, permissionModesOf, offeredLevel, stageWord, isThisComputer,
} from './data';
import { homeTab } from './define';
import * as act from './actions';
import { PermissionLevel } from '@lgtm/api/agents';
import { InteractiveSupport, RunMode } from '@lgtm/api/harness_settings';
import { RunnerState } from '@lgtm/api/runners';
import { ProjectKind, type SessionBackupSummary } from '@lgtm/api/projects';
import { registrySignIn, verifiedOn } from './server/signins';
import { realLeadChoiceOptions, resolveRealLeadChoice, waitingLeadChoice } from './project-lead';
import { LeadSignInMenu, useLeadSignIn } from './signins';
import { StandingNotice, standingWord, useHarnessesInNeed } from './sign-in-notice';
import { useStanding } from './server/sign-in-standing';
import { Dialog, registerDialog, Avatar, Menu, type MenuItem } from './ui';
import { defaultFolderMachine, folderRejected } from './server/folders';
import { workflowsOffered } from './server/workflows';
import * as wf from './server/workflows';
import { usageOffered } from './server/usage';
import {
  actionReplayWindow, createProject, createRepository, projectIntent, repositoryIntent, withinReplayWindow, type ProjectIntent, type RepositoryIntent,
} from './server/agent-actions';
import { agentActionFailure, agentActionUnresolved, projectCreationFailure } from './server/agent-copy';
import { currentMachine, projectReady, retainedAgent } from './server/agent-records';
import { interactiveSupportText, leadRunMode } from './server/interactive';
import { useHarnessSettings } from './server/harness-settings';
import * as server from './server/sync';
import type { SessionScope } from './server/sync';
import { currentPermissionSettings } from './server/requests';
import type { Agent, DialogState, Project, State } from './types';
import { t as tx } from './texts';


// ---- quick switcher ---------------------------------------------------------------
// The real product ranks results with a small embedding model. The mock imitates it here,
// in one function: the query's words, stemmed and with filler words removed, are matched
// against each result's name and its wider text (a project's goal and sprints, a
// repository's description, an agent's role, team and activity). Results that cover more
// of the query rank higher; a word in the name counts more than a word in the text; a
// word that names a kind ("project", "agent", "repository") favours that kind; a project
// lead edges out other agents whose names match; and ties
// rank repositories, then projects, then agents.
const STOP = new Set('a an the of on in at to for and or is was were be been which what who where when how that this it its with from by my me i we our any some all was'.split(' '));
const KIND_WORDS: Record<string, string> = { repository: 'Repository', repositories: 'Repository', repo: 'Repository', repos: 'Repository', project: 'Project', projects: 'Project', team: 'Team', teams: 'Team', agent: 'Agent', agents: 'Agent' };
const KIND_ORDER: Record<string, number> = { Repository: 0, Project: 1, Team: 2, Agent: 3, Page: 4 };
const KIND_LABELS = {
  Repository: tx('dialogs.switcher.repository'),
  Project: tx('dialogs.switcher.project'),
  Team: tx('dialogs.switcher.team'),
  Agent: tx('dialogs.switcher.agent'),
  Page: tx('dialogs.switcher.page'),
};
const stem = (w: string) => w.replace(/(ing|ed|es|s)$/, '').replace(/(.)\1$/, '$1');
const words = (t: string | null | undefined) => (t || '').toLowerCase().split(/[^a-z0-9]+/).filter((w) => w && !STOP.has(w));
/** One row of the quick switcher. */
export interface SearchItem {
  kind: string; label: string; sub: string; text: string; to: string; icon?: string; mono?: boolean; note?: string; tone?: string | null;
  boost?: number; agent?: Agent; wrapOrigin?: boolean;
}
type SwitcherItem = SearchItem & { kind: keyof typeof KIND_LABELS };
export function searchScore(query: string, item: Pick<SearchItem, 'label' | 'text' | 'kind'> & { boost?: number | undefined }): number {
  const qw = words(query); if (!qw.length) return 0;
  const kinds = qw.filter((w) => KIND_WORDS[w]).map((w) => KIND_WORDS[w]);
  const terms = qw.filter((w) => !KIND_WORDS[w]).map(stem); if (!terms.length && !kinds.length) return 0;
  const name = new Set(words(item.label).map(stem)); const text = new Set(words(item.text).map(stem));
  const has = (set: Set<string>, t: string) => set.has(t) || (t.length > 3 && [...set].some((w) => w.startsWith(t)));
  let covered = 0, weight = 0;
  for (const t of terms) { if (has(name, t)) { covered++; weight += 3; } else if (has(text, t)) { covered++; weight += 1; } }
  if (terms.length && !covered) return 0;
  const cover = terms.length ? covered / terms.length : 1;
  return cover * 10 + weight + (kinds.includes(item.kind) ? 4 : 0) + (weight >= 3 ? item.boost || 0 : 0);
}
function Switcher({ s }: { s: State }) {
  const [q, setQ] = useState(''); const [i, setI] = useState(0); const list = useRef<HTMLDivElement>(null);
  const [selectedTo, setSelectedTo] = useState<string>();
  const all: SwitcherItem[] = [];
  for (const r of s.repos) {
    const missingRemote = r.remoteOmitted ? '—' : tx('dialogs.switcher.no_remote');
    all.push({
      kind: 'Repository', label: r.name, sub: r.remote || missingRemote,
      text: `${r.description || ''} ${r.remote || ''}`,
      to: '/r/' + r.id, icon: 'folder-git-2', mono: true, wrapOrigin: Boolean(r.remote),
    });
  }
  for (const p of s.projects.filter((x) => !x.archived)) {
    const st = projectStatus(s, p); const sp = s.sprints.filter((x) => x.project === p.id);
    all.push({ kind: 'Project', label: p.name, sub: repoOf(s, p).name, text: `${repoOf(s, p).name} ${p.goal || ''} ${p.branch || ''} ${sp.map((x) => x.name + ' ' + x.goal).join(' ')}`, note: st.tone === 'warn' ? st.word : stageWord(p.stage), tone: st.tone, to: `/p/${p.id}/${homeTab()}`, icon: 'kanban' });
  }
  for (const a of s.agents) {
    const p = projectOf(s, a.project); if (!p || p.archived) continue; const st = agentStatus(s, a); const t = a.team && teamOf(s, a.team);
    all.push({ kind: 'Agent', label: a.name, sub: `${p.name}${t ? ' · ' + teamName(t) : ''}`, text: `${a.role} ${t ? teamName(t) : ''} ${a.activity || ''} ${p.name} ${repoOf(s, p).name}`, boost: a.role === 'project-lead' ? 0.5 : 0, note: st.word, tone: st.tone, to: routeForAgent(s, a), agent: a });
  }
  // A team is a result of its own, and it opens the team's page (issue 1551).
  for (const t of s.teams) {
    const p = projectOf(s, t.project); if (!p || p.archived) continue;
    all.push({ kind: 'Team', label: teamName(t), sub: p.name, text: `${p.name} ${repoOf(s, p).name}`, to: `/p/${p.id}/team/${t.id}`, icon: 'users' });
  }
  // The pages are those that the sidebar links in this workspace, Usage and Workflows among them (issue 1551).
  const usagePage = usageOffered();
  const pages: [string, string, string][] = [['/home', tx('dialogs.switcher.home'), 'house'], ['/projects', tx('dialogs.switcher.all_projects'), 'table-2'], ['/machines', tx('dialogs.switcher.machines'), 'server'], ['/harnesses', tx('dialogs.switcher.harnesses'), 'key-round'],
    ...(usagePage ? [['/usage', tx('dialogs.switcher.usage'), 'gauge'] as [string, string, string]] : []),
    ...(workflowsOffered() ? [['/workflows', tx('workflows.list.title'), 'workflow'] as [string, string, string]] : []),
    ['/notifications', tx('dialogs.switcher.notifications'), 'smartphone'], ['/settings', tx('dialogs.switcher.service_settings'), 'settings']];
  for (const [to, label, icon] of pages) all.push({ kind: 'Page', label, sub: '', text: '', to, icon });
  for (const id of HARNESS_ORDER) {
    all.push({ kind: 'Page', label: HARNESSES[id]?.name ?? id, sub: '', text: tx('service.harnesses.harnesses'), to: `/harnesses?harness=${id}`, icon: 'key-round' });
  }
  const ql = q.trim();
  const found = ql
    ? all.map((x): [number, SwitcherItem] => [searchScore(ql, x), x]).filter(([n]) => n > 0).sort((a, b) => b[0] - a[0] || KIND_ORDER[a[1].kind]! - KIND_ORDER[b[1].kind]!).map(([, x]) => x)
    : all.filter((x) => x.kind === 'Repository' || x.kind === 'Project' || (x.kind === 'Agent' && x.tone === 'warn'));
  const limit = 14;
  const watchedIndex = found.findIndex((x) => x.to === selectedTo);
  const shown = found.slice(0, limit);
  if (watchedIndex >= limit) shown[limit - 1] = found[watchedIndex]!;
  const activeIndex = Math.max(0, Math.min(watchedIndex, limit - 1));
  const active = shown[activeIndex];
  const watchedActiveTo = active?.to;
  const watchedRepos = s.repos;
  useLayoutEffect(() => {
    if (selectedTo !== watchedActiveTo) setSelectedTo(watchedActiveTo);
  }, [selectedTo, watchedActiveTo]);
  useEffect(() => setI(0), [q]);
  useEffect(() => { list.current?.querySelector('[data-active="true"]')?.scrollIntoView({ block: 'nearest' }); }, [activeIndex, watchedActiveTo, watchedRepos]);
  const search = (value: string) => {
    if (value !== q) setSelectedTo(undefined);
    setQ(value);
  };
  const select = (index: number) => {
    setSelectedTo(shown[index]?.to);
  };
  // A pick is a link, also by the keyboard, so the view it opens offers Back (issue 1616).
  const pick = (x: SearchItem) => { act.closeDialog(); followed(); go(x.to); };
  const key = (e: KeyboardEvent) => {
    if (e.key === 'ArrowDown') { e.preventDefault(); select(Math.min(shown.length - 1, activeIndex + 1)); }
    else if (e.key === 'ArrowUp') { e.preventDefault(); select(Math.max(0, activeIndex - 1)); }
    else if (e.key === 'Enter' && active) { e.preventDefault(); pick(active); }
    else if (e.key === 'Escape') act.closeDialog();
  };
  return <div class="scrim" style="place-items:start center;padding-top:12vh" onPointerDown={(e) => { if (e.target === e.currentTarget) act.closeDialog(); }}>
    <div class="dialog" role="dialog" aria-modal="true" aria-label={tx('dialogs.switcher.find_project_or_agent')} style="width:min(620px,100%)">
      <div class="search" style="padding:10px 12px;border-bottom:1px solid var(--color-line)">
        <Icon name="search" size={16} class="faint" />
        <input autofocus class="input lg" style="border:0;box-shadow:none;padding-left:34px;font-size:var(--text-lg)" placeholder={tx('dialogs.switcher.search_repositories_projects_and_agents')} aria-label={tx('dialogs.switcher.find_project_or_agent')} value={q} onInput={(e) => search(e.currentTarget.value)} onKeyDown={key} ref={(el) => { el && setTimeout(() => el.focus(), 0); }} />
        <kbd>{tx('terminal.keyboard.esc')}</kbd>
      </div>
      <div ref={list} style="overflow:auto;padding:4px;max-height:min(52vh,460px)" role="listbox">
        {shown.length === 0 && <div class="empty" data-empty><strong>{tx('dialogs.switcher.nothing_matches_q', { q })}</strong></div>}
        {shown.map((x, n) => <button type="button" key={x.kind + x.to} role="option" aria-selected={n === activeIndex} data-active={n === activeIndex} class="menu-item" style="min-height:34px" onMouseEnter={() => select(n)} onClick={() => pick(x)}>
          {x.agent ? <Avatar agent={x.agent} s={s} size="sm" /> : <Icon name={x.icon!} size={15} class="faint" />}
          <span class={cx(x.mono && 'mono')} style="font-weight:var(--weight-medium)">{x.label}</span>
          <span
            class={cx('muted grow', !x.wrapOrigin && 'truncate')}
            style={x.wrapOrigin ? { whiteSpace: 'normal', overflowWrap: 'anywhere' } : undefined}
          >{x.sub}</span>
          {x.note && <span class={cx(x.tone === 'warn' && 'warn-text', x.tone === 'error' && 'error-text', !x.tone && 'faint')} style="font-size:var(--text-sm)">
            {x.note}
          </span>}
          <span class="faint" style="font-size:var(--text-xs);width:64px;text-align:right">{KIND_LABELS[x.kind]}</span>
        </button>)}
      </div>
      <div class="dialog-foot" style="justify-content:flex-start;color:var(--color-muted);font-size:var(--text-sm);padding-block:8px">
        <span class="row">{tx('dialogs.switcher.code_2_move', { code: <kbd>↑</kbd>, code_2: <kbd>↓</kbd> })}</span>
        <span class="row">{tx('dialogs.switcher.code_open', { code: <kbd>{tx('dialogs.switcher.enter')}</kbd> })}</span>
      </div>
    </div>
  </div>;
}
registerDialog('switcher', Switcher);

// ---- new project ------------------------------------------------------------------
interface DialogProps { s: State; d: DialogState }
function NewProject({ s, d }: DialogProps) {
  // DialogHost keeps the component mounted when one dialog replaces another of the same type.
  const activation = useRef({ dialog: d, key: 0 });
  if (activation.current.dialog !== d) activation.current = { dialog: d, key: activation.current.key + 1 };
  return <RealNewProject key={activation.current.key} s={s} d={d} />;
}

// ---- new project with a real lead ---------------------------------------------------
// One click freezes the whole submission. A new name first creates the repository, and the project
// keeps the repository that the reply confirmed. Each stage keeps its own request key, so an explicit
// click after a lost reply sends the same request again. An edit replaces only the stages it changes.
const NEW_REPOSITORY = '__new';
const NO_REPOSITORY = '__none';
const DEFAULT_LEAD_HARNESS = 'claude';
// The lead's permission level is part of the pick. A new harness or model keeps it.
interface LeadPick { harness?: string; modelId?: string; modelLabel?: string; effortId?: string; effortLabel?: string; permissionLevel?: PermissionLevel; signInId?: string }
// Once the form was submitted, Run on and Repository each keep their own selection, and only an explicit choice of
// the person in that selector replaces one. The fact is part of the form, so every path that carries the form carries it.
// The merge target is a branch name, or empty for the repository's main branch. The line of the plan comes with the dialog.
interface RecoveryPick { scope: SessionScope; lookup: string; agentId: string; backupId: string; disconnectedStartId: string; projectName: string }
interface CreationForm { recovery?: RecoveryPick; explicitHarness?: boolean; goal: string; runnerId: string; repo: string; name: string; lead: LeadPick; runMode?: RunMode; mergeTarget: string; workflowId?: string; planGoalId?: string; submitted: boolean }
interface RepositoryStage { intent: RepositoryIntent; confirmed?: { repositoryId: string; folderId: string } }
interface ProjectStage { intent: ProjectIntent; receipt?: { projectId: string; leadAgentId: string } }
// What the Add to round trip hands back: the form, and the retained requests with the session that their keys belong to.
// A request that was in flight is aborted when the dialog closes, so it comes back without a result and stays replayable.
interface CreationDraft { form: CreationForm; scope: server.SessionScope | null; repository: RepositoryStage | null; project: ProjectStage | null }
type CreationProgress = { phase: 'sending'; controller: AbortController } | { phase: 'joining'; stage: ProjectStage };
type CreationStep =
  | { kind: 'repository'; stage?: RepositoryStage }
  | { kind: 'project'; stage: ProjectStage }
  | { kind: 'project'; stage?: undefined; body: ProjectIntent['body'] };

function sameLead(a: LeadPick, b: LeadPick): boolean {
  return a.harness === b.harness && a.modelId === b.modelId && a.effortId === b.effortId && a.permissionLevel === b.permissionLevel && a.signInId === b.signInId;
}
// The lead's harness is the one the person chose. Without a choice it is Claude Code when the machine offers it,
// and otherwise the first harness that the machine offers. `needy` holds the harnesses whose sign-in does not work there,
// and one of them is shown only when the machine offers none.
function leadHarness(lead: LeadPick, offered: readonly { harness: string }[], needy: readonly { harness: string }[] = []): string {
  if (lead.harness !== undefined) return lead.harness;
  const options = offered.length ? offered : needy;
  return options.some((c) => c.harness === DEFAULT_LEAD_HARNESS) ? DEFAULT_LEAD_HARNESS : options[0]?.harness ?? DEFAULT_LEAD_HARNESS;
}
// The time left before a retained request may no longer replay its key, by wall time and by elapsed time.
function replayLeft(intent: RepositoryIntent | ProjectIntent): number {
  return actionReplayWindow - Math.max(Date.now() - intent.firstWall, performance.now() - intent.firstElapsed);
}
// A timer cannot follow a wall clock that jumps, so an open replay window is checked again at this interval.
const replayCheckInterval = 1000;

// The level that New project chooses first: the owner's default level of a new lead, or Automatic review while the
// server sends no permission settings (stage 1, part 2).
const defaultLeadLevel = (scope: SessionScope | null): PermissionLevel =>
  (scope && currentPermissionSettings(scope)?.leadLevel) || PermissionLevel.AUTOMATIC_REVIEW;

// The workflows that a project can take, the repository's own before the global and the shipped ones, and the one that it takes without a pick.
function useProjectWorkflows(scope: SessionScope | null, repositoryId: string): { list: { id: string; name: string }[]; own: string } {
  const [read, setRead] = useState<{ entries: wf.DefinitionEntry[]; choices: Record<string, string> }>({ entries: [], choices: {} });
  useEffect(() => {
    if (!scope || !wf.workflowsOffered()) return;
    let active = true;
    wf.listDefinitions().then((r) => { if (active && scope.isCurrent()) setRead({ entries: r.entries, choices: Object.fromEntries(r.choices.map((c) => [c.repositoryId, c.workflowId])) }); }, () => {});
    return () => { active = false; };
  }, [scope]);
  const list = wf.workflowsFor(read.entries, repositoryId).map((e) => ({ id: e.ref!.id, name: e.name || e.ref!.id }));
  return { list, own: read.choices[repositoryId] || 'build-loop' };
}

function RealNewProject({ s, d }: DialogProps) {
  const carried: CreationDraft | undefined = d.draft;
  const [scope] = useState(server.captureSession);
  const defaults = useHarnessSettings(scope);
  const returnedMachine: string | undefined = d.machine;
  const returnedRepo: string | undefined = d.repo;
  const attachmentChanged = carried && (
    (returnedMachine !== undefined && returnedMachine !== carried.form.runnerId) ||
    (returnedRepo !== undefined && returnedRepo !== carried.form.repo)
  );
  // A changed attachment is an explicit edit. Retained requests require the same attachment and session.
  const resumed = !!scope && carried?.scope === scope && !attachmentChanged ? carried : undefined;
  const initial = (): CreationForm => {
    if (carried) return attachmentChanged ? {
      ...carried.form,
      runnerId: returnedMachine ?? carried.form.runnerId,
      repo: returnedRepo ?? carried.form.repo,
    } : carried.form;
    return {
      goal: d.goal || '',
      runnerId: defaultFolderMachine(s.machines, d.machine),
      repo: d.repo || s.repos[0]?.id || NEW_REPOSITORY,
      name: d.newRepo ?? '',
      lead: { ...d.lead },
      mergeTarget: d.mergeTarget ?? '',
      ...(d.planGoal && { planGoalId: d.planGoal }),
      submitted: false,
    };
  };
  const form = useRef<CreationForm | null>(null);
  if (!form.current) form.current = initial();
  const [, renderForm] = useState(form.current);
  const repository = useRef<RepositoryStage | null>(resumed?.repository ?? null);
  const project = useRef<ProjectStage | null>(resumed?.project ?? null);
  // A receipt that was waiting for its records keeps waiting, so the round trip cannot start a second project.
  const creation = useRef<CreationProgress | null>(resumed?.project?.receipt ? { phase: 'joining', stage: resumed.project } : null);
  const [progress, renderProgress] = useState(creation.current);
  const [, recheck] = useState({});
  const [feedback, setFeedback] = useState('');
  const { goal, runnerId, repo, name, mergeTarget } = form.current;

  const lead = form.current.lead;
  const flows = useProjectWorkflows(scope, repo === NEW_REPOSITORY || repo === NO_REPOSITORY ? '' : repo);
  // The owner's pick. A project without a repository starts with one agent that writes, and any other with the repository's choice.
  const workflowFor = (f: CreationForm): string | undefined => f.workflowId ?? (f.repo === NO_REPOSITORY && flows.list.some((x) => x.id === 'one-writer') ? 'one-writer' : undefined);

  const isCurrent = () => !!scope?.isCurrent() && store.state.dialog === d;
  const setProgress = (next: CreationProgress | null) => {
    const previous = creation.current;
    creation.current = next;
    if (previous?.phase === 'sending' && previous !== next) previous.controller.abort();
    renderProgress(next);
  };
  const edit = (patch: Partial<CreationForm>) => {
    const previous = form.current!;
    const next = { ...previous, ...patch };
    const repositoryChanged = next.runnerId !== previous.runnerId || next.repo !== previous.repo ||
      (next.repo === NEW_REPOSITORY && next.name !== previous.name);
    // A workflow belongs to its repository, so another repository starts with its own choice.
    if (next.repo !== previous.repo) next.workflowId = undefined;
    if (repositoryChanged || next.lead.harness !== previous.lead.harness || next.lead.signInId !== previous.lead.signInId ||
        next.runMode === RunMode.INTERACTIVE) next.recovery = undefined;
    const projectChanged = repositoryChanged || next.recovery !== previous.recovery || next.explicitHarness !== previous.explicitHarness || next.goal !== previous.goal || !sameLead(next.lead, previous.lead) ||
      next.runMode !== previous.runMode || next.mergeTarget !== previous.mergeTarget || next.workflowId !== previous.workflowId;
    if (!repositoryChanged && !projectChanged && next.name === previous.name) return;
    form.current = next;
    const waiting = creation.current?.phase === 'joining';
    if (projectChanged && !waiting) {
      const stopped = repositoryChanged || !!project.current;
      if (repositoryChanged) repository.current = null;
      project.current = null;
      if (stopped && creation.current?.phase === 'sending') setProgress(null);
    }
    if (!waiting) setFeedback('');
    renderForm(next);
  };

  const runModeFor = (harness: string, support: InteractiveSupport | undefined, picked?: RunMode) =>
    leadRunMode(support, defaults?.harnesses.find((item) => item.harness === harness)?.runMode, picked);
  const freshChoice = (f: CreationForm) => {
    if (!scope || currentMachine(scope, f.runnerId)?.state !== RunnerState.ONLINE || standing?.held) return undefined;
    const pick = f.lead;
    const { modelId, effortId, permissionLevel } = pick;
    const waits = waitingLeadChoice(standing, permissionLevel ?? defaultLeadLevel(scope));
    if (waits) return modelId === undefined && effortId === undefined && !f.recovery ? { ...waits, runMode: RunMode.ACP } : undefined;
    const harness = leadHarness(pick, realLeadChoiceOptions(scope, f.runnerId));
    const choice = resolveRealLeadChoice(scope, f.runnerId, {
      harness, signInId: leadSignIn.id, ...(modelId !== undefined && { modelId }), ...(effortId !== undefined && { effortId }),
      permissionLevel: permissionLevel ?? defaultLeadLevel(scope), defaultLevel: defaultLeadLevel(scope),
    });
    const support = realLeadChoiceOptions(scope, f.runnerId, leadSignIn.id).find((option) => option.harness === harness)?.interactiveSupport;
    return choice && { ...choice, signInId: leadSignIn.id, runMode: runModeFor(harness, support, f.runMode) ?? (f.explicitHarness ? RunMode.ACP : undefined) };
  };
  const freshProject = (f: CreationForm): ProjectIntent['body'] | undefined => {
    const choice = freshChoice(f);
    const checkpoint = currentCheckpoint(f.recovery);
    if (!choice || (f.recovery && !checkpoint)) return undefined;
    // A repository that the first stage just confirmed needs no watch. A watched one needs the current snapshot.
    const snapshot = f.repo === NEW_REPOSITORY ? undefined : server.currentRepositorySnapshot();
    const without = f.repo === NO_REPOSITORY;
    const repositoryId = without ? '' : f.repo === NEW_REPOSITORY ? repository.current?.confirmed?.repositoryId
      : snapshot && byId(snapshot.repos, f.repo)?.folders[f.runnerId] ? f.repo : undefined;
    if (!repositoryId && !without) return undefined;
    const target = f.mergeTarget.trim();
    return {
      runnerId: f.runnerId, ...(without ? { withoutRepository: true } : { repositoryId }), goal: f.goal,
      ...(workflowFor(f) && { workflowId: workflowFor(f) }), harness: choice.harness,
      ...(checkpoint && { recoverAgentId: checkpoint.agentId, recoverBackupId: checkpoint.backupId,
        recoverDisconnectedStartId: checkpoint.disconnectedStartId }),
      ownerHarnessDefault: !!f.explicitHarness && !!scope && registrySignIn(scope, choice.signInId) && choice.modelId === undefined && choice.effortId === undefined && choice.runMode === RunMode.ACP,
      ...(target && !without && { mergeTarget: target }),
      ...(f.planGoalId && { planGoalId: f.planGoalId }),
      ...(choice.modelId !== undefined && { modelId: choice.modelId }),
      ...(choice.effortId !== undefined && { effortId: choice.effortId }),
      permissionLevel: choice.permissionLevel,
      runMode: choice.runMode,
      // The lead's sign-in: the owner's pick, or the preferred sign-in of its harness on its machine (stage 2, part 6, rule 42).
      ...(choice.signInId !== undefined && { signInId: choice.signInId, signInPreferred: f.lead.signInId === undefined }),
    };
  };
  // A retained request replays before any current check. A fresh request needs current eligibility.
  const nextStep = (f: CreationForm): CreationStep | undefined => {
    if (!scope || !f.goal.trim() || (f.repo === NEW_REPOSITORY && !f.name.trim())) return undefined;
    const repositoryStage = repository.current;
    if (f.repo === NEW_REPOSITORY && !repositoryStage?.confirmed) {
      if (repositoryStage && withinReplayWindow(repositoryStage.intent)) return { kind: 'repository', stage: repositoryStage };
      return freshChoice(f) ? { kind: 'repository' } : undefined;
    }
    const projectStage = project.current;
    if (projectStage && !projectStage.receipt && withinReplayWindow(projectStage.intent)) return { kind: 'project', stage: projectStage };
    const body = freshProject(f);
    return body && { kind: 'project', body };
  };

  const finishJoin = () => {
    const waiting = creation.current;
    if (waiting?.phase !== 'joining' || !isCurrent()) return;
    const { receipt, intent } = waiting.stage;
    if (!receipt || !projectReady(receipt.projectId, receipt.leadAgentId)) return;
    const joined = store.state.projects.some((p) =>
      p.id === receipt.projectId && p.lead === receipt.leadAgentId && p.repo === (intent.body.repositoryId ?? ''));
    if (!joined) return;
    creation.current = null;
    project.current = null;
    act.closeDialog();
    // Another workflow can have no phases, so its project opens at the view that fits it.
    go(`/p/${receipt.projectId}` + ((intent.body.workflowId || flows.own) === 'build-loop' ? '/end-result' : ''));
    // The server chose the project's branch when it created the project.
    const branch = server.projectRecord(receipt.projectId)?.branch;
    if (branch) act.toast(tx('repositories.new_project.works_on_branch', { branch }));
  };
  useLayoutEffect(finishJoin);

  const failed = (error: unknown, drop: () => void, text = agentActionFailure) => {
    if (!scope || server.expireSession(scope, error)) return;
    setProgress(null);
    if (!agentActionUnresolved(error)) drop();
    setFeedback(text(error));
  };
  const sendProject = async (stage: ProjectStage) => {
    if (!scope) return;
    project.current = stage;
    const controller = new AbortController();
    const sending = { phase: 'sending', controller } as const;
    setProgress(sending);
    const current = () => isCurrent() && project.current === stage && creation.current === sending;
    try {
      const reply = await createProject(stage.intent, { scope, signal: controller.signal, isCurrent: current });
      if (!reply || !current()) return;
      if (!reply.projectId || !reply.leadAgentId) {
        setProgress(null);
        setFeedback(folderRejected);
        return;
      }
      const accepted = { ...stage, receipt: { projectId: reply.projectId, leadAgentId: reply.leadAgentId } };
      project.current = accepted;
      setProgress({ phase: 'joining', stage: accepted });
      finishJoin();
    } catch (error) {
      if (current()) failed(error, () => { if (project.current === stage) project.current = null; }, projectCreationFailure);
    }
  };
  const sendRepository = async (stage: RepositoryStage, submission: CreationForm) => {
    if (!scope) return;
    repository.current = stage;
    const controller = new AbortController();
    const sending = { phase: 'sending', controller } as const;
    setProgress(sending);
    const current = () => isCurrent() && repository.current === stage && creation.current === sending;
    try {
      const reply = await createRepository(stage.intent, { scope, signal: controller.signal, isCurrent: current });
      if (!reply || !current()) return;
      const saved = reply.repository;
      const folder = reply.folder;
      if (!saved?.id || !folder?.id || folder.runnerId !== stage.intent.body.runnerId ||
          !saved.folders.some((f) => f.id === folder.id && f.runnerId === folder.runnerId)) {
        setProgress(null);
        setFeedback(folderRejected);
        return;
      }
      repository.current = { ...stage, confirmed: { repositoryId: saved.id, folderId: folder.id } };
      setProgress(null);
      // The project starts only from the unchanged submission and its current eligibility.
      const body = form.current === submission ? freshProject(submission) : undefined;
      if (body) void sendProject({ intent: projectIntent(body) });
    } catch (error) {
      if (current()) failed(error, () => { if (repository.current === stage) repository.current = null; });
    }
  };
  // The retained requests that have no result yet. Only these can replay, and only within their window.
  const unsettled = () => [
    ...(repository.current && !repository.current.confirmed ? [repository.current.intent] : []),
    ...(project.current && !project.current.receipt ? [project.current.intent] : []),
  ];
  const create = () => {
    if (!scope || !isCurrent() || creation.current) return;
    if (repository.current && !repository.current.confirmed && !withinReplayWindow(repository.current.intent)) repository.current = null;
    if (project.current && !project.current.receipt && !withinReplayWindow(project.current.intent)) project.current = null;
    const step = nextStep(form.current!);
    if (!step) {
      // A discarded request can change the button, so it renders again.
      recheck({});
      return;
    }
    // The submission is the form as submitted, so a later edit is a different object and stops the chain.
    if (!form.current!.submitted) form.current = { ...form.current!, submitted: true };
    const submission = form.current!;
    setFeedback('');
    if (step.kind === 'repository') {
      void sendRepository(step.stage ?? { intent: repositoryIntent({ runnerId: submission.runnerId, name: submission.name }) }, submission);
    } else {
      void sendProject(step.stage ?? { intent: projectIntent(step.body) });
    }
  };

  useLayoutEffect(() => () => {
    if (creation.current?.phase === 'sending') creation.current.controller.abort();
  }, []);
  // The button follows a replay window that ends without an edit or a watch update. The window is measured by wall
  // time and by elapsed time, and a timer follows only elapsed time. So the dialog checks the window at an interval
  // and when the tab is shown again, and renders when a window has ended.
  useEffect(() => {
    if (creation.current) return;
    const open = unsettled().filter((intent) => replayLeft(intent) > 0);
    if (!open.length) return;
    const check = () => { if (open.some((intent) => replayLeft(intent) <= 0)) recheck({}); };
    const shown = () => { if (document.visibilityState === 'visible') check(); };
    const timer = setInterval(check, replayCheckInterval);
    document.addEventListener('visibilitychange', shown);
    return () => {
      clearInterval(timer);
      document.removeEventListener('visibilitychange', shown);
    };
  });
  // Before the first submission, a machine or repository that leaves the workspace leaves the form as well.
  useLayoutEffect(() => {
    if (form.current!.submitted) return;
    const patch: Partial<CreationForm> = {};
    if (!byId(s.machines, runnerId)) patch.runnerId = defaultFolderMachine(s.machines, d.machine);
    if (repo !== NEW_REPOSITORY && repo !== NO_REPOSITORY && !byId(s.repos, repo)) patch.repo = s.repos[0]?.id ?? NEW_REPOSITORY;
    if ((patch.runnerId !== undefined && patch.runnerId !== runnerId) || (patch.repo !== undefined && patch.repo !== repo)) edit(patch);
  });

  const m = byId(s.machines, runnerId); const r = byId(s.repos, repo);
  const isNew = repo === NEW_REPOSITORY;
  const without = repo === NO_REPOSITORY;
  const hasRepo = isNew || without || !!r?.folders[runnerId];
  const options = scope ? realLeadChoiceOptions(scope, runnerId) : [];
  // A harness whose sign-in does not work on the machine stays in the menu with its state.
  const needy = useHarnessesInNeed(scope, s, runnerId, options.map((c) => c.harness));
  const harness = leadHarness(lead, options, needy);
  const leadSignIn = useLeadSignIn(harness, runnerId, lead.signInId);
  const standing = useStanding(scope, s, 'new-project', harness, runnerId, lead.signInId);
  const recovery = form.current.recovery;
  const account = leadSignIn.rows.find((row) => row.id === leadSignIn.id);
  const verified = account && verifiedOn(account, runnerId);
  const portable = harness === 'claude' || harness === 'codex';
  const lookup = !isNew && !without && hasRepo && verified && portable ? JSON.stringify([repo, runnerId, harness, leadSignIn.id]) : '';
  const [refresh, setRefresh] = useState(0);
  // Losing verification and regaining it starts a new read even when the lookup key returns to its old value.
  const request = useMemo(() => ({ scope, lookup, refresh }), [scope, lookup, refresh]);
  const [result, setResult] = useState<{ request: typeof request; backups?: SessionBackupSummary[] }>();
  const listing = result?.request === request ? result : undefined;
  const backups = listing?.backups ?? [];
  // A new response may rename a machine. It cannot change the snapshot or the start the owner agreed to stop.
  const currentCheckpoint = (pick?: RecoveryPick) => pick && pick.scope === scope && pick.lookup === lookup && pick.backupId
    ? backups.find((b) => b.agentId === pick.agentId && b.backupId === pick.backupId && b.disconnectedStartId === pick.disconnectedStartId)
    : undefined;
  const selected = currentCheckpoint(recovery);
  useEffect(() => {
    if (!scope || !lookup || !leadSignIn.id) return;
    const cancel = new AbortController();
    const receive = (backups?: SessionBackupSummary[]) => {
      if (!cancel.signal.aborted && scope.isCurrent()) setResult({ request, backups });
    };
    void scope.clients.projects.listSessionBackups({repositoryId: repo, signInId: leadSignIn.id, harness, includeDisconnected: true}, {signal: cancel.signal})
      .then((r) => receive(r.backups), () => receive());
    return () => cancel.abort();
  }, [request]);

  const report = scope && realLeadChoiceOptions(scope, runnerId, leadSignIn.id).find((choice) => choice.harness === harness);
  const offered = report?.result;
  const description = offered?.case === 'description' ? offered.value : undefined;
  const accountDescription = description;
  const canChooseModel = !!description;
  const busy = !!progress;
  const canCreate = !busy && !!nextStep(form.current);
  // Without a sign-in of the harness in Studio, the form says that no harness is signed in, as before.
  const notice = m?.status === 'online' && standing && (standing.signIn || lead.harness !== undefined) ? standing : undefined;
  const why = feedback || (notice && notice.kind !== 'works' && !description ? null : !m ? null : m.status !== 'online' ? tx('dialogs.real_new_project.name_is_offline', { name: m.name })
    : !description ? tx('dialogs.real_new_project.no_signed_in_subscription_is_available') : null);
  const harnessLabel = (id: string) => HARNESSES[id]?.name ?? id;
  const harnessName = harnessLabel(harness);
  const models = modelOptions(accountDescription?.models ?? []);
  const efforts = !accountDescription ? [] : lead.modelId === undefined ? accountDescription.defaultModelEfforts
    : models.find((o) => o.id === lead.modelId)?.efforts ?? [];
  // A model and an effort belong to their harness, so a new harness clears them, and a new model keeps the harness.
  const pickLead = (next: LeadPick, explicitHarness = form.current!.explicitHarness) => edit({ explicitHarness, lead: { ...next, ...(lead.permissionLevel !== undefined && { permissionLevel: lead.permissionLevel }) } });
  // PERMISSION_MODES lists the levels in the order of the contract's values, which start at 1.
  // A level that the harness does not offer gives way to the saved default, or the next lower offered level (second review m1).
  const level = PERMISSION_MODES[offeredLevel(description?.levels, lead.permissionLevel ?? defaultLeadLevel(scope), defaultLeadLevel(scope)) - 1]!;
  const sameHarness: LeadPick = { ...(lead.harness !== undefined && { harness: lead.harness }), ...(lead.signInId !== undefined && { signInId: lead.signInId }) };
  const shown = (list: readonly { id: string; label: string }[], id: string | undefined, saved: string | undefined, empty: string) => {
    const option = id === undefined ? undefined : list.find((o) => o.id === id);
    return option ? option.label || option.id : saved || id || empty;
  };
  const trigger = (label: string, icon?: string) => <>{icon && <Icon name={icon} size={14} />}<span class="truncate" title={label}>{label}</span><Icon name="chevron-down" size={12} /></>;
  // A setting shown as a chip: a native control, so the keyboard and a screen reader treat it as the field it is.
  const chip = (icon: string, control: ComponentChildren, tip?: string, menu = true) => <span class={cx('np-field', menu && 'np-select')} data-tip={tip}>
    <Icon name={icon} size={14} />{control}{menu && <Icon name="chevron-down" size={12} />}
  </span>;
  const pickCheckpoint = (b: SessionBackupSummary) => {
    if (!scope) return;
    edit({ recovery: { scope, lookup, agentId: b.agentId, backupId: b.backupId, disconnectedStartId: b.disconnectedStartId, projectName: b.projectName }, runMode: RunMode.ACP });
  };
  // A checkpoint names the earlier project that it continues, that project's goal when the website knows it, and where and when it was saved.
  const checkpointRow = (b: SessionBackupSummary): MenuItem => ({
    id: 'checkpoint:' + b.agentId, label: b.projectName, checked: b.agentId === selected?.agentId, onSelect: () => pickCheckpoint(b),
    hint: <>
      {s.projects.find((p) => p.lead === b.agentId)?.goal && <span class="np-checkpoint-goal">{s.projects.find((p) => p.lead === b.agentId)!.goal}</span>}
      <span class="np-checkpoint-meta">
        {b.savedAt ? tx('recovery.saved', { machine: b.machineName, ago: ago(Number(b.savedAt.seconds) * 1000) }) : b.machineName}
        {b.disconnectedStartId && <span class="badge warn">{tx('recovery.offline')}</span>}
      </span>
    </>,
  });
  const checkpointStatus = !portable ? tx('recovery.unsupported', { harness: harnessName })
    : !verified ? tx('recovery.unverified')
    : !listing ? null
    : !listing.backups ? tx('recovery.unavailable')
    : !backups.length ? tx('recovery.empty') : null;
  const conversationItems = (): MenuItem[] => [
    { id: 'fresh', icon: 'plus', label: tx('recovery.fresh'), checked: !recovery, onSelect: () => edit({ recovery: undefined }) },
    { id: 'sep', sep: true },
    { id: 'earlier', heading: tx('recovery.earlier') },
    ...(portable && verified && !listing ? [{ id: 'loading', label: tx('recovery.loading'), disabled: true }]
      : checkpointStatus ? [{ id: 'status', label: tx('recovery.none'), why: checkpointStatus, disabled: true }]
      : backups.map(checkpointRow)),
    ...(listing ? [{ id: 'sep-2', sep: true }, { id: 'refresh', icon: 'refresh-cw', label: tx('recovery.refresh'), onSelect: () => setRefresh((value) => value + 1) }] : []),
  ];
  // What the owner must know before creating: a picked checkpoint's state, and why Create project is unavailable.
  const recoveryNote = !recovery ? null
    : !verified ? <small>{tx('recovery.unverified')}</small>
    : !listing ? <small role="status">{tx('recovery.loading')}</small>
    : !listing.backups ? <small role="status">{tx('recovery.unavailable')}</small>
    : !selected ? <span role="alert" class="callout warn">{tx('recovery.changed')}</span>
    : <>
      <small>{tx('recovery.checkout')}</small>
      {selected.disconnectedStartId && <div role="alert" class="callout warn">{tx('recovery.takeover', { machine: selected.machineName })}</div>}
    </>;
  const runMode = runModeFor(harness, report?.interactiveSupport, form.current.runMode);
  const interactiveOffered = report?.interactiveSupport === InteractiveSupport.AVAILABLE;
  const runModeReason = interactiveOffered ? undefined : interactiveSupportText(report?.interactiveSupport);
  return <Dialog title={tx('dialogs.real_new_project.new_project')} size="new-project" onClose={act.closeDialog} onSubmit={create} initialFocus="#np-goal">
    <div class="np-place" role="group" aria-label={tx('dialogs.real_new_project.where')}>
      {chip('server', <select id="np-machine" aria-label={tx('dialogs.real_new_project.run_on')} value={runnerId} onChange={(e) => edit({ runnerId: e.currentTarget.value })}>
        {!m && <option value="" />}
        {s.machines.map((x) => <option value={x.id} disabled={x.status !== 'online'}>
          {x.name}
          {x.status !== 'online' ? (" " + tx('dialogs.real_new_project.offline')) : isThisComputer(s, x) ? (" " + tx('dialogs.real_new_project.this_computer')) : ''}
        </option>)}
      </select>)}
      <span class="np-sep" aria-hidden="true">/</span>
      {chip('folder-git-2', <select id="np-repo" aria-label={tx('dialogs.real_new_project.repository')} value={repo} onChange={(e) => edit({ repo: e.currentTarget.value })}>
        {s.repos.map((x) => <option value={x.id}>{x.name}{m && !x.folders[runnerId] ? (" " + tx('dialogs.real_new_project.not_on_name', { name: m.name })) : ''}</option>)}
        <option value={NEW_REPOSITORY}>{tx('dialogs.real_new_project.new_repository')}</option>
        <option value={NO_REPOSITORY}>{tx('app.project_tree.no_repository')}</option>
      </select>)}
      {isNew && chip('pencil', <input id="np-newrepo" class="np-name" aria-label={tx('dialogs.real_new_project.new_repository_name')} placeholder={tx('dialogs.real_new_project.new_repository_name')}
        value={name} autocomplete="off" spellcheck={false} onInput={(e) => edit({ name: e.currentTarget.value })} />, undefined, false)}
      {!without && <><span class="np-sep" aria-hidden="true">→</span>
      {chip('git-merge', <input id="np-merge" aria-label={tx('repositories.code.merge_into')} value={mergeTarget} placeholder={r?.main || tx('dialogs.real_new_project.main')}
        autocomplete="off" spellcheck={false} onInput={(e) => edit({ mergeTarget: e.currentTarget.value })} />, undefined, false)}</>}
    </div>
    <div class="np-composer">
      <textarea id="np-goal" rows={3} aria-label={tx('dialogs.real_new_project.goal')} placeholder={tx('dialogs.real_new_project.goal')} value={goal}
        onInput={(e) => edit({ goal: e.currentTarget.value })}
        onKeyDown={(e) => { if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) { e.preventDefault(); create(); } }} />
      <div class="np-tools">
        <div class="np-lead" role="group" aria-label={tx('dialogs.real_new_project.project_lead')}>
          <Menu class="pick" label={tx('dialogs.real_new_project.harness')} disabled={!options.length && !needy.length} trigger={trigger(harnessName, 'bot')} items={[...options.map((c) => ({ id: c.harness })), ...needy.map(({ harness, kind }) => ({ id: harness, hint: standingWord(kind) }))].map(({ id, ...more }) => (
            { ...more, label: harnessLabel(id), checked: id === harness, onSelect: () => { pickLead({ harness: id }, true); } }
          ))} />
          <Menu class="pick" label={tx('dialogs.real_new_project.model')} disabled={!canChooseModel && lead.modelId === undefined} trigger={trigger(shown(models, lead.modelId, lead.modelLabel, tx('dialogs.lead_setup.model')))} items={[
            { label: tx('dialogs.real_new_project.harness_default'), checked: lead.modelId === undefined, onSelect: () => pickLead(sameHarness) },
            ...models.map((o) => ({ label: o.label || o.id, checked: o.id === lead.modelId, onSelect: () => pickLead({ ...sameHarness, modelId: o.id, modelLabel: o.label || o.id }) })),
          ]} />
          <Menu class="pick" label={tx('dialogs.real_new_project.effort')} disabled={!description || !efforts.length} trigger={trigger(shown(efforts, lead.effortId, lead.effortLabel, tx('dialogs.lead_setup.effort')))} items={[
            { label: tx('dialogs.real_new_project.harness_default'), checked: lead.effortId === undefined, onSelect: () => pickLead({ ...lead, effortId: undefined, effortLabel: undefined }) },
            ...efforts.map((o) => ({ label: o.label || o.id, checked: o.id === lead.effortId, onSelect: () => pickLead({ ...lead, effortId: o.id, effortLabel: o.label || o.id }) })),
          ]} />
        </div>
        <button type="submit" class="btn primary" disabled={!canCreate} aria-busy={busy}>
          {busy ? tx('dialogs.real_new_project.creating') : tx('dialogs.real_new_project.create_project')}
          {!busy && <Icon name="corner-down-left" size={14} />}
        </button>
      </div>
    </div>
    <div class="np-chips">
      {flows.list.length > 0 && chip('workflow', <select id="np-workflow" aria-label={tx('dialogs.real_new_project.workflow')} value={workflowFor(form.current) || flows.own}
        onChange={(e) => edit({ workflowId: e.currentTarget.value })}>
        {flows.list.map((x) => <option key={x.id} value={x.id}>{x.name}</option>)}
      </select>)}
      {!isNew && !without && hasRepo && harness && <Menu class="pick" label={tx('recovery.conversation')} width={340} disabled={busy}
        trigger={trigger(recovery ? tx('recovery.continue', { project: recovery.projectName }) : tx('recovery.fresh'), 'history')} items={conversationItems} />}
      {chip('shield-check', <select id="np-permission" aria-label={tx('dialogs.real_new_project.permission')} value={level}
        onChange={(e) => edit({ lead: { ...lead, permissionLevel: PERMISSION_MODES.indexOf(e.currentTarget.value) + 1 } })}>
        {permissionModesOf(description?.levels).map((mode) => <option value={mode}>{mode}</option>)}
      </select>)}
      {chip('square-terminal', <select id="np-run-mode" aria-label={tx('interactive.run_mode')} aria-describedby={runModeReason ? 'np-run-mode-support' : undefined}
        value={runMode === undefined ? '' : String(runMode)} onChange={(e) => edit({ runMode: Number(e.currentTarget.value) as RunMode })}>
        {runMode === undefined && <option value="" disabled>{tx('project_lead.use_project_lead.harness_default')}</option>}
        <option value={String(RunMode.ACP)}>{tx('interactive.mode_acp_short')}</option>
        {interactiveOffered && <option value={String(RunMode.INTERACTIVE)}>{tx('interactive.mode_interactive')}</option>}
      </select>, runModeReason)}
      {runModeReason && <span id="np-run-mode-support" hidden>{runModeReason}</span>}
      {harness !== 'opencode' && <LeadSignInMenu lead={leadSignIn} trigger={(label) => trigger(label, 'key-round')} onPick={(id) => {
        if (id !== lead.signInId) pickLead({ harness, signInId: id }, true);
      }} />}
    </div>
    {(recoveryNote || why || (notice && notice.kind !== 'works') || (!hasRepo && r && m)) && <div class="np-notes">
      <StandingNotice s={s} scope={scope} standing={notice} returnTo={() => {
        const draft: CreationDraft = { form: form.current!, scope, repository: repository.current, project: project.current };
        return { type: 'new-project', machine: runnerId, draft };
      }} />
      {recoveryNote}
      {!hasRepo && r && m && <div class="callout warn" style={{ minWidth: 0, overflowWrap: 'anywhere' }}>
        <Icon name="triangle-alert" size={15} />
        <span class="grow">{tx('dialogs.real_new_project.name_is_not_on_name_2', { name: r.name, name_2: m.name })}</span>
        <button type="button" class="btn sm" style={{ maxWidth: '50%', height: 'auto', minHeight: 24, paddingBlock: 4, display: 'block', whiteSpace: 'normal', overflowWrap: 'anywhere' }} onClick={() => {
          const draft: CreationDraft = { form: form.current!, scope, repository: repository.current, project: project.current };
          act.openDialog({ type: 'add-repository', machine: runnerId, repo, back: { type: 'new-project', machine: runnerId, draft } });
        }}>
          {tx('dialogs.real_new_project.add_to_name', { name: m.name })}
        </button>
      </div>}
      {why && <p class="np-why" style={{ overflowWrap: 'anywhere' }}>{why}</p>}
    </div>}
  </Dialog>;
}

registerDialog('new-project', NewProject);

// ---- the code of a project ----------------------------------------------------------
/**
 * The code of a project: its branch, its worktree, its machine and its merge target. A work project of stage 1 has a
 * worktree and a merge target. A project from before stage 1 works in its folder and has no merge target. The machine
 * is shown and not chosen, because the worktree and the branch live on it. Project Settings → General → Code shows the
 * same section.
 */
export function ProjectCode({ s, project }: { s: State; project: Project }) {
  const [scope] = useState(server.captureSession);
  const record = server.projectRecord(project.id);
  const lead = scope ? retainedAgent(scope, project.lead)?.agent : undefined;
  const saved = record?.mergeTarget ?? '';
  const [target, setTarget] = useState(saved);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState('');
  useEffect(() => { setTarget(saved); }, [saved]);
  const work = record?.kind === ProjectKind.WORK || record?.kind === ProjectKind.IMPORT;
  const letters = byId(s.repos, project.repo)?.prefix;
  const none = <span class="muted">{tx('repositories.code.none')}</span>;
  const changed = target.trim() !== '' && target.trim() !== saved;
  const save = async () => {
    if (!scope || !changed || pending) return;
    setPending(true);
    setError('');
    try {
      await server.setMergeTarget(scope, project.id, target.trim());
      if (scope.isCurrent()) act.toast(tx('repositories.code.merge_target_saved'));
    } catch (e) {
      if (scope.isCurrent()) setError(server.reason(e));
    } finally {
      setPending(false);
    }
  };
  return <div class="col" style="gap:var(--space-3)">
    <dl class="dl facts">
      <dt>{tx('repositories.code.branch')}</dt>
      <dd class="mono" style="overflow-wrap:anywhere">{project.branch || none}</dd>
      <dt>{work ? tx('repositories.code.worktree') : tx('repositories.code.folder')}</dt>
      <dd class="mono" style="overflow-wrap:anywhere">{(work ? lead?.worktreePath : project.folder) || none}</dd>
      <dt>{tx('repositories.code.machine')}</dt>
      <dd>{byId(s.machines, project.machine)?.name || project.machine}</dd>
      {letters && project.prefix && <>
        <dt>{tx('service.project_settings.identifiers')}</dt>
        <dd class="mono">{letters}-{project.prefix}</dd>
      </>}
    </dl>
    {work && !project.withoutRepository && <form class="field" onSubmit={(e) => { e.preventDefault(); void save(); }}>
      <label for={'merge-target-' + project.id}>{tx('repositories.code.merge_into')}</label>
      <div class="row" style="gap:var(--space-2)">
        <input id={'merge-target-' + project.id} class="input mono grow" value={target} autocomplete="off" spellcheck={false}
          onInput={(e) => { setTarget(e.currentTarget.value); setError(''); }} />
        <button type="submit" class="btn" disabled={!changed || pending} aria-busy={pending}>{tx('repositories.code.save')}</button>
      </div>
      {error && <span class="why" role="alert" style={{ overflowWrap: 'anywhere' }}>{error}</span>}
    </form>}
  </div>;
}

function ProjectCodeDialog({ s, d }: DialogProps) {
  const project = byId(s.projects, d.project);
  if (!project) return null;
  return <Dialog title={tx('repositories.code.code_of_name', { name: project.name })} size="narrow" onClose={act.closeDialog}>
    <ProjectCode s={s} project={project} />
  </Dialog>;
}
registerDialog('project-code', ProjectCodeDialog);

// ---- merge review -----------------------------------------------------------------

// ---- provider sign-in: the harness's own login, in a terminal on the right machine ---
