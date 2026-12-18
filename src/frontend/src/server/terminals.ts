// The terminals on the Go server (sprint C of docs/specs/2026-12-02-rest-of-the-website-design.md).
//
// The server lists every terminal through one watch for the session. A page attaches to a terminal with the offset of
// the output it already has, and the server sends the output from there. One attachment holds the input of an owner shell. Every attached page can write to an agent terminal. Input travels
// in short calls of at most 4,096 bytes, gathered for at most 10 milliseconds, each with the next sequence number of
// its attachment. A broken attachment is opened again with the offset the page reached, so a reload, a restart of the
// server or a short break of the network returns to the same shell.
//
// No byte of a terminal is kept here beyond what the page draws: the output goes to the terminal's sink and nowhere
// else.
import type { MessageInitShape } from '@bufbuild/protobuf';
import { Code, ConnectError, type CallOptions } from '@connectrpc/connect';
import type { CheckoutRef } from '@lgtm/api/checkouts';
import {
  TerminalService, TerminalState, type OwnerShellContext, type Terminal, type TerminalPlace, type TerminalPlaceSchema, type WatchTerminalsResponse,
} from '@lgtm/api/terminals';
import { notify, update } from '../lib';
import { t } from '../texts';
import { offers } from './api';
import { actionOptions, requestKey } from './agent-actions';
import { captureSession, expireSession, followWatch, reason, type SessionScope, type WatchFeed } from './sync';

export { TerminalState };
export type { Terminal };

/** True when the server answers terminals. */
export const terminalsOffered = (): boolean => offers(TerminalService.typeName);

// ---- the limits of the contract --------------------------------------------------------------
/** The most bytes of one input call. */
export const INPUT_LIMIT = 4096;
/** How long keys are gathered before they are sent, in milliseconds. */
export const GATHER_MS = 10;
/** The sizes a terminal may have. */
export const SIZE = { cols: [10, 500], rows: [5, 300] } as const;
/** A name has 1 to 64 bytes. */
export const NAME_LIMIT = 64;

const clamp = (n: number, [low, high]: readonly [number, number]) => Math.min(high, Math.max(low, Math.round(n)));
/** A size that the server accepts. */
export const fitSize = (cols: number, rows: number): { cols: number; rows: number } => ({ cols: clamp(cols, SIZE.cols), rows: clamp(rows, SIZE.rows) });

// ---- where a terminal opens ------------------------------------------------------------------
/** The owner of a terminal: a project, a repository or a machine, and the checkout in which the shell starts. */
export type Place =
  | { projectId: string; checkout?: CheckoutRef | undefined }
  | { repositoryId: string; checkout?: CheckoutRef | undefined }
  | { clientId: string };

/** The key of the owner of a place, without its checkout. A project's terminals share it, whatever their checkout. */
export const placeKey = (place: Place): string =>
  'projectId' in place ? 'p:' + place.projectId : 'repositoryId' in place ? 'r:' + place.repositoryId : 'c:' + place.clientId;

/** The key of the owner of a terminal. */
export function terminalPlaceKey(place: TerminalPlace | undefined): string {
  const owner = place?.place;
  if (owner?.case === 'projectId') return 'p:' + owner.value;
  if (owner?.case === 'repositoryId') return 'r:' + owner.value;
  if (owner?.case === 'clientId') return 'c:' + owner.value;
  return '';
}

function placeMessage(place: Place): MessageInitShape<typeof TerminalPlaceSchema> {
  if ('clientId' in place) return { place: { case: 'clientId', value: place.clientId } };
  const owner = 'projectId' in place ? { case: 'projectId' as const, value: place.projectId } : { case: 'repositoryId' as const, value: place.repositoryId };
  return { place: owner, ...(place.checkout && { checkout: place.checkout }) };
}

// ---- the session -----------------------------------------------------------------------------
interface Held {
  scope: SessionScope;
  feed: WatchFeed;
  terminals: Map<string, Terminal>;
  loaded: boolean;
}
let held: Held | undefined;
// A changing call keeps its request key while its outcome is unknown, so a second click sends the same request.
const keys = new Map<string, string>();

function current(): Held | undefined {
  const scope = captureSession();
  if (!scope) return undefined;
  if (held?.scope === scope) return held;
  held?.feed.controller.abort();
  for (const attachment of attachments.values()) attachment.stop();
  attachments.clear();
  keys.clear();
  held = { scope, feed: { controller: new AbortController() }, terminals: new Map(), loaded: false };
  const mine = held;
  void followWatch(scope, mine.feed, (signal) => scope.clients.terminals.watchTerminals({}, { signal }), (_s, frame: WatchTerminalsResponse) => {
    const { change } = frame;
    if (change.case === 'all') {
      mine.terminals = new Map(change.value.terminals.map((x) => [x.id, x]));
      mine.loaded = true;
    } else if (change.case === 'saved') mine.terminals.set(change.value.id, change.value);
    else if (change.case === 'removedId') mine.terminals.delete(change.value);
  });
  return mine;
}

/** Every terminal the server listed, or undefined before the watch sent them. Reading starts the watch. */
export function terminalList(): Terminal[] | undefined {
  const mine = current();
  return mine?.loaded ? [...mine.terminals.values()] : undefined;
}

/** The terminals of one owner, oldest first. */
export function terminalsOf(place: Place): Terminal[] | undefined {
  const key = placeKey(place);
  return terminalList()?.filter((x) => terminalPlaceKey(x.place) === key).sort((a, b) => Number(a.openedAt?.seconds ?? 0n) - Number(b.openedAt?.seconds ?? 0n));
}

/** The next free default name, "Terminal {n}", among the given terminals. */
export function nextName(list: Terminal[]): string {
  const taken = new Set(list.map((x) => x.name));
  for (let n = 1; ; n++) { const name = t('terminals.default_name', { n }); if (!taken.has(name)) return name; }
}

const unanswered = (error: unknown) => !(error instanceof ConnectError) || error.code === Code.DeadlineExceeded || error.code === Code.Unavailable
  || (error.code === Code.Unknown && error.cause instanceof TypeError);

async function change<T>(intent: string, call: (scope: SessionScope, options: CallOptions) => Promise<T>): Promise<T> {
  const scope = captureSession();
  if (!scope) throw new ConnectError(t('server.sync.reason.the_server_did_not_answer'), Code.Unauthenticated);
  const key = keys.get(intent) ?? requestKey();
  keys.set(intent, key);
  try {
    const reply = await call(scope, actionOptions(scope, key, scope.signal));
    keys.delete(intent);
    return reply;
  } catch (error) {
    expireSession(scope, error);
    if (!unanswered(error)) keys.delete(intent);
    throw error;
  }
}

/** The sentence of a failed call. */
export const failure = (error: unknown): string => reason(error);

/** Opens a terminal. The server answers with its record, and the watch lists it. */
export async function openTerminal(place: Place, name: string, cols: number, rows: number): Promise<Terminal | undefined> {
  const size = fitSize(cols, rows);
  const checkout = 'clientId' in place ? '' : place.checkout?.place.case ? place.checkout.place.case + ':' + place.checkout.place.value : '';
  const reply = await change(`open:${placeKey(place)}:${checkout}:${name}`,
    (scope, options) => scope.clients.terminals.openTerminal({ place: placeMessage(place), name, ...size }, options));
  const made = reply.terminal;
  if (made && held) { held.terminals.set(made.id, made); notify(); }
  return made;
}

/** Renames a terminal. */
export async function renameTerminal(terminalId: string, name: string): Promise<void> {
  const reply = await change(`rename:${terminalId}:${name}`, (scope, options) => scope.clients.terminals.renameTerminal({ terminalId, name }, options));
  if (reply.terminal && held) { held.terminals.set(reply.terminal.id, reply.terminal); notify(); }
}

/** Closes a terminal. Its shell ends. */
export async function closeTerminal(terminalId: string): Promise<void> {
  await change('close:' + terminalId, (scope, options) => scope.clients.terminals.closeTerminal({ terminalId }, options));
}

// ---- attachments -----------------------------------------------------------------------------
/** What the page knows of its attachment to one terminal. */
export interface Attachment {
  inputStarted?: boolean;
  readonly terminalId: string;
  /** The identifier the server gave the attachment, empty while it is being made. */
  attachId: string;
  /** True when this page holds the input. */
  holdsInput: boolean;
  /** attaching, attached, reconnecting, or ended once the shell ended or the server refused the terminal. */
  state: 'attaching' | 'attached' | 'reconnecting' | 'ended';
  /** The offset of the next output byte the page needs. */
  offset: bigint;
  /** The last context reported by the keeper on this attachment. */
  ownerShellContext?: OwnerShellContext | undefined;
  /** The shell's exit code once it ended, when known. */
  exitCode?: number | undefined;
  /** Why the terminal cannot be used, such as a refusal of the server. */
  error: string;
  /** True while this attachment may send input. */
  acceptsInput(): boolean;
  /** Sends input, gathered for 10 milliseconds. */
  write(data: string | Uint8Array): void;
  pasteImage(file: File): Promise<void>;
  /** Reports the size of an agent terminal page or an owner shell holder. */
  resize(cols: number, rows: number): void;
  /** Moves the input to this page. */
  takeOver(): Promise<void>;
  /** Leaves the terminal. The shell keeps running. */
  stop(): void;
}

/** Where the output of an attachment goes. */
export interface Sink {
  /** A piece of output, in order. */
  output(data: Uint8Array): void;
  /** Output between the page's offset and the next piece was no longer kept. */
  lost(nextOffset: bigint): void;
}

const attachments = new Map<string, Attachment>();
const encoder = new TextEncoder();

/** The attachment of a terminal while the page is attached to it. */
export const attachmentOf = (terminalId: string): Attachment | undefined => attachments.get(terminalId);

/** Splits bytes into parts of at most `limit` bytes without cutting a character of UTF-8. */
export function chunks(bytes: Uint8Array, limit = INPUT_LIMIT): Uint8Array[] {
  const parts: Uint8Array[] = [];
  let start = 0;
  while (start < bytes.length) {
    let end = Math.min(bytes.length, start + limit);
    // A continuation byte is 10xxxxxx. A part never ends before one, unless one character is longer than the limit.
    if (end < bytes.length) { let back = end; while (back > start && (bytes[back]! & 0xc0) === 0x80) back--; if (back > start) end = back; }
    parts.push(bytes.subarray(start, end));
    start = end;
  }
  return parts;
}

/**
 * Attaches to a terminal from `offset`, and follows it until `stop`. A broken stream is opened again with the offset the
 * page reached. The attachment that ends is kept, so the page can still say why.
 */
export function attach(terminalId: string, offset: bigint, sink: Sink): Attachment {
  const existing = attachments.get(terminalId);
  if (existing) existing.stop();
  const scope = captureSession();
  const controller = new AbortController();
  let stream = new AbortController();
  let inputWarning = '';
  let sequence = 0n;
  let gathered: Uint8Array[] = [];
  let timer: ReturnType<typeof setTimeout> | undefined;
  let sending: Promise<void> = Promise.resolve();
  let size: { cols: number; rows: number } | undefined;
  let sentSize = '';

  const currentTerminal = () => scope?.isCurrent() && held?.scope === scope ? held.terminals.get(terminalId) : undefined;

  const sendSize = () => {
    if (!scope || !size || !me.acceptsInput() || !me.attachId) return;
    const key = `${me.attachId}:${size.cols}x${size.rows}`;
    if (key === sentSize) return;
    sentSize = key;
    const request = { terminalId, attachId: me.attachId, ...size };
    scope.clients.terminals.resizeTerminal(request, { signal: AbortSignal.any([scope.signal, controller.signal]) }).catch((error: unknown) => {
      if (!expireSession(scope, error)) sentSize = '';
    });
  };
  // Keys and pasted image paths share one ordered queue. Only a confirmed
  // write advances it. After an ambiguous failure even Enter may have arrived,
  // so discard the rest of that attachment's input and never retry the bytes.
  const sendInput = async (attachId: string, data: Uint8Array) => {
    if (!scope || me.attachId !== attachId || !me.acceptsInput()) return;
    const number = sequence + 1n;
    const signal = AbortSignal.any([scope.signal, controller.signal, stream.signal]);
    try {
      await scope.clients.terminals.writeTerminal({ terminalId, attachId, sequence: number, data }, { signal, timeoutMs: 15000 });
      if (signal.aborted || me.attachId !== attachId) return;
      sequence = number;
      inputWarning = '';
      if (me.error) { me.error = ''; notify(); }
    } catch (error) {
      if (signal.aborted || me.attachId !== attachId || expireSession(scope, error)) return;
      if (error instanceof ConnectError && error.code === Code.FailedPrecondition) {
        // Losing input to another page must never trigger an automatic takeover.
        if (currentTerminal()?.agentId) me.error = failure(error);
        else { me.holdsInput = false; me.error = ''; gathered = []; }
      } else {
        inputWarning = t('terminal.terminal_tab.check_input');
        me.error = inputWarning;
        me.state = 'reconnecting';
        me.holdsInput = false;
        me.attachId = '';
        gathered = [];
        clearTimeout(timer);
        timer = undefined;
        stream.abort();
      }
      notify();
    }
  };
  const flush = () => {
    timer = undefined;
    if (!gathered.length || !scope) return;
    const total = gathered.reduce((n, x) => n + x.length, 0);
    const bytes = new Uint8Array(total);
    let at = 0;
    for (const x of gathered) { bytes.set(x, at); at += x.length; }
    gathered = [];
    const attachId = me.attachId;
    for (const part of chunks(bytes)) {
      sending = sending.then(() => sendInput(attachId, part));
    }
  };

  const me: Attachment = {
    terminalId, attachId: '', holdsInput: false, state: 'attaching', offset, error: '',
    acceptsInput() {
      const terminal = currentTerminal();
      return !controller.signal.aborted && terminal?.state === TerminalState.OPEN && me.state === 'attached' && (!!terminal.agentId || me.holdsInput);
    },
    pasteImage(file) {
      if (!scope || !me.acceptsInput() || currentTerminal()?.place?.place.case !== 'clientId') return Promise.resolve();
      me.inputStarted = true;
      clearTimeout(timer);
      flush();
      const attachId = me.attachId;
      const current = () => me.attachId === attachId && me.acceptsInput();
      // Put the path between the keys typed before and after the paste, even on a slow link.
      sending = sending.then(async () => {
        if (!current()) return;
        if (!['image/png', 'image/jpeg'].includes(file.type) || !file.size || file.size > 8 << 20) {
          me.error = t('super.image_size'); notify(); return;
        }
        const signal = AbortSignal.any([scope.signal, controller.signal]);
        try {
          const image = new Uint8Array(await file.arrayBuffer());
          if (!current()) return;
          const { path } = await scope.clients.terminals.uploadTerminalImage({ terminalId, attachId, image }, { signal });
          if (!current()) return;
          // Never feed shell syntax, control characters or a submit key from the remote response to a terminal.
          if (!/^(?:[A-Za-z]:)?\/[A-Za-z0-9_. /-]+\/lgtm-term-[a-zA-Z0-9_-]+\/clipboard-[0-9a-f]{32}\.(?:png|jpeg)$/.test(path.replaceAll('\\', '/')) ||
              path.length > 2048 || path.includes('..')) {
            me.error = t('super.image_failed'); notify(); return;
          }
          const data = encoder.encode(path.includes(' ') ? '"' + path + '" ' : path + ' ');
          await sendInput(attachId, data);
        } catch (error) {
          if (!expireSession(scope, error) && current()) { me.error = failure(error); notify(); }
        }
      });
      return sending;
    },
    write(data) {
      if (!me.acceptsInput()) return;
      const bytes = typeof data === 'string' ? encoder.encode(data) : data;
      if (!bytes.length) return;
      me.inputStarted = true;
      gathered.push(bytes);
      timer ??= setTimeout(flush, GATHER_MS);
    },
    resize(cols, rows) {
      size = fitSize(cols, rows);
      sendSize();
    },
    async takeOver() {
      const terminal = currentTerminal();
      if (!scope || !terminal || terminal.agentId || !me.attachId || me.state !== 'attached') return;
      try {
        await scope.clients.terminals.takeOverTerminal({ terminalId, attachId: me.attachId }, { signal: AbortSignal.any([scope.signal, controller.signal]) });
        if (controller.signal.aborted) return;
        me.holdsInput = true; me.error = ''; sentSize = '';
        sendSize();
      } catch (error) {
        if (!expireSession(scope, error)) me.error = failure(error);
      }
      notify();
    },
    stop() {
      controller.abort();
      if (timer) clearTimeout(timer);
      if (attachments.get(terminalId) === me) attachments.delete(terminalId);
    },
  };
  attachments.set(terminalId, me);
  if (!scope) { me.state = 'ended'; me.error = t('server.sync.reason.the_server_did_not_answer'); return me; }

  void (async () => {
    const signal = AbortSignal.any([scope.signal, controller.signal]);
    for (let wait = 500; !signal.aborted && scope.isCurrent(); wait = Math.min(wait * 2, 8000)) {
      stream = new AbortController();
      const streamSignal = AbortSignal.any([signal, stream.signal]);
      try {
        for await (const frame of scope.clients.terminals.attachTerminal({ terminalId, offset: me.offset }, { signal: streamSignal })) {
          if (signal.aborted) return;
          if (streamSignal.aborted) break;
          const { change } = frame;
          if (change.case === 'attached') {
            // A new attachment counts its input from 1 again.
            me.attachId = change.value.attachId; me.holdsInput = change.value.holdsInput; me.state = 'attached'; me.error = inputWarning;
            me.ownerShellContext = change.value.ownerShellContext;
            gathered = [];
            sequence = 0n; sentSize = ''; wait = 500;
            if (change.value.oldestOffset > me.offset) { me.offset = change.value.oldestOffset; sink.lost(me.offset); }
            sendSize();
          } else if (change.case === 'output') {
            const { offset: at, data } = change.value;
            const end = at + BigInt(data.length);
            if (end <= me.offset) continue;
            if (at > me.offset) sink.lost(at);
            sink.output(at < me.offset ? data.subarray(Number(me.offset - at)) : data);
            me.offset = end;
          } else if (change.case === 'holdsInput') {
            me.holdsInput = change.value; sentSize = '';
            if (me.holdsInput) sendSize();
          } else if (change.case === 'ownerShellContext') {
            me.ownerShellContext = change.value;
          } else if (change.case === 'end') {
            me.state = 'ended'; me.holdsInput = false; me.exitCode = change.value.exitCode;
            notify();
            return;
          }
          notify();
        }
      } catch (error) {
        if (signal.aborted || expireSession(scope, error)) return;
        // A terminal that the server no longer holds, or that it refuses, has ended for this page.
        if (!stream.signal.aborted && error instanceof ConnectError && (error.code === Code.NotFound || error.code === Code.FailedPrecondition || error.code === Code.PermissionDenied)) {
          me.state = 'ended'; me.holdsInput = false; me.error = failure(error);
          notify();
          return;
        }
      }
      stream.abort();
      if (signal.aborted) return;
      me.state = 'reconnecting'; me.holdsInput = false;
      notify();
      await new Promise<void>((done) => {
        const go = setTimeout(done, wait);
        signal.addEventListener('abort', () => { clearTimeout(go); done(); }, { once: true });
      });
    }
  })();
  return me;
}

// ---- "Paste in terminal" ---------------------------------------------------------------------
/** A command that waits for the terminal of its project. */
const pastes = new Map<string, string>();

/** The text a command block puts at the prompt: its lines, trimmed and joined, without a line break. */
export const pastedText = (command: string): string => command.trim().split('\n').map((line) => line.trim()).filter(Boolean).join(' && ');

/** Keeps a command for the terminal of a project. The panel of the project writes it when a terminal holds the input. */
export function queuePaste(projectId: string, command: string): void {
  pastes.set('p:' + projectId, pastedText(command));
  update(() => {});
}

/** Takes the command that waits for a place, if any. */
export function takePaste(place: Place): string | undefined {
  const key = placeKey(place);
  const text = pastes.get(key);
  pastes.delete(key);
  return text;
}

/** True when a command waits for a place. */
export const pasteWaiting = (place: Place): boolean => pastes.has(placeKey(place));
