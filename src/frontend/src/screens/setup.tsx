// The guided first run, as the owner chose on 2026-12-07: a step rail beside one content pane on a wide screen,
// and one column on a phone. It holds the welcome, the repository step with its three tabs, and the done step.
// The agent step comes from auth.tsx, which drives the steps for the sample and for a server.
//
// The design is docs/specs/2026-12-07-guided-onboarding-design.md, and design/DESIGN.md "The first run".
import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import type { ComponentChildren } from 'preact';
import { GithubAccountKind, GithubSignInState } from '@lgtm/api/connections';
import { FolderScanRefusal, type ScannedFolder } from '@lgtm/api/projects';
import { Icon, ago, cx, go, update } from '../lib';
import * as act from '../actions';
import { FolderPickerDialog } from '../folder-picker';
import { sampleIdentifiers } from '../data';
import { GITHUB_MARK } from '../brands';
import { SAMPLE } from '../server/address';
import { copyText } from '../secure-context';
import { changeServer, connect, expireSession, type SessionScope } from '../server/sync';
import {
  addRepository, folderFailure, folderIntent, folderRejected, folderScanRefusal, listFolders, scanFolders,
} from '../server/folders';
import {
  cancelGitHubSignIn, connectionsOffered, getGitHubSignIn, githubWebAddress, listSignInAccounts, searchSignInRepositories,
  startGitHubSignIn, type GitHubAccountRow, type GitHubRepositoryRow, type GitHubSignInStart,
} from '../server/connections';
import { repoTracking, setUpRepository, trackRepository, waitForClone } from '../server/repositories';
import { agentActionFailure as actionText } from '../server/agent-copy';
import { cloneFailure } from './service';
import { passWelcome, welcomePath } from '../welcome';
import type { Machine, State } from '../types';
import { t } from '../texts';

// ---- the frame: the rail, the content pane and its foot ---------------------------------------------------------
export type GuidedStep = 'welcome' | 'agents' | 'models' | 'repositories' | 'addons' | 'done';
const RAIL: Exclude<GuidedStep, 'welcome'>[] = ['agents', 'models', 'repositories', 'addons', 'done'];

/** The current step, and the furthest step reached. A tab that passed the welcome starts at the agent step. */
export function useGuidedSteps(firstStep: () => GuidedStep, initialReach = 0) {
  const [step, setStep] = useState<GuidedStep>(firstStep);
  const [reach, setReach] = useState(() => Math.max(initialReach, RAIL.findIndex((name) => name === step)));
  const to = (next: GuidedStep) => {
    setStep(next);
    const i = RAIL.indexOf(next as Exclude<GuidedStep, 'welcome'>);
    if (i >= 0) setReach((r) => Math.max(r, i));
  };
  return { step, reach, to };
}
const STEP_NAMES = { models: t('setup.steps.models'), agents: t('setup.steps.agents'), repositories: t('setup.steps.repositories'), addons: t('setup.addons.step_name'), done: t('setup.steps.done') };
const PATH_NAMES = { personal: t('setup.welcome.personal'), server: t('setup.welcome.server'), sample: t('setup.steps.sample') };
/** The line above a step's title at a desk: the path chosen on the welcome and the step, as "Personal · step 1 of 4". */
function stepLine(at: number): string {
  const path = welcomePath();
  const step = { step: at + 1, count: RAIL.length };
  return path ? t('setup.steps.path_step_of', { path: PATH_NAMES[path], ...step }) : t('setup.steps.step_of', step);
}

function Spinner({ size = 14 }: { size?: number }) { return <Icon name="loader-circle" size={size} class="auth-spin" />; }
function GitHubMark({ size = 14 }: { size?: number }) {
  return <svg class="icon" width={size} height={size} viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d={GITHUB_MARK} /></svg>;
}

/** The guided frame. `reach` is the furthest step the person reached, and the rail opens any step up to it. */
export function Guided({ step, reach, onStep, locked, onSkip, skipping, foot, wide, children }: {
  step: GuidedStep; reach: number; onStep: (step: GuidedStep) => void; locked?: boolean;
  onSkip?: () => void; skipping?: boolean; foot: ComponentChildren; wide?: boolean; children: ComponentChildren;
}) {
  const at = RAIL.indexOf(step as Exclude<GuidedStep, 'welcome'>);
  const skip = onSkip && <button type="button" class="btn ghost sm" disabled={skipping} onClick={onSkip}>{t('auth.first_run.skip_setup')}</button>;
  return <main class="guided">
    <aside class="gs-rail">
      <div class="gs-brand"><span class="auth-mark">{t('auth.brand.lg')}</span><span>{t('auth.brand.lgtm_studio')}</span></div>
      <ol class="gs-steps" aria-label={t('auth.steps.setup_steps')}>
        {RAIL.map((name, i) => {
          const done = i < at;
          const now = i === at;
          return <li key={name} class={cx(done && 'done', now && 'now')} aria-current={now ? 'step' : undefined}>
            <button type="button" disabled={locked || i > reach} onClick={() => onStep(name)}>
              <span class="mark">{done ? <Icon name="check" size={11} /> : i + 1}</span>
              <span>{STEP_NAMES[name]}</span>
            </button>
          </li>;
        })}
      </ol>
      <div class="gs-rail-foot">{skip}</div>
    </aside>
    <section class="gs-main">
      <div class="gs-body" key={step}>
        <div class={cx('gs-col', wide && 'wide')}>
          {at >= 0 && <div class="gs-mstep">
            <span>{t('setup.steps.step_of', { step: at + 1, count: RAIL.length })} · <b>{STEP_NAMES[RAIL[at]!]}</b></span>
            {skip}
          </div>}
          {at >= 0 && <p class="gs-eye">{stepLine(at)}</p>}
          {children}
        </div>
      </div>
      <div class="gs-foot"><div class={cx('gs-foot-in', wide && 'wide')}>{foot}</div></div>
    </section>
  </main>;
}

// ---- the welcome ------------------------------------------------------------------------------------------------
/**
 * The welcome asks where Studio runs. Before a server is chosen, Personal connects to the server that served the page,
 * and in setup it opens the agent step. Studio server opens the connection screen. Pro, Team and Enterprise are not built.
 */
export function Welcome({ s, onPersonal }: { s: State; onPersonal?: () => void }) {
  const personal = () => {
    passWelcome('personal');
    if (onPersonal) { onPersonal(); return; }
    // The website asks its own address first. A server behind it signs in, and its first run opens the agent step.
    go('/setup');
    void connect('/');
  };
  const studioServer = () => { passWelcome('server'); if (s.server.status !== 'ask') changeServer(); };
  const sample = () => {
    passWelcome('sample');
    if (s.server.sample && onPersonal) onPersonal();
    else void connect(SAMPLE);
  };
  const cards: [string, string, string, string | null, ComponentChildren][] = [
    ['monitor', t('setup.welcome.personal'), t('setup.welcome.personal_text'), t('setup.welcome.free'),
      <button type="button" class="btn primary" onClick={personal}>{t('setup.welcome.start')}</button>],
    ['monitor-smartphone', t('setup.welcome.plans'), t('setup.welcome.plans_text'), null,
      <button type="button" class="btn" disabled>{t('setup.welcome.coming_soon')}</button>],
    ['server', t('setup.welcome.server'), t('setup.welcome.server_text'), null,
      <button type="button" class="btn" onClick={studioServer}>{t('setup.welcome.connect')}</button>],
  ];
  return <Guided step="welcome" reach={-1} onStep={() => {}} locked wide
    foot={<><span class="grow" /><span class="faint">{t('setup.welcome.or')}</span>
      <button type="button" class="btn ghost" disabled={s.server.status === 'connecting'} onClick={sample}>{t('connect.connect.use_sample_data')}</button></>}>
    <h1 class="gs-title">{t('setup.welcome.title')}</h1>
    <p class="gs-lede">{t('setup.welcome.lede')}</p>
    <div class="gs-cards">
      {cards.map(([icon, title, text, tag, button]) => <section key={title} class="gs-card" aria-label={title}>
        <div class="gs-card-h"><span class="gs-tile"><Icon name={icon} size={18} /></span>{tag && <span class="gs-tag">{tag}</span>}</div>
        <b>{title}</b>
        <p>{text}</p>
        {button}
      </section>)}
    </div>
  </Guided>;
}

// ---- the repository picks -------------------------------------------------------------------------------------
/** One repository that the person picked on one of the three tabs. */
export type RepoPick =
  | { kind: 'folder'; key: string; name: string; path: string; shown: string; branch?: string }
  | { kind: 'github'; key: string; name: string; link: string; fullName: string }
  | { kind: 'link'; key: string; name: string; link: string; parent: string };

interface ScanRoot { typed: string; loading: boolean; result?: ScannedFolder; error?: string }
type GhPhase = 'idle' | 'checking' | 'off' | 'starting' | 'code' | 'signed' | 'expired' | 'denied' | 'failed' | 'unavailable';
interface TreeListing { loading: boolean; resolved?: string; children?: { name: string; isRepository: boolean }[]; error?: string }

/** The name a clone's folder takes from its link, as `git clone` does. */
export const repoName = (link: string) => (link.trim().replace(/\/+$/, '').split(/[/:]/).pop() || '').replace(/\.git$/, '');
/** A remote without its scheme, user, port separator and `.git`, for comparing two spellings of one remote. */
const remoteKey = (remote: string) => remote.trim().toLowerCase().replace(/^[a-z+]+:\/\//, '').replace(/^[^@/]+@/, '').replace(':', '/').replace(/\.git$/, '').replace(/\/+$/, '');
/** A path as the person typed its folder: the resolved prefix becomes the typed one, so `~` stays `~`. */
const shownPath = (path: string, root: ScannedFolder) => root.resolvedPath && path.startsWith(root.resolvedPath + '/') ? root.path.replace(/\/+$/, '') + path.slice(root.resolvedPath.length) : path;
const trimPath = (path: string) => path.trim().replace(/(.)\/+$/, '$1');

export interface Picker {
  tab: 'folders' | 'github' | 'link'; setTab(tab: Picker['tab']): void;
  roots: ScanRoot[]; scanError: string; picked: Map<string, RepoPick>; toggle(pick: RepoPick, on?: boolean): void;
  addFolder(path: string): Promise<string>;
  gh: { phase: GhPhase; start?: GitHubSignInStart; login?: string; error?: string };
  ghSignIn(): void; ghCancel(): void; ghRefresh(): void;
  accounts: GitHubAccountRow[]; account: string; setAccount(login: string): void;
  searchFailed: boolean; query: string; setQuery(text: string): void; repos: GitHubRepositoryRow[]; reposLoading: boolean;
  link: string; setLink(text: string): void; name: string; setName(text: string): void; dest: string; setDest(path: string): void;
  choose(path: string): Promise<string>;
  nameError: string; picks(): RepoPick[];
  /** Empties the selection once it is added. */
  clear(): void;
}

/**
 * The state of the repository step, kept by the step's driver so that it survives a visit to another step.
 * `machine` is the machine that scans, lists and clones, and `workspace` is its Studio folder.
 */
export function usePicker({ s, scope, machine, workspace, active, initialTab }: {
  s: State; scope: SessionScope | null; machine: Machine | undefined; workspace: string; active: boolean; initialTab?: Picker['tab'];
}): Picker {
  const clientId = machine?.id ?? '';
  const machineName = machine?.name ?? t('repositories.tracking.the_machine');
  const sample = scope?.url === SAMPLE;
  const [tab, setTab] = useState<Picker['tab']>(initialTab ?? 'folders');
  const [roots, setRoots] = useState<ScanRoot[]>([]);
  const [scanError, setScanError] = useState('');
  const [picked, setPicked] = useState(() => new Map<string, RepoPick>());
  const [gh, setGh] = useState<Picker['gh']>({ phase: 'idle' });
  const [accounts, setAccounts] = useState<GitHubAccountRow[]>([]);
  const [account, setAccount] = useState('');
  const [query, setQuery] = useState('');
  const [repos, setRepos] = useState<GitHubRepositoryRow[]>([]);
  const [reposLoading, setReposLoading] = useState(false);
  const [link, setLinkText] = useState('');
  const [name, setNameText] = useState('');
  const [nameEdited, setNameEdited] = useState(false);
  const [dest, setDest] = useState(workspace);
  const [tree, setTree] = useState<Record<string, TreeListing>>({});
  const currentClient = useRef(clientId);
  currentClient.current = clientId;
  const life = useRef(new AbortController());
  useEffect(() => () => life.current.abort(), []);
  const signal = () => AbortSignal.any([life.current.signal, ...(scope ? [scope.signal] : [])]);
  const reader = () => ({ client: scope!.clients.projects, signal: signal() });
  const failed = (error: unknown) => { if (scope) expireSession(scope, error); return folderFailure(error).text; };

  // The Studio folder is scanned once the step opens. Another machine starts over.
  const scanned = useRef('');
  useEffect(() => {
    if (!active || !scope || !clientId || machine?.status !== 'online' || scanned.current === clientId) return;
    scanned.current = clientId;
    setRoots([{ typed: workspace, loading: true }]); setScanError(''); setDest(workspace); setTree({}); setPicked(new Map());
    scanFolders(clientId, [workspace], reader()).then(
      (reply) => {
        if (currentClient.current !== clientId || !scope.isCurrent()) return;
        const result = reply.folders[0];
        if (!result) return setRoots([{ typed: workspace, loading: false, error: folderRejected }]);
        // A scanned folder selects nothing, as the owner decided on 2026-12-07, so the person chooses each repository.
        setRoots([{ typed: workspace, loading: false, result, ...(result.refusal !== FolderScanRefusal.UNSPECIFIED && { error: folderScanRefusal(result.refusal, workspace, machineName) }) }]);
      },
      (error) => { if (currentClient.current === clientId && scope.isCurrent()) setRoots([{ typed: workspace, loading: false, error: failed(error) }]); },
    );
  }, [active, scope, clientId, workspace, machine?.status]);

  const toggle = (pick: RepoPick, on?: boolean) => setPicked((now) => {
    const next = new Map(now);
    if (on ?? !next.has(pick.key)) next.set(pick.key, pick); else next.delete(pick.key);
    return next;
  });
  const addFolder = async (typed: string): Promise<string> => {
    const path = trimPath(typed);
    if (!path) return t('setup.folders.enter_a_folder');
    if (roots.some((r) => r.typed === path)) return t('setup.folders.already_listed', { path });
    if (!scope || !clientId) return folderRejected;
    try {
      const reply = await scanFolders(clientId, [path], reader());
      if (currentClient.current !== clientId || !scope.isCurrent()) return folderRejected;
      const result = reply.folders[0];
      if (!result) return folderRejected;
      if (result.refusal !== FolderScanRefusal.UNSPECIFIED) return folderScanRefusal(result.refusal, path, machineName);
      if (!result.repositories.length && result.cut) return t('setup.folders.cut_empty');
      if (!result.repositories.length) return result.worktreesLeftOut
        ? t('setup.folders.only_worktrees', { path, count: result.worktreesLeftOut })
        : t('setup.folders.none_found', { path });
      setRoots((now) => [...now, { typed: path, loading: false, result }]);
      return '';
    } catch (error) {
      return failed(error);
    }
  };

  // ---- GitHub
  const polling = useRef<{ id: string; timer?: ReturnType<typeof setTimeout> } | null>(null);
  const stopPolling = () => { const p = polling.current; polling.current = null; if (p?.timer) clearTimeout(p.timer); };
  useEffect(() => stopPolling, []);
  const loadAccounts = async () => {
    if (!scope) return;
    try {
      const list = await listSignInAccounts(scope, signal());
      setAccounts(list);
      setAccount((now) => list.some((a) => a.login === now) ? now : list[0]?.login ?? '');
      return list;
    } catch (error) {
      if (scope) expireSession(scope, error);
      return undefined;
    }
  };
  // The tab asks once whether the person is already signed in.
  useEffect(() => {
    if (!active || tab !== 'github' || gh.phase !== 'idle' || !scope) return;
    if (!sample && !connectionsOffered()) { setGh({ phase: 'unavailable' }); return; }
    setGh({ phase: 'checking' });
    void loadAccounts().then((list) => setGh(list?.length ? { phase: 'signed' } : { phase: 'off' }));
  }, [active, tab, gh.phase, scope]);
  const poll = (start: GitHubSignInStart) => {
    stopPolling();
    const mine = { id: start.id } as { id: string; timer?: ReturnType<typeof setTimeout> };
    polling.current = mine;
    const next = () => {
      mine.timer = setTimeout(async () => {
        if (polling.current !== mine || !scope) return;
        try {
          const reply = await getGitHubSignIn(scope, start.id, signal());
          if (polling.current !== mine) return;
          if (reply.state === GithubSignInState.WAITING) return next();
          polling.current = null;
          if (reply.state === GithubSignInState.SIGNED_IN) {
            setGh({ phase: 'signed', start, ...(reply.login && { login: reply.login }) });
            void loadAccounts();
          } else setGh({ phase: reply.state === GithubSignInState.EXPIRED ? 'expired' : reply.state === GithubSignInState.DENIED ? 'denied' : 'failed' });
        } catch (error) {
          if (polling.current !== mine) return;
          polling.current = null;
          if (scope) expireSession(scope, error);
          setGh({ phase: 'failed', error: actionText(error) });
        }
      }, start.intervalMs);
    };
    next();
  };
  const ghSignIn = () => {
    if (!scope) return;
    setGh({ phase: 'starting' });
    startGitHubSignIn(scope, signal()).then(
      (start) => { setGh({ phase: 'code', start }); poll(start); },
      (error) => { expireSession(scope, error); setGh({ phase: 'failed', error: actionText(error) }); },
    );
  };
  const ghCancel = () => {
    const id = gh.start?.id;
    stopPolling();
    setGh({ phase: 'off' });
    if (scope && id) cancelGitHubSignIn(scope, id).catch((error) => { expireSession(scope, error); });
  };
  // The repositories of the chosen account, a moment after the search text stops changing.
  const [refreshes, setRefreshes] = useState(0);
  const [searchFailed, setSearchFailed] = useState(false);
  useEffect(() => {
    if (!scope || gh.phase !== 'signed' || !account) return;
    const controller = new AbortController();
    setReposLoading(true); setSearchFailed(false);
    const timer = setTimeout(() => {
      searchSignInRepositories(scope, account, query.trim(), AbortSignal.any([controller.signal, signal()])).then(
        (list) => { if (!controller.signal.aborted) { setRepos(list); setReposLoading(false); } },
        (error) => { if (!controller.signal.aborted) { expireSession(scope, error); setRepos([]); setSearchFailed(true); setReposLoading(false); } },
      );
    }, query ? 250 : 0);
    return () => { controller.abort(); clearTimeout(timer); };
  }, [scope, gh.phase, account, query, refreshes]);
  const ghRefresh = () => { void loadAccounts(); setRefreshes((n) => n + 1); };

  // ---- Git link
  const listTree = async (path: string): Promise<TreeListing> => {
    if (!scope || !clientId) return { loading: false, error: folderRejected };
    try {
      const reply = await listFolders(clientId, path, reader());
      if (reply.refusal !== FolderScanRefusal.UNSPECIFIED) return { loading: false, error: folderScanRefusal(reply.refusal, path, machineName) };
      return { loading: false, resolved: reply.resolvedPath, children: reply.folders.map((f) => ({ name: f.name, isRepository: f.isRepository })) };
    } catch (error) {
      return { loading: false, error: failed(error) };
    }
  };
  const open = (path: string) => {
    if (tree[path]) return;
    setTree((now) => ({ ...now, [path]: { loading: true } }));
    void listTree(path).then((listing) => setTree((now) => ({ ...now, [path]: listing })));
  };
  useEffect(() => { if (active && tab === 'link') { open(dest); } }, [active, tab, dest, clientId]);
  const choose = async (typed: string): Promise<string> => {
    const path = trimPath(typed);
    if (!/^(~|\/)/.test(path)) return t('auth.check_path.use_a_full_path_such_as');
    const listing = await listTree(path);
    if (listing.error) return listing.error;
    setTree((now) => ({ ...now, [path]: listing }));
    setDest(path);
    return '';
  };
  const setLink = (text: string) => { setLinkText(text); if (!nameEdited) setNameText(repoName(text)); };
  const setName = (text: string) => { const next = text.trim(); setNameText(next); setNameEdited(next !== repoName(link)); };
  const destChildren = tree[dest]?.children;
  const nameError = !link.trim() ? '' : !name ? t('setup.link.name_empty')
    : /[\\/]/.test(name) || name === '.' || name === '..' ? t('setup.link.name_path')
    : destChildren?.some((c) => c.name === name) ? t('setup.link.name_taken', { path: dest, name }) : '';

  const picks = (): RepoPick[] => [
    ...picked.values(),
    ...(link.trim() && !nameError ? [{ kind: 'link' as const, key: 'link', name, link: link.trim(), parent: dest }] : []),
  ];
  return {
    tab, setTab, roots, scanError, picked, toggle, addFolder,
    gh, ghSignIn, ghCancel, ghRefresh, accounts, account, setAccount: (login) => { if (login !== account) { setRepos([]); setReposLoading(true); setAccount(login); } setQuery(''); },
    query, setQuery, repos, reposLoading, searchFailed,
    link, setLink, name, setName, dest, setDest: (path) => { setDest(path); open(path); }, choose,
    nameError, picks,
    clear: () => { setPicked(new Map()); setLinkText(''); setNameText(''); setNameEdited(false); },
  };
}

/** True when Studio already has the scanned repository on the machine. */
function inStudio(s: State, clientId: string, r: { path: string; repositoryId?: string }): boolean {
  if (r.repositoryId) return true;
  return s.repos.some((repo) => repo.folders[clientId] === r.path || (repo.folderRecords ?? []).some((f) => f.clientId === clientId && f.resolvedPath === r.path));
}

// ---- the repository step --------------------------------------------------------------------------------------
/** The three tabs of the repository step. Every tab adds to one selection. */
export function RepositoriesStep({ s, p, machine, workspace, machines }: {
  s: State; p: Picker; machine: Machine | undefined; workspace: string; machines?: ComponentChildren;
}) {
  const tabs: [Picker['tab'], ComponentChildren, string][] = [
    ['folders', <Icon name="folder" size={14} />, t('setup.tabs.folders')],
    ['github', <GitHubMark />, t('setup.tabs.github')],
    ['link', <Icon name="link" size={14} />, t('setup.tabs.link')],
  ];
  const selection = p.picks();
  const tabRefs = useRef<(HTMLButtonElement | null)[]>([]);
  const keys = (e: KeyboardEvent, i: number) => {
    if (e.key !== 'ArrowRight' && e.key !== 'ArrowLeft') return;
    e.preventDefault();
    const n = (i + (e.key === 'ArrowRight' ? 1 : tabs.length - 1)) % tabs.length;
    p.setTab(tabs[n]![0]); tabRefs.current[n]?.focus();
  };
  return <>
    <h1 class="gs-title">{t('setup.repositories.title')}</h1>
    {machines}
    <div class="gs-repo-grid">
    <div class="gs-picker">
    <div class="gs-seg" role="tablist" aria-label={t('setup.tabs.source')}>
      {tabs.map(([id, icon, label], i) => <button key={id} ref={(el) => { tabRefs.current[i] = el; }} type="button" role="tab" id={'gs-tab-' + id}
        aria-selected={p.tab === id} aria-controls={'gs-panel-' + id} tabIndex={p.tab === id ? 0 : -1} onKeyDown={(e) => keys(e, i)} onClick={() => p.setTab(id)}>
        {icon}<span>{label}</span>
      </button>)}
    </div>
    <div role="tabpanel" id={'gs-panel-' + p.tab} aria-labelledby={'gs-tab-' + p.tab}>
      {p.tab === 'folders' ? <FoldersTab s={s} p={p} machine={machine} />
        : p.tab === 'github' ? <GitHubTab s={s} p={p} machine={machine} workspace={workspace} />
        : <LinkTab p={p} machine={machine} workspace={workspace} />}
    </div>
    </div>
    <aside class="gs-review" aria-label="Selected repositories">
      <h2 class="gs-sect" aria-live="polite">Selected · {selection.length}</h2>
      {machine && <p class="gs-hint">On {machine.name}</p>}
      {selection.length === 0 ? <p class="gs-hint">Choose repositories from any tab to review them here.</p> :
        <ul>{selection.map(pick => {
          const label = pick.kind === 'github' ? pick.fullName : pick.name;
          const parent = pick.kind === 'link' ? pick.parent : workspace;
          return <li key={pick.key}>
            <span><b>{label}</b><small>{pick.kind === 'folder' ? 'Use ' + pick.shown : 'Clone to ' + parent.replace(/\/$/, '') + '/' + pick.name}</small></span>
            <button type="button" class="btn ghost icon sm" aria-label={'Remove ' + label}
              onClick={() => { if (pick.kind === 'link') { p.setName(''); p.setLink(''); } else p.toggle(pick, false); }}>
              <Icon name="x" size={14} />
            </button>
          </li>;
        })}</ul>}
      {selection.length > 0 && <p class="gs-hint">Studio adds these checkouts. You can review the first message before starting each import.</p>}
    </aside>
    </div>
  </>;
}

const Check = () => <span class="gs-cb"><Icon name="check" size={12} /></span>;

/** A folder with more repositories than this shows a filter above its list. */
const FILTER_FROM = 8;

function FoldersTab({ s, p, machine }: { s: State; p: Picker; machine: Machine | undefined }) {
  const [picking, setPicking] = useState(false);
  const [filters, setFilters] = useState<Record<string, string>>({});
  const clientId = machine?.id ?? '';
  return <>
    {p.roots.map((root) => {
      const list = root.result?.repositories ?? [];
      const filter = (filters[root.typed] ?? '').trim().toLowerCase();
      const shown = filter ? list.filter((r) => (r.name + '\n' + shownPath(r.path, root.result!)).toLowerCase().includes(filter)) : list;
      const free = root.result ? list.filter((r) => !inStudio(s, clientId, r)).map((r) => folderRepoPick(r, root.result!)) : [];
      const visible = new Set(shown.map((r) => 'folder:' + r.path));
      const freeShown = free.filter((pick) => visible.has(pick.key));
      const chosen = free.filter((pick) => p.picked.has(pick.key)).length;
      return <div key={root.typed} class="gs-group">
        <div class="gs-pick-h">
          <p class="gs-sect">{t('setup.folders.in_folder', { path: <span class="mono">{root.typed}</span> })}</p>
          {free.length > 0 && <span class="gs-acts">
            <span class="gs-count" aria-live="polite">{t('setup.folders.selected_count', { count: chosen, total: free.length })}</span>
            <button type="button" class="link sm" disabled={freeShown.every((pick) => p.picked.has(pick.key))}
              onClick={() => freeShown.forEach((pick) => p.toggle(pick, true))}>{t('setup.folders.select_all')}</button>
            <button type="button" class="link sm" disabled={!freeShown.some((pick) => p.picked.has(pick.key))}
              onClick={() => freeShown.forEach((pick) => p.toggle(pick, false))}>{t('setup.folders.select_none')}</button>
          </span>}
        </div>
        {list.length > FILTER_FROM && <input type="search" class="input gs-search" value={filters[root.typed] ?? ''} placeholder={t('setup.folders.filter')}
          aria-label={t('setup.folders.filter_label', { path: root.typed })} spellcheck={false} autocapitalize="off" autocomplete="off"
          onInput={(e) => { const text = e.currentTarget.value; setFilters((now) => ({ ...now, [root.typed]: text })); }} />}
        {root.loading ? <p class="gs-hint" role="status"><Spinner size={13} />{t('setup.folders.scanning', { path: root.typed })}</p>
          : root.error ? <p class="gs-hint err" role="alert"><Icon name="circle-alert" size={13} />{root.error}</p>
          : !list.length ? <p class="gs-hint">{root.result?.cut ? t('setup.folders.cut_empty') : t('setup.folders.none_found', { path: root.typed })}</p>
          : !shown.length ? <p class="gs-hint">{t('setup.folders.no_match', { text: filters[root.typed]!.trim() })}</p>
          : <div class={cx('gs-pick', list.length > FILTER_FROM && 'long')} role="group" aria-label={root.typed}>
            {shown.map((r) => {
              const pick = folderRepoPick(r, root.result!);
              const here = inStudio(s, clientId, r);
              const on = !here && p.picked.has(pick.key);
              const details = r.detailsUnavailable ? [t('setup.folders.details_unavailable')]
                : [r.branch ?? t('setup.folders.detached'), r.clean ? t('setup.folders.clean') : t('setup.folders.changed')];
              return <button key={r.path} type="button" class="gs-pick-row" role="checkbox" aria-checked={on} aria-disabled={here}
                onClick={() => { if (!here) p.toggle(pick); }}>
                <Check />
                <span class="gs-pick-text"><b>{r.name}</b><small><span class="mono">{pick.kind === 'folder' ? pick.shown : ''}</span> · {details.join(' · ')}</small></span>
                {here ? <span class="gs-tag">{t('setup.folders.in_studio')}</span> : <Icon name="git-branch" size={14} class="faint" />}
              </button>;
            })}
          </div>}
        {root.result?.cut && list.length > 0 && <p class="gs-hint">{t('setup.folders.cut')}</p>}
        {!!root.result?.worktreesLeftOut && <p class="gs-hint">{t('setup.folders.worktrees_left_out', { count: root.result.worktreesLeftOut })}</p>}
      </div>;
    })}
    <div class="gs-pick-foot"><span /><button type="button" class="btn sm" onClick={() => setPicking(true)}><Icon name="folder-plus" size={14} /><span>{t('setup.folders.add_folder')}</span></button></div>
    {picking && <FolderPickerDialog key={machine?.id} title={t('setup.folders.add_folder')} machine={machine} onPick={p.addFolder} onClose={() => setPicking(false)} />}
  </>;
}
const folderRepoPick = (r: ScannedFolder['repositories'][number], root: ScannedFolder): RepoPick =>
  ({ kind: 'folder', key: 'folder:' + r.path, name: r.name, path: r.path, shown: shownPath(r.path, root), ...(r.branch && { branch: r.branch }) });

function GitHubTab({ s, p, machine, workspace }: { s: State; p: Picker; machine: Machine | undefined; workspace: string }) {
  const { gh } = p;
  const clientId = machine?.id ?? '';
  // A repository is on this machine when Studio has its folder there, or when a scanned folder has its remote.
  const scannedRemotes = useMemo(() => new Set(p.roots.flatMap((r) => r.result?.repositories ?? []).flatMap((r) => r.remote ? [remoteKey(r.remote)] : [])), [p.roots]);
  const onMachine = (r: GitHubRepositoryRow) => (r.repositoryId && s.repos.some((x) => x.id === r.repositoryId && !!x.folders[clientId]))
    || scannedRemotes.has(remoteKey(r.httpsLink)) || scannedRemotes.has(remoteKey(r.sshLink));
  const [failedCopy, setFailedCopy] = useState<string>();
  const [copying, setCopying] = useState(false);
  const copyAndOpen = async (event: MouseEvent) => {
    const start = gh.start;
    const button = event.currentTarget as HTMLButtonElement;
    if (!start || copying) return;
    const address = githubWebAddress(start.verificationUri);
    setCopying(true);
    try {
      // The browser can take focus as soon as GitHub opens. Finish copying first.
      await copyText(start.userCode);
    } catch {
      setFailedCopy(start.id);
      return;
    } finally {
      setCopying(false);
    }
    if (!button.isConnected) return;
    setFailedCopy(undefined);
    act.toast(t('setup.github.copied'));
    if (address) window.open(address, '_blank', 'noopener');
  };
  const selected = p.accounts.find(a => a.login === p.account) ?? p.accounts[0];
  const address = githubWebAddress(selected?.installationLink || gh.start?.installLink || '');
  const install = () => { if (address) window.open(address, '_blank', 'noopener'); };
  if (gh.phase === 'unavailable') return <p class="gs-hint">{t('setup.github.unavailable')}</p>;
  if (gh.phase === 'idle' || gh.phase === 'checking') return <p class="gs-hint" role="status"><Spinner size={13} />{t('setup.github.checking')}</p>;
  if (gh.phase === 'off' || gh.phase === 'starting') return <div class="gs-rows">
    <div class="gs-row"><span class="gs-tile"><GitHubMark size={16} /></span>
      <span><b>{t('setup.github.sign_in_title')}</b><small>{t('setup.github.sign_in_text')}</small></span>
      <button type="button" class="btn sm" disabled={gh.phase === 'starting'} aria-busy={gh.phase === 'starting'} onClick={p.ghSignIn}>{gh.phase === 'starting' && <Spinner />}<span>{t('setup.github.sign_in')}</span></button>
    </div>
  </div>;
  if (gh.phase === 'code' && gh.start) {
    const manual = failedCopy === gh.start.id;
    const address = githubWebAddress(gh.start.verificationUri);
    const minutes = Math.max(1, Math.round((gh.start.expiresAt - Date.now()) / 60_000));
    return <>
      <div class="gs-rows">
        <div class="gs-row"><span class="gs-tile"><GitHubMark size={16} /></span>
          <span><b>{t('setup.github.code_title')}</b><small>{t('setup.github.code_where', { address: <span class="mono">{gh.start.verificationUri.replace(/^https:\/\//, '')}</span>, minutes })}</small>
            <span class="gs-code" aria-label={t('setup.github.code')}>{gh.start.userCode}</span></span>
        </div>
      </div>
      {manual && <p class="gs-hint err" role="alert">{t('setup.github.copy_failed')}{' '}
        {address && <a href={address} target="_blank" rel="noopener noreferrer">{t('setup.github.open')}</a>}
      </p>}
      <div class="gs-pick-foot">
        <span class="gs-state off" role="status"><Spinner />{t('setup.github.waiting')}</span>
        <span class="gs-acts">
          <button type="button" class="btn sm ghost" onClick={p.ghCancel}>{t('setup.cancel')}</button>
          <button type="button" class="btn sm" disabled={copying} onClick={copyAndOpen}><Icon name="external-link" size={14} /><span>{t('setup.github.copy_open')}</span></button>
        </span>
      </div>
    </>;
  }
  if (gh.phase !== 'signed') return <div class="gs-rows">
    <div class="gs-row"><span class="gs-tile err"><Icon name="circle-alert" size={15} /></span>
      <span><b>{gh.phase === 'expired' ? t('setup.github.expired') : gh.phase === 'denied' ? t('setup.github.denied') : t('setup.github.failed')}</b>{gh.error && <small>{gh.error}</small>}</span>
      <button type="button" class="btn sm" onClick={p.ghSignIn}>{t('setup.github.try_again')}</button>
    </div>
  </div>;
  const login = gh.login || p.accounts.find(a => a.kind === GithubAccountKind.PERSONAL)?.login;
  return <>
    <div class="gs-access">
      <section>
        <b><Icon name="circle-check" size={15} /> {login ? t('setup.github.signed_in_as', { login }) : 'Signed in to GitHub'}</b>
        <p class="gs-hint">Device sign-in lets Studio act on your behalf within your GitHub permissions.</p>
      </section>
      <section>
        <b><Icon name="shield-check" size={15} /> GitHub App access</b>
        <p class="gs-hint">{selected ? selected.allRepositories
          ? `All repositories on ${selected.login} (${selected.repositoryCount})`
          : `${selected.repositoryCount} selected repositories on ${selected.login}`
          : 'Install the app to choose which repositories Studio can access.'}</p>
        <button type="button" class="btn sm" disabled={!address} onClick={install}><Icon name="external-link" size={14} />
          <span>{selected ? 'Manage repository access' : t('setup.github.install')}</span></button>
      </section>
    </div>
    {p.accounts.length === 0 ? <p class="gs-hint">{t('setup.github.no_accounts')} <button type="button" class="link sm" onClick={p.ghRefresh}>{t('setup.github.refresh')}</button></p> : <>
      <div class="gs-pick-h gs-gap">
        <div class="gs-seg flat" role="radiogroup" aria-label={t('setup.github.account')}>
          {p.accounts.map((a) => <button key={a.login} type="button" role="radio" aria-checked={p.account === a.login} onClick={() => p.setAccount(a.login)}>{a.login}</button>)}
        </div>
        <button type="button" class="link sm" onClick={p.ghRefresh}>{t('setup.github.refresh')}</button>
      </div>
      <p class="gs-hint">{t('setup.repositories.clone_destination', { folder: <span class="mono">{workspace}</span>, machine: machine?.name ?? '' })}</p>
      <div class="gs-query"><input class="input gs-search" type="search" value={p.query} placeholder={t('setup.github.search', { login: p.account })} aria-label={t('setup.github.search_label')}
        onInput={(e) => p.setQuery(e.currentTarget.value)} />
        {p.reposLoading && <span role="status" aria-label={t('setup.github.loading')}><Spinner size={15} /></span>}
      </div>
      {p.searchFailed ? <p role="alert">GitHub search failed. <button class="link" type="button" onClick={p.ghRefresh}>Retry search</button></p>
        : p.reposLoading && !p.repos.length ? null
        : !p.repos.length ? <p class="gs-hint">{t('setup.github.no_repositories')}</p>
        : <div class="gs-pick" role="group" aria-label={t('setup.github.repositories_of', { login: p.account })} aria-busy={p.reposLoading}>
          {p.repos.map((r) => {
            const here = onMachine(r);
            const key = 'github:' + r.fullName;
            const on = !here && p.picked.has(key);
            const pick: RepoPick = { kind: 'github', key, name: r.fullName.split('/').pop() ?? r.fullName, fullName: r.fullName, link: r.httpsLink || r.sshLink };
            return <button key={r.fullName} type="button" class="gs-pick-row" role="checkbox" aria-checked={on} aria-disabled={here}
              onClick={() => { if (!here) p.toggle(pick); }}>
              <Check />
              <span class="gs-pick-text"><b>{r.fullName}</b><small>{r.private ? t('setup.github.private') : t('setup.github.public')}{r.pushedAt ? ' · ' + t('setup.github.updated', { when: ago(r.pushedAt) }) : ''}</small></span>
              {here && <span class="gs-tag">{t('setup.github.in_folder', { path: workspace })}</span>}
            </button>;
          })}
        </div>}
    </>}
  </>;
}

function LinkTab({ p, machine, workspace }: { p: Picker; machine: Machine | undefined; workspace: string }) {
  const [choosing, setChoosing] = useState(false);
  return <div class="gs-stack">
    <p class="gs-hint">{t('setup.repositories.clone_destination', { folder: <span class="mono">{p.dest}</span>, machine: machine?.name ?? '' })}</p>
    <div class="field">
      <label for="gs-link">{t('setup.link.link')}</label>
      <input id="gs-link" class="input mono" value={p.link} placeholder={t('setup.link.placeholder')} spellcheck={false} autocapitalize="off" autocomplete="off"
        onInput={(e) => p.setLink(e.currentTarget.value)} />
    </div>
    <div class="field">
      <span class="label" id="gs-tree-label">{t('setup.link.clone_into')}</span>
      <div class="field">
        <label for="gs-clone-name">{t('setup.link.folder_name')}</label>
        <input id="gs-clone-name" class="input mono" value={p.name} spellcheck={false} aria-invalid={!!p.nameError}
          aria-describedby="gs-name-error" onInput={(e) => p.setName(e.currentTarget.value)} />
      </div>
      <div class="gs-pick-foot">
        <span class="mono gs-path">{p.dest}/<b>{p.link.trim() ? p.name || '…' : t('setup.link.name_placeholder')}</b></span>
        <button type="button" class="btn sm" onClick={() => setChoosing(true)}><Icon name="folder-open" size={14} /><span>{t('setup.link.choose')}</span></button>
      </div>
      {p.nameError && <p id="gs-name-error" class="gs-hint err" role="alert">{p.nameError}</p>}
      {p.dest !== workspace && <p class="gs-hint"><Icon name="info" size={12} />{t('setup.link.outside')}</p>}
    </div>
    <p class="gs-hint">{t('setup.link.credentials')}</p>
    {choosing && <FolderPickerDialog key={machine?.id} title={t('setup.link.choose_title')} machine={machine} initialPath={p.dest} onPick={p.choose} onClose={() => setChoosing(false)} />}
  </div>;
}

// ---- adding the picks -----------------------------------------------------------------------------------------
/** One repository of the done step: what was picked, and how its addition or clone goes. */
export interface AddRow {
  pick: RepoPick; phase: 'adding' | 'queued' | 'cloning' | 'added' | 'cloned' | 'failed'; text?: string;
  repositoryId?: string; path: string;
}

/** Setup adds folders and clones repositories. Only the repository page can start an agent. */
export function useAdding({ s, scope, machine, workspace }: {
  s: State; scope: SessionScope | null; machine: Machine | undefined; workspace: string;
}) {
  const [rows, setRows] = useState<AddRow[]>([]);
  const clientId = machine?.id ?? '';
  const machineName = machine?.name ?? t('repositories.tracking.the_machine');
  const sample = scope?.url === SAMPLE;
  const patch = (key: string, change: Partial<AddRow>) => setRows((now) => now.map((r) => r.pick.key === key ? { ...r, ...change } : r));
  const clonePath = (pick: RepoPick) => `${pick.kind === 'link' ? pick.parent : workspace}/${pick.name}`;

  const addSample = (picks: RepoPick[]) => {
    picks.forEach((pick, i) => {
      const finish = () => act.sampleLater(() => {
        const path = pick.kind === 'folder' ? pick.shown : clonePath(pick);
        const id = act.slug(pick.name);
        update((st) => {
          const known = st.repos.find((r) => r.id === id);
          if (known) known.folders[clientId] = path;
          else st.repos.push({ id, name: pick.name, prefix: sampleIdentifiers.trackRepository(pick.name), main: pick.kind === 'folder' ? pick.branch ?? 'main' : 'main',
            remote: pick.kind === 'folder' ? null : pick.link.replace(/^https:\/\//, '').replace(/\.git$/, ''), sampleImport: { state: 'new' }, folders: { [clientId]: path } });
          st.expanded['repo:' + (known ? known.id : id)] = true;
        });
        patch(pick.key, { phase: pick.kind === 'folder' ? 'added' : 'cloned', repositoryId: id, path });
      }, (pick.kind === 'folder' ? 500 : 1400) + i * 300);
      if (pick.kind === 'folder' || !scope) { finish(); return; }
      const projects = scope.clients.projects;
      void projects.trackRepository({ link: pick.link }, { signal: scope.signal }).then((reply) => projects.setUpRepository({
        repositoryId: reply.repository?.id ?? '', clientId,
        ...(pick.name !== reply.repository?.name && { name: pick.name }),
        ...(pick.kind === 'link' && pick.parent !== workspace && { parentFolder: pick.parent }),
      }, { signal: scope.signal })).then(
        () => { if (scope.isCurrent()) finish(); },
        (error) => { if (scope.isCurrent()) patch(pick.key, { phase: 'failed', text: actionText(error) }); },
      );
    });
  };

  const addOne = async (pick: RepoPick) => {
    if (!scope) return;
    const isCurrent = () => scope.isCurrent();
    try {
      if (pick.kind === 'folder') {
        const reply = await addRepository(folderIntent({ procedure: 'add', clientId, path: pick.path }), { client: scope.clients.projects, signal: scope.signal, isCurrent });
        if (!reply) return;
        if (!reply.repository?.id) return patch(pick.key, { phase: 'failed', text: folderRejected });
        return patch(pick.key, { phase: 'added', repositoryId: reply.repository.id });
      }
      const repository = await trackRepository(scope, pick.link);
      if (!repository) return patch(pick.key, { phase: 'failed', text: folderRejected });
      if (repository.folders.some((f) => f.clientId === clientId)) return patch(pick.key, { phase: 'added', repositoryId: repository.id });
      await setUpRepository(scope, {
        repositoryId: repository.id, clientId,
        ...(pick.name !== repository.name && { name: pick.name }),
        ...(pick.kind === 'link' && pick.parent !== workspace && { parentFolder: pick.parent }),
      });
      patch(pick.key, { phase: 'cloning', repositoryId: repository.id });
      await waitForClone(scope, repository, clientId);
    } catch (error) {
      if (expireSession(scope, error)) return;
      patch(pick.key, { phase: 'failed', text: pick.kind === 'folder' ? folderFailure(error).text : actionText(error) });
    }
  };

  const cloneInOrder = async (picks: RepoPick[]) => {
    for (const pick of picks) {
      if (!scope?.isCurrent()) return;
      if (pick.kind === 'folder') continue;
      patch(pick.key, { phase: 'cloning' });
      await addOne(pick);
    }
  };

  const add = (picks: RepoPick[]) => {
    setRows(picks.map((pick) => ({ pick, phase: pick.kind === 'folder' ? 'adding' : sample ? 'cloning' : 'queued', path: pick.kind === 'folder' ? pick.shown : clonePath(pick) })));
    if (sample) addSample(picks);
    else {
      for (const pick of picks) if (pick.kind === 'folder') void addOne(pick);
      void cloneInOrder(picks);
    }
  };

  // A clone on a server finishes when the repositories watch shows its folder on the machine, or fails with its reason.
  const shown = rows.map((row): AddRow => {
    if (sample || row.phase !== 'cloning' || !row.repositoryId) return row;
    const repo = s.repos.find((r) => r.id === row.repositoryId);
    if (!repo) return row;
    const setup = repoTracking(repo).setup;
    if (setup?.state === 'failed') return { ...row, phase: 'failed', text: cloneFailure(setup.failure, row.pick.name, machineName) };
    const folder = repo.folders[clientId];
    return folder ? { ...row, phase: 'cloned', path: folder } : row;
  });
  const running = shown.some((r) => r.phase === 'adding' || r.phase === 'queued' || r.phase === 'cloning');
  return { rows: shown, add, running, reset: () => setRows([]) };
}

export function readyRepository(row: AddRow): row is AddRow & { repositoryId: string } {
  return (row.phase === 'added' || row.phase === 'cloned') && !!row.repositoryId;
}

/** The list of the done step. */
export function DoneList({ rows, machine, onTalk, working }: {
  rows: AddRow[]; machine: Machine | undefined; onTalk?: (id: string) => void; working: boolean;
}) {
  if (!rows.length) return <p class="gs-hint">{t('setup.done.none_hint')}</p>;
  return <>
    <p class="gs-sect">{t('setup.done.on', { machine: machine?.name ?? '' })}</p>
    <ul class="gs-rows" aria-label={t('setup.done.list')}>
      {rows.map((r) => <li key={r.pick.key} class="gs-row">
        <span class={cx('gs-tile', readyRepository(r) && 'ok', r.phase === 'failed' && 'err')}><Icon name="folder-git-2" size={16} /></span>
        <span><b>{r.pick.name}</b><small class="mono">{r.path}</small>{r.phase === 'failed' && <small class="error-text" role="alert">{r.text}</small>}
          {r.phase === 'cloned' && <small>{t('setup.done.no_agent')}</small>}</span>
        <span class="gs-end">
          <span role="status" class={cx('gs-state', readyRepository(r) && 'ok', r.phase === 'failed' && 'err', (r.phase === 'adding' || r.phase === 'queued' || r.phase === 'cloning') && 'off')}>
            {r.phase === 'adding' || r.phase === 'queued' || r.phase === 'cloning' ? <Spinner /> : <Icon name={r.phase === 'failed' ? 'circle-alert' : 'circle-check'} size={14} />}
            {t(`setup.done.${r.phase}` as 'setup.done.added')}
          </span>
          {onTalk && readyRepository(r) &&
            <button type="button" class="btn sm primary" disabled={working} aria-label={t('setup.done.talk_name', { name: r.pick.name })}
              onClick={() => onTalk(r.repositoryId)}>{t('setup.done.talk_short')}</button>}
        </span>
      </li>)}
    </ul>
  </>;
}

/** The title of the done step. */
export function doneTitle(rows: AddRow[], running: boolean): string {
  const ok = rows.filter(readyRepository);
  if (running) return t('setup.done.title_running');
  if (ok.length === 1) return t('setup.done.title_one', { name: ok[0]!.pick.name });
  if (ok.length > 1) return t('setup.done.title_many', { count: ok.length });
  return t('setup.done.title_none');
}

/** The primary button of the repository step names how many repositories it adds. */
export function addLabel(count: number): string {
  return count ? t('setup.repositories.add_count', { count }) : t('setup.repositories.add');
}
