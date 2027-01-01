// The website's side of the Usage service of the contract: the account watch, the recorded usage of
// a period, the findings and the owner's actions on them.
//
// The account rows carry their own times. The website decides on its own clock when a measured
// percentage stops being known, so a warning ends without a new message from the server.
import { useEffect, useState } from 'preact/hooks';
import { timestampFromMs, timestampMs } from '@bufbuild/protobuf/wkt';
import type { MessageInitShape } from '@bufbuild/protobuf';
import {
  AccountLimitSignal, UsageFindingAction, type UsageDimension, UsageGuardrailScope, UsageService,
  type AccountUsage, type GetUsageRequestSchema, type GetUsageResponse, type UsageFinding, type WatchAccountUsageResponse,
} from '@lgtm/api/usage';
import { USAGE_WARN_PERCENT } from '../data';
import { MIN } from '../lib';
import { actionOptions, requestKey } from './agent-actions';
import { agentActionUnresolved } from './agent-copy';
import { offers } from './api';
import { expireSession, type SessionScope } from './sync';

/** The share of a window that warns: 90 percent. The server starts new agents until 99 percent. */
export const WARN_BASIS_POINTS = USAGE_WARN_PERCENT * 100;
/** A percentage or a warning without a reset is no longer known after this long, and a reading this old is stale. */
export const FRESH_FOR = 30 * MIN;

export interface LimitView {
  key: string; modelId: string | undefined; windowMinutes: number | undefined; usedBasisPoints: number | undefined;
  observedAt: number; resetsAt: number; signal: AccountLimitSignal;
}
export interface AccountView {
  id: string; accountId: string; runnerId: string; harness: string; signedIn: boolean;
  /** The sign-in that the server holds for this account, which names its row (stage 2, part 6). */
  signInId: string | undefined;
  /** Zero when no reading arrived. */
  observedAt: number;
  ordinaryUsageAllowed: boolean | undefined;
  observationRevision: string;
  limits: LimitView[];
}

const ms = (value: Parameters<typeof timestampMs>[0] | undefined): number => (value ? timestampMs(value) : 0);
function toAccount(row: AccountUsage): AccountView {
  return {
    id: row.id, accountId: row.accountId, runnerId: row.runnerId, harness: row.harness, signedIn: row.signedIn, signInId: row.signInId,
    observedAt: ms(row.observedAt), ordinaryUsageAllowed: row.ordinaryUsageAllowed, observationRevision: row.observationRevision,
    limits: row.limits.map((l) => ({
      key: l.key, modelId: l.modelId, windowMinutes: l.windowMinutes, usedBasisPoints: l.usedBasisPoints,
      observedAt: ms(l.observedAt) || ms(row.observedAt), resetsAt: ms(l.resetsAt), signal: l.signal,
    })),
  };
}

// ---- what a window says now ---------------------------------------------------------------
/**
 * The state of one window at a time:
 * - `measured` has a known share used.
 * - `warning` is a provider warning without a known share.
 * - `rejected` is a provider rejection. It holds until its reported reset passes or a new reading replaces it.
 * - `unknown` has no share, a share whose reset passed, or a share without a reset older than 30 minutes.
 */
export type WindowState =
  | { kind: 'measured'; usedBasisPoints: number; warns: boolean }
  | { kind: 'warning' } | { kind: 'rejected' } | { kind: 'unknown' };
export function windowState(l: LimitView, now: number): WindowState {
  if (l.resetsAt && l.resetsAt <= now) return { kind: 'unknown' };
  if (l.signal === AccountLimitSignal.REJECTED) return { kind: 'rejected' };
  const expired = !l.resetsAt && now - l.observedAt >= FRESH_FOR;
  if (expired) return { kind: 'unknown' };
  if (l.usedBasisPoints !== undefined) {
    const used = Math.min(10_000, l.usedBasisPoints);
    return { kind: 'measured', usedBasisPoints: used, warns: used >= WARN_BASIS_POINTS || l.signal === AccountLimitSignal.WARNING };
  }
  return l.signal === AccountLimitSignal.WARNING ? { kind: 'warning' } : { kind: 'unknown' };
}

export type AccountRestriction = 'denied' | 'rejected' | 'near';

/** Explains why ordinary selection skips this signed-in account. */
export function accountRestriction(a: AccountView, now: number): AccountRestriction | null {
  if (!a.signedIn) return null;
  if (a.ordinaryUsageAllowed === false) return 'denied';
  let near = false;
  for (const limit of a.limits) {
    const state = windowState(limit, now);
    if (state.kind === 'rejected') return 'rejected';
    if (state.kind !== 'measured') continue;
    if (state.usedBasisPoints >= 10_000) return 'rejected';
    near ||= state.usedBasisPoints >= WARN_BASIS_POINTS;
  }
  return near ? 'near' : null;
}

/** True when the newest reading of a signed-in account is older than 30 minutes. */
export const isStale = (a: AccountView, now: number): boolean => a.observedAt > 0 && now - a.observedAt > FRESH_FOR;

/** Why an account warns: the provider stopped ordinary usage, or one window and its state. */
export type AccountWarning = { kind: 'denied' } | { kind: 'window'; limit: LimitView; state: WindowState };
/** The reason an account warns now, or null. A rejection comes before a warning, and a warning before a share. */
export function accountWarning(a: AccountView, now: number): AccountWarning | null {
  if (!a.signedIn) return null;
  if (a.ordinaryUsageAllowed === false) return { kind: 'denied' };
  if (a.observedAt === 0) return null;
  let best: { limit: LimitView; state: WindowState; rank: number } | null = null;
  for (const limit of a.limits) {
    const state = windowState(limit, now);
    const rank = state.kind === 'rejected' ? 30_000 : state.kind === 'warning' ? 20_000 : state.kind === 'measured' && state.warns ? 10_000 + state.usedBasisPoints : -1;
    if (rank >= 0 && (!best || rank > best.rank)) best = { limit, state, rank };
  }
  return best && { kind: 'window', limit: best.limit, state: best.state };
}

const accountClearKeys = new WeakMap<SessionScope, Map<string, { revision: string; key: string }>>();

/** Clears the exact restriction rendered by the watch. The watch supplies the resulting state. */
export async function clearAccountUsageRestriction(scope: SessionScope, row: AccountView): Promise<boolean> {
  let keys = accountClearKeys.get(scope);
  if (!keys) {
    keys = new Map();
    accountClearKeys.set(scope, keys);
  }
  const prior = keys.get(row.id);
  const revision = row.observationRevision;
  const intent = prior?.revision === revision ? prior : { revision, key: requestKey() };
  keys.set(row.id, intent);
  const forget = () => { if (keys.get(row.id) === intent) keys.delete(row.id); };
  try {
    const reply = await scope.clients.usage.clearAccountUsageRestriction({
      accountRowId: row.id, accountId: row.accountId, observationRevision: revision,
    }, { ...actionOptions(scope, intent.key, scope.signal), timeoutMs: 30_000 });
    forget();
    return reply.cleared;
  } catch (error) {
    if (expireSession(scope, error) || !agentActionUnresolved(error)) forget();
    throw error;
  }
}

// ---- the account watch ------------------------------------------------------------------
interface AccountFeed { scope: SessionScope; controller: AbortController; rows: Map<string, AccountView>; ready: boolean; users: number }
let feed: AccountFeed | null = null;
const listeners = new Set<() => void>();
const emit = () => { for (const listener of listeners) listener(); };

/** True when the connected server offers the Usage service. */
export const usageOffered = (): boolean => offers(UsageService.typeName);

function applyAccounts(f: AccountFeed, frame: WatchAccountUsageResponse): void {
  const { change } = frame;
  if (change.case === 'all') {
    f.rows = new Map(change.value.accounts.map((row) => [row.id, toAccount(row)]));
    f.ready = true;
  } else if (change.case === 'saved') {
    f.rows.set(change.value.id, toAccount(change.value));
  } else if (change.case === 'removedId') {
    f.rows.delete(change.value);
  }
}

function pause(signal: AbortSignal, delay: number): Promise<void> {
  return new Promise((done) => {
    if (signal.aborted) { done(); return; }
    const finish = () => { clearTimeout(timer); signal.removeEventListener('abort', finish); done(); };
    const timer = setTimeout(finish, delay);
    signal.addEventListener('abort', finish, { once: true });
  });
}

async function followAccounts(f: AccountFeed): Promise<void> {
  const signal = AbortSignal.any([f.scope.signal, f.controller.signal]);
  for (let wait = 500; !signal.aborted && f.scope.isCurrent(); wait = Math.min(wait * 2, 8000)) {
    try {
      for await (const frame of f.scope.clients.usage.watchAccountUsage({}, { signal })) {
        if (signal.aborted || feed !== f) return;
        // The rows of a reconnect wait for its first snapshot, so a change never lands on an old list.
        if (!f.ready && frame.change.case !== 'all') continue;
        applyAccounts(f, frame);
        wait = 500;
        emit();
      }
    } catch (error) {
      if (signal.aborted || expireSession(f.scope, error)) return;
    }
    if (feed !== f) return;
    f.ready = false;
    await pause(signal, wait);
  }
}

function acquire(scope: SessionScope): void {
  if (feed && feed.scope !== scope) { feed.controller.abort(); feed = null; }
  if (!feed) {
    feed = { scope, controller: new AbortController(), rows: new Map(), ready: false, users: 0 };
    void followAccounts(feed);
  }
  feed.users++;
}
function release(scope: SessionScope): void {
  if (!feed || feed.scope !== scope) return;
  if (--feed.users > 0) return;
  feed.controller.abort();
  feed = null;
}

export interface AccountsView { rows: AccountView[]; ready: boolean }
const none: AccountsView = { rows: [], ready: false };
/** Follows the account rows of the session while a component that reads them is mounted. */
export function useAccountUsage(scope: SessionScope | null, on: boolean): AccountsView {
  const [, redraw] = useState(0);
  useEffect(() => {
    if (!scope || !on) return undefined;
    const listener = () => redraw((n) => n + 1);
    listeners.add(listener);
    acquire(scope);
    redraw((n) => n + 1);
    return () => { listeners.delete(listener); release(scope); };
  }, [scope, on]);
  if (!scope || !on || !feed || feed.scope !== scope) return none;
  return { rows: [...feed.rows.values()], ready: feed.ready };
}

// ---- periods ------------------------------------------------------------------------------
export type Period = 'day' | 'week' | 'month';
/**
 * The half-open bounds of a period in the browser's time zone. Today is the current calendar date. This
 * week starts on Monday. The last 30 days are 30 complete calendar dates up to and including today.
 */
export function periodBounds(period: Period, now: number): { from: number; until: number } {
  const d = new Date(now);
  const day = (offset: number) => new Date(d.getFullYear(), d.getMonth(), d.getDate() + offset).getTime();
  if (period === 'day') return { from: day(0), until: day(1) };
  if (period === 'month') return { from: day(-29), until: day(1) };
  const monday = -((d.getDay() + 6) % 7);
  return { from: day(monday), until: day(monday + 7) };
}

// ---- reads and actions ------------------------------------------------------------------
/** One page of a usage query. The bounds are milliseconds of the browser's clock, and the period is half-open. */
export interface UsageQuery {
  from: number; until: number; findingId?: string | undefined; groupBy: UsageDimension;
  filters: { dimension: UsageDimension; key: string }[]; pageSize: number; pageToken: string;
}
/** Reads one page of recorded usage. */
export async function readUsage(scope: SessionScope, query: UsageQuery): Promise<GetUsageResponse> {
  const request: MessageInitShape<typeof GetUsageRequestSchema> = {
    from: timestampFromMs(query.from), until: timestampFromMs(query.until), groupBy: query.groupBy,
    filters: query.filters.map((f) => ({ dimension: f.dimension, key: f.key })), pageSize: query.pageSize, pageToken: query.pageToken,
  };
  if (query.findingId !== undefined) request.findingId = query.findingId;
  try {
    return await scope.clients.usage.getUsage(request, { signal: scope.signal });
  } catch (error) {
    expireSession(scope, error);
    throw error;
  }
}

export interface FindingPage { findings: UsageFinding[]; next: string }
/** Reads one page of the open findings, or of the handled ones. */
export async function readFindings(scope: SessionScope, handled: boolean, pageToken = ''): Promise<FindingPage> {
  try {
    const reply = await scope.clients.usage.listUsageFindings({ handled, pageToken }, { signal: scope.signal });
    return { findings: reply.findings, next: reply.nextPageToken };
  } catch (error) {
    expireSession(scope, error);
    throw error;
  }
}

// An action whose outcome is open keeps its request key, so a retry of the same action replays it. A reply, a definite
// refusal or the session's end drops the key, so the next try is a new request.
const pendingKeys = new Map<string, string>();
/** Applies, dismisses or reopens a finding. Only apply takes a scope. */
export async function actOnFinding(scope: SessionScope, findingId: string, action: UsageFindingAction, where = UsageGuardrailScope.UNSPECIFIED): Promise<UsageFinding | undefined> {
  const body = { findingId, action, scope: action === UsageFindingAction.APPLY ? where : UsageGuardrailScope.UNSPECIFIED };
  const intent = JSON.stringify([findingId, body.action, body.scope]);
  const key = pendingKeys.get(intent) ?? requestKey();
  pendingKeys.set(intent, key);
  try {
    const reply = await scope.clients.usage.actOnUsageFinding(body, actionOptions(scope, key, scope.signal));
    pendingKeys.delete(intent);
    return reply.finding;
  } catch (error) {
    if (expireSession(scope, error) || !agentActionUnresolved(error)) pendingKeys.delete(intent);
    throw error;
  }
}

// ---- numbers --------------------------------------------------------------------------------
/** A count of tokens in a few characters: 950, 12K, 4.0M. */
export function formatTokens(tokens: bigint | number): string {
  const n = Number(tokens);
  if (n >= 1_000_000) return (n / 1_000_000).toFixed(1) + 'M';
  if (n >= 1_000) return Math.round(n / 1_000) + 'K';
  return String(n);
}
/** An estimate in millionths of a dollar, in whole dollars. */
export function formatUsd(micros: bigint | undefined): string {
  if (micros === undefined) return '—';
  const dollars = Number(micros) / 1_000_000;
  return dollars <= 0 ? '$0' : dollars < 1 ? '<$1' : '$' + Math.round(dollars).toLocaleString('en-US');
}
/** The whole percent of a part, or null when the whole is zero. */
export function percentOf(part: bigint, whole: bigint): number | null {
  return whole > 0n ? Math.round(Number((part * 1000n) / whole) / 10) : null;
}
