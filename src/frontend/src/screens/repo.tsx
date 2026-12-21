import { actionOptions, requestKey } from '../server/agent-actions';
import { ThreadView } from '../thread';
import { repositoryEntry } from './repository-entry';
import { BasicPublication, basicFields, type BasicAction, RepositorySetupSettings, useInventory } from './repository-import';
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
import { Icon, cx, go, href, store } from '../lib';
import { byId, mainOf, PERMISSION_MODES, permissionModesOf, offeredLevel, HARNESSES } from '../data';
import * as act from '../actions';
import { Dialog, Empty, NotConnected, registerDialog, Tabs, type TabItem } from '../ui';
import { useLeadSignIn } from '../signins';
import { ProjectShell, TalkToggle } from './mission';
import { RepoDesign } from './design';
import { browserAvailable, browserTabs, designPage } from './browser';
import { mapsOffered } from './map';
import { designTool } from './architecture/design-pages';
import { mockupsOffered } from '../server/mockups';
import { FilesTab, ServerFilesTab } from './files';
import { filesOffered, gitOffered } from '../server/checkouts';
import { GitTab } from './git';
import { RepoCenter, RepoWidgets } from './center';
import { ServerTerminalPanel, TerminalPanel } from './terminal';
import { terminalsOffered } from '../server/terminals';
import { RepoSetup, cloneFailure } from './service';
import { RepoBoard } from './project';
import { RepoScreens, ServerDesignTab, mocksOf } from './mocks';
import type { Agent, Id, Repo, Route, State } from '../types';
import { t } from '../texts';
import { LeadRunModeField, realLeadChoiceOptions, resolveRealLeadChoice } from '../project-lead';
import { repositoryAgentOf } from '../server/agent-records';
import { agentActionFailure, agentActionUnresolved } from '../server/agent-copy';
import { RunMode } from '@lgtm/api/harness_settings';
import { registrySignIn } from '../server/signins';
import { useHarnessSettings } from '../server/harness-settings';
import { leadRunMode } from '../server/interactive';
import type { ProjectIntent } from '../server/agent-actions';
import { repoTracking, repositoryAgentIntent, startRepositoryAgent, untrackRepository } from '../server/repositories';
import { defaultFolderMachine } from '../server/folders';
import { captureSession, expireSession, reason } from '../server/sync';
import { RepoTests } from './tests';
import { testsOffered } from '../server/tests';
import { actionsOffered } from '../server/actions';
import { ServerActionsTab } from './workflow';
import { AgentFilesPage, agentFilesOffered } from '../agent-files';

/** The shell that puts an agent's conversation beside the views. The application passes it in. */
export type AgentShell = ComponentType<{
  s: State; lead?: Agent | undefined; column?: ComponentChildren; label: string; route: Route; home: boolean;
  tabrow: ComponentChildren; flush: boolean; children: ComponentChildren;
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
  const child = route.parts[2] || 'center';
  const terminal = s.server.repositoryMode && child === 'terminal';
  // The Tests view of stage 2, part 11 is a view of a repository on a server that runs tests.
  const testsTab = s.server.repositoryMode && testsOffered();
  const agentFiles = s.server.repositoryMode && agentFilesOffered();
  const actionsTab = s.server.repositoryMode && actionsOffered();
  const chats = s.server.agentMode && chatsOffered() && repositoryAgentOf(s, repoId);
  const repoTabs = [REPO_TABS[0]!, ...(chats ? [{ id: 'chats', label: t('chats.tab') }] : []), ...REPO_TABS.slice(1), ...(actionsTab ? [{ id: 'actions', label: TITLES.actions! }] : []), ...(testsTab ? [{ id: 'tests', label: t('tests.view.tab') }] : []), ...((s.server.repositoryMode || s.server.sample) ? [{ id: 'settings', label: t('agent_files.settings_tab') }] : [])];
  const tab = terminal || repoTabs.some(({ id }) => id === child) ? child : 'center';
  const title = tab === 'chats' ? t('chats.tab') : terminal ? t('repo.repo_view.terminal') : tab === 'settings' ? t('agent_files.settings_tab') : TITLES[tab];
  useEffect(() => { if (!r) return undefined; document.title = t('repo.document_title.repository', { title, repo: r.name }); return () => { document.title = t('repo.document_title.default'); }; }, [title, r?.name]);
  const row = useRef<HTMLElement>(null);
  if (!r) return <div class="view-body"><div class="page"><div class="empty" data-empty><strong>{t('repo.repo_view.this_repository_is_not_known')}</strong><span><a class="link" href={href('/home')}>{t('repo.repo_view.go_to_home')}</a></span></div></div></div>;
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
  const tabLinks = <Tabs tabs={repoTabs} current={tab} base={`/r/${r.id}/`} />;

  if (s.server.repositoryMode) {
    const folders = r.folderRecords ?? [];
    const { tracked } = repoTracking(r);
    if (!folders.length && tracked && tab !== 'settings') return s.server.agentMode ? <RepoSetup s={s} repo={r} /> : <div class="view-body"><NotConnected what="This page" /></div>;
    if (!isWatchedRepositoryPage(route.parts, child)) return <div class="view-body"><div class="page">
      <Empty title={t('repo.repo_view.this_page_does_not_exist')}><a class="link" href={href('/home')}>{t('repo.repo_view.go_to_home')}</a></Empty>
    </div></div>;

    // On a server that answers terminals, the panel under the view holds the repository's terminals, and the old address
    // of the terminal shows the command center with the panel.
    const serverTerm = terminalsOffered() && (!!s.prefs.termOpen || terminal);
    const withTerm = (view: ComponentChildren) => serverTerm ? <div class="with-term"><div class="wt-view fill">{view}</div><ServerTerminalPanel s={s} place={{ repositoryId: r.id }} /></div> : view;
    const unavailable = terminal && terminalsOffered() ? <RepoCenter s={s} repo={r} /> : <NotConnected what={terminal ? 'The terminal' : tab === 'files' ? 'Files' : 'This page'} />;
    const settingsBody = tab === 'settings' ? <div class="wf" data-main>
      <nav class="wf-nav" aria-label={t('agent_files.settings_pages')}>
        {settingsOffered() && <a class="wf-tab" aria-current={p3 === 'models' ? 'page' : undefined} href={href(`/r/${r.id}/settings/models`)}>Models</a>}
        {agentFiles && folders.length > 0 && <a class="wf-tab" aria-current={p3 !== 'models' && p3 !== 'import' ? 'page' : undefined} href={href(`/r/${r.id}/settings/agent-files`)}>{t('agent_files.nav')}</a>}
        {filesOffered() && folders.length > 0 && <a class="wf-tab" aria-current={p3 === 'import' ? 'page' : undefined} href={href(`/r/${r.id}/settings/import`)}>Repository setup</a>}
      </nav>
      {p3 === 'import' ? <RepositorySetupSettings s={s} repo={r} /> : p3 === 'models' && settingsOffered() ? <ModelsPage key={r.id} s={s} repositoryId={r.id} />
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
    </div> : null;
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
    if (s.server.agentMode && Shell) {
      const agent = repositoryAgentOf(s, r.id); const who = t('repositories.page.repository_agent');
      const body = settingsBody ? settingsBody : tab === 'center' ? <RepoCenter s={s} repo={r} /> : tab === 'board' ? <RepoBoard s={s} repo={r} route={route} />
        : tab === 'design' && !code ? <>{designNav()}{unavailable}</> : code ?? unavailable;
      return <div class="workspace"><div class="view">
        <Shell s={s} lead={agent} column={agent ? undefined : <StartRepositoryAgent key={r.id} s={s} r={r} />}
          label={who} route={route} home={false} flush={tab === 'board' || !!code || serverTerm}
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
        {withTerm(settingsBody ? settingsBody : tab === 'center' ? <RepoCenter s={s} repo={r} /> : tab === 'design' && !code ? <>{designNav()}{unavailable}</> : code ?? unavailable)}
      </div>
    </div></div>;
  }

  // A repository the sample only tracks is on no machine yet. Its page sets it up.
  if (!Object.keys(r.folders).length) return <RepoSetup s={s} repo={r} />;
  const place = mainOf(s, r); const agent = r.agent ? byId(s.agents, r.agent) : undefined;
  const old = tab === 'design' && !!p3 && page === 'file' && p3 !== 'file';
  const nav = designNav(mocksOf(s, place).screens.length);
  // Browser, Previews and Architecture are mounted from the one list of such pages.
  const tool = tab === 'design' ? designTool(page) : undefined;
  let body;
  if (tab === 'design' && page === 'screens') body = <div class={cx('wf', p3 === 'screen' && 'mk-full')} data-main={p3 === 'screen' ? undefined : true}>{nav}<RepoScreens s={s} project={place} open={p3 === 'screen' ? route.parts[4] || 'none' : null} /></div>;
  else if (tab === 'design') body = <div class="wf mk-full">
    {!(tool?.hidesRowInFocus && s.ui.focus) && nav}
    {tool ? tool.render({ s, place, route, base: `/r/${r.id}/design` })
      : <RepoDesign s={s} repoId={r.id} within={{ base: `/r/${r.id}/design/file`, cat: old ? p3 : route.parts[4], item: old ? route.parts[4] : route.parts[5] }} />}
  </div>;
  else if (tab === 'files') body = <FilesTab s={s} project={place} route={route} />;
  else if (tab === 'git') body = <GitTab s={s} project={place} />;
  else if (tab === 'settings') body = <div class="page" data-main><ModelsPage key={r.id} s={s} repositoryId={r.id} /></div>;
  else if (tab === 'board') body = <RepoBoard s={s} repo={r} route={route} />;
  else body = <RepoCenter s={s} repo={r} />;
  // The terminal of a repository opens in its main checkout, under the view.
  const term = !!s.prefs.termOpen;
  if (term) body = <div class="with-term"><div class={cx('wt-view', (tab === 'design' || tab === 'files' || tab === 'git' || tab === 'board') && 'fill')}>{body}</div><TerminalPanel s={s} place={place} /></div>;
  const fill = term || tab === 'design' || tab === 'files' || tab === 'git' || tab === 'board';
  const hasList = tab === 'git' || tab === 'files';
  const tabrow = <nav class="tabrow" aria-label={t('repo.repo_view.repository_views')}>
    {agent && <TalkToggle s={s} home={false} locked={false} who="Repository agent" short="Agent" />}
    {tabLinks}
    <div class="tab-end not-phone">
      {tab === 'center' && <RepoWidgets s={s} />}
      {hasList && <button type="button" class="icon-btn" aria-pressed={!!s.prefs.listOpen} aria-label={s.prefs.listOpen ? t('repo.repo_view.hide_the_list') : t('repo.repo_view.show_the_list')} title={s.prefs.listOpen ? t('repo.repo_view.hide_the_list') : t('repo.repo_view.show_the_list')} onClick={() => act.setPref('listOpen', !s.prefs.listOpen)}><Icon name="panel-right" size={15} /></button>}
    </div>
  </nav>;
  // A repository that has no agent yet shows its views alone.
  if (!agent) return <div class="workspace"><div class="view">{tabrow}<div class={cx('view-body', fill && 'rp-fill')}>{body}</div></div></div>;
  return <div class="workspace">
    <div class="view">
      <ProjectShell s={s} project={place} path={route.path} flush={fill} focus={(tab === 'board' || tab === 'design' && page === 'architecture') && !!s.ui.focus} list={hasList && !!s.prefs.listOpen} tabrow={tabrow}>
        {body}
      </ProjectShell>
    </div>
  </div>;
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

registerDialog('start-repository-agent', ({ d, s }) => {
  const repo = byId(s.repos, d.repo);
  const agent = repo && repositoryAgentOf(s, repo.id);
  const finish = () => {
    if (!repo || store.state.dialog !== d) return;
    act.closeDialog();
    go(`/r/${repo.id}`);
  };
  useEffect(() => { if (agent) finish(); }, [agent]);
  if (!repo || agent) return null;
  return <Dialog title={t('repositories.page.start_repository_agent')} onClose={act.closeDialog}>
    <StartRepositoryAgent s={s} r={repo} preferredMachine={d.machine} onStarted={finish} />
  </Dialog>;
});

function StartRepositoryAgent({ s, r, preferredMachine, onStarted }: {
  s: State; r: Repo; preferredMachine?: Id; onStarted?: () => void;
}) {
  const [scope] = useState(captureSession);
  const settings = useHarnessSettings(scope);
  const prefix = useId();
  const machines = s.machines.filter((m) => r.folderRecords?.some((f) => f.clientId === m.id));
  const [customGoal, setGoal] = useState<string>();
  const [clientId, setClientId] = useState(() => defaultFolderMachine(machines, preferredMachine) || machines[0]?.id || '');
  const [pick, setPick] = useState<StartPick>({ permissionLevel: PermissionLevel.AUTOMATIC_REVIEW });
  const [pickedMode, setPickedMode] = useState<RunMode>();
  const [phase, setPhase] = useState<'idle' | 'sending' | 'started'>('idle');
  const [feedback, setFeedback] = useState('');
  const intent = useRef<ProjectIntent | null>(null);
  const edit = (apply: () => void) => { intent.current = null; setFeedback(''); apply(); };

  const options = scope ? realLeadChoiceOptions(scope, clientId) : [];
  const initial = options.find(c => c.harness === DEFAULT_HARNESS) ?? options[0];
  const harness = pick.harness ?? initial?.harness;
  // Registry accounts distinguish an explicit owner selection from the automatic model policy.
  const separateDefault = scope && initial && registrySignIn(scope, initial.signInId);
  const unavailable = harness && !options.some(c => c.harness === harness);
  const account = useLeadSignIn(harness ?? "", clientId, pick.signInId);
  const report = scope && realLeadChoiceOptions(scope, clientId, account.id).find((c) => c.harness === harness);
  const offered = report?.result;
  const runMode = leadRunMode(report?.interactiveSupport, settings?.harnesses.find((item) => item.harness === harness)?.runMode, pickedMode) ?? (pick.harness ? RunMode.ACP : undefined);
  const description = offered?.case === 'description' ? offered.value : undefined;
  const models = modelOptions(description?.models ?? []);
  const efforts = !description ? [] : pick.modelId === undefined ? description.defaultModelEfforts : models.find((m) => m.id === pick.modelId)?.efforts ?? [];
  const machine = byId(s.machines, clientId);
  // A level that the harness does not offer gives way to Automatic review, or the next lower offered level (second review m1).
  const level = offeredLevel(description?.levels, pick.permissionLevel, PermissionLevel.AUTOMATIC_REVIEW);
  const choice = scope && harness && machine?.status === 'online' ? resolveRealLeadChoice(scope, clientId, {
    harness, signInId: account.id, ...(pick.modelId !== undefined && { modelId: pick.modelId }), ...(pick.effortId !== undefined && { effortId: pick.effortId }),
    permissionLevel: pick.permissionLevel,
  }) : undefined;
  const scan = useInventory(r.folderRecords?.find(f => f.clientId === clientId)?.id ?? '', true);
  const entry = scan.data && repositoryEntry(scan.data);
  const [manualLead, setManualLead] = useState(false);
  const basic = entry?.kind === 'basic';
  const direct = scan.data?.directImport && (entry?.kind === 'import' || basic);
  const importing = !direct && entry?.kind === 'import';
  const canChat = basic && !entry.pending;
  const choosing = direct && (!basic || canChat) && !scan.loading && !scan.error;
  const [showSettings, setShowSettings] = useState(false);
  const saved = entry?.kind === 'restore';
  const emptyChat = entry?.kind === 'active' || entry?.kind === 'ready';
  const goal = customGoal ?? (emptyChat || saved || canChat ? '' : t('repositories.page.first_message_template'));
  const ready = !scan.loading && !scan.error && (!entry || importing || canChat || emptyChat);
  const canStart = ready && !!goal.trim() && (!!intent.current || !!choice);
  const why = feedback || (machine && machine.status !== 'online' ? t('repositories.page.machine_offline', { name: machine.name })
    : machine && !description ? t('repositories.page.no_signed_in_harness') : '');
  // A set-up whose clone was stored and whose agent was refused keeps its reason until an agent starts on the folder.
  const { setup } = repoTracking(r);
  const setupFailure = setup?.state === 'failed'
    ? cloneFailure(setup.failure, r.name, byId(s.machines, setup.clientId)?.name ?? t('repositories.tracking.the_machine')) : '';

  const decide = async (action: 'start_import' | 'skip_import' | 'merge_basic' | BasicAction) => {
    const inv = scan.data?.inventory;
    if (!scope || !direct || !inv || phase !== 'idle' || scan.loading || scan.error) return;
    const override = action === 'start_import' && manualLead;
    if (override && (!choice || !harness)) return;
    setPhase('sending'); setFeedback('');
    try {
      const reply = await scope.clients.files.repositorySetup({
        checkout: { place: { case: 'folderId', value: scan.folder } },
        action, head: inv.head, expectedBranch: inv.branch,
        mergeLocalImport: action === 'start_import' && inv.localImportDelivery,
        ...basicFields(action, scan.data),
        expectedImportRepository: action === 'start_import' ? inv.importGithubRepository : undefined,
        expectedBasicCommit: canChat ? scan.data?.commit : undefined,
        ...(override && harness && { importLead: { harness, modelId: pick.modelId, effortId: pick.effortId, signInId: account.id } }),
      }, actionOptions(scope, requestKey(), scope.signal));
      if (!scope.isCurrent()) return;
      if (reply.activeImportProjectId) {
        onStarted?.();
        go('/p/' + reply.activeImportProjectId + '/end-result');
      } else scan.refresh();
    } catch (e) {
      if (!expireSession(scope, e)) setFeedback(reason(e));
    } finally {
      setPhase('idle');
    }
  };

  const restore = async () => {
    if (!scope || phase !== 'idle' || entry?.kind !== 'restore' || !scan.data?.inventory) return;
    setPhase('sending'); setFeedback('');
    try {
      await scope.clients.files.repositorySetup({
        checkout: { place: { case: 'folderId', value: scan.folder } },
        action: 'restore', head: scan.data.inventory.head, expectedBranch: scan.data.inventory.branch,
      }, actionOptions(scope, requestKey(), scope.signal));
      if (scope.isCurrent()) scan.refresh();
    } catch (e) {
      if (!expireSession(scope, e)) setFeedback(reason(e));
    } finally {
      setPhase('idle');
    }
  };

  const start = async () => {
    if (!scope || phase !== 'idle' || !canStart) return;
    if (!intent.current) {
      if (!choice) return;
      intent.current = repositoryAgentIntent({ importRepository: importing, repositoryId: r.id, clientId, goal, ...choice, runMode, signInId: account.id,
        ownerHarnessDefault: !!pick.harness && account.rows.some((a) => a.id === account.id && !!a.registryId) && !pick.modelId && !pick.effortId && runMode === RunMode.ACP });
    }
    const sent = intent.current;
    setPhase('sending'); setFeedback('');
    try {
      if (scan.data?.inventory && importing) {
        await scope.clients.files.repositorySetup({
          checkout: { place: { case: 'folderId', value: scan.folder } },
          action: 'register_tests', head: scan.data.inventory.head, expectedBranch: scan.data.inventory.branch,
        }, actionOptions(scope, requestKey(), scope.signal));
      }
      const reply = await startRepositoryAgent(sent, { scope, signal: scope.signal, isCurrent: () => scope.isCurrent() });
      if (!reply) return setPhase('idle');
      // The agent joins through the watches, and its conversation then takes this column's place.
      intent.current = null;
      setPhase('started');
      onStarted?.();
    } catch (e) {
      if (expireSession(scope, e)) return;
      const unresolved = agentActionUnresolved(e);
      if (!unresolved && intent.current === sent) intent.current = null;
      setFeedback(unresolved ? agentActionFailure(e) : reason(e));
      setPhase('idle');
    }
  };
  const field = (id: string, label: string, control: ComponentChildren) => <div class="field">
    <label for={id}>{label}</label>
    {control}
  </div>;
  const leadFields = (id: string, chat: boolean) => <>
      {field(id + '-harness', t('repositories.page.harness'), <select id={id + '-harness'} class="select" value={(separateDefault ? pick.harness : harness) ?? ''} disabled={!options.length}
        onChange={(e) => { const value = e.currentTarget.value; edit(() => setPick({ harness: value || undefined, permissionLevel: pick.permissionLevel })); }}>
        {!harness && <option value="" disabled>{t('auth.first_run.no_harness_signed_in')}</option>}
        {unavailable && <option value={harness} disabled>{HARNESSES[harness]?.name ?? harness} (unavailable)</option>}
        {initial && separateDefault && <option value="">{HARNESSES[initial.harness]?.name ?? initial.harness} (automatic)</option>}
        {options.map((c) => <option key={c.harness} value={c.harness}>{HARNESSES[c.harness]?.name ?? c.harness}</option>)}
      </select>)}
      {chat && <LeadRunModeField id={id + '-run-mode'} support={report?.interactiveSupport} value={runMode}
        onChange={(mode) => edit(() => setPickedMode(mode))} />}
      {account.rows.length > 0 && field(id + '-account', t('project_lead.use_project_lead.subscription'), <select id={id + '-account'} class="select" value={account.id ?? ''} onChange={(e) => { const id = e.currentTarget.value; edit(() => setPick({ harness, signInId: id, permissionLevel: pick.permissionLevel })); }}>
        {account.rows.map((row) => <option key={row.id} value={row.id}>{row.name}</option>)}
      </select>)}
      {field(id + '-model', t('repositories.page.model'), <select id={id + '-model'} class="select" value={pick.modelId ?? ''} disabled={!description}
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
  const machineSelect = <select id={prefix + '-machine'} class="select" value={clientId} disabled={phase !== 'idle'}
    onChange={(e) => { const value = e.currentTarget.value; edit(() => { if (scan.data) setGoal(undefined); setClientId(value); setPick({ permissionLevel: pick.permissionLevel }); }); }}>
    {machines.map((m) => <option key={m.id} value={m.id} disabled={m.status !== 'online'}>{m.name}</option>)}
  </select>;
  const chatSettings = <>
    {leadFields(prefix, true)}
    {field(prefix + '-level', t('repositories.page.permission'), <select id={prefix + '-level'} class="select" value={String(level)}
      onChange={(e) => { const value = Number(e.currentTarget.value) as PermissionLevel; edit(() => setPick({ ...pick, permissionLevel: value })); }}>
      {permissionModesOf(description?.levels).map((mode) => <option key={mode} value={String(PERMISSION_MODES.indexOf(mode) + 1)}>{mode}</option>)}
    </select>)}
  </>;
  if (emptyChat) {
    const name = t('repositories.page.repository_agent');
    const label = t('ui.composer.message_the_name', { name: name.toLowerCase() });
    const busy = phase !== 'idle';
    return <>
      <div class="panel-head">
        <span class="avatar sm"><Icon name="network" size={12} /></span>
        <span class="who truncate">{name}</span>
        <span class="what truncate grow muted" role="status">{busy ? t('repositories.page.starting') : t('mission.state_word.stopped')}</span>
        <button type="button" class="icon-btn" aria-label={t('app.sidebar.settings')} aria-expanded={showSettings}
          disabled={busy} onClick={() => setShowSettings(!showSettings)}><Icon name="settings" size={15} /></button>
      </div>
      {showSettings && <div class="col repo-chat-settings">
        {field(prefix + '-machine', t('repositories.page.run_on'), machineSelect)}
        {chatSettings}
        {entry.kind === 'ready' && entry.summary && <details><summary>Repository summary</summary><p style="white-space:pre-wrap">{entry.summary}</p></details>}
      </div>}
      <ThreadView layout="column" rows={[]} resetKey={r.id} real
        label={t('mission.lead_rows.conversation_with_the_name', { name: name.toLowerCase() })} empty={t('mission.lead_rows.no_messages')} />
      <form class="mc-box repo-first-message" aria-busy={busy} onSubmit={(e) => { e.preventDefault(); void start(); }}>
        {setupFailure && <p class="error-text" data-setup-failure>{setupFailure}</p>}
        {why && <p class={feedback ? 'error-text' : 'muted'} role={feedback ? 'alert' : undefined}>{why}</p>}
        <div class="mc-unit"><div class="composer">
          <textarea aria-label={t('ui.composer.message')} placeholder={label} rows={2} value={goal} disabled={busy}
            onInput={(e) => { const value = e.currentTarget.value; edit(() => setGoal(value)); }}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) {
                e.preventDefault();
                if (canStart && !busy) void start();
              }
            }} />
          <div class="tools-row">
            <button type="submit" class="send" aria-label={t('ui.composer.send')} disabled={!canStart || busy}>
              <Icon name="arrow-up" size={15} />
            </button>
          </div>
        </div></div>
      </form>
    </>;
  }
  // A direct import shows its choice as labelled facts, grouped under the button each group belongs to.
  const setupShown = direct && !scan.loading && !scan.error;
  const inventory = scan.data?.inventory;
  const firstMessage = field(prefix + '-goal', t('repositories.page.first_message'), <textarea id={prefix + '-goal'} class="textarea" rows={saved || canChat ? 3 : 9} style="max-height:36dvh;overflow-y:auto;resize:vertical" value={goal}
    onInput={(e) => { const value = e.currentTarget.value; edit(() => setGoal(value)); }} />);
  return <form class="col" style="gap:var(--space-3);padding:var(--space-4);overflow:auto;min-height:0" aria-busy={phase !== 'idle'}
    onSubmit={(e) => { e.preventDefault(); void start(); }}>
    {!onStarted && <h2 class="page-title">{t('repositories.page.repository_agent')}</h2>}
    {setupFailure && <p class="error-text" data-setup-failure style="margin:0;overflow-wrap:anywhere">{setupFailure}</p>}
    {scan.error && <p class="error-text" role="alert">{scan.error} <button class="btn sm" type="button" onClick={scan.refresh}>Retry</button></p>}
    {scan.loading && <p role="status">Checking checkout…</p>}
    {entry?.kind === 'blocked' && <p role="alert">{entry.reason} <button type="button" class="btn sm" onClick={scan.refresh}>Retry scan</button></p>}
    {entry?.kind === 'finish' && <p>Finish the saved setup first. <a class="link" href={href(`/r/${r.id}/settings/import`)}>Review repository setup</a></p>}
    {saved && <div class="col" style="gap:var(--space-2);overflow-wrap:anywhere">
      <strong>Studio</strong>
      <span>This checkout has a saved setup. You can restore it without starting an agent.</span>
      {entry.summary && <details><summary>Repository summary</summary><p style="white-space:pre-wrap">{entry.summary}</p></details>}
      <div><button type="button" class="btn primary" disabled={phase !== 'idle'} onClick={() => void restore()}>
        {phase === 'idle' ? 'Use saved setup' : 'Restoring…'}
      </button></div>
    </div>}
    {importing && <div class="col" style="gap:var(--space-2);overflow-wrap:anywhere">
      <strong>Studio</strong>
      <span>No saved setup was found on {scan.data?.inventory?.branch} at {scan.data?.inventory?.head.slice(0, 8)}. Start an import to survey this repository.</span>
    </div>}
    {!setupShown && field(prefix + '-machine', t('repositories.page.run_on'), machineSelect)}
    {setupShown && <div class="col setup-recap">
      <strong>{canChat ? 'Basic setup saved' : basic ? 'Finish basic setup' : 'Set up this repository'}</strong>
      {basic && <span>{canChat ? inventory?.basicSetup || scan.data?.basicPublication ? 'Import when you need it, or send a message below.' :
        'The setup commit is on lgtm-studio-import locally. You can import later or send a message below.' :
        'Retry to recover the setup commit on lgtm-studio-import.'}</span>}
      <dl class="dl">
        <dt><label for={prefix + '-machine'}>{t('repositories.page.run_on')}</label></dt><dd>{machineSelect}</dd>
        <dt>Local branch</dt>
        <dd class="branch-route">
          <span class="input mono"><span class="truncate">{inventory?.branch} · {inventory?.head.slice(0, 8)}</span></span>
          <span class="branch-route-arrow" aria-label="to">→</span>
          <span class="input mono"><span class="truncate">lgtm-studio-import</span></span>
        </dd>
      </dl>
      {/* The skip consequence is the Skip for now group below, so the publication shows only once it has a state. */}
      {scan.data && (basic || scan.data.basicPublication) && <BasicPublication data={scan.data} busy={phase !== 'idle'} act={decide} />}
      {choosing && <section aria-label="Start import">
        <span class="label">Start import</span>
        <dl class="dl">
          <dt>Agent</dt><dd>Maps the code and writes a repository guide. You choose what else to import.</dd>
          {inventory?.importGithubRepository && <>
            <dt>After review</dt><dd>Pushes the full import to {inventory.importGithubRepository} on GitHub and merges a pull request into {inventory.branch} when repository rules allow</dd>
            <dt>Local checkout</dt><dd>Stays unchanged</dd>
          </>}
          {inventory?.localImportDelivery && <>
            <dt>After review</dt><dd>Merges the full import into {inventory.branch} if the local branch is clean and unchanged</dd>
          </>}
          <dt>Import lead</dt>
          <dd class="row" style="flex-wrap:wrap;gap:var(--space-3)">
            {!manualLead && <span>Planning · High complexity</span>}
            <button type="button" class="link" aria-pressed={manualLead} disabled={phase !== 'idle'}
              onClick={() => setManualLead(on => !on)}>{manualLead ? 'Use the default lead' : 'Choose the import lead'}</button>
          </dd>
        </dl>
        {manualLead && leadFields(prefix + '-import', false)}
      </section>}
      {!basic && <section aria-label="Skip for now">
        <span class="label">Skip for now</span>
        <dl class="dl">
          <dt>Agent</dt><dd>None runs. Saves only the basic setup.</dd>
          {inventory?.importGithubRepository ? <>
            <dt>Pushes</dt><dd>Only .lgtm/studio.json to lgtm-studio-import on {inventory.importGithubRepository}</dd>
            <dt>Merge</dt><dd>You decide who merges it</dd>
          </> : <>
            <dt>Setup commit</dt><dd>Stays on lgtm-studio-import locally</dd>
          </>}
        </dl>
      </section>}
      <div class="row" style="flex-wrap:wrap;gap:var(--space-2)">
        {choosing && <button type="button" class="btn primary" disabled={phase !== 'idle' || (manualLead && !choice) ||
          (!!scan.data && !scan.data.inventory?.basicSetup && ['pushing', 'merging', 'merged'].includes(scan.data.basicPublication))}
          onClick={() => void decide('start_import')}>Start import</button>}
        {canChat && scan.data?.inventory?.localImportDelivery && !scan.data.inventory.basicSetup && <button type="button" class="btn" disabled={phase !== 'idle' || scan.data.inventory.changed}
          onClick={() => void decide('merge_basic')}>Merge basic setup into {scan.data.inventory.branch}</button>}
        {!canChat && <button type="button" class="btn" disabled={phase !== 'idle'}
          onClick={() => void decide('skip_import')}>{basic ? 'Retry basic setup' : 'Skip for now'}</button>}
      </div>
      {phase === 'sending' && <span role="status">Waiting for Studio…</span>}
      {manualLead && !canChat && !feedback && why && <p class="muted">{why}</p>}
    </div>}
    {feedback && entry && !intent.current && <div>
      {!ready && <p class="error-text" role="alert">{feedback}</p>}
      <button type="button" class="btn sm" onClick={() => edit(scan.refresh)}>Refresh setup</button>
    </div>}
    {ready && <>
      {importing ? <details><summary>Edit import instructions</summary>{firstMessage}</details> : firstMessage}
      {chatSettings}
      {why && <p class={feedback ? 'error-text' : 'muted'} role={feedback ? 'alert' : undefined} style="margin:0;overflow-wrap:anywhere">{why}</p>}
      <span class="row"><button type="submit" class="btn primary" disabled={!canStart || phase !== 'idle'} aria-busy={phase !== 'idle'}>
        {phase === 'idle' ? importing ? 'Start import' : t('repositories.page.start_repository_agent') : t('repositories.page.starting')}
      </button></span>
    </>}
  </form>;
}
