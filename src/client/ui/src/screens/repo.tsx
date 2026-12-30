import { RepositorySetupSettings } from './repository-import';
import { holdStart, useStartState, waitForRepositoryAgent, type StartState } from './start-state';
import { StartColumn } from './start-import';
import { modelOptions } from '../model-options';
import { ChatScope } from '@lgtm/api/chats';
import { chatsOffered } from '../server/chats';
import { ChatsPage } from './scoped-chat';
import { ModelsPage } from './model-defaults';
import { settingsOffered } from '../server/settings';
// A repository's own view. A repository has a main checkout on its base branch, and a
// repository agent that works there. The owner talks to that agent on the left, as to a project
// lead, and the views on the right show the main checkout: its command center, its design, its
// files and its Git. The command center lists the projects, so there is no second list of them.
import type { ComponentChildren, ComponentType } from 'preact';
import { useEffect, useId, useRef, useState } from 'preact/hooks';
import { PermissionLevel } from '@lgtm/api/agents';
import { Icon, go, href, store } from '../lib';
import { byId, mainOf, PERMISSION_MODES, permissionModesOf, offeredLevel, HARNESSES } from '../data';
import * as act from '../actions';
import { Dialog, Empty, NotConnected, registerDialog, Tabs, type TabItem } from '../ui';
import { useLeadSignIn } from '../signins';
import { StandingNotice, standingWord, useHarnessesInNeed } from '../sign-in-notice';
import { useStanding } from '../server/sign-in-standing';
import { TalkToggle } from './mission';
import { browserAvailable, browserTabs, designPage, PreviewSettings, previewsOffered } from './browser';
import { mapsOffered } from './map';
import { mockupsOffered } from '../server/mockups';
import { ServerFilesTab } from './files';
import { filesOffered, gitOffered } from '../server/checkouts';
import { GitTab } from './git';
import { RepoCenter, RepoWidgets } from './center';
import { ServerTerminalPanel } from './terminal';
import { terminalsOffered } from '../server/terminals';
import { RepoSetup, cloneFailure } from './service';
import { RepoBoard } from './project';
import { ServerDesignTab } from './mocks';
import type { Agent, Id, Repo, Route, State } from '../types';
import { t } from '../texts';
import { LeadRunModeField, realLeadChoiceOptions, resolveRealLeadChoice, waitingLeadChoice } from '../project-lead';
import { repositoryAgentOf } from '../server/agent-records';
import { agentActionFailure, agentActionUnresolved } from '../server/agent-copy';
import { RunMode } from '@lgtm/api/harness_settings';
import { preferredOn, registrySignIn } from '../server/signins';
import { useHarnessSettings } from '../server/harness-settings';
import { leadRunMode } from '../server/interactive';
import type { ProjectIntent } from '../server/agent-actions';
import { repoTracking, repositoryAgentIntent, startRepositoryAgent, untrackRepository } from '../server/repositories';
import { captureSession, expireSession, reason } from '../server/sync';
import { RepoTests } from './tests';
import { testsOffered } from '../server/tests';
import { actionsOffered } from '../server/actions';
import { ServerActionsTab } from './workflow';
import { AgentFilesPage, agentFilesOffered } from '../agent-files';

/** The shell that puts an agent's conversation beside the views. The application passes it in. */
export type AgentShell = ComponentType<{
  s: State; lead?: Agent | undefined; column?: ComponentChildren; label: string; route: Route; home: boolean;
  tabrow: ComponentChildren; flush: boolean; list: boolean; children: ComponentChildren;
}>;

const TITLES: Record<string, string> = { center: t('repo.titles.center'), board: t('repo.titles.board'), design: t('repo.titles.design'), files: t('repo.titles.files'), git: t('repo.titles.git'), tests: t('tests.view.title'), actions: t('workflow.runs.actions') };
const REPO_TABS: TabItem[] = [
  { id: 'center', label: t('repo.navigation.command_center'), icon: 'layout-dashboard', short: true },
  { id: 'board', label: t('repo.navigation.board') },
  { id: 'design', label: t('repo.navigation.design') },
  { id: 'files', label: t('repo.navigation.files') },
  { id: 'git', label: t('repo.navigation.git') },
];

function isWatchedRepositoryPage(parts: Route['parts'], child: string): boolean {
  switch (child) {
    case 'chats':
      return parts.length <= 4 && chatsOffered();
    case 'center':
    case 'terminal':
      return parts.length <= 3;
    case 'board':
      return parts.length <= 3 || (parts.length === 4 && (parts[3] === 'table' || parts[3] === 'roadmap'));
    case 'files':
    case 'git':
      return true;
    case 'actions':
      return parts.length <= 3 && actionsOffered();
    case 'tests':
      return parts.length <= 3 && testsOffered();
    case 'settings':
      if (parts[3] === 'previews') return parts.length === 4 && previewsOffered();
      return parts.length <= 3 || (parts.length === 4 && ((parts[3] === 'import' && filesOffered()) || (parts[3] === 'agent-files' && agentFilesOffered()) || (parts[3] === 'models' && settingsOffered())));
    case 'design':
      switch (parts[3]) {
        case undefined:
        case 'file':
          return true;
        case 'screens':
        case 'browser':
        case 'previews':
        case 'architecture':
          return parts.length === 4;
        case 'screen':
          return parts.length === 5;
        default:
          // Older Design file links put the category and optional item directly under Design.
          return parts.length <= 5;
      }
    default:
      return false;
  }
}

export function RepoView({ s, repoId, route, shell: Shell }: { s: State; repoId: Id; route: Route; shell?: AgentShell }) {
  const r = byId(s.repos, repoId);
  if (!r) return <div class="view-body"><div class="page"><div class="empty" data-empty><strong>{t('repo.repo_view.this_repository_is_not_known')}</strong><span><a class="link" href={href('/home')}>{t('repo.repo_view.go_to_home')}</a></span></div></div></div>;
  return <RepositoryPage key={r.id} s={s} r={r} route={route} shell={Shell} />;
}

function RepositoryPage({ s, r, route, shell: Shell }: { s: State; r: Repo; route: Route; shell?: AgentShell }) {
  const repoId = r.id;
  const child = route.parts[2] || 'center';
  const terminal = child === 'terminal';
  // The Tests view of stage 2, part 11 is a view of a repository on a server that runs tests.
  const testsTab = testsOffered();
  const agentFiles = agentFilesOffered();
  const actionsTab = actionsOffered();
  const chats = chatsOffered() && repositoryAgentOf(s, repoId);
  const repoTabs = [REPO_TABS[0]!, ...(chats ? [{ id: 'chats', label: t('chats.tab') }] : []), ...REPO_TABS.slice(1), ...(actionsTab ? [{ id: 'actions', label: TITLES.actions! }] : []), ...(testsTab ? [{ id: 'tests', label: t('tests.view.tab') }] : []), ...([{ id: 'settings', label: t('agent_files.settings_tab') }])];
  const tab = terminal || repoTabs.some(({ id }) => id === child) ? child : 'center';
  const title = tab === 'chats' ? t('chats.tab') : terminal ? t('repo.repo_view.terminal') : tab === 'settings' ? t('agent_files.settings_tab') : TITLES[tab];
  useEffect(() => { document.title = t('repo.document_title.repository', { title, repo: r.name }); return () => { document.title = t('repo.document_title.default'); }; }, [title, r.name]);
  const row = useRef<HTMLElement>(null);
  // The Design view of a repository: its design file, its running product, and the map of its code.
  // An older address named a part of the design file straight after "design".
  // Screens is the first page. It lists every drawn screen of the main checkout, where a project
  // lists only the screens it draws or changes.
  // A repository-only server keeps the existing disconnected page links.
  const pages: [string, string][] = [['screens', t('repo.navigation.screens')], ['file', t('repo.pages.design_file')],
    ...(browserAvailable() ? browserTabs() : [['browser', t('repo.navigation.browser')] as [string, string]]),
    ['architecture', t('repo.navigation.architecture')]];
  const p3 = designPage(route); const page = p3 === 'screen' || !p3 ? 'screens' : pages.some(([id]) => id === p3) ? p3 : 'file';
  const designNav = (drawn = 0) => <nav class="wf-nav mk-nav" aria-label={t('repo.repo_view.design_views')} ref={row}>
    {pages.map(([id, label]) => <a key={id} class="wf-tab" aria-current={page === id ? 'page' : undefined} href={href(`/r/${r.id}/design${id === 'screens' ? '' : '/' + id}`)}>{label}{id === 'screens' && drawn > 0 && <span class="count">{drawn}</span>}</a>)}
  </nav>;
  const start = useStartState(s, r, tab === 'center' || terminal ? 'center' : tab === 'settings' && p3 === 'import' ? 'setup' : 'other', tab);
  const center = <RepoCenter s={s} repo={r} start={start} />;
  const tabLinks = <Tabs tabs={repoTabs} current={tab} base={`/r/${r.id}/`} />;

  const folders = r.folderRecords ?? [];
  const { tracked } = repoTracking(r);
  if (!folders.length && tracked && tab !== 'settings') return <RepoSetup s={s} repo={r} />;
  if (!isWatchedRepositoryPage(route.parts, child)) return <div class="view-body"><div class="page">
    <Empty title={t('repo.repo_view.this_page_does_not_exist')}><a class="link" href={href('/home')}>{t('repo.repo_view.go_to_home')}</a></Empty>
  </div></div>;

  // On a server that answers terminals, the panel under the view holds the repository's terminals, and the old address
  // of the terminal shows the command center with the panel.
  const serverTerm = terminalsOffered() && (!!s.prefs.termOpen || terminal);
  const withTerm = (view: ComponentChildren) => serverTerm ? <div class="with-term"><div class="wt-view fill">{view}</div><ServerTerminalPanel s={s} place={{ repositoryId: r.id }} /></div> : view;
  const unavailable = terminal && terminalsOffered() ? center : <NotConnected what={terminal ? 'The terminal' : tab === 'files' ? 'Files' : 'This page'} />;
  const settingsBody = tab !== 'settings' ? null : p3 === 'previews'
    ? <div class="wf" data-main><PreviewSettings s={s} project={mainOf(s, r)} /></div>
    : <div class="wf" data-main>
    <nav class="wf-nav" aria-label={t('agent_files.settings_pages')}>
      {settingsOffered() && <a class="wf-tab" aria-current={p3 === 'models' ? 'page' : undefined} href={href(`/r/${r.id}/settings/models`)}>{t('repo.repository_page.models')}</a>}
      {agentFiles && folders.length > 0 && <a class="wf-tab" aria-current={p3 !== 'models' && p3 !== 'import' ? 'page' : undefined} href={href(`/r/${r.id}/settings/agent-files`)}>{t('agent_files.nav')}</a>}
      {filesOffered() && folders.length > 0 && <a class="wf-tab" aria-current={p3 === 'import' ? 'page' : undefined} href={href(`/r/${r.id}/settings/import`)}>{t('repo.repository_page.repository_setup')}</a>}
    </nav>
    {p3 === 'import' ? <RepositorySetupSettings s={s} repo={r} start={start} /> : p3 === 'models' && settingsOffered() ? <ModelsPage key={r.id} s={s} repositoryId={r.id} />
      : agentFiles && folders.length > 0 && <AgentFilesPage s={s} levelKey={{ repositoryId: r.id }} repositoryId={r.id} />}
    <div class="page af-page">
      <div class="row">
        <span class="grow" />
        <button type="button" class="btn danger"
          onClick={() => act.openDialog({ type: 'remove-repository', repositoryId: r.id, name: r.name, tracked })}>
          <Icon name="trash-2" size={13} />{t('repo.remove.action')}
        </button>
      </div>
    </div>
  </div>;
  if (!folders.length) return <div class="workspace"><div class="view">
    <nav class="tabrow" aria-label={t('repo.repo_view.repository_views')}>
      <Tabs tabs={repoTabs.filter(({ id }) => id === 'settings')} current={tab} base={`/r/${r.id}/`} />
    </nav>
    <div class="view-body">{settingsBody ?? unavailable}</div>
  </div></div>;
  if (tab === 'chats' && chats) return <div class="workspace"><div class="view">
    <nav class="tabrow" aria-label={t('repo.repo_view.repository_views')}>{tabLinks}</nav>
    <div class="view-body" style="overflow:hidden;display:flex;flex-direction:column">
      {withTerm(<ChatsPage key={r.id} s={s} lead={chats} parent={{ scope: ChatScope.REPOSITORY, repositoryId: r.id }} route={route} />)}
    </div>
  </div></div>;
  // Actions lists workflows from the same first main checkout as the server.
  const actionFolder = folders.reduce((first, folder) => folder.id < first.id ? folder : first);
  // Files and Git show the main checkout when the server answers them.
  const code = terminal ? null : tab === 'actions' && actionsTab ? <ServerActionsTab s={s} route={route} place={{ repositoryId: r.id }} folderId={actionFolder.id} />
    : tab === 'tests' && testsTab ? <RepoTests s={s} repo={r} route={route} /> : tab === 'files' && filesOffered() ? <ServerFilesTab s={s} place={{ repositoryId: r.id }} base={`/r/${r.id}`} name={r.name} route={route} />
    : tab === 'git' && gitOffered() ? <GitTab s={s} project={mainOf(s, r)} place={{ repositoryId: r.id }} />
    : tab === 'design' && (mockupsOffered() || browserAvailable() || mapsOffered()) ? <ServerDesignTab s={s} place={mainOf(s, r)} base={`/r/${r.id}/design`} route={route} /> : null;
  // On a server that runs agents, the repository agent talks to the owner beside the views, as a project lead does.
  if (Shell) {
    const { agent } = start; const who = t('repositories.page.repository_agent');
    const body = settingsBody ? settingsBody : tab === 'center' ? center : tab === 'board' ? <RepoBoard s={s} repo={r} route={route} />
      : tab === 'design' && !code ? <>{designNav()}{unavailable}</> : code ?? unavailable;
    return <div class="workspace"><div class="view">
      <Shell s={s} lead={agent} column={agent ? undefined : <StartRepositoryAgent s={s} r={r} state={start} />}
        label={who} route={route} home={false} flush={tab === 'board' || !!code || serverTerm}
        list={!!code && (tab === 'files' || tab === 'git')}
        tabrow={<nav class="tabrow" aria-label={t('repo.repo_view.repository_views')}>
          <TalkToggle s={s} home={false} locked={false} who={who} short={t('repositories.page.agent_short')} />
          {tabLinks}
          {tab === 'center' && <div class="tab-end not-phone"><RepoWidgets s={s} /></div>}
        </nav>}>
        {withTerm(body)}
      </Shell>
    </div></div>;
  }
  return <div class="workspace"><div class="view">
    <nav class="tabrow" aria-label={t('repo.repo_view.repository_views')}>
      {tabLinks}
      {tab === 'center' && <div class="tab-end not-phone"><RepoWidgets s={s} /></div>}
    </nav>
    <div class="view-body" style={code || serverTerm ? 'overflow:hidden;display:flex;flex-direction:column' : ''}>
      {withTerm(settingsBody ? settingsBody : tab === 'center' ? center : tab === 'design' && !code ? <>{designNav()}{unavailable}</> : code ?? unavailable)}
    </div>
  </div></div>;

  // A repository the sample only tracks is on no machine yet. Its page sets it up.
  
  // Browser, Previews and Architecture are mounted from the one list of such pages.
  // The terminal of a repository opens in its main checkout, under the view.
  // A repository that has no agent yet shows the greeting of Studio and a composer beside its views.
}

registerDialog('remove-repository', ({ d }) => {
  const [scope] = useState(captureSession);
  const [pending, setPending] = useState(false);
  const [feedback, setFeedback] = useState('');
  const close = () => { if (!pending) act.closeDialog(); };
  const remove = async () => {
    if (!scope?.isCurrent() || pending) return;
    setPending(true);
    setFeedback('');
    try {
      await untrackRepository(scope, d.repositoryId);
    } catch (e) {
      if (!scope.isCurrent() || store.state.dialog !== d) return;
      setFeedback(agentActionUnresolved(e) ? agentActionFailure(e) : reason(e));
      setPending(false);
      return;
    }
    if (!scope.isCurrent() || store.state.dialog !== d) return;
    act.closeDialog();
    act.toast(t('repo.remove.removed_name', { name: d.name }));
    go('/home');
  };
  return <Dialog title={t('repo.remove.title', { name: d.name })} size="narrow" onClose={close} foot={<>
    <button type="button" class="btn" disabled={pending} onClick={close}>{t('ui.confirm_dialog.cancel')}</button>
    <button type="button" class="btn danger" aria-busy={pending} disabled={pending} onClick={remove}>
      {pending ? t('ui.confirm_dialog.working') : t('repo.remove.action')}
    </button>
  </>}>
    <p style="line-height:1.55">{d.tracked ? t('repo.remove.body') : t('repo.remove.local_body')}</p>
    {feedback && <p class="error-text" role="alert">{feedback}</p>}
  </Dialog>;
});

// ---- the start of the repository agent ------------------------------------------------
// A repository without an agent offers its start in the agent's column. The agent works in the folder that the
// repository has on the chosen machine, which becomes the main checkout. One click freezes the request with its key,
// so a second click after a lost reply sends the same request again, and an edit starts a new one.
const DEFAULT_HARNESS = 'claude';
interface StartPick { signInId?: string; harness?: string; modelId?: string; effortId?: string; permissionLevel: PermissionLevel }

function StartRepositoryAgent({ s, r, state }: { s: State; r: Repo; state: StartState }) {
  const [scope] = useState(captureSession);
  const settings = useHarnessSettings(scope);
  const prefix = useId();
  // The composer and the Start importing panel work on one checkout, which the repository keeps while folders are added.
  const { machines, client: runnerId, held } = state;
  const [pick, setPick] = useState<StartPick>({ permissionLevel: PermissionLevel.AUTOMATIC_REVIEW });
  const [pickedMode, setPickedMode] = useState<RunMode>();
  const [phase, setPhase] = useState<'idle' | 'sending'>('idle');
  const [feedback, setFeedback] = useState('');
  const intent = useRef<ProjectIntent | null>(null);
  const edit = (apply: () => void) => { intent.current = null; setFeedback(''); apply(); };

  const options = scope ? realLeadChoiceOptions(scope, runnerId) : [];
  const initial = options.find(c => c.harness === DEFAULT_HARNESS) ?? options[0];
  // A harness whose sign-in does not work on the machine stays in the list with its state.
  const needy = useHarnessesInNeed(scope, s, runnerId, options.map((c) => c.harness));
  const harness = pick.harness ?? initial?.harness ?? needy[0]?.harness;
  // Registry accounts distinguish an explicit owner selection from the automatic model policy.
  const separateDefault = scope && initial && registrySignIn(scope, initial.signInId);
  const unavailable = harness && !options.some(c => c.harness === harness) && !needy.some(c => c.harness === harness);
  const account = useLeadSignIn(harness ?? "", runnerId, pick.signInId);
  // With more than one account, the preferred one stays apart from the same account as the owner's choice.
  const automatic = account.rows.length > 1 ? preferredOn(account.rows, harness ?? '', runnerId) : undefined;
  const standing = useStanding(scope, s, 'agent:' + r.id, harness, runnerId, pick.signInId);
  const report = scope && realLeadChoiceOptions(scope, runnerId, account.id).find((c) => c.harness === harness);
  const offered = report?.result;
  const runMode = leadRunMode(report?.interactiveSupport, settings?.harnesses.find((item) => item.harness === harness)?.runMode, pickedMode) ?? (pick.harness ? RunMode.ACP : undefined);
  const description = offered?.case === 'description' ? offered.value : undefined;
  const models = modelOptions(description?.models ?? []);
  const efforts = !description ? [] : pick.modelId === undefined ? description.defaultModelEfforts : models.find((m) => m.id === pick.modelId)?.efforts ?? [];
  const machine = byId(s.machines, runnerId);
  // A level that the harness does not offer gives way to Automatic review, or the next lower offered level (second review m1).
  const level = offeredLevel(description?.levels, pick.permissionLevel, PermissionLevel.AUTOMATIC_REVIEW);
  const waits = pick.modelId === undefined && pick.effortId === undefined ? waitingLeadChoice(standing, pick.permissionLevel) : undefined;
  const choice = !scope || !harness || machine?.status !== 'online' || standing?.held ? undefined : waits ?? resolveRealLeadChoice(scope, runnerId, {
    harness, signInId: account.id, ...(pick.modelId !== undefined && { modelId: pick.modelId }), ...(pick.effortId !== undefined && { effortId: pick.effortId }),
    permissionLevel: pick.permissionLevel,
  });
  const [goal, setGoal] = useState('');
  const canStart = !!goal.trim() && (!!intent.current || !!choice);
  const why = feedback || (machine && machine.status !== 'online' ? t('repositories.page.machine_offline', { name: machine.name })
    : machine && !description && !(standing && standing.kind !== 'works') ? t('repositories.page.no_signed_in_harness') : '');
  // A set-up whose clone was stored and whose agent was refused keeps its reason until an agent starts on the folder.
  const { setup } = repoTracking(r);
  const setupFailure = setup?.state === 'failed'
    ? cloneFailure(setup.failure, r.name, byId(s.machines, setup.runnerId)?.name ?? t('repositories.tracking.the_machine')) : '';

  const start = async () => {
    if (!scope || phase !== 'idle' || !canStart) return;
    if (!intent.current) {
      if (!choice) return;
      intent.current = repositoryAgentIntent({ repositoryId: r.id, runnerId, goal, signInId: account.id, ...choice, signInPreferred: pick.signInId === undefined, runMode,
        ownerHarnessDefault: !!pick.harness && registrySignIn(scope, waits?.signInId ?? account.id) && !pick.modelId && !pick.effortId && runMode === RunMode.ACP });
    }
    const release = holdStart(r.id);
    if (!release) return;
    const sent = intent.current;
    setPhase('sending'); setFeedback('');
    try {
      const reply = await startRepositoryAgent(sent, { scope, signal: scope.signal, isCurrent: () => scope.isCurrent() });
      if (!reply) return;
      intent.current = null;
      const joined = await waitForRepositoryAgent(scope, r.id, reply.projectId, reply.leadAgentId);
      if (!joined && scope.isCurrent()) act.toast(t('repositories.page.agent_unconfirmed', { name: r.name }), 'error');
    } catch (e) {
      if (expireSession(scope, e)) return;
      const unresolved = agentActionUnresolved(e);
      if (!unresolved && intent.current === sent) intent.current = null;
      setFeedback(unresolved ? agentActionFailure(e) : reason(e));
    } finally {
      release();
      setPhase('idle');
    }
  };
  const field = (id: string, label: string, control: ComponentChildren) => <div class="field">
    <label for={id}>{label}</label>
    {control}
  </div>;
  const leadFields = (id: string, chat: boolean) => <>
      {field(id + '-harness', t('repositories.page.harness'), <select id={id + '-harness'} class="select" value={(separateDefault ? pick.harness : harness) ?? ''} disabled={!options.length && !needy.length}
        onChange={(e) => { const value = e.currentTarget.value; edit(() => setPick({ harness: value || undefined, permissionLevel: pick.permissionLevel })); }}>
        {!harness && <option value="" disabled>{t('auth.first_run.no_harness_signed_in')}</option>}
        {unavailable && <option value={harness} disabled>{t('repo.start_repository_agent.harness_unavailable', { harness: HARNESSES[harness]?.name ?? harness })}</option>}
        {initial && separateDefault && <option value="">{t('repo.start_repository_agent.harness_automatic', { harness: HARNESSES[initial.harness]?.name ?? initial.harness })}</option>}
        {options.map((c) => <option key={c.harness} value={c.harness}>{HARNESSES[c.harness]?.name ?? c.harness}</option>)}
        {needy.map((c) => <option key={c.harness} value={c.harness}>{(HARNESSES[c.harness]?.name ?? c.harness) + ' · ' + standingWord(c.kind)}</option>)}
      </select>)}
      {chat && <LeadRunModeField id={id + '-run-mode'} support={report?.interactiveSupport} value={runMode}
        onChange={(mode) => edit(() => setPickedMode(mode))} />}
      {account.rows.length > 0 && field(id + '-account', t('project_lead.use_project_lead.subscription'), <select id={id + '-account'} class="select" value={(automatic ? pick.signInId : account.id) ?? ''} onChange={(e) => { const id = e.currentTarget.value; edit(() => setPick({ harness: id ? harness : pick.harness, signInId: id || undefined, permissionLevel: pick.permissionLevel })); }}>
        {automatic && <option value="">{t('repo.start_repository_agent.harness_automatic', { harness: automatic.name })}</option>}
        {account.rows.map((row) => <option key={row.id} value={row.id}>{row.name}</option>)}
      </select>)}
      {field(id + '-model', t('repositories.page.model'), <select id={id + '-model'} class="select" value={pick.modelId ?? ''} disabled={!description && pick.modelId === undefined}
        onChange={(e) => { const value = e.currentTarget.value; edit(() => setPick({ ...pick, harness, modelId: value || undefined, effortId: undefined } as StartPick)); }}>
        <option value="">{t('repositories.page.harness_default')}</option>
        {models.map((m) => <option key={m.id} value={m.id}>{m.label || m.id}</option>)}
      </select>)}
      {field(id + '-effort', t('repositories.page.effort'), <select id={id + '-effort'} class="select" value={pick.effortId ?? ''} disabled={!efforts.length}
        onChange={(e) => { const value = e.currentTarget.value; edit(() => setPick({ ...pick, harness, effortId: value || undefined } as StartPick)); }}>
        <option value="">{t('repositories.page.harness_default')}</option>
        {efforts.map((o) => <option key={o.id} value={o.id}>{o.label || o.id}</option>)}
      </select>)}
  </>;
  const machineSelect = <select id={prefix + '-machine'} class="select" value={runnerId} disabled={phase !== 'idle' || held}
    onChange={(e) => { const value = e.currentTarget.value; edit(() => { state.choose(value); setPick({ permissionLevel: pick.permissionLevel }); }); }}>
    {machines.map((m) => <option key={m.id} value={m.id} disabled={m.status !== 'online'}>{m.name}</option>)}
  </select>;
  const chatSettings = <>
    {leadFields(prefix, true)}
    {field(prefix + '-level', t('repositories.page.permission'), <select id={prefix + '-level'} class="select" value={String(level)}
      onChange={(e) => { const value = Number(e.currentTarget.value) as PermissionLevel; edit(() => setPick({ ...pick, permissionLevel: value })); }}>
      {permissionModesOf(description?.levels).map((mode) => <option key={mode} value={String(PERMISSION_MODES.indexOf(mode) + 1)}>{mode}</option>)}
    </select>)}
  </>;
  const busy = phase !== 'idle' || held;
  const inv = state.scan.data?.inventory;
  return <StartColumn repoId={r.id} real busy={busy} status={busy ? t('repositories.page.starting') : t('mission.state_word.stopped')}
    greeting={{ name: r.name, machine: machine?.name ?? '', branch: inv?.branch, commit: inv?.head, view: state.view.kind }}
    goal={goal} canStart={canStart} onGoal={(value) => edit(() => setGoal(value))} send={() => void start()}
    settings={<>
      {field(prefix + '-machine', t('repositories.page.run_on'), machineSelect)}
      {chatSettings}
      {state.view.kind === 'imported' && state.scan.data?.summary && <details><summary>{t('repo.start_repository_agent.repository_summary')}</summary><p style="white-space:pre-wrap">{state.scan.data.summary}</p></details>}
    </>}
    notes={<>
      {setupFailure && <p class="error-text" data-setup-failure>{setupFailure}</p>}
      {machine?.status === 'online' && <StandingNotice s={s} scope={scope} standing={standing} />}
      {why && <p class={feedback ? 'error-text' : 'muted'} role={feedback ? 'alert' : undefined}>{why}</p>}
    </>} />;
}
