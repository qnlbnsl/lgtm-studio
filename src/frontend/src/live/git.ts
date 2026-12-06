// Live actions for Git and the service pages. Only replies and fresh reads write records.
import { store, live, engineWrite, update, notify, refuse, go } from '../lib';
import { randomId } from '../secure-context';
import * as engine from '../engine';
import * as act from '../actions';
import { HARNESSES } from '../data';
import type { Id, Notification, Settings, State, Subscription, Harness, Project } from '../types';
import type { Worktree, GitFile, GitCommit, ConflictFile, ConflictChoice, GitReview, GitTabName } from '../screens/git';
import { t } from '../texts';

// ---- the shapes this module reads -------------------------------------------------
// The automatic read policy's records, as packages/studio/src/gitRefresh.ts defines them.
interface GitRecord {
  identity: string; phase: string; summaryDirty: number; reviewDirty: number; epoch: number; failures: number;
  nextAttempt: number; lastSuccess: number | null; lastError: string | null; lastToast: number | null;
  summaryAbort?: AbortController | undefined; detailAbort?: AbortController | undefined;
}
interface GitController {
  records: Map<Id, GitRecord>; selected?: Id | undefined; lastStart: number | null; readonly reading: Id | null;
  enabled: boolean; readonly ownerBusy: boolean;
  // This module adds these to the policy's controller.
  project: Id; ownIds: Set<string>; timer?: ReturnType<typeof setTimeout> | undefined;
}
// Engine records. Their full types live in packages/contracts; this module reads only these fields.
interface HarnessRow { id: string; defaultPermission?: string; defaultModel?: string; defaultEffort?: string; [field: string]: unknown }
interface LeadRow { harness: string; permission?: string; model?: string; effort?: string; permissionChosen?: boolean; account?: unknown; [field: string]: unknown }
interface ProjectRow { lead?: LeadRow; [field: string]: unknown }
interface ServiceRecords {
  harnesses: HarnessRow[]; project: ProjectRow | undefined; roles: { limits: Record<string, unknown>; [field: string]: unknown };
  web: { requestId?: unknown; serverState?: unknown; [field: string]: unknown }; roleFile: unknown;
}
interface AccountRow { id: Id; harness: string; [field: string]: unknown }
// The typed mappings from packages/studio that this module uses.
interface GitMaps {
  fallbackMs: number; maximumAutomaticRequests: number;
  createGitController(): GitController;
  gitRefreshRecord(identity: string, now: number, epoch?: number): GitRecord;
  dirtyGitRecord(record: GitRecord, group: string, now: number): void;
  finishGitRecord(record: GitRecord, now: number, error: string | null, summarySucceeded?: boolean): void;
  nextAutomaticRead(now: number, controller: GitController): { id: Id; at: number } | undefined;
  mapGitState(state: unknown, parent: string | null): Partial<Worktree>;
  mapGitChanges(rows: unknown): GitFile[];
  mapGitDiff(diff: unknown): Partial<GitFile>;
  mapGitCommit(commit: unknown, branches: unknown): GitCommit;
  mapCommitFiles(files: unknown): GitFile[];
  mapConflict(conflict: unknown): ConflictFile;
  mapMainReview(review: unknown, comparison: unknown, lead: string, evidence?: unknown): GitReview;
  mapAlertSettings(settings: unknown): Partial<Settings>;
  mapPhoneOffer(settings: unknown): State['phoneOffer'];
  mapAlerts(alerts: unknown[], agents: State['agents'], requests: unknown[]): Notification[];
  mapHarnesses(rows: HarnessRow[]): Record<string, Harness>;
  mapInstalledHarnesses(bases: Record<string, Harness>, installations: unknown, recipes: unknown[]): Record<string, Harness>;
  mapServiceSettings(project: ProjectRow | undefined, harnesses: HarnessRow[], roles: unknown, web: unknown, roleFile: unknown): Partial<Settings>;
  mapAccounts(accounts: AccountRow[] | undefined, statuses: unknown, harnesses: HarnessRow[], project: ProjectRow | undefined): Subscription[];
}
type Payload = { worktreeId?: Id; destinationId?: Id; [field: string]: unknown };
interface RequestOptions { signal?: AbortSignal; onRequestId?: (id: string) => void }
type Send = (tag: string, payload?: Payload, options?: RequestOptions) => Promise<unknown>;
/** What observe() receives: a store patch, and a pushed Git change. */
type ObservedPatch = Partial<State> & { git?: { requestId?: string; worktreeIds: Id[]; group: string } };
interface SettingsItem { key: string; patch: Partial<Settings>; edit: object; done: ((saved: boolean) => void)[] }
interface SettingsQueue { items: SettingsItem[]; running: boolean }
type RetryKey = { alertId: Id; generation?: unknown; attempt?: unknown; name?: unknown };
/** The head, the base head and the decision the owner saw in the merge review. */
interface Approval { head: string; baseHead: string; decision: string }

let mapping: GitMaps | undefined;
export function installMappings(value: GitMaps): void { mapping = value; }
const S = () => store.state;
export const busy = (key: string): boolean => key === 'git-read' ? !!gitController && [...gitController.records.values()].some((r) => r.phase === 'reading') : !!S()?.ui?.gitPending?.[key];
const pending = (key: string, value: boolean) => { S().ui.gitPending ||= {}; S().ui.gitPending![key] = value; notify(); };
export async function run(key: string, work: () => Promise<unknown>): Promise<boolean> {
  if (busy(key)) return false;
  pending(key, true);
  if (key === 'git') holdGit();
  const generation = sessionGeneration;
  const current = () => generation === sessionGeneration;
  try { await work(); return true; }
  catch (e) { if (current() && (e as Error).name !== 'AbortError' && S().session.status === 'in') act.toast(e, 'error', 'The service did not complete the request.'); return false; }
  finally { if (current()) { pending(key, false); if (key === 'git') scheduleGit(); } }
}
const mutatesGit = (tag: string) => /^project\.(stage|unstage|discard$|commit$|pull$|push$|fetch$|integrate$|update$|merge\.abort$|conflict\.(choose|resolve|reopen)$|review\.(prepare|approve|decline)$)/.test(tag);
async function request(tag: string, payload: Payload = {}, options: RequestOptions = {}) {
  const c = gitController;
  if (!c || !mutatesGit(tag)) return Object.keys(options).length ? engine.request(tag, payload, options) : engine.request(tag, payload);
  const w = wt(payload.worktreeId), headChange = /\.(commit|pull|push|fetch|integrate|update|abort|approve)$/.test(tag);
  const ids = tag === 'project.fetch' ? [...c.records.keys()] : w ? headChange ? affectedGit(w, wt(payload.destinationId) || (tag === 'project.review.approve' ? destination(w) : undefined)) : [w.id] : [];
  if (tag === 'project.pull' && w) ids.push(...S().worktrees.filter((x) => x.repo === w.repo && !x.parentId).map((x) => x.id));
  // These two actions publish their own reply without changing the summary.
  const directReply = tag === 'project.review.prepare' || tag === 'project.conflict.choose';
  for (const id of ids) { const r = c.records.get(id); if (r) { supersedeGit(r); if (!directReply) { mapping!.dirtyGitRecord(r, 'summary', Date.now()); if (headChange || tag.includes('review.')) mapping!.dirtyGitRecord(r, 'review', Date.now()); } } }
  // Read controllers belong to the reader, never to this transport wrapper.
  // Sent commands remain alive across screen lifecycle changes.
  return engine.request(tag, payload, { ...options, onRequestId: (id: string) => {
    c.ownIds.add(id); if (c.ownIds.size > 256) c.ownIds.delete(c.ownIds.values().next().value!);
    options.onRequestId?.(id);
  } });
}
const draftValues = () => Object.fromEntries([...settingsDrafts].map(([key, draft]) => [key, draft.value]));
const settingsPatch = (patch: Partial<Settings>) => engineWrite({ settings: { ...S().settings, ...patch, ...draftValues() } });
let sessionGeneration = 0;
let settingsQueue: SettingsQueue = { items: [], running: false };
const settingsDrafts = new Map<string, { value: unknown; edit: object }>();
let service: ServiceRecords | undefined;
let accounts: AccountRow[] | undefined;
let statuses: unknown;
let subscriptionsLoaded = false;
let screen: { name: string; project: Id | undefined } | undefined;
let revision = 0;
let serviceRead = 0;
let refreshTimer: ReturnType<typeof setTimeout> | undefined;
let retryPending: RetryKey | undefined;
// A connection snapshot can replace the skeletons. Keep already-read detail while refreshing.
export function observe(patch: ObservedPatch): void {
  if (patch.session && patch.session.status !== 'in') {
    sessionGeneration++;
    for (const item of settingsQueue.items) for (const done of item.done) done(false);
    settingsQueue = { items: [], running: false }; settingsDrafts.clear();
    S().ui.gitPending = {};
    stopGit();
    service = accounts = statuses = retryPending = undefined; subscriptionsLoaded = false; S().ui.serviceReady = false; revision++; clearTimeout(refreshTimer);
    Object.assign(patch, { notifications: [], settings: { ntfyServer: '', ntfyTopic: '', ntfyToken: '', tokenSet: false, ntfyEnabled: false, email: {}, notifyOn: {}, quiet: {} } });
  }
  if (patch.settings && S().session.status === 'in') patch.settings = { ...patch.settings, ...draftValues() };
  if (patch.worktrees) patch.worktrees = patch.worktrees.map((w) => ({ ...w, ...(S().worktrees?.find((x) => x.id === w.id && identity(x) === identity(w)) || {}), ...Object.fromEntries(Object.entries(w).filter(([k]) => !['files', 'commits', 'ahead', 'behind', 'merge'].includes(k))) }));
  if (patch.subscriptions && subscriptionsLoaded) patch.subscriptions = S().subscriptions;
  if (screen?.name === 'git') {
    if (patch.worktrees) reconcileGit(patch.worktrees);
    if (patch.git && gitController) {
      if (patch.git.requestId && gitController.ownIds.has(patch.git.requestId)) { return; }
      for (const [id, r] of gitController.records) if (!patch.git.worktreeIds.length || patch.git.worktreeIds.includes(id)) mapping!.dirtyGitRecord(r, patch.git.group, Date.now());
      scheduleGit();
    }
    if (patch.conn?.status === 'live' && S().conn?.status !== 'live') dirtyAllGit();
  }
  if (screen && screen.name !== 'git' && (patch.conn?.status === 'live' || patch.projects)) {
    clearTimeout(refreshTimer); refreshTimer = setTimeout(() => refreshScreen(), 100);
  }
}
export function openScreen(name: string, project?: Id): () => void {
  if (!live.on) return () => {};
  stopGit();
  screen = { name, project };
  if (name === 'git') startGit(project!); else void refreshScreen();
  const visit = screen;
  const refresh = () => { if (screen === visit) { if (name === 'git') dirtyAllGit(); else void refreshScreen(); } };
  if (typeof document !== 'undefined') addEventListener('focus', refresh);
  const visibility = () => { if (screen !== visit || name !== 'git') return; if (typeof document !== 'undefined' && document.hidden) suspendGit(); else { if (gitController) { gitController.enabled = true; dirtyAllGit(); } } };
  if (typeof document !== 'undefined') document.addEventListener('visibilitychange', visibility);
  return () => { if (screen !== visit) return; stopGit(); screen = undefined; revision++; clearTimeout(refreshTimer); removeEventListener('focus', refresh); if (typeof document !== 'undefined') document.removeEventListener('visibilitychange', visibility); };
}
async function refreshScreen() {
  if (!mapping || !screen || S().session.status !== 'in') return;
  if (screen.name === 'git') return;
  if (busy('settings') || busy('read-service')) { clearTimeout(refreshTimer); refreshTimer = setTimeout(refreshScreen, 200); return; }
  return run('read-service', () => loadService(screen?.name));
}
async function loadService(name: string | undefined, refreshHarnesses = false) {
  const version = revision, readVersion = ++serviceRead;
  const currentRead = () => version === revision && readVersion === serviceRead && S().session.status === 'in';
  if (name === 'notifications' || name === 'phone-offer') {
    const settings = await request('client.alerts.settings');
    if (name === 'phone-offer') {
      if (currentRead()) {
        settingsPatch(mapping!.mapAlertSettings(settings));
        engineWrite({ phoneOffer: mapping!.mapPhoneOffer(settings) });
      }
      return;
    }
    const items: unknown[] = []; let after = 0;
    for (;;) { const page = await request('client.alerts.list', { after, limit: 200 }); items.push(...page.items); if (page.next === undefined || page.next <= after) break; after = page.next; }
    const requests: unknown[] = []; after = 0;
    for (;;) { const page = await request('client.requests', { after, limit: 200 }); requests.push(...page.items); if (page.next === undefined || page.next <= after) break; after = page.next; }
    if (!currentRead()) return;
    settingsPatch(mapping!.mapAlertSettings(settings));
    engineWrite({ notifications: mapping!.mapAlerts(items, S().agents, requests), phoneOffer: mapping!.mapPhoneOffer(settings) });
    return;
  }
  const [accountReply, harnessReply, project, roles, web, roleFile] = await Promise.all([
    request('accounts', { operation: 'list' }), request('harnesses', { operation: 'list' }), request('project.settings'),
    request('roles.settings.get'), request('client.web.settings'), request('roles.role-file.get')
  ]);
  if (!currentRead()) return;
  const installationReply = await request('client.harness.status', { refresh: refreshHarnesses });
  const recipes = await Promise.all(installationReply.harnesses.map(async (row: { harnessId: string }) => {
    try { return (await request('client.harness.recipe', { harnessId: row.harnessId })).recipe; } catch { return null; }
  }));
  if (!currentRead()) return;
  service = { harnesses: harnessReply.harnesses, project: project.settings, roles: roles.settings, web, roleFile: roleFile.file };
  const checkedSnapshot = await request('client.snapshot');
  if (!currentRead()) return;
  accounts = accountReply.accounts; statuses = checkedSnapshot.accounts;
  Object.keys(HARNESSES).forEach((k) => { delete HARNESSES[k]; });
  Object.assign(HARNESSES, mapping!.mapHarnesses(service.harnesses));
  Object.assign(HARNESSES, mapping!.mapInstalledHarnesses(HARNESSES, installationReply.harnesses, recipes));
  settingsPatch(mapping!.mapServiceSettings(service.project, service.harnesses, service.roles, service.web, service.roleFile));
  engineWrite({ subscriptions: mapping!.mapAccounts(accounts, statuses, service.harnesses, service.project) });
  subscriptionsLoaded = true; S().ui.serviceReady = true; notify();
  return true;
}
export const refreshAccounts = () => loadService('subscriptions');
export const accountAction = (id: Id, operation: string, patch: Record<string, unknown> = {}) => run('subscriptions', async () => {
  const account = accounts?.find((a) => a.id === id);
  if (!account) throw new Error(t('live.git.labels.refresh_subscriptions_before_changing_this_account'));
  await request('accounts', operation === 'set' ? { operation, account: { ...account, ...patch } } : { operation, accountId: id });
  await loadService('subscriptions');
});
export const addAccount = (harness: string, name: string, home?: string) => run('subscriptions', async () => {
  const h = HARNESSES[harness];
  if (!h?.installed) throw new Error(t('live.git.labels.install_the_harness_before_adding_an_account'));
  if (!service?.harnesses.some((row) => row.id === harness) && h.settings) await request('harnesses', { operation: 'set', harness: h.settings });
  await request('accounts', { operation: 'add', account: { id: 'account-' + randomId(), harness, displayName: name, enabled: true, ...(home ? { home } : {}) } });
  await loadService('subscriptions'); act.closeDialog();
});
export const harnessRecipe = async (harnessId: string) => (await request('client.harness.recipe', { harnessId })).recipe;
export const installHarness = async (harnessId: string) => {
  const result = await request('client.harness.install', { harnessId });
  await run('read-service', () => loadService('harnesses'));
  return result;
};
export const checkHarnesses = () => run('read-service', () => loadService('harnesses', true));
export const checkAccount = async (accountId: Id) => {
  const result = await request('client.harness.account.check', { accountId });
  // The snapshot combines stored evidence with positive local observations.
  // A local absence cannot override an opened session or assert sign-out.
  await refreshAccounts();
  return result;
};
export const harnessSetting = (harnessId: string, patch: Partial<HarnessRow>) => run('subscriptions', async () => {
  const previous = service?.harnesses.find((h) => h.id === harnessId) || HARNESSES[harnessId]?.settings;
  if (!previous) { refuse(); return; }
  const harness = { ...previous, ...patch };
  for (const field of ['defaultModel', 'defaultEffort']) if (harness[field] === '') delete harness[field];
  await request('harnesses', { operation: 'set', harness });
  await loadService('harnesses');
});
export const makeDefault = (id: Id) => run('subscriptions', async () => {
  const account = accounts?.find((a) => a.id === id), h = service?.harnesses.find((h) => h.id === account?.harness);
  if (!service?.project || !h) throw new Error(t('live.git.labels.configure_project_lead_defaults_first'));
  const lead = service.project.lead?.harness === h.id ? service.project.lead : { harness: h.id, permission: h.defaultPermission,
    ...(h.defaultModel ? { model: h.defaultModel } : {}), ...(h.defaultEffort ? { effort: h.defaultEffort } : {}) };
  await request('project.settings.set', { settings: { ...service.project, lead: { ...lead, account: { _tag: 'named', accountId: id } } } });
  await loadService('subscriptions');
});
export const accountModel = (harness: string, model: string) => run('subscriptions', async () => {
  const h = service?.harnesses.find((x) => x.id === harness);
  if (!h) throw new Error(t('live.git.labels.refresh_harness_settings_first'));
  await request('harnesses', { operation: 'set', harness: { ...h, defaultModel: model } }); await loadService('subscriptions');
});
export const markAvailable = (id: Id) => run('subscriptions', async () => { await request('accounts mark-available', { accountId: id }); await loadService('subscriptions'); });
// Retain edits immediately. Only unsent values of the same field coalesce;
// each write waits for the preceding write and its complete readback.
export const saveSettings = (patch: Partial<Settings>): Promise<boolean> => {
  const queue = settingsQueue, key = Object.keys(patch)[0]!, edit = {};
  for (const [field, value] of Object.entries(patch)) settingsDrafts.set(field, { value, edit });
  settingsPatch(patch);
  const previous = queue.items.find(item => item.key === key);
  if (previous) queue.items.splice(queue.items.indexOf(previous), 1);
  return new Promise<boolean>(resolve => {
    queue.items.push({ key, patch: { ...patch }, edit, done: [...(previous?.done || []), resolve] });
    if (!queue.running) void drainSettings(queue);
  });
};
async function drainSettings(queue: SettingsQueue) {
  queue.running = true; pending('settings', true);
  const connection = engine.connection();
  const current = () => queue === settingsQueue && connection === engine.connection() && S().session.status === 'in';
  try {
    while (queue.items.length && current()) {
      const item = queue.items.shift()!; let saved = false;
      try { revision++; await writeSettings(item.patch, current); saved = current(); }
      catch (e) { if (current()) act.toast(e, 'error', 'The service did not complete the request.'); }
      if (current()) {
        for (const field of Object.keys(item.patch)) if (settingsDrafts.get(field)?.edit === item.edit) settingsDrafts.delete(field);
        if (service) settingsPatch(mapping!.mapServiceSettings(service.project, service.harnesses, service.roles, service.web, service.roleFile));
      }
      for (const done of item.done) done(saved);
    }
  } finally {
    for (const item of queue.items.splice(0)) for (const done of item.done) done(false);
    queue.running = false;
    if (queue === settingsQueue) pending('settings', false);
  }
}
async function writeSettings(patch: Partial<Settings>, current: () => boolean) {
  if (!service) throw new Error(t('live.git.labels.wait_for_the_service_settings_to_load'));
  const key = Object.keys(patch)[0]!;
  const limits: Record<string, string> = { stallWorker: 'stallMinutes', capacityBackoff: 'capacityBackoffMinutes', capacityRetries: 'capacityRetries', crashRetries: 'crashRetries', teamIdle: 'teamIdleMinutes' };
  if (key in limits || ['stallWatch', 'standingRules'].includes(key)) {
    const settings = key in limits ? { ...service.roles, limits: { ...service.roles.limits, [limits[key]]: patch[key] } } : { ...service.roles, [key]: patch[key] };
    await request('roles.settings.set', { settings });
  } else if (key === 'workspaceFolder') {
    if (!service.project) throw new Error(t('live.git.labels.configure_the_project_workspace_and_shell_first'));
    await request('project.settings.set', { settings: { ...service.project, workspaceFolder: patch.workspaceFolder } });
  } else if (['defaultHarness', 'defaultModel', 'defaultEffort', 'defaultPermission'].includes(key)) {
    if (!service.project) throw new Error(t('live.git.labels.configure_the_project_workspace_and_shell_first'));
    const h = service.harnesses.find((h) => h.id === (patch.defaultHarness || service!.project!.lead?.harness));
    if (!h) throw new Error(t('live.git.labels.choose_a_harness_first'));
    const permission: Record<string, string> = { 'Read only': 'read-only', 'Ask before every change': 'ask', 'Edit files without asking': 'edit', 'Automatic review': 'auto', 'Full access': 'full' };
    const lead: LeadRow = key === 'defaultHarness' || !service.project.lead ? { harness: h.id, account: { _tag: 'any' }, permission: h.defaultPermission,
      ...(h.defaultModel ? { model: h.defaultModel } : {}), ...(h.defaultEffort ? { effort: h.defaultEffort } : {}) } : { ...service.project.lead };
    if (key === 'defaultModel') lead.model = patch[key] as string;
    if (key === 'defaultEffort') lead.effort = patch[key] as string;
    if (key === 'defaultPermission') { lead.permission = permission[patch[key] as string]; lead.permissionChosen = true; }
    await request('project.settings.set', { settings: { ...service.project, lead } });
  } else if (key === 'terminalEnabled') {
    const { requestId, serverState, ...previous } = service.web;
    await request('client.web.settings.set', { settings: { ...previous, terminalEnabled: patch.terminalEnabled } });
  } else if (key === 'webEnabled') {
    const { requestId, serverState, ...previous } = service.web;
    const settings: Record<string, unknown> = { ...previous, enabled: patch.webEnabled, port: patch.port, heartbeatSeconds: patch.checkIn, proxyMode: patch.proxyMode };
    if (patch.publicAddress) settings.publicAddress = patch.publicAddress; else delete settings.publicAddress;
    await request('client.web.settings.set', { settings });
  } else { refuse(); return; }
  // Finish a current readback before the next queued write spreads these
  // service records. Session loss can still invalidate a read in flight.
  while (current() && !await loadService('settings')) {}
}
export const saveCarrier = (form: { server: string; topic: string; token: string }) => run('notifications', async () => {
  const carrier = form.server ? { _tag: 'ntfy', server: form.server, topic: form.topic } : { _tag: 'none' };
  await request('client.alerts.carrier.set', { carrier });
  if (carrier._tag === 'none') await request('client.alerts.carrier.clear-token');
  else if (form.token) await request('client.alerts.carrier.set-token', { origin: new URL(form.server).origin, nonce: randomId(), value: form.token });
  await loadService('notifications');
});
export const clearToken = () => run('notifications', async () => { await request('client.alerts.carrier.clear-token'); await loadService('notifications'); });
export const notifyKind = (kind: string, push: boolean) => run('notifications', async () => {
  await request('client.alerts.settings.set', { kind: kind === 'failed' ? 'failure' : kind, push }); await loadService('notifications');
});
export const sendTest = (name = 'ntfy') => run('notifications', async () => {
  const r = await request('client.alerts.test', { name });
  if (!r.accepted) throw new Error(r.reason === 'token missing' ? t('live.git.send_test.set_a_password_or_access_token') : r.reason === 'service missing' ? t('live.git.send_test.configure_this_carrier_first') : t('live.git.send_test.the_carrier_delivery_failed_check_your'));
  act.toast(name === 'email' ? t('live.git.send_test.your_mail_server_accepted_the_test') : t('live.git.send_test.the_ntfy_server_accepted_the_test'));
});
export const saveEmail = (form: { host: string; port: string | number; security: string; username: string; from: string; to: string; secret?: string; enabled?: boolean; tokenSet?: boolean }) => run('notifications', async () => {
  const { secret, enabled, tokenSet, ...fields } = form;
  const carrier = { _tag: 'email', host: fields.host.trim(), port: Number(fields.port), security: fields.security, username: fields.username.trim(), from: fields.from.trim(), to: fields.to.trim() };
  const saved = S().settings.email || {};
  const credentialChanged = (['host', 'port', 'security', 'username'] as const).some((key) => String(saved[key]) !== String(carrier[key]));
  if (saved.tokenSet && credentialChanged && !secret) throw new Error(t('live.git.labels.changing_the_mail_server_or_user_name'));
  if (!saved.tokenSet && !secret) throw new Error(t('live.git.labels.enter_a_password_or_app_key_before'));
  const result = await request('client.alerts.carrier.set', { carrier });
  if (secret) await request('client.alerts.carrier.set-token', { name: 'email', origin: JSON.stringify([carrier.host, carrier.port, carrier.security, carrier.username]), nonce: randomId(), value: secret });
  // Initial setup turns email on after its password is stored. An edited
  // destination restores only a carrier that the owner previously had on.
  if (secret && (!saved.host || saved.enabled && result.enabled === false)) await request('client.alerts.carrier.enabled.set', { name: 'email', enabled: true });
  await loadService('notifications');
});
export const removeEmail = () => run('notifications', async () => { await request('client.alerts.carrier.remove', { name: 'email' }); await loadService('notifications'); });
export const carrierEnabled = (name: string, enabled: boolean) => run('notifications', async () => { await request('client.alerts.carrier.enabled.set', { name, enabled }); await loadService('notifications'); });
export const clearEmailSecret = () => run('notifications', async () => { await request('client.alerts.carrier.clear-token', { name: 'email' }); await loadService('notifications'); });
export const saveQuiet = (quiet: Settings['quiet']) => run('notifications', async () => {
  await request('client.alerts.quiet.set', { quiet: { enabled: quiet.on, start: quiet.from, end: quiet.to, timeZone: quiet.timeZone, failureOverride: quiet.failed } }); await loadService('notifications');
});
export const retryAlert = (n: Notification) => run('notifications', async () => {
  if (retryPending && retryPending.alertId !== n.id) throw new Error(t('live.git.labels.recover_the_pending_notification_retry_first'));
  retryPending ||= { alertId: n.id, generation: n.generation, attempt: n.attempt, ...(n.carrier ? { name: n.carrier } : {}) };
  let r;
  try { r = await request('client.alerts.retry', retryPending); }
  catch (e) { if ((e as { refused?: boolean }).refused) retryPending = undefined; throw e; }
  retryPending = undefined;
  await loadService('notifications');
  if (!r.accepted) throw new Error(r.reason);
});
export const dismissAlerts = () => run('notifications', async () => { for (const n of S().notifications.filter((n) => !n.read)) await request('client.alerts.dismiss', { alertId: n.id }); await loadService('notifications'); });
export const dismissOffer = () => run('notifications', async () => { await request('client.alerts.prompt.dismiss'); await loadService('notifications'); });
// Git reads and actions follow below.
const wt = (id: Id | undefined) => S().worktrees.find((w) => w.id === id);
const scope = (w: Worktree) => ({ worktreeId: w.id });
// Engine replies are loose records; each caller reads the fields it needs.
const read = (reply: { result?: unknown }): any => { if (!('result' in reply)) throw new Error(t('live.git.labels.the_service_returned_no_usable_git_record')); return reply.result; };
const writeWt = (id: Id, patch: Partial<Worktree>) => engineWrite({ worktrees: S().worktrees.map((w) => w.id === id ? { ...w, ...patch } : w) });
function local(w: Worktree | undefined): asserts w is Worktree { if (!w || w.machine !== 'local') throw new Error(t('live.git.labels.git_is_available_only_for_a_workspace')); }
function destination(w: Worktree) { return S().worktrees.find((x) => x.repo === w.repo && x.id === w.parentId); }
// A changed head affects its checkout and each direct child's parent-relative counts.
// Include both endpoints for operations that can change the destination too.
function affectedGit(w: Worktree, target?: Worktree) {
  const roots = new Set(target ? [w.id, target.id] : [w.id]);
  return S().worktrees.filter((x) => x.repo === w.repo && (roots.has(x.id) || roots.has(x.parentId!))).map((x) => x.id);
}
// All automatic admission lives in this visit's controller and its single timer.
let gitController: GitController | undefined;
let lastAutomaticStart: number | null = null;
const identity = (w: Worktree) => JSON.stringify([w.repo, w.folder, w.branch, w.machine, w.parentId]);
const gitRows = (project: Id, rows: Worktree[] = S().worktrees) => rows.filter((w) => w.machine === 'local' && (w.project === project || w.kind === 'base' && w.repo === S().projects.find((p) => p.id === project)?.repo));
const selectedGit = (project: Id) => gitRows(project).find((w) => w.branch === S().inspecting[project]) || gitRows(project).find((w) => w.kind === 'project') || gitRows(project)[0];
function recordFor(w: Worktree, c: GitController | undefined = gitController): GitRecord {
  let r = c!.records.get(w.id);
  if (!r || r.identity !== identity(w)) {
    if (r) { supersedeGit(r); }
    r = mapping!.gitRefreshRecord(identity(w), Date.now(), (r?.epoch || 0) + 1); c!.records.set(w.id, r);
  }
  return r;
}
function reconcileGit(rows: Worktree[] = S().worktrees) {
  const c = gitController; if (!c) return;
  const list = gitRows(c.project, rows), ids = new Set(list.map((w) => w.id));
  for (const [id, r] of c.records) if (!ids.has(id)) { supersedeGit(r); c.records.delete(id); }
  for (const w of list) recordFor(w, c);
  scheduleGit();
}
function supersedeGit(r: GitRecord) { r.epoch++; retireGitRead(r); r.detailAbort?.abort(); }
// Every summary ending releases its phase here, using its controller as a lease.
function retireGitRead(r: GitRecord, abort = r.summaryAbort, result?: { error: string | null; summarySucceeded: boolean }) {
  if (r.summaryAbort !== abort || r.phase !== 'reading') return;
  r.summaryAbort = undefined;
  if (result) mapping!.finishGitRecord(r, Date.now(), result.error, result.summarySucceeded);
  else { r.phase = 'due'; r.nextAttempt = Date.now(); abort?.abort(); }
}
function holdGit() { if (gitController) clearTimeout(gitController.timer); }
function suspendGit() {
  const c = gitController; if (!c) return;
  c.enabled = false; clearTimeout(c.timer);
  for (const r of c.records.values()) { supersedeGit(r); }
}
function stopGit() {
  const c = gitController; if (!c) return;
  suspendGit(); c.ownIds.clear(); gitController = undefined;
}
function startGit(project: Id) {
  if (!mapping) return;
  const c = gitController = mapping.createGitController();
  c.project = project; c.ownIds = new Set();
  Object.defineProperties(c, {
    lastStart: { get: () => lastAutomaticStart, set: (value: number | null) => { lastAutomaticStart = value; } },
    ownerBusy: { get: () => busy('git') },
    selected: { get: () => selectedGit(project)?.id }
  });
  reconcileGit();
  if (typeof document !== 'undefined' && document.hidden) { suspendGit(); return; }
  // The initial demand captures epochs, so a newer owner read-back always wins.
  clearTimeout(c.timer);
  void loadGit(project).catch((e) => {
    if (gitController === c && c.enabled && e.name !== 'AbortError') act.toast(e, 'error', 'The service did not complete the request.');
  }).finally(scheduleGit);
}
function dirtyAllGit() {
  const c = gitController; if (!c) return;
  const now = Date.now(), due = Math.min(now + 100, ...[...c.records.values()].filter((r) => r.phase === 'due' && !r.failures).map((r) => r.nextAttempt));
  for (const r of c.records.values()) {
    mapping!.dirtyGitRecord(r, 'summary', now);
    if (r.phase === 'due' && !r.failures) r.nextAttempt = Math.min(r.nextAttempt, due);
  }
  scheduleGit();
}
function scheduleGit() {
  const c = gitController; if (!c) return;
  clearTimeout(c.timer);
  const next = mapping!.nextAutomaticRead(Date.now(), c); if (!next) return;
  c.timer = setTimeout(async () => {
    if (gitController !== c) return;
    c.timer = undefined;
    const admitted = mapping!.nextAutomaticRead(Date.now(), c);
    if (!admitted || admitted.at > Date.now()) { scheduleGit(); return; }
    const r = c.records.get(admitted.id), w = wt(admitted.id);
    if (!r || !w) { reconcileGit(); return; }
    if (r.phase === 'idle' || r.summaryDirty === 0 && r.lastSuccess !== null && Date.now() >= r.lastSuccess + mapping!.fallbackMs) mapping!.dirtyGitRecord(r, 'summary', Date.now());
    let requests = 0;
    const automaticRequest = (tag: string, payload?: Payload, options?: RequestOptions) => {
      if (++requests > mapping!.maximumAutomaticRequests) throw new Error(t('live.git.labels.the_service_returned_no_usable_git_record'));
      if (requests === 1) c.lastStart = Date.now();
      return request(tag, payload, options);
    };
    try { await readGitRecord(w, c.project, r, c, false, false, automaticRequest); }
    finally { scheduleGit(); }
  }, Math.max(0, next.at - Date.now()));
}
async function readGitRecord(w: Worktree, project: Id, r: GitRecord, c: GitController | undefined, forced: boolean, reviews = false, send: Send = request): Promise<Error | null | undefined> {
  if (forced) { supersedeGit(r); r.failures = 0; r.nextAttempt = Date.now(); r.summaryDirty++; if (reviews || w.review?.status === 'open') r.reviewDirty++; }
  const epoch = r.epoch, summary = r.summaryDirty, reviewCount = r.reviewDirty;
  const valid = () => r.epoch === epoch && S().session.status === 'in' && (!c || gitController === c && c.enabled && c.records.get(w.id) === r);
  if (!valid() || !wt(w.id) || identity(wt(w.id)!) !== r.identity) return;
  const abort = r.summaryAbort = new AbortController();
  const ask = async (tag: string, payload: Payload) => { if (!valid()) return; const reply = await send(tag, payload, { signal: abort.signal }) as { result?: unknown }; return valid() ? read(reply) : undefined; };
  r.phase = 'reading'; let failure: Error | null = null, summarySucceeded = false;
  try {
    let state;
    if (forced || summary || r.lastSuccess === null) {
      state = await ask('project.git.state', { ...scope(w), ...(w.parent ? { target: w.parent } : {}) }); if (!state) return;
      const old = wt(w.id)!, headChanged = old.head !== state.head || old.mergeHead !== state.mergeHead;
      if (headChanged) r.detailAbort?.abort();
      writeWt(w.id, { ...mapping!.mapGitState(state, w.parent), ...(headChanged ? {
        files: old.files.map((f) => ({ ...f, loaded: false, hunks: [] })),
        merge: old.merge ? { ...old.merge, files: old.merge.files.map((f) => ({ ...f, loaded: false, parts: [], selection: undefined })) } : null
      } : {}) });
      const changes = await ask('project.changes', scope(w)); if (!changes) return;
      const files = mapping!.mapGitChanges(changes.items).map((f) => {
        const cached = !headChanged && old.files.find((x) => x.id === f.id && x.path === f.path && x.staged === f.staged && x.status === f.status && x.oldPath === f.oldPath);
        return cached ? { ...f, kind: cached.kind, hunks: cached.hunks, add: cached.add, del: cached.del, diffError: cached.diffError, loaded: cached.loaded } : f;
      });
      let resolved = { items: old.merge?.files.filter((f) => f.resolved) || [], truncated: false };
      if (state.mergeHead) try { resolved = await ask('project.conflict.resolved', scope(w)); if (!resolved) return; } catch (e) { failure = e as Error; }
      if (!valid()) return;
      const merge = state.mergeHead || changes.items.some((x: { conflict?: boolean }) => x.conflict) ? { from: state.mergeHead || '', by: null, startedAt: null,
        files: [...changes.items.filter((x: { conflict?: boolean }) => x.conflict), ...resolved.items.map((f) => ({ ...f, resolved: true }))].map((x) => {
          const cached = (!headChanged && old.merge?.files.find((f) => f.path === x.path && !!f.resolved === !!x.resolved)) as ConflictFile | undefined;
          return { ...cached, id: x.path, path: x.path, parts: cached?.parts || [], resolved: !!x.resolved, fingerprint: x.fingerprint || cached?.fingerprint, loaded: !!cached?.loaded };
        }) } : null;
      writeWt(w.id, { ...mapping!.mapGitState(state, w.parent), files, merge, gitError: null, ready: !changes.truncated, truncated: changes.truncated || resolved.truncated });
      summarySucceeded = true;
      if (!failure) r.summaryDirty = Math.max(0, r.summaryDirty - summary);
    }
    if (w.kind === 'project' && (reviewCount || reviews)) {
      try {
        const status = await ask('project.review.status', { ...scope(w), projectId: project }); if (!status) return;
        writeWt(w.id, { reviewLoaded: true });
        if (status.review) {
          const fresh = mapping!.mapMainReview(status.review, undefined, S().projects.find((p) => p.id === project)?.lead || '', status.evidence);
          const old = wt(w.id)!.review;
          const review = old?.id === fresh.id && old.head === fresh.head && old.baseHead === fresh.baseHead ? { ...old, ...fresh, files: old.files, evidence: { ...old.evidence, tests: fresh.evidence.tests, review: fresh.evidence.review } } : fresh;
          writeWt(w.id, { review, merged: status.review.outcome === 'merged' && status.review.head === (state?.head || wt(w.id)!.head) ? status.review.decidedAt : null });
        }
      } catch (e) { failure ||= e as Error; }
    }
    if (valid() && !failure) r.reviewDirty = Math.max(0, r.reviewDirty - reviewCount);
    if (valid() && summarySucceeded && !failure && selectedGit(project)?.id === w.id && (forced || !busy('git'))) await loadGitDetail(w.id, undefined, !forced, forced, send);
  } catch (e) { failure = e as Error; }
  finally {
    if (valid()) {
      retireGitRead(r, abort, { error: failure ? failure.message || t('live.git.read_git_record.the_worktree_could_not_be_refreshed') : null, summarySucceeded });
      writeWt(w.id, { stale: !!failure });
      if (!forced && failure && failure.name !== 'AbortError' && (r.lastToast === null || Date.now() - r.lastToast >= 60000)) { r.lastToast = Date.now(); act.toast(t('live.git.read_git_record.this_worktree_could_not_be_refreshed'), 'error'); }
    } else retireGitRead(r, abort);
  }
  return valid() ? failure : undefined;
}
async function loadGit(project: Id | undefined, ids?: Id[], reviews = false) {
  if (!mapping || !project || live.on && !gitController) return;
  const c = gitController; let failure: Error | null | undefined;
  const rows = gitRows(project).filter((w) => !ids || ids.includes(w.id)).map((w) => ({ w, epoch: c?.records.get(w.id)?.epoch }));
  for (const { w, epoch } of rows) {
    if (c && gitController !== c) break;
    const current = wt(w.id);
    if (!current || identity(current) !== identity(w) || c && c.records.get(w.id)?.epoch !== epoch) continue;
    const r = recordFor(current, c), error = await readGitRecord(current, project, r, c, true, reviews); failure ||= error;
    // A cancelled visit cannot begin another worktree read on the new page.
    if (error?.name === 'AbortError') break;
  }
  if (failure) throw failure;
}

// A file whose body the detail view reads: a changed file, or a conflicted one.
type DetailFile = Partial<GitFile> & Partial<ConflictFile> & { id: Id; path: string };
async function loadGitDetail(id: Id, selectedCommit?: string, automatic = false, force = false, send: Send = request) {
  if (live.on && !gitController) return;
  const w = wt(id); local(w); if (!mapping) return;
  const c = gitController, r = recordFor(w, c), epoch = r.epoch;
  if (automatic && r.detailAbort) return;
  r.detailAbort?.abort(); const abort = r.detailAbort = new AbortController();
  const valid = () => !abort.signal.aborted && r.epoch === epoch && wt(id) && S().session.status === 'in' && (!c || gitController === c && c.enabled && c.records.get(id) === r);
  const ask = async (tag: string, payload: Payload) => { if (!valid()) return; const value = read(await send(tag, payload, { signal: abort.signal }) as { result?: unknown }); return valid() ? value : undefined; };
  const ui = S().gitUi[id] || {}, tab = ui.tab || (w.merge ? 'conflicts' : 'changes');
  const failed = (error: unknown) => { if ((error as Error | undefined)?.name !== 'AbortError' && valid() && (r.lastToast === null || Date.now() - r.lastToast >= 60000)) { r.lastToast = Date.now(); act.toast((error as Error | undefined)?.message || t('live.git.load_git_detail.the_service_did_not_complete_the'), 'error'); } };
  let progressive = false;
  const publishBodies = async <F>(files: F[], load: (f: F) => Promise<void>) => {
    if (!files.length) return;
    await load(files[0]);
    if (!valid() || files.length < 2) return;
    progressive = true;
    void (async () => { for (const f of files.slice(1)) { if (!valid()) return; await load(f); } })()
      .finally(() => { if (r.detailAbort === abort) r.detailAbort = undefined; });
  };
  try {
    if (tab === 'history') {
      if (automatic) return;
      const history = await ask('project.history', { ...scope(w), limit: 200 }); if (!history) return;
      const branches = await ask('project.branches', { repoId: w.repo }); if (!branches) return;
      const commits: GitCommit[] = history.items.map((entry: unknown) => { const fresh = mapping!.mapGitCommit(entry, branches.items), old = wt(id)!.commits?.find((x) => x.hash === fresh.hash); return old ? { ...fresh, files: old.files, loaded: old.loaded } : fresh; });
      writeWt(id, { commits, historyTruncated: history.truncated });
      const commit = selectedCommit || ui.commit || commits[0]?.hash; if (!commit) return;
      const existing = commits.find((entry) => entry.hash === commit);
      let files: GitFile[] | undefined = existing?.loaded ? existing.files : undefined;
      if (!files) {
        const inventory = await ask('project.commit.files', { ...scope(w), commit }); if (!inventory) return;
        files = mapping.mapCommitFiles(inventory.items);
        writeWt(id, { commits: wt(id)!.commits.map((entry) => entry.hash === commit ? { ...entry, files: files!, loaded: true } : entry) });
      }
      files = files.filter((f) => !f.loaded || f.diffError);
      await publishBodies(files, async (f) => { try { const diff = await ask('project.diff', { ...scope(w), path: f.path, commit }); if (!diff) return;
        writeWt(id, { commits: wt(id)!.commits.map((entry) => entry.hash === commit ? { ...entry, files: entry.files.map((x) => x.id === f.id ? { ...x, ...mapping!.mapGitDiff(diff), loaded: true } : x) } : entry) });
      } catch (error) { failed(error); } });
    } else {
      const conflicts = tab === 'conflicts' && w.merge;
      const files: DetailFile[] = conflicts ? w.merge!.files : w.files;
      const selected = files.find((f) => f.id === ui[conflicts ? 'cfile' : 'file']) || files.find((f) => conflicts || !f.conflict && !f.staged) || files.find((f) => !f.conflict);
      const ordered = [selected, ...files.filter((f) => f !== selected)].filter(Boolean) as DetailFile[];
      await publishBodies(automatic ? ordered.slice(0, 1) : ordered, async (f) => {
        if (!valid()) return;
        if (conflicts && f.resolved || !conflicts && f.conflict || !automatic && !force && f.loaded && !f.diffError && !f.conflictError) return;
        try {
          const body = await ask(conflicts ? 'project.conflict' : 'project.diff', { ...scope(w), path: f.path, ...(!conflicts ? { staged: f.staged } : {}) }); if (!body) return;
          const currentFile: DetailFile | undefined = (conflicts ? wt(id)!.merge?.files : wt(id)!.files)?.find((x: DetailFile) => x.id === f.id);
          if (!currentFile || (conflicts ? currentFile.resolved !== f.resolved : currentFile.path !== f.path || currentFile.staged !== f.staged || currentFile.status !== f.status || currentFile.oldPath !== f.oldPath)) return;
          if (conflicts) {
            const old = wt(id)!.merge?.files.find((x) => x.id === f.id); if (!old) return;
            if (old.selection?.fingerprint === body.fingerprint && old.selection!.head === body.head) body.choices = old.selection!.choices;
            writeWt(id, { merge: { ...wt(id)!.merge!, files: wt(id)!.merge!.files.map((x) => x.id === f.id ? { ...mapping!.mapConflict(body), loaded: true } : x) } });
          } else { const diff = mapping!.mapGitDiff(body); writeWt(id, { files: wt(id)!.files.map((x) => x.id === f.id ? { ...x, ...diff, loaded: true, diffError: diff.diffError || '' } : x) }); }
        } catch (error) {
          failed(error);
        }
      });
    }
  } catch (error) { failed(error); }
  finally { if (!progressive && r.detailAbort === abort) r.detailAbort = undefined; }
}
export function refreshGit(project: Id | undefined = screen?.project) { return run('git', async () => {
  for (const r of gitController?.records.values() || []) supersedeGit(r);
  await loadGit(project, undefined, true);
  const w = S().worktrees.find((w) => w.project === project && w.kind === 'project' && !w.stale && w.head && w.review?.delivery?.mode === 'github' && w.review.status === 'open' && w.head !== w.review.head);
  if (w) {
    try {
      const target = destination(w);
      const prepared = read(await request('project.review.prepare', { ...scope(w), projectId: project, destinationId: target!.id }));
      writeWt(w.id, { review: mapping!.mapMainReview(prepared.review, prepared.comparison, S().projects.find((p) => p.id === project)?.lead || '') });
    } catch (error) { act.toast(error, 'error', 'Git was refreshed, but the pull request could not be prepared.'); }
  }
}); }
export function gitDetail(id: Id, commit?: string) { return run('git', () => loadGitDetail(id, commit)); }
export function selectGit(id: Id, tab?: GitTabName, commit?: string) {
  update((s) => { const w = wt(id)!; s.inspecting[(w.project || screen?.project)!] = w.branch; s.gitUi[id] = { ...s.gitUi[id], ...(tab ? { tab } : {}), ...(commit ? { commit } : {}) }; });
  return gitDetail(id, commit);
}
export function stage(id: Id, ids: Id[], staged: boolean, all = false) { return run('git', async () => {
  const w = wt(id); local(w);
  if (all) await request(staged ? 'project.stage.all' : 'project.unstage.all', scope(w));
  else for (const fid of ids) { const f = w.files.find((f) => f.id === fid); if (f) await request(staged ? 'project.stage' : 'project.unstage', { ...scope(w), path: f.path }); }
  await loadGit(screen?.project);
}); }
export function discard(w: Worktree, files: GitFile[]) { return run('git-plan', async () => {
  local(w);
  const plan = read(await request('project.discard.plan', { ...scope(w), paths: [...new Set(files.map((f) => f.path))] }));
  act.confirm({ title: t('live.git.discard.discard_changes'), body: t('live.git.discard.the_planned_changes_will_be_discarded'), lost: plan.paths, action: t('live.git.labels.discard'), onConfirm: () => run('git', async () => {
    await request('project.discard', { ...scope(w), plan, confirmed: true }); await loadGit(screen?.project);
  }) });
}); }
export function commit(id: Id, message: string) { return run('git', async () => {
  const w = wt(id); local(w);
  await request('project.commit', { ...scope(w), message });
  update((s) => { s.gitUi[id] = { ...s.gitUi[id], message: '' }; });
  await loadGit(screen?.project, affectedGit(w), true);
}); }
async function confirmGit(command: () => Promise<unknown>, readback: () => Promise<unknown>) {
  let refusal: Error | undefined;
  try { await command(); } catch (error) { refusal = error as Error; }
  if (refusal?.name === 'AbortError') throw refusal;
  try { await readback(); } catch (error) { if (!refusal) throw error; }
  if (refusal) throw refusal;
}
export function syncGit(id: Id, operation: string) { return run('git', async () => {
  const w = wt(id); local(w);
  await confirmGit(() => request('project.' + operation, scope(w)), async () => {
    const ids = operation === 'fetch' ? undefined : affectedGit(w);
    // Pull fetches every origin branch, so every parentless row's upstream count can change.
    if (operation === 'pull') ids!.push(...S().worktrees.filter((x) => x.repo === w.repo && !x.parentId && !ids!.includes(x.id)).map((x) => x.id));
    await loadGit(screen?.project, ids, true);
  });
}); }
export function integrate(id: Id) { return run('git', async () => {
  const w = wt(id); local(w); const target = destination(w); local(target);
  if (w.kind !== 'team') { refuse(); return; }
  const generation = sessionGeneration;
  await confirmGit(() => request('project.integrate', { ...scope(w), destinationId: target.id, expectedHead: w.head }), () => loadGit(screen?.project, affectedGit(w, target), true));
  if (generation === sessionGeneration && S().session.status === 'in') act.toast(t('live.git.integrate.integrated_into_branch', { branch: target.branch }));
}); }
export function openReview(w: Worktree, project: Project) { return run('git', async () => {
  local(w); const target = destination(w); local(target);
  const prepared = read(await request('project.review.prepare', { ...scope(w), projectId: project.id, destinationId: target.id }));
  writeWt(w.id, { review: mapping!.mapMainReview(prepared.review, prepared.comparison, project.lead) });
  act.openDialog({ type: 'merge-review', worktreeId: w.id, requestId: prepared.review.reviewId });
}); }
export function answerReview(id: Id, option: string, reason?: string, approval?: Approval) {
  if (option !== 'merge') { refuse(); return; }
  return run('git', async () => {
    const w = S().worktrees.find((w) => w.review?.id === id); local(w); const r = w.review!;
    const shown = approval || { head: r.head, baseHead: r.baseHead, decision: r.evidence.tests.ok && r.evidence.review.ok ? 'approve' : 'approve_without_evidence' };
    const review = read(await request('project.review.approve', { ...scope(w), projectId: r.project, reviewId: r.id, expectedHead: shown.head, expectedBaseHead: shown.baseHead, confirmed: true,
      decision: shown.decision }));
    writeWt(w.id, { review: mapping!.mapMainReview(review, undefined, r.agent) });
    if (review.outcome === 'merged') { act.closeDialog(); if (review.localSync) act.toast(review.localSync); }
    await confirmGit(async () => { if (review.outcome !== 'merged') throw new Error(review.reason || t('live.git.answer_review.the_merge_was_refused')); }, () => loadGit(r.project, affectedGit(w, wt(r.destinationId) || destination(w)), true));
  });
}
export function choose(id: Id, fid: Id, kid: string, choice: ConflictChoice | null) { return run('git', async () => {
  const w = wt(id); local(w); const file = w.merge!.files.find((f) => f.id === fid), part = file?.parts.find((p) => p.id === kid);
  if (!choice || part?.choice === choice) return;
  if (!file?.selection || !part) { refuse(); return; }
  const conflict = read(await request('project.conflict.choose', { ...scope(w), selection: file.selection, hunk: part.hunk, choice }));
  writeWt(id, { merge: { ...w.merge!, files: w.merge!.files.map((f) => f.id === fid ? { ...mapping!.mapConflict(conflict), loaded: true } : f) } });
}); }
export function resolve(id: Id, fid: Id, value: boolean) {
  if (!value) { refuse(); return; }
  return run('git', async () => {
    const w = wt(id); local(w); const f = w.merge!.files.find((x) => x.id === fid);
    await request('project.conflict.resolve', { ...scope(w), selection: f!.selection });
    update((s) => { s.gitUi[id] = { ...s.gitUi[id], tab: 'changes' }; });
    await loadGit(screen?.project);
    act.toast(t('live.git.resolve.file_resolved_stage_it_before_continuing'));
  });
}
export function continueMerge(id: Id) {
  const message = S().gitUi[id]?.message?.trim();
  if (!message) { act.toast(t('live.git.continue_merge.write_the_merge_commit_message_in'), 'error'); return; }
  return commit(id, message);
}
