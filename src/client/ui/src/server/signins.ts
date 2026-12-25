// The sign-ins of harnesses that the server holds (stage 2, part 6, item s2-signin-web).
//
// The server keeps each secret in OpenBao and hands it to the machines itself. The website submits secrets through
// AddSignIn or ReplaceSignInSecret. No reply carries a secret back.
// The website reads the sign-ins through one watch, which a screen holds open while it shows them.
import { useEffect, useState } from 'preact/hooks';
import { sha256Hex } from '../secure-context';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { Code, ConnectError, type CallOptions } from '@connectrpc/connect';
import {
  RegistryCheckFailure, SignInAttemptState, SignInKind, SignInMachineState, SignInMethod, SignInService,
  type AddSignInRequestSchema, type HarnessSignInMethods, type PlatformFields,
  type SendSignInInputRequest, type SignIn, type SignInAttempt, type SignInMachine, type WatchSignInsResponse,
} from '@lgtm/api/signins';
import { HARNESS_ORDER } from '../data';
import { offers } from './api';
import { actionOptions, requestKey } from './agent-actions';
import { agentActionUnresolved } from './agent-copy';
import { expireSession, type SessionScope } from './sync';

export { SignInAttemptState, SignInKind, SignInMachineState, SignInMethod };
export type { PlatformFields, SignIn, SignInAttempt, SignInMachine };

/** True when the connected server holds the sign-ins of harnesses. */
export const signInsOffered = (): boolean => offers(SignInService.typeName);

/** The harnesses whose sign-ins the server holds, in website order. */
export const SIGN_IN_HARNESSES = HARNESS_ORDER.filter(id => id !== 'opencode');

/**
 * Codex shows an address and a one-time code. The other harnesses run their sign-in program in the terminal.
 */
export const machineMethod = (harness: string): SignInMethod =>
  harness === 'codex' ? SignInMethod.DEVICE_CODE : SignInMethod.TERMINAL;

/** The longest name of a sign-in, in bytes (rule 9). */
export const NAME_BYTES = 64;
/** The longest Claude Code token or key, in bytes (rules 4 and 77). */
export const TOKEN_BYTES = 4096;
export const VARIABLE_BYTES = 4096;
export const CREDENTIALS_BYTES = 32768;
/** The longest piece of input that one SendSignInInput carries, in bytes. */
export const INPUT_BYTES = 4096;
export const bytes = (text: string) => new TextEncoder().encode(text).length;

/** Why a name cannot be used, or null. A name is 1 to 64 bytes and unique within its harness. */
export function nameProblem(name: string, harness: string, list: readonly SignIn[], except?: string): 'empty' | 'long' | 'taken' | null {
  const trimmed = name.trim();
  if (!trimmed) return 'empty';
  if (bytes(trimmed) > NAME_BYTES) return 'long';
  if (list.some((x) => x.id !== except && x.harness === harness && x.name === trimmed)) return 'taken';
  return null;
}

/** A token or key is 1 to 4,096 bytes of printable ASCII without spaces. */
export const tokenShaped = (token: string): boolean => token.length > 0 && token.length <= TOKEN_BYTES && !/[^!-~]/.test(token);

/** Records from before kinds were added describe subscriptions. */
export const signInKind = (signIn: SignIn): SignInKind =>
  signIn.kind === SignInKind.UNSPECIFIED ? SignInKind.SUBSCRIPTION : signIn.kind;

// ---- what a sign-in is on each machine --------------------------------------------------------
/** The state of a sign-in on a machine. A machine without an entry has not been checked. */
export function machineEntry(signIn: SignIn, runnerId: string): SignInMachine | undefined {
  return signIn.machines.find((m) => m.runnerId === runnerId);
}
export function stateOn(signIn: SignIn, runnerId: string): SignInMachineState {
  return machineEntry(signIn, runnerId)?.state ?? SignInMachineState.NOT_CHECKED;
}
/** Session delivery and a verified chat profile are separate for registry accounts with a Studio chat adapter. */
export function registryIssue(signIn: SignIn, runnerId: string): 'auth' | 'profile' | 'check' | 'preparing' | undefined {
  if (!signIn.registryId) return;
  const entry = machineEntry(signIn, runnerId);
  if (entry?.state === SignInMachineState.REFUSED) {
    return entry.checkFailure === RegistryCheckFailure.AUTH_REQUIRED ? 'auth' : 'check';
  }
  if (entry?.state === SignInMachineState.WORKS && entry.profilePending && !entry.description?.signedIn) return 'preparing';
  if (entry?.state === SignInMachineState.WORKS && SIGN_IN_HARNESSES.includes(signIn.harness) && !entry.description?.signedIn) return 'profile';
}

export function needsRecheck(signIn: SignIn, runnerId: string): boolean {
  const issue = registryIssue(signIn, runnerId);
  return issue === 'profile' || issue === 'check';
}

export function verifiedOn(signIn: SignIn, runnerId: string): boolean {
  return stateOn(signIn, runnerId) === SignInMachineState.WORKS && !registryIssue(signIn, runnerId);
}

/** Use the current account check in preference to an older machine scan for the same registry sign-in. */
export function registryProblemOn(rows: readonly SignIn[], harness: string, runnerId: string, choiceId?: string): SignIn | undefined {
  const accounts = rows.filter((x) => x.enabled && x.harness === harness && x.registryId);
  return accounts.find((x) => registryIssue(x, runnerId) === 'preparing')
    ?? accounts.find((x) => registryIssue(x, runnerId) === 'auth')
    ?? accounts.find((x) => needsRecheck(x, runnerId))
    ?? rows.find((x) => x.id === choiceId && x.harness === harness && x.registryId && (!x.enabled || !verifiedOn(x, runnerId)));
}

/** Registry sign-ins need verification. Legacy accounts can be retried after refusal. */
export function usableOn(signIn: SignIn, runnerId: string): boolean {
  if (signIn.registryId) return verifiedOn(signIn, runnerId);
  const state = stateOn(signIn, runnerId);
  return state !== SignInMachineState.NO_SESSION && state !== SignInMachineState.SIGNED_OUT;
}
/** The sign-ins of one harness in their order. */
export function ofHarness(list: readonly SignIn[], harness: string): SignIn[] {
  return list.filter((x) => x.harness === harness).sort((a, b) => a.position - b.position || a.name.localeCompare(b.name));
}
/**
 * The preferred sign-in of a harness on a machine (rule 8): the one marked for new agents there while it is enabled and
 * usable, and otherwise the first enabled sign-in in the order that can be used there.
 */
export function preferredOn(list: readonly SignIn[], harness: string, runnerId: string): SignIn | undefined {
  const own = ofHarness(list, harness).filter((x) => x.enabled && usableOn(x, runnerId));
  // The server refuses a start with a sign-in that is known to be refused there, so one that is not goes first.
  const open = own.filter((x) => stateOn(x, runnerId) !== SignInMachineState.REFUSED);
  return open.find((x) => machineEntry(x, runnerId)?.preferred) ?? open[0] ?? own.find((x) => machineEntry(x, runnerId)?.preferred) ?? own[0];
}
/** How many sign-ins of a harness work on a machine. */
export const workingOn = (list: readonly SignIn[], harness: string, runnerId: string): number =>
  list.filter((x) => x.enabled && x.harness === harness && verifiedOn(x, runnerId)).length;

/** The time of the last check on a machine, or zero. */
export const checkedAt = (entry: SignInMachine | undefined): number => (entry?.checkedAt ? timestampMs(entry.checkedAt) : 0);

/** True while an attempt runs and may still sign the machine in. */
export const attemptOpen = (attempt: SignInAttempt | undefined): boolean =>
  attempt?.state === SignInAttemptState.STARTING || attempt?.state === SignInAttemptState.WAITING_FOR_OWNER;

// ---- the watch -----------------------------------------------------------------------------------
interface Feed { scope: SessionScope; controller: AbortController; rows: Map<string, SignIn>; ready: boolean; seen: boolean; users: number }
let feed: Feed | null = null;

export function registrySignIn(scope: SessionScope, id: string | undefined): boolean {
  return !!id && feed?.scope === scope && !!feed.rows.get(id)?.registryId;
}
export function verifiedAccountChoices(scope: SessionScope, runnerId: string) {
  if (!feed?.ready || feed.scope !== scope) return [];
  return [...feed.rows.values()].flatMap((account) => {
    const machine = machineEntry(account, runnerId);
    return account.enabled && machine?.state === SignInMachineState.WORKS && machine.description?.signedIn
      ? [{ harness: account.harness, account: account.id, preferred: machine.preferred, description: machine.description }] : [];
  });
}
const listeners = new Set<() => void>();
const emit = () => { for (const listener of listeners) listener(); };

function apply(f: Feed, frame: WatchSignInsResponse): void {
  const { change } = frame;
  if (change.case === 'all') {
    f.rows = new Map(change.value.signIns.map((row) => [row.id, row]));
    f.ready = f.seen = true;
  } else if (change.case === 'saved') {
    f.rows.set(change.value.id, change.value);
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

async function follow(f: Feed): Promise<void> {
  const signal = AbortSignal.any([f.scope.signal, f.controller.signal]);
  for (let wait = 500; !signal.aborted && f.scope.isCurrent(); wait = Math.min(wait * 2, 8000)) {
    try {
      for await (const frame of f.scope.clients.signIns.watchSignIns({}, { signal })) {
        if (signal.aborted || feed !== f) return;
        // A reconnect waits for its snapshot, so a change never lands on an old list.
        if (!f.ready && frame.change.case !== 'all') continue;
        apply(f, frame);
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
    feed = { scope, controller: new AbortController(), rows: new Map(), ready: false, seen: false, users: 0 };
    void follow(feed);
  }
  feed.users++;
}
// A page that leaves and the page that follows it release and acquire the feed in turn. The watch stays open for a
// short while after its last reader, so a change of page keeps the list instead of reopening it empty.
const LINGER_MS = 10_000;
function release(scope: SessionScope): void {
  const f = feed;
  if (!f || f.scope !== scope) return;
  if (--f.users > 0) return;
  setTimeout(() => {
    if (feed !== f || f.users > 0) return;
    f.controller.abort();
    feed = null;
  }, LINGER_MS);
}

/** `ready` follows the connection. `seen` stays while the watch reconnects, and the rows are then the last ones that it sent. */
export interface SignInsView { rows: SignIn[]; ready: boolean; seen: boolean }
const none: SignInsView = { rows: [], ready: false, seen: false };
/** Follows the sign-ins of the session while a component that reads them is mounted. */
export function useSignIns(scope: SessionScope | null): SignInsView {
  const on = !!scope && signInsOffered();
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
  return { rows: [...feed.rows.values()], ready: feed.ready, seen: feed.seen };
}

type Methods = Pick<HarnessSignInMethods, 'kinds' | 'platforms'>;
const subscriptionOnly: Methods = { kinds: [SignInKind.SUBSCRIPTION], platforms: [] };

/** Follows the available methods while a dialog needs them. Null means the snapshot offers no methods. */
export function useSignInMethods(scope: SessionScope | null, harness: string): Methods | null | undefined {
  const [methods, setMethods] = useState<Methods | null>();
  useEffect(() => {
    setMethods(undefined);
    if (!scope) return;
    const controller = new AbortController();
    const signal = AbortSignal.any([scope.signal, controller.signal]);
    void (async () => {
      for (let wait = 500; !signal.aborted && scope.isCurrent(); wait = Math.min(wait * 2, 8000)) {
        let receivedSnapshot = false;
        try {
          for await (const { change } of scope.clients.signIns.watchSignInMethods({}, { signal })) {
            if (signal.aborted || !scope.isCurrent()) return;
            if (change.case === 'all') {
              receivedSnapshot = true;
              setMethods(change.value.harnesses.find((entry) => entry.harness === harness) ?? null);
            } else if (receivedSnapshot && change.case === 'saved' && change.value.harness === harness) {
              setMethods(change.value);
            } else if (receivedSnapshot && change.case === 'removedId' && change.value === harness) {
              setMethods(null);
            }
            wait = 500;
          }
        } catch (error) {
          if (signal.aborted || expireSession(scope, error)) return;
          if (ConnectError.from(error).code === Code.Unimplemented) {
            setMethods(subscriptionOnly);
            return;
          }
        }
        await pause(signal, wait);
      }
    })();
    return () => controller.abort();
  }, [scope, harness]);
  return methods;
}

// ---- actions -------------------------------------------------------------------------------------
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
async function keyed<T>(scope: SessionScope, intent: string, run: (options: CallOptions) => Promise<T>): Promise<T> {
  const key = keys.get(intent) ?? requestKey();
  keys.set(intent, key);
  try {
    const reply = await call(scope, () => run(actionOptions(scope, key, scope.signal)));
    keys.delete(intent);
    return reply;
  } catch (e) {
    if (!agentActionUnresolved(e)) keys.delete(intent);
    throw e;
  }
}

// A secret contributes only a digest to the retry intent.
async function digest(text: string): Promise<string> {
  return sha256Hex(text);
}

export type SignInSecret = Exclude<NonNullable<MessageInitShape<typeof AddSignInRequestSchema>['secret']>, { case: undefined }>;

async function secretIntent(secret: SignInSecret | undefined): Promise<unknown> {
  if (!secret) return null;
  if (secret.case !== 'platform') return [secret.case, await digest(secret.value)];
  const { platform, variables, credentialsFile } = secret.value;
  const pairs = variables?.map(({ name, value }) => [name, value]).sort(([a], [b]) => (a ?? '').localeCompare(b ?? ''));
  return [secret.case, await digest(JSON.stringify([platform, pairs, credentialsFile && Array.from(credentialsFile)]))];
}

/** Adds a sign-in, last in the order of its harness. */
export async function addSignIn(scope: SessionScope, harness: string, name: string, secret?: SignInSecret, registryId?: string): Promise<SignIn | undefined> {
  const intent = JSON.stringify(['add', harness, name, await secretIntent(secret), registryId]);
  const reply = await keyed(scope, intent, (options) => scope.clients.signIns.addSignIn({ harness, name, secret, syncSession: !secret, registryId }, options));
  return reply.signIn;
}

/** Replaces a sign-in's secret in place. */
export async function replaceSignInSecret(scope: SessionScope, signInId: string, secret: SignInSecret): Promise<SignIn | undefined> {
  const intent = JSON.stringify(['replace', signInId, await secretIntent(secret)]);
  const reply = await keyed(scope, intent, (options) => scope.clients.signIns.replaceSignInSecret(
    { signInId, secret }, options));
  return reply.signIn;
}

/** The fields of a sign-in that the owner changes. An empty model clears it. */
export interface SignInPatch { name?: string; enabled?: boolean; position?: number }
export async function updateSignIn(scope: SessionScope, signInId: string, patch: SignInPatch): Promise<SignIn | undefined> {
  const reply = await keyed(scope, JSON.stringify(['update', signInId, patch]), (options) =>
    scope.clients.signIns.updateSignIn({ signInId, ...patch }, options));
  return reply.signIn;
}

/** Stops the agents of a sign-in and removes it. */
export async function removeSignIn(scope: SessionScope, signInId: string): Promise<void> {
  await keyed(scope, JSON.stringify(['remove', signInId]), (options) => scope.clients.signIns.removeSignIn({ signInId }, options));
}

/** Describes the harness with the sign-in on each machine, or on one of them. The outcomes arrive through the watch. */
export async function checkSignIn(scope: SessionScope, signInId: string, runnerId?: string): Promise<void> {
  await keyed(scope, JSON.stringify(['check', signInId, runnerId ?? '', Date.now()]), (options) =>
    scope.clients.signIns.checkSignIn({ signInId, ...(runnerId !== undefined && { runnerId }) }, options));
}

/** Removes the secret of a sign-in, or the session of one machine. The record stays. */
export async function signOut(scope: SessionScope, signInId: string, runnerId?: string): Promise<void> {
  await keyed(scope, JSON.stringify(['sign-out', signInId, runnerId ?? '']), (options) =>
    scope.clients.signIns.signOut({ signInId, ...(runnerId !== undefined && { runnerId }) }, options));
}

/** Marks or unmarks a sign-in as the one for new agents of its harness on a machine. */
export async function setPreferred(scope: SessionScope, signInId: string, runnerId: string, preferred: boolean): Promise<void> {
  await keyed(scope, JSON.stringify(['preferred', signInId, runnerId, preferred]), (options) =>
    scope.clients.signIns.setMachinePreferred({ signInId, runnerId, preferred }, options));
}

/** Starts a sign-in attempt on a machine: its own sign-in program in the terminal, or the sign-in of a login folder. */
export async function startMachineSignIn(
  scope: SessionScope, signInId: string, runnerId: string, method: SignInMethod, loginFolder?: string,
): Promise<SignInAttempt | undefined> {
  const intent = JSON.stringify(['attempt', signInId, runnerId, method, loginFolder ?? '', Date.now()]);
  const reply = await keyed(scope, intent, (options) => scope.clients.signIns.startMachineSignIn(
    { signInId, runnerId, method, ...(loginFolder !== undefined && { loginFolder }) }, options));
  return reply.attempt;
}

/** Ends a waiting attempt. */
export async function cancelMachineSignIn(scope: SessionScope, attemptId: string): Promise<void> {
  await keyed(scope, JSON.stringify(['cancel', attemptId]), (options) => scope.clients.signIns.cancelMachineSignIn({ attemptId }, options));
}

/**
 * Follows the masked output of an attempt until it ends or the signal aborts. A reconnect reads the output again from
 * the start, and the offsets drop what this page already showed.
 */
export async function followOutput(scope: SessionScope, attemptId: string, signal: AbortSignal, onData: (data: Uint8Array) => void, onAddress: (address: string) => void, onMethods?: (labels: string[]) => void): Promise<void> {
  let shown = 0n;
  const both = AbortSignal.any([scope.signal, signal]);
  for (let delay = 500; !both.aborted && scope.isCurrent(); delay = Math.min(8000, delay * 2)) {
    try {
      for await (const piece of scope.clients.signIns.followSignInOutput({ attemptId }, { signal: both })) {
        const end = piece.offset + BigInt(piece.data.length);
        if (end <= shown) continue;
        if (piece.authorizationUrl) onAddress(piece.authorizationUrl);
        if (piece.authMethods.length) onMethods?.(piece.authMethods);
        onData(piece.offset >= shown ? piece.data : piece.data.subarray(Number(shown - piece.offset)));
        shown = end;
        delay = 500;
      }
      return;
    } catch (error) {
      if (both.aborted || expireSession(scope, error)) return;
      if (![Code.Unavailable, Code.DeadlineExceeded, Code.Unknown].includes(ConnectError.from(error).code)) throw error;
      await pause(both, delay);
    }
  }
}

/** Sends a key, an authorization code or a viewport change in the attempt’s input order. */
export async function sendInput(scope: SessionScope, attemptId: string, sequence: number, input: Partial<Pick<SendSignInInputRequest, 'data' | 'cols' | 'rows' | 'authorizationCode' | 'registryChoice'>>): Promise<void> {
  await keyed(scope, JSON.stringify(['input', attemptId, sequence]), (options) =>
    scope.clients.signIns.sendSignInInput({ attemptId, sequence: BigInt(sequence), ...input }, options));
}
