// The owner's GitHub accounts on the server (stage 1, part 5, item s1-repo-W3).
//
// The server keeps each account's personal access token in OpenBao, and uses it only to list repositories. A token
// leaves this website once, in ConnectGitHub, and no reply carries it back. The server asks GitHub at the moment of a
// search and keeps no copy, so the website keeps none either.
import { timestampMs } from '@bufbuild/protobuf/wkt';
import { createClient, type CallOptions, type Client } from '@connectrpc/connect';
import { createConnectTransport } from '@connectrpc/connect-web';
import { ConnectionService, type GitHubAccount, type GitHubRepository } from '@lgtm/api/connections';
import { SAMPLE } from './address';
import { offers } from './api';
import { actionOptions, requestKey } from './agent-actions';
import { agentActionUnresolved } from './agent-copy';
import { expireSession, type SessionScope } from './sync';

/** True when the connected server has the connections to GitHub. */
export function connectionsOffered(): boolean { return offers(ConnectionService.typeName); }

// The typed clients in api.ts do not hold this service yet, so the client is made here, with the same transport as
// api.ts makes for a real server: the session is a cookie of the server, so each call sends the server's cookies.
const clients = new Map<string, Client<typeof ConnectionService>>();
function connections(scope: SessionScope): Client<typeof ConnectionService> {
  if (scope.url === SAMPLE) throw new Error('The sample has no connections.');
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
export interface GitHubAccountRow { login: string; connectedAt: number; refused: boolean }
const toAccount = ({ login, connectedAt, refused }: GitHubAccount): GitHubAccountRow => ({
  login, refused, connectedAt: connectedAt ? timestampMs(connectedAt) : 0,
});

/** The longest token that the server takes, in bytes. */
export const TOKEN_BYTES = 1024;
/** The longest search text that the server takes, in bytes. */
export const QUERY_BYTES = 256;

/** Reads the connected accounts. */
export async function listGitHubAccounts(scope: SessionScope, signal: AbortSignal): Promise<GitHubAccountRow[]> {
  const reply = await call(scope, () => connections(scope).listGitHubAccounts({}, { signal: AbortSignal.any([scope.signal, signal]) }));
  return reply.accounts.map(toAccount);
}

// A connect whose outcome is open keeps its key under a digest of the token, so the token itself stays nowhere.
async function tokenDigest(token: string): Promise<string> {
  const digest = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(token));
  return Array.from(new Uint8Array(digest), (byte) => byte.toString(16).padStart(2, '0')).join('');
}

/** Connects the account of a personal access token. */
export async function connectGitHub(scope: SessionScope, token: string): Promise<GitHubAccountRow | undefined> {
  const retained = 'connect:' + await tokenDigest(token);
  const reply = await keyedCall(scope, retained, (options) => connections(scope).connectGitHub({ token }, options));
  return reply.account && toAccount(reply.account);
}

/** Removes an account, and the server deletes its token. */
export async function disconnectGitHub(scope: SessionScope, login: string): Promise<void> {
  await keyedCall(scope, 'disconnect:' + login, (options) => connections(scope).disconnectGitHub({ login }, options));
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
