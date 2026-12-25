// The agent files of the server (stage 2, part 10, item s2-guard-web-files): the levels of guardrail text, harness
// documents and skills, the secrets of tool servers by name, the texts of the roles, the history of each level, the
// Setup of an agent's start, and the owner's approvals of a repository's own instruction file.
//
// A level is the global level, the level of one repository, or the level of one project. The website reads each level,
// the secrets and the role texts through a watch, which stays open while a screen shows it. Every change names the
// revision it started from, so a save over a newer revision is refused with `aborted`.
import { useEffect, useState } from 'preact/hooks';
import { sha256Hex } from '../secure-context';
import { Code, ConnectError, type CallOptions } from '@connectrpc/connect';
import type { AgentRole } from '@lgtm/api/agents';
import {
  AgentFilesService, LevelMode, RepositoryFileDecision,
  type GetAgentSetupResponse, type Level, type LevelRevision, type RepositoryFile, type RepositoryFileApproval,
  type RoleText, type Skill, type SkillFile, type ToolSecret,
} from '@lgtm/api/agent_files';
import { HARNESS_ORDER } from '../data';
import { offers } from './api';
import { actionOptions, requestKey } from './agent-actions';
import { agentActionUnresolved } from './agent-copy';
import { expireSession, type SessionScope } from './sync';

export { LevelMode, RepositoryFileDecision };
export type { GetAgentSetupResponse, Level, LevelRevision, RepositoryFile, RepositoryFileApproval, RoleText, Skill, SkillFile, ToolSecret };

/** True when the connected server keeps agent files. */
export const agentFilesOffered = (): boolean => offers(AgentFilesService.typeName);

// ---- the bounds of the design's rules 3 to 6, 15b and 39 -----------------------------------------
export const TEXT_BYTES = 12_288;
export const DOCUMENT_BYTES = 16_384;
export const SKILL_TEXT_BYTES = 98_304;
export const SKILL_FILES = 32;
export const SKILL_FILE_BYTES = 65_536;
export const SKILL_BYTES = 262_144;
export const SKILLS = 16;
export const SECRET_VALUE_BYTES = 4096;
export const ROLE_TEXT_BYTES = 24_576;
export const REPOSITORY_FILE_BYTES = 32_768;

export const byteLength = (text: string): number => new TextEncoder().encode(text).length;

/** The four harnesses with a document on every level, in the order of the page. */
export const DOCUMENT_HARNESSES: readonly string[] = HARNESS_ORDER.filter(id => id !== 'opencode');

/** A level: the global level when both are absent. Never both. */
export interface LevelKey { projectId?: string | undefined; repositoryId?: string | undefined }
export const levelId = (key: LevelKey): string => key.projectId ? 'p:' + key.projectId : key.repositoryId ? 'r:' + key.repositoryId : 'global';
const levelFields = (key: LevelKey) => ({
  ...(key.projectId !== undefined && { projectId: key.projectId }),
  ...(key.repositoryId !== undefined && { repositoryId: key.repositoryId }),
});

/** A skill's name: 1 to 64 bytes of lowercase letters, digits and dashes (rule 6). */
export const skillNameShaped = (name: string): boolean => /^[a-z0-9-]{1,64}$/.test(name);
/** A secret's name: 1 to 64 bytes of capital letters, digits and underscores (rule 15b). */
export const secretNameShaped = (name: string): boolean => /^[A-Z0-9_]{1,64}$/.test(name);
/**
 * A path of a skill's further file (rule 6): at most 256 bytes, elements of letters, digits, dots, dashes and
 * underscores that begin with no dot, and not `SKILL.md`.
 */
export function skillPathShaped(path: string): boolean {
  if (!path || byteLength(path) > 256 || path === 'SKILL.md') return false;
  return path.split('/').every((part) => /^[A-Za-z0-9_-][A-Za-z0-9._-]*$/.test(part));
}
/** The size of a skill in bytes: its `SKILL.md` and its files. */
export const skillBytes = (text: string, files: readonly { content: Uint8Array }[]): number =>
  byteLength(text) + files.reduce((sum, f) => sum + f.content.length, 0);

// ---- the reserved keys of rule 10 ------------------------------------------------------------------
// The server holds the list and refuses a save that sets one of them. The page checks the keys it can see before it
// sends, so the editor names the key at once. The names under `env` that the guard refuses stay with the server.
const RESERVED: Record<string, readonly string[]> = {
  claude: ['model', 'effortLevel', 'permissions.defaultMode', 'apiKeyHelper', 'forceLoginMethod', 'forceLoginOrgUUID', 'enabledPlugins',
    'extraKnownMarketplaces', 'autoMemoryEnabled', 'disableRemoteControl', 'remoteControlAtStartup', 'disableClaudeAiConnectors',
    'syncClaudeAiSkills', 'syncClaudeAiPlugins', 'mcpServers.lgtm'],
  codex: ['model', 'model_reasoning_effort', 'model_provider', 'model_providers', 'profile', 'profiles', 'projects', 'approval_policy', 'sandbox_mode',
    'sandbox_workspace_write', 'notify', 'cli_auth_credentials_store', 'project_doc_max_bytes', 'project_doc_fallback_filenames',
    'developer_instructions', 'model_instructions_file', 'mcp_servers.lgtm'],
  antigravity: ['agentMode', 'toolPermission', 'enableTerminalSandbox', 'permissions', 'model', 'thoughtLevel', 'modelProvider',
    'mcpServers', 'env', 'hooks', 'plugins', 'customizationDiscovery', 'trustedWorkspaces', 'attribution'],
  cursor: ['version', 'editor', 'permissions', 'approvalMode', 'attribution', 'model'],
};

/** The key paths that a JSON object sets, each as its names joined by dots. */
function jsonPaths(value: unknown, prefix: string[] = [], out: string[][] = []): string[][] {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return out;
  for (const [key, inner] of Object.entries(value)) {
    const path = [...prefix, key];
    out.push(path);
    jsonPaths(inner, path, out);
  }
  return out;
}

/** Splits a TOML key such as `a."b.c".d` into its names. */
function tomlKey(text: string): string[] {
  const names: string[] = [];
  const re = /\s*(?:"((?:[^"\\]|\\.)*)"|'([^']*)'|([A-Za-z0-9_-]+))\s*(?:\.|$)/y;
  for (let m = re.exec(text); m && m[0]; m = re.exec(text)) names.push(m[1] ?? m[2] ?? m[3] ?? '');
  return names;
}

/** The key paths that a TOML document sets: its tables and the keys inside them. Strings over several lines are skipped. */
function tomlPaths(text: string): string[][] {
  const out: string[][] = [];
  let table: string[] = [];
  let open: string | null = null;
  for (const raw of text.split('\n')) {
    const line = raw.trim();
    if (open) { if (line.includes(open)) open = null; continue; }
    if (!line || line.startsWith('#')) continue;
    const header = /^\[\[?([^\]]+)\]\]?/.exec(line);
    if (header) { table = tomlKey(header[1]!); out.push(table); continue; }
    const eq = /^((?:"(?:[^"\\]|\\.)*"|'[^']*'|[A-Za-z0-9_.\s'"-])+?)\s*=\s*(.*)$/.exec(line);
    if (!eq) continue;
    const names = tomlKey(eq[1]!);
    for (let i = 1; i <= names.length; i++) out.push([...table, ...names.slice(0, i)]);
    const rest = eq[2]!;
    for (const quote of ['"""', "'''"]) if (rest.startsWith(quote) && rest.indexOf(quote, 3) < 0) open = quote;
  }
  return out;
}

export type DocumentProblem = { kind: 'reserved' | 'unsupported'; path: string } | { kind: 'not-object' } | { kind: 'long' } | null;
/**
 * Why a harness document cannot be saved, as far as the page can tell: it is too long, a JSON document is not an object,
 * or it sets a key that LGTM Studio reserves (rule 10). An empty document is the empty object.
 */
export function documentProblem(harness: string, text: string): DocumentProblem {
  if (byteLength(text) > DOCUMENT_BYTES) return { kind: 'long' };
  if (!text.trim()) return null;
  let paths: string[][];
  if (harness === 'codex') paths = tomlPaths(text);
  else {
    let value: unknown;
    try { value = JSON.parse(text); } catch { return { kind: 'not-object' }; }
    if (!value || typeof value !== 'object' || Array.isArray(value)) return { kind: 'not-object' };
    paths = jsonPaths(value);
  }
  const joined = paths.map((p) => p.join('.'));
  for (const reserved of RESERVED[harness] ?? []) if (joined.includes(reserved)) return { kind: 'reserved', path: reserved };
  if (harness === 'antigravity') {
    const supported = ['colorScheme', 'altScreenMode', 'notifications', 'vimMode', 'screenReaderMode'];
    const unknown = paths.find((path) => path.length === 1 && !supported.includes(path[0]!));
    if (unknown) return { kind: 'unsupported', path: unknown[0]! };
  }
  // Every tool server of Cursor whose name begins with `lgtm` is reserved.
  if (harness === 'cursor') {
    const own = paths.find((p) => p.length === 2 && p[0] === 'mcpServers' && p[1]!.toLowerCase().startsWith('lgtm'));
    if (own) return { kind: 'reserved', path: own.join('.') };
  }
  return null;
}

/** The path that a server's refusal names, when its message has the shape `… reserved …: <path>` or ends with the path. */
export function refusedPath(e: unknown): string | undefined {
  if (!(e instanceof ConnectError) || e.code !== Code.InvalidArgument) return undefined;
  return /reserved[^:]*:\s*([A-Za-z0-9_.-]+)/i.exec(e.rawMessage)?.[1];
}

/** True when a save was refused because the level changed since the page read it (rule 8). */
export const staleSave = (e: unknown): boolean => e instanceof ConnectError && e.code === Code.Aborted;

// ---- line differences of rule 38c -----------------------------------------------------------------
export interface DiffLine { kind: 'same' | 'add' | 'del'; text: string }
/** The lines of `after` against `before`: kept, added and removed, in order. */
export function lineDiff(before: string, after: string): DiffLine[] {
  const a = before ? before.split('\n') : [];
  const b = after ? after.split('\n') : [];
  let start = 0;
  while (start < a.length && start < b.length && a[start] === b[start]) start++;
  let endA = a.length; let endB = b.length;
  while (endA > start && endB > start && a[endA - 1] === b[endB - 1]) { endA--; endB--; }
  const x = a.slice(start, endA); const y = b.slice(start, endB);
  // The longest common sequence of the changed middle, by a table of lengths.
  const n = x.length; const m = y.length;
  const table = Array.from({ length: n + 1 }, () => new Uint32Array(m + 1));
  for (let i = n - 1; i >= 0; i--) for (let j = m - 1; j >= 0; j--) table[i]![j] = x[i] === y[j] ? table[i + 1]![j + 1]! + 1 : Math.max(table[i + 1]![j]!, table[i]![j + 1]!);
  const middle: DiffLine[] = [];
  let i = 0; let j = 0;
  while (i < n && j < m) {
    if (x[i] === y[j]) { middle.push({ kind: 'same', text: x[i]! }); i++; j++; }
    else if (table[i + 1]![j]! >= table[i]![j + 1]!) middle.push({ kind: 'del', text: x[i++]! });
    else middle.push({ kind: 'add', text: y[j++]! });
  }
  while (i < n) middle.push({ kind: 'del', text: x[i++]! });
  while (j < m) middle.push({ kind: 'add', text: y[j++]! });
  return [...a.slice(0, start).map((text) => ({ kind: 'same' as const, text })), ...middle, ...a.slice(endA).map((text) => ({ kind: 'same' as const, text }))];
}

/** The parts of a level, each a text or bytes, keyed as the history names them: `text`, `document:<harness>`, `skill:<name>/<path>`. */
export function levelParts(level: Level | undefined): Map<string, string | Uint8Array> {
  const parts = new Map<string, string | Uint8Array>();
  if (!level) return parts;
  parts.set('text', level.text);
  for (const d of level.documents) parts.set('document:' + d.harness, d.text);
  for (const s of level.skills) {
    parts.set(`skill:${s.name}/SKILL.md`, s.text);
    for (const f of s.files) parts.set(`skill:${s.name}/${f.path}`, f.content);
  }
  return parts;
}

/** Text of a file's bytes, or null when it is not valid UTF-8. */
export function utf8(content: Uint8Array): string | null {
  try { return new TextDecoder('utf-8', { fatal: true }).decode(content); } catch { return null; }
}

// ---- watches ---------------------------------------------------------------------------------------
interface Feed<T> { key: string; scope: SessionScope; controller: AbortController; value: T; ready: boolean; users: number }
const feeds = new Map<string, Feed<unknown>>();
const listeners = new Set<() => void>();
const emit = () => { for (const listener of listeners) listener(); };

function pause(signal: AbortSignal, delay: number): Promise<void> {
  return new Promise((done) => {
    if (signal.aborted) { done(); return; }
    const finish = () => { clearTimeout(timer); signal.removeEventListener('abort', finish); done(); };
    const timer = setTimeout(finish, delay);
    signal.addEventListener('abort', finish, { once: true });
  });
}

export interface FeedSpec<T, F extends { change: { case: string | undefined } }> {
  key: string;
  empty: () => T;
  open: (scope: SessionScope, signal: AbortSignal) => AsyncIterable<F>;
  apply: (value: T, frame: F) => T;
}

async function follow<T, F extends { change: { case: string | undefined } }>(f: Feed<T>, spec: FeedSpec<T, F>): Promise<void> {
  const signal = AbortSignal.any([f.scope.signal, f.controller.signal]);
  for (let wait = 500; !signal.aborted && f.scope.isCurrent(); wait = Math.min(wait * 2, 8000)) {
    try {
      for await (const frame of spec.open(f.scope, signal)) {
        if (signal.aborted || feeds.get(f.key) !== f) return;
        // A reconnect waits for its snapshot, so a change never lands on an old value.
        if (!f.ready && frame.change.case !== 'all') continue;
        if (frame.change.case === 'all') { f.value = spec.empty(); f.ready = true; }
        f.value = spec.apply(f.value, frame);
        wait = 500;
        emit();
      }
    } catch (error) {
      if (signal.aborted || expireSession(f.scope, error)) return;
    }
    if (feeds.get(f.key) !== f) return;
    f.ready = false;
    await pause(signal, wait);
  }
}

// A page that leaves and the page that follows release and acquire a feed in turn. A feed stays open for a short
// while after its last reader, so a change of page keeps the value instead of reopening it empty.
const LINGER_MS = 10_000;
function acquire<T, F extends { change: { case: string | undefined } }>(scope: SessionScope, spec: FeedSpec<T, F>): void {
  let f = feeds.get(spec.key) as Feed<T> | undefined;
  if (f && f.scope !== scope) { f.controller.abort(); feeds.delete(spec.key); f = undefined; }
  if (!f) {
    f = { key: spec.key, scope, controller: new AbortController(), value: spec.empty(), ready: false, users: 0 };
    feeds.set(spec.key, f as Feed<unknown>);
    void follow(f, spec);
  }
  f.users++;
}
function release(scope: SessionScope, key: string): void {
  const f = feeds.get(key);
  if (!f || f.scope !== scope) return;
  if (--f.users > 0) return;
  setTimeout(() => {
    if (feeds.get(key) !== f || f.users > 0) return;
    f.controller.abort();
    feeds.delete(key);
  }, LINGER_MS);
}

export function useFeed<T, F extends { change: { case: string | undefined } }>(scope: SessionScope | null, spec: FeedSpec<T, F>, offered = agentFilesOffered()): { value: T; ready: boolean } {
  const on = !!scope && offered;
  const [, redraw] = useState(0);
  useEffect(() => {
    if (!scope || !on) return undefined;
    const listener = () => redraw((n) => n + 1);
    listeners.add(listener);
    acquire(scope, spec);
    redraw((n) => n + 1);
    return () => { listeners.delete(listener); release(scope, spec.key); };
  }, [scope, on, spec.key]);
  const f = feeds.get(spec.key) as Feed<T> | undefined;
  if (!scope || !on || !f || f.scope !== scope) return { value: spec.empty(), ready: false };
  return { value: f.value, ready: f.ready };
}

/** Puts a level that a reply carried into its feed, unless the watch already holds a newer revision. */
function keepLevel(level: Level | undefined): void {
  if (!level) return;
  const f = feeds.get('level:' + levelId(level)) as Feed<Level | undefined> | undefined;
  if (!f || (f.value && f.value.revision > level.revision)) return;
  // Only the live watch computes this count. A save receipt for the same
  // revision may arrive later with the protobuf default of zero.
  if (f.value) level = { ...level, changedAgents: f.value.changedAgents };
  f.value = level;
  emit();
}

const levelSpec = (key: LevelKey) => ({
  key: 'level:' + levelId(key),
  empty: () => undefined as Level | undefined,
  open: (scope: SessionScope, signal: AbortSignal) => scope.clients.agentFiles.watchLevel(levelFields(key), { signal }),
  apply: (value: Level | undefined, frame: { change: { case: 'all'; value: { levels: Level[] } } | { case: 'saved'; value: Level } | { case: 'removedId'; value: string } | { case: undefined; value?: undefined } }) =>
    frame.change.case === 'all' ? frame.change.value.levels[0] : frame.change.case === 'saved' ? frame.change.value : frame.change.case === 'removedId' ? undefined : value,
});

/** Follows one level while a component that shows it is mounted. */
export function useLevel(scope: SessionScope | null, key: LevelKey): { level: Level | undefined; ready: boolean } {
  const { value, ready } = useFeed(scope, levelSpec(key));
  return { level: value, ready };
}

const secretSpec = {
  key: 'secrets',
  empty: () => new Map<string, ToolSecret>(),
  open: (scope: SessionScope, signal: AbortSignal) => scope.clients.agentFiles.watchToolSecrets({}, { signal }),
  apply: (value: Map<string, ToolSecret>, frame: { change: { case: 'all'; value: { secrets: ToolSecret[] } } | { case: 'saved'; value: ToolSecret } | { case: 'removedId'; value: string } | { case: undefined; value?: undefined } }) => {
    const next = new Map(value);
    if (frame.change.case === 'all') for (const x of frame.change.value.secrets) next.set(x.name, x);
    else if (frame.change.case === 'saved') next.set(frame.change.value.name, frame.change.value);
    else if (frame.change.case === 'removedId') next.delete(frame.change.value);
    return next;
  },
};
/** Follows the names of the secrets of tool servers. No value ever arrives. */
export function useToolSecrets(scope: SessionScope | null): { secrets: ToolSecret[]; ready: boolean } {
  const { value, ready } = useFeed(scope, secretSpec);
  return { secrets: [...value.values()].sort((a, b) => a.name.localeCompare(b.name)), ready };
}

const roleSpec = {
  key: 'roles',
  empty: () => new Map<AgentRole, RoleText>(),
  open: (scope: SessionScope, signal: AbortSignal) => scope.clients.agentFiles.watchRoleTexts({}, { signal }),
  apply: (value: Map<AgentRole, RoleText>, frame: { change: { case: 'all'; value: { roles: RoleText[] } } | { case: 'saved'; value: RoleText } | { case: 'removedId'; value: string } | { case: undefined; value?: undefined } }) => {
    const next = new Map(value);
    if (frame.change.case === 'all') for (const x of frame.change.value.roles) next.set(x.role, x);
    else if (frame.change.case === 'saved') next.set(frame.change.value.role, frame.change.value);
    return next;
  },
};
/** Follows the text of every role. */
export function useRoleTexts(scope: SessionScope | null): { roles: RoleText[]; ready: boolean } {
  const { value, ready } = useFeed(scope, roleSpec);
  return { roles: [...value.values()].sort((a, b) => a.role - b.role), ready };
}

// ---- changes ---------------------------------------------------------------------------------------
async function call<T>(scope: SessionScope, run: () => Promise<T>): Promise<T> {
  scope.signal.throwIfAborted();
  try {
    return await run();
  } catch (e) {
    expireSession(scope, e);
    throw e;
  }
}

// A change whose outcome is open keeps its request key, so a second click with the same intent replays it. A reply or
// a definite refusal drops the key, and the next click is a new request.
const keys = new Map<string, string>();
export async function keyed<T>(scope: SessionScope, intent: unknown[], run: (options: CallOptions) => Promise<T>): Promise<T> {
  const id = JSON.stringify(intent, (_, v: unknown) => typeof v === 'bigint' ? v.toString() : v instanceof Uint8Array ? Array.from(v) : v);
  const key = keys.get(id) ?? requestKey();
  keys.set(id, key);
  try {
    const reply = await call(scope, () => run(actionOptions(scope, key, scope.signal)));
    keys.delete(id);
    return reply;
  } catch (e) {
    if (!agentActionUnresolved(e)) keys.delete(id);
    throw e;
  }
}

/** Saves a level's guardrail text and its mode. */
export async function saveText(scope: SessionScope, key: LevelKey, baseRevision: bigint, text: string, mode: LevelMode): Promise<Level | undefined> {
  const reply = await keyed(scope, ['text', levelId(key), baseRevision, text, mode], (options) =>
    scope.clients.agentFiles.saveText({ ...levelFields(key), baseRevision, text, mode }, options));
  keepLevel(reply.level);
  return reply.level;
}

/** Saves the document of one harness of a level and its mode. */
export async function saveDocument(scope: SessionScope, key: LevelKey, baseRevision: bigint, harness: string, text: string, mode: LevelMode): Promise<Level | undefined> {
  const reply = await keyed(scope, ['document', levelId(key), baseRevision, harness, text, mode], (options) =>
    scope.clients.agentFiles.saveDocument({ ...levelFields(key), baseRevision, harness, text, mode }, options));
  keepLevel(reply.level);
  return reply.level;
}

/** Saves a skill with all its files. */
export async function saveSkill(scope: SessionScope, key: LevelKey, baseRevision: bigint, name: string, text: string, files: SkillFile[], roles: AgentRole[], replaceRoles = false): Promise<Level | undefined> {
  const body = files.map((f) => ({ path: f.path, content: f.content, program: f.program }));
  const reply = await keyed(scope, ['skill', levelId(key), baseRevision, name, text, body, roles, replaceRoles], (options) =>
    scope.clients.agentFiles.saveSkill({ ...levelFields(key), baseRevision, name, text, files: body, roles, replaceRoles }, options));
  keepLevel(reply.level);
  return reply.level;
}

/** Removes a skill of a level. */
export async function removeSkill(scope: SessionScope, key: LevelKey, baseRevision: bigint, name: string): Promise<Level | undefined> {
  const reply = await keyed(scope, ['remove-skill', levelId(key), baseRevision, name], (options) =>
    scope.clients.agentFiles.removeSkill({ ...levelFields(key), baseRevision, name }, options));
  keepLevel(reply.level);
  return reply.level;
}

// An intent that holds a secret's value is kept under a digest of the value, so the value itself stays nowhere.
async function digest(text: string): Promise<string> {
  return sha256Hex(text);
}
export const hex = (bytes: Uint8Array): string => Array.from(bytes, (byte) => byte.toString(16).padStart(2, '0')).join('');

/** Stores a secret of tool servers in OpenBao. The value is sent once and never shown again. */
export async function setToolSecret(scope: SessionScope, name: string, value: string): Promise<void> {
  await keyed(scope, ['secret', name, await digest(value)], (options) => scope.clients.agentFiles.setToolSecret({ name, value }, options));
}

/** Removes a secret. A secret that a document names is refused. */
export async function removeToolSecret(scope: SessionScope, name: string): Promise<void> {
  await keyed(scope, ['remove-secret', name], (options) => scope.clients.agentFiles.removeToolSecret({ name }, options));
}

/** Saves the text of a role, or restores the shipped text when the text is undefined. */
export async function saveRoleText(scope: SessionScope, role: AgentRole, text: string | undefined): Promise<RoleText | undefined> {
  const reply = await keyed(scope, ['role', role, text ?? null], (options) =>
    scope.clients.agentFiles.saveRoleText({ role, ...(text !== undefined && { text }) }, options));
  return reply.role;
}

/** Saves an older revision of a level as its next revision. */
export async function restoreRevision(scope: SessionScope, key: LevelKey, baseRevision: bigint, revision: bigint): Promise<Level | undefined> {
  const reply = await keyed(scope, ['restore', levelId(key), baseRevision, revision], (options) =>
    scope.clients.agentFiles.restoreLevelRevision({ ...levelFields(key), baseRevision, revision }, options));
  keepLevel(reply.level);
  return reply.level;
}

/** Marks every agent whose Setup changed since its start to start again, and says how many were marked. */
export async function restartChangedAgents(scope: SessionScope): Promise<number> {
  const reply = await keyed(scope, ['restart', Date.now()], (options) => scope.clients.agentFiles.restartChangedAgents({}, options));
  return reply.marked;
}

// ---- reads -----------------------------------------------------------------------------------------
/** The revisions of a level, newest first. */
export async function levelHistory(scope: SessionScope, key: LevelKey): Promise<LevelRevision[]> {
  const reply = await call(scope, () => scope.clients.agentFiles.listLevelHistory(levelFields(key), { signal: scope.signal }));
  return reply.revisions;
}

const revisions = new Map<string, Level>();
/** A level as it was at a revision. A revision does not change, so each is read once. */
export async function levelAt(scope: SessionScope, key: LevelKey, revision: bigint): Promise<Level | undefined> {
  const id = levelId(key) + '@' + revision;
  const known = revisions.get(id);
  if (known) return known;
  const reply = await call(scope, () => scope.clients.agentFiles.getLevelRevision({ ...levelFields(key), revision }, { signal: scope.signal }));
  if (reply.level) revisions.set(id, reply.level);
  return reply.level;
}

/** What the current start of an agent received. */
export async function agentSetup(scope: SessionScope, agentId: string): Promise<GetAgentSetupResponse> {
  return call(scope, () => scope.clients.agentFiles.getAgentSetup({ agentId }, { signal: scope.signal }));
}
/** True when the agent has no start yet. */
export const notStarted = (e: unknown): boolean => e instanceof ConnectError && e.code === Code.FailedPrecondition;

// ---- the repository file of rules 34a to 34e -----------------------------------------------------
// The contract has no watch of the approvals, so the page reads the approvals of each known repository, again after
// each decision and every half minute while a screen shows them.
const POLL_MS = 30_000;
interface Approvals { scope: SessionScope; rows: Map<string, RepositoryFileApproval[]>; loading: Set<string>; users: number; timer?: ReturnType<typeof setInterval>; repositories: Set<string> }
let approvals: Approvals | null = null;

async function loadApprovals(a: Approvals, repositoryId: string): Promise<void> {
  if (a.loading.has(repositoryId)) return;
  a.loading.add(repositoryId);
  try {
    const reply = await a.scope.clients.agentFiles.listRepositoryFileApprovals({ repositoryId }, { signal: a.scope.signal });
    if (approvals !== a) return;
    a.rows.set(repositoryId, reply.approvals);
    emit();
  } catch (e) {
    expireSession(a.scope, e);
  } finally {
    a.loading.delete(repositoryId);
  }
}

/** Reads the approvals of the repositories while a component that shows them is mounted. */
export function useRepositoryFiles(scope: SessionScope | null, repositoryIds: readonly string[], foregroundDelay?: number): Map<string, RepositoryFileApproval[]> {
  const on = !!scope && agentFilesOffered();
  const [, redraw] = useState(0);
  const ids = repositoryIds.join('\n');
  useEffect(() => {
    if (!scope || !on) return undefined;
    if (approvals && approvals.scope !== scope) { clearInterval(approvals.timer); approvals = null; }
    if (!approvals) approvals = { scope, rows: new Map(), loading: new Set(), users: 0, repositories: new Set() };
    const a = approvals;
    a.users++;
    const mine = ids ? ids.split('\n') : [];
    for (const id of mine) { if (!a.rows.has(id)) void loadApprovals(a, id); a.repositories.add(id); }
    a.timer ??= setInterval(() => { for (const id of a.repositories) void loadApprovals(a, id); }, POLL_MS);
    const foreground = foregroundDelay === undefined ? undefined
      : setInterval(() => { for (const id of mine) void loadApprovals(a, id); }, foregroundDelay);
    const listener = () => redraw((n) => n + 1);
    listeners.add(listener);
    return () => {
      clearInterval(foreground);
      listeners.delete(listener);
      if (--a.users <= 0) { clearInterval(a.timer); a.timer = undefined; }
    };
  }, [scope, on, ids, foregroundDelay]);
  if (!scope || !on || !approvals || approvals.scope !== scope) return new Map();
  return approvals.rows;
}

/** Approves one content of a repository file. Every later start in the repository gets it. */
export async function approveRepositoryFile(scope: SessionScope, repositoryId: string, sha256: Uint8Array): Promise<void> {
  await keyed(scope, ['approve', repositoryId, hex(sha256)], (options) => scope.clients.agentFiles.approveRepositoryFile({ repositoryId, sha256 }, options));
  if (approvals?.scope === scope) await loadApprovals(approvals, repositoryId);
}

/** Refuses one content of a repository file, or withdraws its approval. */
export async function refuseRepositoryFile(scope: SessionScope, repositoryId: string, sha256: Uint8Array): Promise<void> {
  await keyed(scope, ['refuse', repositoryId, hex(sha256)], (options) => scope.clients.agentFiles.refuseRepositoryFile({ repositoryId, sha256 }, options));
  if (approvals?.scope === scope) await loadApprovals(approvals, repositoryId);
}
