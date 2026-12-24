import { t } from '../texts';
// The files and pictures that the owner attaches to a message of an agent on the server. Stage 2, part 8.
//
// The page uploads a file in parts of at most 1 mebibyte when the owner sends, and then names the uploaded files in
// SendMessage. A sent picture is read back in parts, joined into a blob of its stored type, and shown through an
// object address of that blob. Only the four raster types are drawn; every other file shows as a name and a size.
import { Code, ConnectError, createClient, type CallOptions, type Client } from '@connectrpc/connect';
import { createConnectTransport } from '@connectrpc/connect-web';
import { AttachmentKind, type Attachment as AttachmentRecord } from '@lgtm/api/agents';
import { AttachmentService } from '@lgtm/api/attachments';
import { toast } from '../actions';
import { actionOptions, requestKey } from './agent-actions';
import { agentActionFailure, agentActionUnresolved } from './agent-copy';
import { offers } from './api';
import { expireSession, type SessionScope } from './sync';

/** The largest part that the page sends or that the server returns. */
export const ATTACHMENT_PART = 1_048_576;
/** One message names at most this many files. */
export const MESSAGE_FILES = 10;
/** The four raster types that the page draws as pictures. */
const RASTER = new Set(['image/png', 'image/jpeg', 'image/gif', 'image/webp']);
const attemptTimeout = 30_000;
// A part whose outcome is open is sent again at the same offset; the server answers a repeated part with the same reply.
const partAttempts = 3;

/** True when the server offers the upload of files. */
export const attachmentsOffered = (): boolean => offers(AttachmentService.typeName);

// The contract's sentences of the attachment calls, by their codes. Any other failure takes the agent actions' words.
const attachmentRefusals: Partial<Record<Code, readonly string[]>> = {
  [Code.NotFound]: ['The attachment was not found.'],
  [Code.InvalidArgument]: ['The request body is invalid.'],
  [Code.ResourceExhausted]: ['The message holds too many files.'],
  [Code.FailedPrecondition]: ['The part does not match the upload.', 'An attachment is not ready to send.'],
};

/** The sentence of a failed attachment call, or of a SendMessage that names attachments. */
export function attachmentFailure(error: unknown): string {
  if (error instanceof ConnectError) {
    const { code, rawMessage } = error;
    if (attachmentRefusals[code]?.includes(rawMessage)) return rawMessage;
    if (code === Code.InvalidArgument && / is larger than 100 MB$/.test(rawMessage)) return rawMessage;
  }
  return agentActionFailure(error);
}

// The upload calls go through a client of their own, beside the clients of api.ts, on the same address and cookies.
const clientsBySession = new WeakMap<SessionScope, Client<typeof AttachmentService>>();
function attachmentClient(scope: SessionScope): Client<typeof AttachmentService> | undefined {
  let client = clientsBySession.get(scope);
  if (!client) {
    const transport = createConnectTransport({ baseUrl: scope.url, fetch: (input, init) => fetch(input, { ...init, credentials: 'include' }) });
    client = createClient(AttachmentService, transport);
    clientsBySession.set(scope, client);
  }
  return client;
}

const callOptions = (scope: SessionScope): CallOptions => ({ signal: scope.signal, timeoutMs: attemptTimeout });

/** One file as the owner chose it: the resized copy or the original. */
export interface AttachmentUpload {
  blob: Blob;
  name: string;
  /** The type that the browser reported, kept by the server for nothing but a diagnostic. */
  declaredType: string;
  /** The size of the original when the page resized a photo. */
  resizedFrom?: number | undefined;
}

async function retried<T>(call: () => Promise<T>): Promise<T> {
  for (let attempt = 1; ; attempt++) {
    try {
      return await call();
    } catch (error) {
      if (attempt >= partAttempts || !agentActionUnresolved(error)) throw error;
    }
  }
}

/** Uploads one file in parts and returns its attachment's identifier once every byte has arrived. */
async function uploadOne(scope: SessionScope, client: Client<typeof AttachmentService>, agentId: string, file: AttachmentUpload): Promise<string> {
  const key = requestKey();
  const body = {
    agentId, name: file.name, size: BigInt(file.blob.size), declaredMediaType: file.declaredType,
    ...(file.resizedFrom !== undefined && { resizedFromBytes: BigInt(file.resizedFrom) }),
  };
  // CreateAttachment keeps its key, so an attempt whose reply was lost returns the same attachment.
  const created = await retried(() => client.createAttachment(body, { ...actionOptions(scope, key, scope.signal), timeoutMs: attemptTimeout }));
  const size = Math.max(1, Math.min(ATTACHMENT_PART, created.partSize || ATTACHMENT_PART));
  let complete: AttachmentRecord | undefined;
  for (let offset = 0; offset < file.blob.size; offset += size) {
    const data = new Uint8Array(await file.blob.slice(offset, offset + size).arrayBuffer());
    const reply = await retried(() => client.putAttachmentPart({ attachmentId: created.attachmentId, offset: BigInt(offset), data }, callOptions(scope)));
    complete = reply.attachment;
  }
  if (!complete) throw new ConnectError(t('server.attachments.upload.part_mismatch'), Code.FailedPrecondition);
  return created.attachmentId;
}

/**
 * Uploads the files of one message in order. It returns their identifiers, or undefined after a failure, which it
 * shows. A file that `done` already holds is not uploaded again, so a second Send after a failure uploads only the rest.
 */
export async function uploadAttachments(
  scope: SessionScope, agentId: string, files: readonly AttachmentUpload[], done: (string | undefined)[] = [],
): Promise<string[] | undefined> {
  const client = attachmentClient(scope);
  const isCurrent = () => scope.isCurrent() && !scope.signal.aborted;
  if (!client || !isCurrent()) return undefined;
  try {
    for (let i = 0; i < files.length; i++) done[i] ??= await uploadOne(scope, client, agentId, files[i]!);
    return isCurrent() ? done.slice(0, files.length) as string[] : undefined;
  } catch (error) {
    if (!isCurrent() || expireSession(scope, error)) return undefined;
    toast(attachmentFailure(error), 'error');
    return undefined;
  }
}

/** True when the page draws the attachment as a picture: an image of one of the four raster types. */
export const drawnAsPicture = (record: Pick<AttachmentRecord, 'kind' | 'mediaType'>): boolean =>
  record.kind === AttachmentKind.IMAGE && RASTER.has(record.mediaType);

// The object addresses of the pictures read in one session. They are released when the session ends.
const picturesBySession = new WeakMap<SessionScope, Map<string, Promise<string>>>();

async function readAll(scope: SessionScope, client: Client<typeof AttachmentService>, attachmentId: string): Promise<Blob> {
  const parts: BlobPart[] = [];
  let offset = 0n;
  let type = '';
  for (;;) {
    const reply = await retried(() => client.readAttachmentPart({ attachmentId, offset }, callOptions(scope)));
    type = reply.mediaType;
    if (reply.data.length) parts.push(new Uint8Array(reply.data));
    offset += BigInt(reply.data.length);
    if (offset >= reply.size) break;
    if (!reply.data.length) throw new ConnectError(t('server.attachments.labels.the_read_of_the_attachment_stopped_early'), Code.DataLoss);
  }
  // The blob takes the stored type only when it is one of the four raster types, so no other type reaches a tab.
  return new Blob(parts, { type: RASTER.has(type) ? type : 'application/octet-stream' });
}

/** Reads the files of a sent message again, so that a new message can carry them. It shows a failure and returns nothing. */
export async function readFiles(scope: SessionScope, records: readonly AttachmentRecord[]): Promise<File[]> {
  const client = attachmentClient(scope);
  if (!client) return [];
  try {
    return await Promise.all(records.map(async (x) => {
      const blob = await readAll(scope, client, x.id);
      return new File([blob], x.name, { type: blob.type });
    }));
  } catch (error) {
    if (!scope.signal.aborted && !expireSession(scope, error)) toast(attachmentFailure(error), 'error');
    return [];
  }
}

/** Reads a sent picture in parts once per session, and returns the object address of its blob. */
export function readPicture(scope: SessionScope, attachmentId: string): Promise<string> {
  const client = attachmentClient(scope);
  if (!client) return Promise.reject(new Error(t('server.attachments.labels.the_website_has_no_server_for_attachments')));
  let pictures = picturesBySession.get(scope);
  if (!pictures) {
    const cache = pictures = new Map();
    picturesBySession.set(scope, cache);
    scope.signal.addEventListener('abort', () => {
      for (const url of cache.values()) void url.then(URL.revokeObjectURL, () => {});
      cache.clear();
    }, { once: true });
  }
  let read = pictures.get(attachmentId);
  if (!read) {
    const cache = pictures;
    read = readAll(scope, client, attachmentId).then((blob) => URL.createObjectURL(blob));
    cache.set(attachmentId, read);
    // A failed read is forgotten, so the row reads again when it comes into view next time.
    read.catch(() => { if (cache.get(attachmentId) === read) cache.delete(attachmentId); });
  }
  return read;
}
