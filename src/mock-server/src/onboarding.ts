// The sample answers of the guided first run: folder scans, the folder tree of a clone, the tracking and set-up of a
// clone, and a GitHub sign-in with GitHub's device flow. The records are invented, and no call leaves the engine.
//
// A sign-in becomes signed in after a few polls, so "Use sample data" walks the whole first run.
import { create } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError, type ConnectRouter, type HandlerContext } from '@connectrpc/connect';
import {
  ConnectionService, GitHubAccountSchema, GitHubRepositorySchema, GithubAccountKind, GithubMode, GithubSignInState,
  type GitHubRepository,
} from '@lgtm/api/connections';
import {
  ChildFolderSchema, FolderScanRefusal, ListFoldersResponseSchema, ProjectService, RepositorySchema, ScanFoldersResponseSchema,
  ScannedFolderSchema, ScannedRepositorySchema, type ListFoldersRequest, type ScanFoldersRequest, type SetUpRepositoryRequest,
  type SetUpRepositoryResponseSchema, type TrackRepositoryRequest, type TrackRepositoryResponseSchema,
} from '@lgtm/api/projects';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { sampleRepositories } from './identifiers.ts';

/** The home folder of the sample machine, as the machine resolves `~`. */
const HOME = '/home/maya';

interface SampleRepository { name: string; branch?: string; clean: boolean; remote?: string; repositoryId?: string }
// The repositories the sample machine has, by the folder that holds them. A folder that is not here holds none.
const SCANS: Record<string, Record<string, SampleRepository>> = {
  'studio-test': {
    'atlas-web': { name: 'atlas-web', branch: 'main', clean: true, remote: 'github.com/acme/atlas-web' },
    'checkout-api': { name: 'checkout-api', branch: 'main', clean: false, remote: 'github.com/acme/checkout-api' },
    'lgtm-studio': { name: 'lgtm-studio', branch: 'master', clean: true, remote: 'github.com/mayaokafor/lgtm-studio', repositoryId: sampleRepositories.lgtm.id },
  },
  // A folder of many repositories, so that the first run's filter shows.
  archive: {
    'analytics-dashboard': { name: 'analytics-dashboard', branch: 'main', clean: true },
    'billing-service': { name: 'billing-service', branch: 'main', clean: true },
    'docs-site': { name: 'docs-site', branch: 'main', clean: true },
    'email-templates': { name: 'email-templates', branch: 'main', clean: true },
    'feature-flags': { name: 'feature-flags', branch: 'main', clean: true },
    'infra-terraform': { name: 'infra-terraform', branch: 'main', clean: true },
    'legacy-admin': { name: 'legacy-admin', branch: 'main', clean: true },
    'load-tests': { name: 'load-tests', branch: 'main', clean: true },
    'marketing-site': { name: 'marketing-site', branch: 'main', clean: true },
    'search-indexer': { name: 'search-indexer', branch: 'main', clean: true },
    'support-bot': { name: 'support-bot', branch: 'main', clean: true },
    'warehouse-etl': { name: 'warehouse-etl', branch: 'main', clean: true },
  },
  code: {
    'design-system': { name: 'design-system', branch: 'main', clean: true, remote: 'github.com/acme/design-system' },
    'mobile-app': { name: 'mobile-app', branch: 'develop', clean: true },
    'runners/acme-portal': { name: 'acme-portal', branch: 'main', clean: false },
  },
};
// The linked Git worktrees in each folder, which a scan counts and leaves out.
const WORKTREES: Record<string, number> = { 'studio-test': 2, worktrees: 2 };
// The child folders of each folder the tree can open, relative to the home folder.
const CHILDREN: Record<string, [string, boolean][]> = {
  '': [['.cache', false], ['.config', false], ['Documents', false], ['archive', false], ['code', false], ['studio-test', false], ['worktrees', false]],
  archive: [['analytics-dashboard', true], ['billing-service', true], ['docs-site', true], ['email-templates', true], ['feature-flags', true], ['infra-terraform', true], ['legacy-admin', true], ['load-tests', true], ['marketing-site', true], ['search-indexer', true], ['support-bot', true], ['warehouse-etl', true]],
  'studio-test': [['atlas-web', true], ['checkout-api', true], ['lgtm-studio', true], ['notes', false]],
  // A folder that holds only linked worktrees, which a scan leaves out.
  worktrees: [['atlas-web-fix', true], ['atlas-web-review', true]],
  code: [['clients', false], ['design-system', true], ['mobile-app', true]],
  'code/clients': [['acme-portal', true]],
  Documents: [],
};

// Repository folders and hidden folders can also be opened by the picker.
for (const [parent, repositories] of Object.entries(SCANS)) {
  for (const at of Object.keys(repositories)) CHILDREN[`${parent}/${at}`] ??= [];
}
CHILDREN['.cache'] = [];
CHILDREN['.config'] = [];

/** The folder below the home folder that a typed path names, or undefined for a path outside it. */
function relativeToHome(path: string): string | undefined {
  const trimmed = path.trim().replace(/\/+$/, '');
  if (trimmed === '~' || trimmed === HOME) return '';
  if (trimmed.startsWith('~/')) return trimmed.slice(2);
  if (trimmed.startsWith(HOME + '/')) return trimmed.slice(HOME.length + 1);
  return undefined;
}
const usablePath = (path: string) => path.startsWith('/') || path === '~' || path.startsWith('~/');

/** ScanFolders: the repositories of a folder and the folders under it, up to three levels deep. */
export function scanFolders(req: ScanFoldersRequest): MessageInitShape<typeof ScanFoldersResponseSchema> {
  if (req.folders.length < 1 || req.folders.length > 16) throw new ConnectError('Name from 1 through 16 folders.', Code.InvalidArgument);
  if (req.folders.some((f) => !usablePath(f))) throw new ConnectError('The machine, repository or folder path is invalid.', Code.InvalidArgument);
  const folders = req.folders.map((path) => {
    const under = relativeToHome(path);
    const known = under !== undefined && under in CHILDREN;
    if (!known) return create(ScannedFolderSchema, { path, refusal: FolderScanRefusal.NOT_FOUND });
    const resolved = under ? `${HOME}/${under}` : HOME;
    const repositories = Object.entries(SCANS)
      .flatMap(([parent, list]) => Object.entries(list).map(([at, r]) => ({ at: `${parent}/${at}`, r })))
      .filter(({ at }) => !under || at === under || at.startsWith(under + '/'))
      .sort((a, b) => a.at.localeCompare(b.at))
      .map(({ at, r }) => create(ScannedRepositorySchema, {
        path: `${HOME}/${at}`, name: r.name, clean: r.clean,
        ...(r.branch && { branch: r.branch }), ...(r.remote && { remote: r.remote }), ...(r.repositoryId && { repositoryId: r.repositoryId }),
      }));
    const worktreesLeftOut = Object.entries(WORKTREES)
      .filter(([parent]) => !under || parent === under || parent.startsWith(under + '/'))
      .reduce((sum, [, count]) => sum + count, 0);
    return create(ScannedFolderSchema, { path, resolvedPath: resolved, repositories, worktreesLeftOut });
  });
  return { folders };
}

/** ListFolders: the child folders of one folder, hidden ones included. */
export function listFolders(req: ListFoldersRequest): MessageInitShape<typeof ListFoldersResponseSchema> {
  if (!usablePath(req.path)) throw new ConnectError('The machine, repository or folder path is invalid.', Code.InvalidArgument);
  if (req.path === '/' || req.path === '/home') return {
    resolvedPath: req.path, folders: [{ name: req.path === '/' ? 'home' : 'maya', isRepository: false }],
  };
  const under = relativeToHome(req.path);
  // A folder that the sample does not list is not on the sample machine.
  if (under === undefined || !(under in CHILDREN)) return { refusal: FolderScanRefusal.NOT_FOUND };
  const children = CHILDREN[under]!;
  return {
    resolvedPath: under ? `${HOME}/${under}` : HOME,
    folders: children.map(([name, isRepository]) => create(ChildFolderSchema, { name, isRepository })),
  };
}

// ---- tracking and setting up a clone -----------------------------------------------------------------
/** The links of the sample: an HTTPS or SSH link to a repository, at most 2,048 bytes. */
const usableLink = (link: string) => link.length <= 2048 && (/^https:\/\/[^/@\s]+\/\S+$/.test(link) || /^(ssh:\/\/)?[\w.-]+@[\w.-]+[:/]\S+$/.test(link));
const linkName = (link: string) => (link.trim().replace(/\/+$/, '').split(/[/:]/).pop() || '').replace(/\.git$/, '');

/** TrackRepository: the sample tracks a link as a repository without a folder, named after the link. */
export function trackRepository(req: TrackRepositoryRequest): MessageInitShape<typeof TrackRepositoryResponseSchema> {
  const link = req.link.trim();
  if (!usableLink(link) || !linkName(link)) throw new ConnectError('The link is not an HTTPS or SSH link to a repository.', Code.InvalidArgument);
  const name = linkName(link);
  return { repository: create(RepositorySchema, { id: 'tracked-' + name.toLowerCase().replace(/[^a-z0-9]+/g, '-'), name, tracked: true, cloneLink: link }) };
}

/**
 * SetUpRepository: the sample takes the clone and names its operation. A set-up without a harness clones without an agent,
 * as the owner decided on 2026-12-07, so a model, effort or permission level without a harness is refused, as the server does.
 */
export function setUpRepository(req: SetUpRepositoryRequest): MessageInitShape<typeof SetUpRepositoryResponseSchema> {
  const choice = req.harness === undefined
    ? req.modelId === undefined && req.effortId === undefined && req.permissionLevel === undefined
    : req.harness !== '' && new TextEncoder().encode(req.harness).length <= 32;
  if (!req.repositoryId || !req.runnerId || !choice) throw new ConnectError('The identifier, turn, or agent choice is invalid.', Code.InvalidArgument);
  if (req.name !== undefined && (!req.name || /[\\/]/.test(req.name) || req.name === '.' || req.name === '..')) {
    throw new ConnectError('The folder name is invalid.', Code.InvalidArgument);
  }
  if (req.parentFolder !== undefined && !usablePath(req.parentFolder)) throw new ConnectError('The parent folder is invalid.', Code.InvalidArgument);
  return { operationId: crypto.randomUUID() };
}

// ---- GitHub ------------------------------------------------------------------------------------------
const LOGIN = 'mayaokafor';
const INSTALL_LINK = 'https://github.com/apps/lgtm-studio/installations/new';
const ACCOUNTS: { login: string; kind: GithubAccountKind; repos: [string, boolean, number, string?][] }[] = [
  { login: LOGIN, kind: GithubAccountKind.PERSONAL, repos: [
    ['lgtm-studio', false, 2, sampleRepositories.lgtm.id], ['dotfiles', false, 14 * 24], ['blog', false, 30 * 24],
  ] },
  { login: 'acme', kind: GithubAccountKind.ORGANIZATION, repos: [
    ['atlas-docs', false, 1, sampleRepositories['atlas-docs'].id], ['billing-api', true, 20, sampleRepositories['billing-api'].id],
    ['checkout-api', true, 26], ['design-system', false, 72], ['infra', true, 7 * 24], ['docs-site', false, 30 * 24],
  ] },
];
/** How many polls a sample sign-in waits before it is signed in. */
const POLLS_TO_APPROVE = 2;

function repository(login: string, name: string, priv: boolean, hoursAgo: number, repositoryId?: string): GitHubRepository {
  return create(GitHubRepositorySchema, {
    login, fullName: `${login}/${name}`, private: priv, description: '', defaultBranch: 'main',
    httpsLink: `https://github.com/${login}/${name}.git`, sshLink: `git@github.com:${login}/${name}.git`,
    pushedAt: timestampFromMs(Date.now() - hoursAgo * 3_600_000), ...(repositoryId && { repositoryId }),
  });
}

/** Registers the GitHub sign-in of the sample. One engine holds one person's sign-in. */
export function registerGitHubSignIn(router: ConnectRouter, needSession: (ctx: HandlerContext) => void): void {
  const signIns = new Map<string, { polls: number; state: GithubSignInState; expiresAt: number }>();
  let signedInAt = 0;
  const need = (id: string) => {
    const found = signIns.get(id);
    if (!found) throw new ConnectError('The sign-in was not found.', Code.NotFound);
    return found;
  };
  router.service(ConnectionService, {
    listGitHubAccounts(_req, ctx) {
      needSession(ctx);
      if (!signedInAt) return { accounts: [] };
      return {
        modeInUse: GithubMode.SIGN_IN,
        accounts: ACCOUNTS.map((a) => create(GitHubAccountSchema, {
          login: a.login, kind: a.kind, connectedBy: GithubMode.SIGN_IN, connectedAt: timestampFromMs(signedInAt),
          allRepositories: false, repositoryCount: a.repos.length, installationLink: INSTALL_LINK,
        })),
      };
    },
    searchGitHubRepositories(req, ctx) {
      needSession(ctx);
      if (!signedInAt) return { repositories: [] };
      const query = req.query.trim().toLowerCase();
      const repositories = ACCOUNTS.filter((a) => !req.login || a.login === req.login)
        .flatMap((a) => a.repos.map(([name, priv, hours, id]) => repository(a.login, name, priv, hours, id)))
        .filter((r) => !query || r.fullName.toLowerCase().includes(query));
      return { repositories };
    },
    startGitHubSignIn(_req, ctx) {
      needSession(ctx);
      // The sample runs in the page, including on plain HTTP without randomUUID.
      const id = crypto.randomUUID?.() ?? 'sample-github-' + signIns.size;
      const expiresAt = Date.now() + 15 * 60_000;
      signIns.set(id, { polls: 0, state: GithubSignInState.WAITING, expiresAt });
      return {
        signInId: id, userCode: 'WDJB-MJHT', verificationUri: 'https://github.com/login/device',
        expiresAt: timestampFromMs(expiresAt), intervalSeconds: 1, installLink: INSTALL_LINK,
      };
    },
    getGitHubSignIn(req, ctx) {
      needSession(ctx);
      const found = need(req.signInId);
      if (found.state === GithubSignInState.WAITING) {
        if (Date.now() > found.expiresAt) found.state = GithubSignInState.EXPIRED;
        else if (++found.polls >= POLLS_TO_APPROVE) { found.state = GithubSignInState.SIGNED_IN; signedInAt ||= Date.now(); }
      }
      return { state: found.state, ...(found.state === GithubSignInState.SIGNED_IN && { login: LOGIN }) };
    },
    cancelGitHubSignIn(req, ctx) {
      needSession(ctx);
      const found = need(req.signInId);
      if (found.state === GithubSignInState.WAITING) found.state = GithubSignInState.FAILED;
      return {};
    },
  });
}

/** Registers ScanFolders, ListFolders, TrackRepository and SetUpRepository for an engine whose ProjectService has no block of its own. */
export function registerFolderCalls(router: ConnectRouter, needSession: (ctx: HandlerContext) => void): void {
  router.rpc(ProjectService.method.scanFolders, (req, ctx) => { needSession(ctx); return scanFolders(req); });
  router.rpc(ProjectService.method.listFolders, (req, ctx) => { needSession(ctx); return listFolders(req); });
  router.rpc(ProjectService.method.trackRepository, (req, ctx) => { needSession(ctx); return trackRepository(req); });
  router.rpc(ProjectService.method.setUpRepository, (req, ctx) => { needSession(ctx); return setUpRepository(req); });
}
