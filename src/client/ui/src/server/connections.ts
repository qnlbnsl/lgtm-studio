import { t } from '../texts';
import { sha256Hex } from '../secure-context';
// The owner's GitHub App and personal token connections. Replies carry account metadata and setup information.
import { timestampMs } from '@bufbuild/protobuf/wkt';
import { createClient, type CallOptions, type Client } from '@connectrpc/connect';
import { createConnectTransport } from '@connectrpc/connect-web';
import { ConnectionService, GithubMode, GithubSignInState, type GitHubAccount, type GitHubPullTarget, type GitHubRepository } from '@lgtm/api/connections';
import { SAMPLE } from './address';
import { offers } from './api';
import { actionOptions, requestKey } from './agent-actions';
import { agentActionUnresolved } from './agent-copy';
import { expireSession, type SessionScope } from './sync';

/** True when the connected server has the connections to GitHub. */
export function connectionsOffered(): boolean { return offers(ConnectionService.typeName); }

// A real server's runner is made here, with the same transport as api.ts makes for a real server: the session is a
// cookie of the server, so each call sends the server's cookies. The sample inside the page answers only the
// GitHub sign-in of the first run, through the clients of api.ts.
const clients = new Map<string, Client<typeof ConnectionService>>();
function connections(scope: SessionScope, sample = false): Client<typeof ConnectionService> {
  if (scope.url === SAMPLE) {
    if (sample) return scope.clients.connections;
    throw new Error(t('server.connections.labels.the_sample_has_no_connections'));
  }
  let client = clients.get(scope.url);
  if (!client) {
    client = createClient(ConnectionService, createConnectTransport({
      baseUrl: scope.url, fetch: (input, init) => fetch(input, { ...init, credentials: 'include' }),
    }));
    clients.set(scope.url, client);
  }
  return client;
}

async function call<T>(scope: SessionScope, run: () => Promise<T>): Promise<T> {
  scope.signal.throwIfAborted();
  try {
    return await run();
  } catch (e) {
    expireSession(scope, e);
    throw e;
  }
}

// A call that got no answer keeps its request key, so a second click with the same request replays it.
// A definite answer or refusal drops the key.
const keys = new Map<string, string>();
async function keyedCall<T>(scope: SessionScope, retained: string, run: (options: CallOptions) => Promise<T>): Promise<T> {
  const key = keys.get(retained) ?? requestKey();
  keys.set(retained, key);
  try {
    const reply = await call(scope, () => run(actionOptions(scope, key, scope.signal)));
    keys.delete(retained);
    return reply;
  } catch (e) {
    if (!agentActionUnresolved(e)) keys.delete(retained);
    throw e;
  }
}

/** One connected GitHub account, as the website shows it. */
export type GitHubAccountRow = Omit<GitHubAccount, '$typeName' | '$unknown' | 'connectedAt'> & { connectedAt: number };
const toAccount = ({ $typeName, $unknown, connectedAt, ...account }: GitHubAccount): GitHubAccountRow => ({
  ...account, connectedBy: account.connectedBy || GithubMode.TOKEN,
  connectedAt: connectedAt ? timestampMs(connectedAt) : 0,
});

/** The longest token that the server takes, in bytes. */
export const TOKEN_BYTES = 8192;
/** The longest search text that the server takes, in bytes. */
export const QUERY_BYTES = 256;

export interface GitHubConnections { accounts: GitHubAccountRow[]; modeInUse: GithubMode }

/** Reads both kinds of connection and the current mode for Settings. */
export async function readGitHubConnections(scope: SessionScope, signal: AbortSignal): Promise<GitHubConnections> {
  const reply = await call(scope, () => connections(scope).listGitHubAccounts({}, { signal: AbortSignal.any([scope.signal, signal]) }));
  return { accounts: reply.accounts.map(toAccount), modeInUse: reply.modeInUse };
}

/** The repository search uses the accounts of the current mode. */
export async function listGitHubAccounts(scope: SessionScope, signal: AbortSignal): Promise<GitHubAccountRow[]> {
  const { accounts, modeInUse } = await readGitHubConnections(scope, signal);
  return modeInUse ? accounts.filter((a) => a.connectedBy === modeInUse) : accounts;
}

/** Reads the owner from a stored GitHub remote. */
export function githubRepositoryOwner(remote: string | null | undefined): string | undefined {
  if (!remote) return undefined;
  const absolute = /^(?:https?|ssh|git):\/\//i.test(remote);
  const prefix = absolute ? /^(?:https?|ssh|git):\/\/(?:[^/@]+@)?github\.com(?::\d+)?\//i : /^(?:[^/@]+@)?github\.com[/:]/i;
  const start = remote.match(prefix);
  if (!start) return undefined;
  const path = remote.slice(start[0].length);
  const match = path.match(/^([a-z0-9](?:[a-z0-9-]{0,37}[a-z0-9])?)\/([a-z0-9_.-]+)\/?$/i);
  const repo = match?.[2]?.replace(/\.git$/, '');
  if (repo && repo !== '.' && repo !== '..' && repo.length <= 100) return match?.[1]?.toLowerCase();
  return undefined;
}

/** A browser destination supplied by the server must use the web. */
export function githubWebAddress(address: string): string | undefined {
  if (!URL.canParse(address)) return undefined;
  const url = new URL(address);
  if ((url.protocol === 'https:' || url.protocol === 'http:') && !url.username && !url.password) return url.href;
  return undefined;
}

/** The window that GitHub's pages open in. The desktop gives them one of their own, which shares the session. */
export const githubWindow = () => window.studioBrowser ? 'studio-github' : '_self';

/** Starts the server's manifest flow for the owner's account or an organization. */
export function startGitHubApp(scope: SessionScope, organization: string | undefined, signal: AbortSignal) {
  return call(scope, () => connections(scope).startGitHubApp({ organization }, { signal: AbortSignal.any([scope.signal, signal]) }));
}

/** Starts authorization for an existing App connection. */
export async function authorizeGitHubApp(scope: SessionScope, login: string, signal: AbortSignal): Promise<string> {
  const reply = await call(scope, () => connections(scope).authorizeGitHubApp({ login }, { signal: AbortSignal.any([scope.signal, signal]) }));
  return reply.address;
}

// A connect whose outcome is open keeps its key under a digest of the token, so the token itself stays nowhere.
async function tokenDigest(token: string): Promise<string> {
  return sha256Hex(token);
}

/** Connects the account of a personal access token. */
export async function connectGitHub(scope: SessionScope, token: string): Promise<GitHubAccountRow | undefined> {
  const retained = 'connect:' + await tokenDigest(token);
  const reply = await keyedCall(scope, retained, (options) => connections(scope).connectGitHub({ token }, options));
  return reply.account && toAccount(reply.account);
}

/** Removes one connection of an account. */
export async function disconnectGitHub(scope: SessionScope, { login, connectedBy }: GitHubAccountRow): Promise<void> {
  await keyedCall(scope, `disconnect:${connectedBy}:${login}`, (options) => connections(scope).disconnectGitHub({ login, connectedBy }, options));
}

/** One repository that a connected account reaches. `repositoryId` names the stored repository with an equal remote. */
export interface GitHubRepositoryRow {
  login: string; fullName: string; private: boolean; description: string; defaultBranch: string;
  httpsLink: string; sshLink: string; pushedAt: number; repositoryId?: string;
}
const toRepository = (r: GitHubRepository): GitHubRepositoryRow => ({
  login: r.login, fullName: r.fullName, private: r.private, description: r.description, defaultBranch: r.defaultBranch,
  httpsLink: r.httpsLink, sshLink: r.sshLink, pushedAt: r.pushedAt ? timestampMs(r.pushedAt) : 0,
  ...(r.repositoryId && { repositoryId: r.repositoryId }),
});

/** Searches the repositories of one account, or of every account without a login. */
export async function searchGitHub(
  scope: SessionScope, { login, query, pageToken }: { login?: string; query: string; pageToken?: string }, signal: AbortSignal,
): Promise<{ repositories: GitHubRepositoryRow[]; next?: string }> {
  const reply = await call(scope, () => connections(scope).searchGitHubRepositories(
    { query, ...(login && { login }), ...(pageToken && { pageToken }) }, { signal: AbortSignal.any([scope.signal, signal]) }));
  return { repositories: reply.repositories.map(toRepository), ...(reply.nextPageToken && { next: reply.nextPageToken }) };
}

// ---- the GitHub sign-in of the first run, with GitHub's device flow ----------------------------------

/** What the person needs to approve a device sign-in on GitHub. */
export interface GitHubSignInStart {
  id: string; userCode: string; verificationUri: string; expiresAt: number; intervalMs: number; installLink: string;
}

/** Starts a device sign-in. The sample inside the page answers it too. */
export async function startGitHubSignIn(scope: SessionScope, signal: AbortSignal): Promise<GitHubSignInStart> {
  const reply = await call(scope, () => connections(scope, true).startGitHubSignIn({}, { signal: AbortSignal.any([scope.signal, signal]) }));
  return {
    id: reply.signInId, userCode: reply.userCode, verificationUri: reply.verificationUri,
    expiresAt: reply.expiresAt ? timestampMs(reply.expiresAt) : 0,
    // GitHub asks for at least five seconds between polls. The sample asks for one.
    intervalMs: Math.max(1, reply.intervalSeconds || 5) * 1000, installLink: reply.installLink,
  };
}

/** The state of a device sign-in, and the login once it is signed in. */
export async function getGitHubSignIn(scope: SessionScope, id: string, signal: AbortSignal): Promise<{ state: GithubSignInState; login?: string }> {
  const reply = await call(scope, () => connections(scope, true).getGitHubSignIn({ signInId: id }, { signal: AbortSignal.any([scope.signal, signal]) }));
  return { state: reply.state, ...(reply.login && { login: reply.login }) };
}

/** Stops a waiting device sign-in. */
export async function cancelGitHubSignIn(scope: SessionScope, id: string): Promise<void> {
  await call(scope, () => connections(scope, true).cancelGitHubSignIn({ signInId: id }, { signal: scope.signal }));
}

/** The accounts of the person's GitHub sign-in: the installations of the shared App that the person reaches. */
export async function listSignInAccounts(scope: SessionScope, signal: AbortSignal): Promise<GitHubAccountRow[]> {
  const reply = await call(scope, () => connections(scope, true).listGitHubAccounts({}, { signal: AbortSignal.any([scope.signal, signal]) }));
  return reply.accounts.map(toAccount).filter((a) => a.connectedBy === GithubMode.SIGN_IN);
}

/** Searches the repositories of one account of the sign-in. */
export async function searchSignInRepositories(
  scope: SessionScope, login: string, query: string, signal: AbortSignal,
): Promise<GitHubRepositoryRow[]> {
  const reply = await call(scope, () => connections(scope, true).searchGitHubRepositories({ query, login }, { signal: AbortSignal.any([scope.signal, signal]) }));
  return reply.repositories.map(toRepository);
}

// Never send an account, token or provider URL from the page. The server looks
// up the stored GitHub repository and checks both commits again before posting.
export function listPulls(scope: SessionScope, repositoryId: string, page: number) {
  return call(scope, () => connections(scope).listGitHubPulls({ repositoryId, page }, { signal: scope.signal }));
}

export function prepareReview(scope: SessionScope, target: GitHubPullTarget) {
  return call(scope, () => connections(scope).prepareGitHubReview({ target }, { signal: scope.signal }));
}

export async function submitReview(scope: SessionScope, target: GitHubPullTarget, event: 'APPROVE' | 'COMMENT', body: string) {
  const retained = 'review:' + await sha256Hex(JSON.stringify([scope.url, target, event, body]));
  return keyedCall(scope, retained, (options) => connections(scope).submitGitHubReview({ target, event, body, confirmed: true }, options));
}
