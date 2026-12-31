// The settings of the service and of a project on the server (sprint B of the rest of the website).
//
// The server keeps one record of the service's settings, with a revision. The page reads it through one watch for the
// whole session, and a change sends the editable settings with the revision that the page read. A record of another
// revision is refused, and the watch then brings the new one.
//
// The calls of a project, a machine's agent limit, the status of the server and the generated commit message are here
// too, so the screens call one module for everything that sprint B made real.
import type { Project } from '../types';
import { clone, create } from '@bufbuild/protobuf';
import { Code, ConnectError, type CallOptions } from '@connectrpc/connect';
import {
  GithubAs, ProjectSettingsSchema, type Project as ProjectRecord, type ProjectSettings,
} from '@lgtm/api/projects';
import {
  ServiceSettingsSchema, SettingsService, SiteApplyState, UpdateCheck, VaultState,
  type CheckForUpdateResponse, type GetServerStatusResponse, type ServiceSettings, type WatchServiceSettingsResponse,
} from '@lgtm/api/settings';
import { update } from '../lib';
import { t } from '../texts';
import { offers } from './api';
import { actionOptions, requestKey } from './agent-actions';
import { captureSession, expireSession, followWatch, projectRecord, reason, setWebsiteCheckInterval, type SessionScope, type WatchFeed } from './sync';

export { GithubAs, SiteApplyState, UpdateCheck, VaultState };
export type { CheckForUpdateResponse, GetServerStatusResponse, ProjectSettings, ServiceSettings };

/** True when the server answers the settings of the service. */
export const settingsOffered = (): boolean => offers(SettingsService.typeName);

// ---- the session ---------------------------------------------------------------------
interface SettingsRecord {
  settings: ServiceSettings;
  effective: string;
  siteEnabled: boolean;
  siteAddress: string;
  sitePort: number;
  siteApplyState: SiteApplyState;
}
interface Held {
  scope: SessionScope;
  feed: WatchFeed;
  record?: SettingsRecord;
  saving: boolean;
}
let held: Held | undefined;
// A changing call keeps its request key while its outcome is unknown, so a second click sends the same request.
const keys = new Map<string, string>();

function current(): Held | undefined {
  const scope = captureSession();
  if (!scope) return undefined;
  if (held?.scope === scope) return held;
  held?.feed.controller.abort();
  keys.clear();
  held = { scope, feed: { controller: new AbortController() }, saving: false };
  const mine = held;
  void followWatch(scope, mine.feed, (signal) => scope.clients.settings.watchServiceSettings({}, { signal }), (_s, frame: WatchServiceSettingsResponse) => {
    const { change } = frame;
    const view = change.case === 'all' ? change.value.views[0] : change.case === 'saved' ? change.value : undefined;
    if (view?.settings) {
      mine.record = {
        settings: view.settings, effective: view.effectivePublicAddress,
        siteEnabled: view.effectiveSiteEnabled, siteAddress: view.effectiveSiteAddress,
        sitePort: view.effectiveSitePort, siteApplyState: view.siteApplyState,
      };
      if (view.siteApplyState !== SiteApplyState.UNSPECIFIED) {
        setWebsiteCheckInterval(scope, view.settings.siteCheckIntervalSeconds ?? 15, view.effectiveSiteEnabled);
      }
    }
  });
  return mine;
}

const unanswered = (error: unknown) => !(error instanceof ConnectError) || error.code === Code.DeadlineExceeded || error.code === Code.Unavailable
  || (error.code === Code.Unknown && error.cause instanceof TypeError);

async function change<T>(intent: string | undefined, call: (scope: SessionScope, options: CallOptions) => Promise<T>): Promise<T> {
  const scope = captureSession();
  if (!scope) throw new ConnectError(t('server.sync.reason.the_server_did_not_answer'), Code.Unauthenticated);
  const key = (intent && keys.get(intent)) || requestKey();
  if (intent) keys.set(intent, key);
  try {
    const reply = await call(scope, actionOptions(scope, key, scope.signal));
    if (intent) keys.delete(intent);
    return reply;
  } catch (error) {
    expireSession(scope, error);
    if (intent && !unanswered(error)) keys.delete(intent);
    throw error;
  }
}

async function read<T>(call: (scope: SessionScope, options: CallOptions) => Promise<T>): Promise<T> {
  const scope = captureSession();
  if (!scope) throw new ConnectError(t('server.sync.reason.the_server_did_not_answer'), Code.Unauthenticated);
  try {
    return await call(scope, { signal: scope.signal });
  } catch (error) {
    expireSession(scope, error);
    throw error;
  }
}

/** The sentence of a failed call. */
export const failure = (error: unknown): string => reason(error);

// ---- the settings of the service ----------------------------------------------------------
/** The settings and the public address that takes effect, once the watch sent them. Reading starts the watch. */
export function serviceSettings(): SettingsRecord | undefined {
  return current()?.record;
}

/** True while a change of the settings waits for its answer. */
export const settingsSaving = (): boolean => !!held?.saving && held.scope === captureSession();

/**
 * Changes the settings. All editable fields go to the server with the revision the page read, so a field that this
 * page does not show keeps its value. Resolves to false and throws nothing when the server refused the change; the
 * refusal's sentence is returned as `refused`.
 */
export async function saveServiceSettings(edit: (next: ServiceSettings) => void): Promise<{ stored: boolean; refused?: string }> {
  const mine = current();
  const record = mine?.record;
  if (!mine || !record || mine.saving) return { stored: false };
  // Separate calls own model policy and the restored setup checklist.
  const next = clone(ServiceSettingsSchema, { ...record.settings, modelDefaults: undefined, setupChecklist: undefined });
  edit(next);
  mine.saving = true;
  update(() => {});
  try {
    const reply = await change('service-settings:' + record.settings.revision,
      (scope, options) => scope.clients.settings.setServiceSettings({ baseRevision: record.settings.revision, settings: next }, options));
    // The reply holds the new revision. The watch sends the same record, with the address that takes effect.
    if (held === mine && reply.settings && (!mine.record || mine.record.settings.revision < reply.settings.revision)) {
      mine.record = { ...record, settings: reply.settings };
      if (record.siteApplyState !== SiteApplyState.UNSPECIFIED) {
        setWebsiteCheckInterval(mine.scope, reply.settings.siteCheckIntervalSeconds ?? 15, record.siteEnabled);
      }
    }
    return { stored: true };
  } catch (error) {
    return { stored: false, refused: failure(error) };
  } finally {
    mine.saving = false;
    update(() => {});
  }
}

/** The status of the server. */
export const serverStatus = (): Promise<GetServerStatusResponse> => read((scope, options) => scope.clients.settings.getServerStatus({}, options));

/** Asks whether a newer version exists. */
export const checkForUpdate = (): Promise<CheckForUpdateResponse> => read((scope, options) => scope.clients.settings.checkForUpdate({}, options));

/** Restarts the server. Its process ends one second after the answer, and the watches reconnect. */
export async function restartServer(): Promise<void> {
  await change('restart', (scope, options) => scope.clients.settings.restartServer({}, options));
}

/**
 * Checks a public address as the server does: empty, or http or https with a host, at most 512 bytes.
 * A path is the prefix under which the owner's proxy serves the product, such as /lgtm.
 */
export function publicAddressProblem(value: string): string | null {
  if (!value) return null;
  if (new TextEncoder().encode(value).length > 512) return t('settings.remote.address_too_long');
  if (!/^https?:\/\//i.test(value)) return t('service.remote.the_public_address_must_start_with');
  let url: URL;
  try { url = new URL(value); } catch { return t('settings.remote.address_shape'); }
  // The address names a host, an optional port and an optional path of plain segments.
  const path = /^https?:\/\/[^/]*(\/.*)?$/i.exec(value)?.[1]?.replace(/\/$/, '') ?? '';
  if (!url.hostname || url.username || url.password || url.search || url.hash || /[?#%\\]/.test(value) ||
    (path && !path.split('/').slice(1).every((segment) => /^[A-Za-z0-9._~-]+$/.test(segment) && segment !== '.' && segment !== '..'))) {
    return t('settings.remote.address_shape');
  }
  return null;
}

/** Sets a shared machine budget or a lower target for one import. */
export async function setResourceUsage(id: string, level: string, projectId?: string): Promise<void> {
  // Each selection is a new absolute setting. Replaying a lost receipt
  // could leave a different level selected in the meantime.
  await change(undefined, (scope, options) =>
    scope.clients.runners.setResourceUsage({ id, level, projectId }, options));
}

// ---- a project ---------------------------------------------------------------------------
/** The settings of a project as the server last sent them, with a new project's values when it sent none. */
export function projectSettings(projectId: string): ProjectSettings {
  return projectRecord(projectId)?.settings ?? create(ProjectSettingsSchema, { autoMergeFix: true, nightlyFullRun: true });
}

/** Renames a project. The branch keeps its name. */
export async function renameProject(projectId: string, name: string): Promise<ProjectRecord | undefined> {
  const reply = await change(`name:${projectId}:${name}`, (scope, options) => scope.clients.projects.updateProject({ projectId, name }, options));
  return reply.project;
}

/** Changes a project's goal. The lead hears of it. */
export async function setProjectGoal(projectId: string, goal: string): Promise<ProjectRecord | undefined> {
  const reply = await change(`goal:${projectId}:${goal}`, (scope, options) => scope.clients.projects.updateProject({ projectId, goal }, options));
  return reply.project;
}

/** Restores an archived project. */
export async function restoreProject(projectId: string): Promise<ProjectRecord | undefined> {
  const reply = await change('restore:' + projectId, (scope, options) => scope.clients.projects.restoreProject({ projectId }, options));
  return reply.project;
}

/** Deletes an archived project. It leaves every list through the watches' removed arms. */
export async function deleteProject(projectId: string): Promise<void> {
  await change('delete:' + projectId, (scope, options) => scope.clients.projects.deleteProject({ projectId }, options));
}

/** The server resolves the recorded folder and starting revision from the project. */
export function importExtrasInventory(projectId: string) {
  return read((scope, options) => scope.clients.requests.getImportExtrasInventory({ projectId }, options));
}

/** A retry of an identical Finish reuses its request key. */
export function finishImportExtras(projectId: string, extras: NonNullable<Project['importExtras']>, testDefinitionSha256: string, reconsiderPreviews = false) {
  const decision = { projectId, extras, testDefinitionSha256, reconsiderPreviews };
  return change('import-extras:' + JSON.stringify(decision), (scope, options) => scope.clients.requests.finishImportExtras(decision, options));
}

/** Opens the products checklist of an import again that closed without an answer. */
export function reopenProducts(projectId: string) {
  return change('import-products:' + projectId, (scope, options) => scope.clients.requests.reopenImportChoice({ projectId }, options));
}

/** Changes the settings of a project. The other settings keep the values the server sent. */
export async function setProjectSettings(projectId: string, edit: (next: ProjectSettings) => void): Promise<ProjectRecord | undefined> {
  const next = clone(ProjectSettingsSchema, projectSettings(projectId));
  edit(next);
  const reply = await change(`project-settings:${projectId}:${JSON.stringify(next, (_k, v: unknown) => typeof v === 'bigint' ? String(v) : v)}`,
    (scope, options) => scope.clients.projects.setProjectSettings({ projectId, settings: next }, options));
  return reply.project;
}

// ---- the generated commit message ----------------------------------------------------------
/** Writes a commit message for the staged changes of a checkout, named by its key in the checkouts module. */
export async function generateCommitMessage(checkoutKey: string): Promise<string> {
  const place = checkoutKey.startsWith('f:') ? { case: 'folderId' as const, value: checkoutKey.slice(2) } : { case: 'agentId' as const, value: checkoutKey.slice(2) };
  const reply = await read((scope, options) => scope.clients.git.generateCommitMessage({ checkout: { place } }, options));
  return reply.message;
}
