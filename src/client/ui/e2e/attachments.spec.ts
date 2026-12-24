// Item s2-extras-W2 of stage 2, part 8: files and images in a message on the Go server. The composer uploads the
// staged files in parts when the owner sends, and then names them in SendMessage. The thread's rows show the pictures
// and the files of a message; a picture is read in parts when its row comes into view, and it opens in a tab of its
// own. The paired checks E6 and E7 run these screens against the real server.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError } from '@connectrpc/connect';
import {
  AgentRole, AgentService, AgentState, AttachmentKind, MessageDelivery, MessageOrigin, MessageUndeliveredReason, ThreadItemKind, ThreadNoteKind, type AgentSchema, type AttachmentSchema,
  type ThreadItemSchema,
} from '@lgtm/api/agents';
import { AttachmentService } from '@lgtm/api/attachments';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { expect, type Page } from '@playwright/test';
import { controlledAgentUnary, controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

type Agent = MessageInitShape<typeof AgentSchema>;
type Item = MessageInitShape<typeof ThreadItemSchema>;
type Stored = MessageInitShape<typeof AttachmentSchema>;
const exact = { exact: true };
const part = 1_048_576;
const machine = { id: 'files-machine', name: 'Files machine', state: RunnerState.ONLINE, agentLimit: 3 };
const folder = { id: 'files-folder', runnerId: machine.id, resolvedPath: '/fixture/files' };
const repository = { id: 'files-repository', name: 'Files repository', mainBranch: 'main', folders: [folder] };
const project = {
  id: 'files-project', name: 'Files project', goal: 'Read the attached files.',
  leadAgentId: 'files-lead', repositoryId: repository.id, folderId: folder.id, runnerId: machine.id,
};
const lead = {
  id: project.leadAgentId, name: 'Files lead', role: AgentRole.PROJECT_LEAD, projectId: project.id,
  runnerId: machine.id, harness: 'claude', holdsFolder: true, startedAt: timestampFromMs(Date.UTC(2026, 11, 2, 12)),
};
const idle = (threadRevision: bigint): Agent => ({ ...lead, state: AgentState.IDLE, threadRevision });
const text = (number: bigint, turn: bigint, kind: ThreadItemKind, value: string): Item =>
  ({ number, turn, threadRevision: number, kind, content: { case: 'text', value } });
const goal = text(1n, 1n, ThreadItemKind.USER, project.goal);
const answer = text(2n, 1n, ThreadItemKind.AGENT, 'The first answer of the lead.');

// A picture of one pixel, which the browser can decode.
const pixel = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==', 'base64');

interface Upload { id: string; agentId: string; name: string; size: number; declared: string; resizedFrom?: bigint | undefined; bytes: Buffer[]; received: number }

async function servePeer(pageOrigin: string) {
  const clients = controlledAgentWatch(RunnerService.method.watchRunners);
  const repositories = controlledAgentWatch(ProjectService.method.watchRepositories);
  const projects = controlledAgentWatch(ProjectService.method.watchProjects);
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const thread = controlledAgentWatch(AgentService.method.watchThread);
  const send = controlledAgentUnary(AgentService.method.sendMessage);
  const uploads: Upload[] = [];
  const creates: { requestKey: string | null; body: Omit<Upload, 'id' | 'bytes' | 'received'> }[] = [];
  const puts: { attachmentId: string; offset: bigint; length: number; requestKey: string | null }[] = [];
  const reads: { attachmentId: string; offset: bigint }[] = [];
  // The stored files that ReadAttachmentPart serves, with a small reply so that the page must join several parts.
  const stored = new Map<string, { bytes: Buffer; mediaType: string }>();
  const fault = { refusePart: false };
  const server = await serveAgentServer({
    pageOrigin,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
        services: [ProjectService.typeName, AgentService.typeName, AttachmentService.typeName],
      }));
      for (const endpoint of [clients, repositories, projects, agents, thread, send]) endpoint.register(router);
      router.rpc(AgentService.method.watchHarnessChoices, async function* () {
        yield { change: { case: 'all', value: { choices: [] } } };
      });
      router.rpc(AttachmentService.method.createAttachment, (body, context) => {
        const id = 'upload-' + (uploads.length + 1);
        const upload: Upload = {
          id, agentId: body.agentId, name: body.name, size: Number(body.size), declared: body.declaredMediaType,
          resizedFrom: body.resizedFromBytes, bytes: [], received: 0,
        };
        uploads.push(upload);
        creates.push({ requestKey: context.requestHeader.get('Lgtm-Request-Key'), body: {
          agentId: upload.agentId, name: upload.name, size: upload.size, declared: upload.declared, resizedFrom: upload.resizedFrom,
        } });
        return { attachmentId: id, partSize: part };
      });
      router.rpc(AttachmentService.method.putAttachmentPart, (body, context) => {
        puts.push({ attachmentId: body.attachmentId, offset: body.offset, length: body.data.length,
          requestKey: context.requestHeader.get('Lgtm-Request-Key') });
        const upload = uploads.find((x) => x.id === body.attachmentId);
        if (!upload) throw new ConnectError('The attachment was not found.', Code.NotFound);
        if (fault.refusePart) throw new ConnectError('The part does not match the upload.', Code.FailedPrecondition);
        if (Number(body.offset) !== upload.received) throw new ConnectError('The part does not match the upload.', Code.FailedPrecondition);
        upload.bytes.push(Buffer.from(body.data));
        upload.received += body.data.length;
        if (upload.received < upload.size) return { received: BigInt(upload.received) };
        const image = /^image\/(png|jpeg)$/.test(upload.declared);
        return { received: BigInt(upload.received), attachment: {
          id: upload.id, name: upload.name, size: BigInt(upload.size), mediaType: upload.declared,
          kind: image ? AttachmentKind.IMAGE : AttachmentKind.FILE,
          ...(upload.resizedFrom !== undefined && { resizedFromBytes: upload.resizedFrom }),
        } };
      });
      router.rpc(AttachmentService.method.readAttachmentPart, (body) => {
        reads.push({ attachmentId: body.attachmentId, offset: body.offset });
        const file = stored.get(body.attachmentId);
        if (!file) throw new ConnectError('The attachment was not found.', Code.NotFound);
        const from = Number(body.offset);
        return { data: file.bytes.subarray(from, from + 25), size: BigInt(file.bytes.length), mediaType: file.mediaType };
      });
    },
  });
  return { origin: server.origin, close: server.stop, clients, repositories, projects, agents, thread, send,
    uploads, creates, puts, reads, stored, fault };
}

type Peer = Awaited<ReturnType<typeof servePeer>>;
const filesTest = test.extend<{ peer: Peer }>({
  peer: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    const peer = await servePeer(web.origin);
    const allowed = new Set([web.origin, peer.origin]);
    await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
    try {
      await page.goto(web.origin);
      await page.evaluate((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
      await page.goto(web.origin + '/?visit=1#/p/' + project.id + '/end-result');
      await expect.poll(() => page.evaluate(() => Boolean(window.lgtm))).toBe(true);
      await use(peer);
    } finally {
      await Promise.all([peer.close(), web.stop()]);
    }
  },
});

const region = (page: Page) => page.getByRole('region', { name: lead.name, ...exact });
const toggle = (page: Page) => page.getByRole('button', { name: /^(Show|Hide) the conversation with the project lead$/i });
const sendButton = (page: Page) => region(page).getByRole('button', { name: 'Send', ...exact });
const fileInput = (page: Page) => region(page).locator('input[type=file]');

/** Seeds the records, shows the lead's column and answers its thread watch with `items`. */
async function openLead(page: Page, peer: Peer, agent: Agent, items: Item[]) {
  await expect.poll(() => [peer.clients, peer.repositories, peer.projects, peer.agents].map(({ attempts }) => attempts.length),
    { message: 'The browser opened the four workspace watches.' }).toEqual([1, 1, 1, 1]);
  peer.clients.attempts[0]!.send({ change: { case: 'all', value: { runners: [machine] } } });
  peer.repositories.attempts[0]!.send({ change: { case: 'all', value: { repositories: [repository] } } });
  peer.projects.attempts[0]!.send({ change: { case: 'all', value: { projects: [project] } } });
  peer.agents.attempts[0]!.send({ change: { case: 'all', value: { agents: [agent] } } });
  await expect(toggle(page)).toBeVisible();
  if (await toggle(page).getAttribute('aria-pressed') === 'false') await toggle(page).click();
  await expect(region(page)).toBeVisible();
  await expect.poll(() => peer.thread.calls.length, { message: 'The shown lead opened its thread watch.' }).toBe(1);
  peer.thread.attempts[0]!.send({ change: { case: 'all', value: { threadRevision: agent.threadRevision!, items } }, position: { value: 500n } });
}

/** Drops a noisy photo of 2,400 by 1,600 pixels on the message box, which the composer resizes before it is sent. */
async function dropLargePhoto(page: Page): Promise<number> {
  return region(page).locator('.composer').evaluate(async (box) => {
    const canvas = document.createElement('canvas');
    canvas.width = 2400; canvas.height = 1600;
    const g = canvas.getContext('2d')!;
    const image = g.createImageData(canvas.width, canvas.height);
    let seed = 7;
    for (let i = 0; i < image.data.length; i++) { seed = (seed * 1103515245 + 12345) & 0x7fffffff; image.data[i] = i % 4 === 3 ? 255 : seed >> 23; }
    g.putImageData(image, 0, 0);
    const blob = await new Promise<Blob>((done) => canvas.toBlob((b) => done(b!), 'image/png'));
    const transfer = new DataTransfer();
    transfer.items.add(new File([blob], 'photo.png', { type: 'image/png' }));
    box.dispatchEvent(new DragEvent('drop', { dataTransfer: transfer, bubbles: true, cancelable: true }));
    return blob.size;
  });
}

filesTest('the composer uploads the chosen files in parts when the owner sends, then names them in the message', async ({ page, peer }) => {
  await openLead(page, peer, idle(2n), [goal, answer]);
  const notes = Buffer.alloc(part + 500, 'a');
  await fileInput(page).setInputFiles([
    { name: 'notes.txt', mimeType: 'text/plain', buffer: notes },
    { name: 'dot.png', mimeType: 'image/png', buffer: pixel },
  ]);
  const original = await dropLargePhoto(page);
  await expect(region(page).getByText(/^Resized from .* to /)).toBeVisible();
  await expect(region(page).getByText('notes.txt', exact)).toBeVisible();
  expect(peer.creates, 'Nothing is uploaded before the owner sends.').toHaveLength(0);

  await expect(sendButton(page), 'A message with files may have blank text.').toBeEnabled();
  await sendButton(page).click();
  await expect.poll(() => peer.send.calls.length, { message: 'SendMessage after the uploads' }).toBe(1);

  expect(peer.creates.map((c) => c.body)).toEqual([
    { agentId: lead.id, name: 'notes.txt', size: notes.length, declared: 'text/plain', resizedFrom: undefined },
    { agentId: lead.id, name: 'dot.png', size: pixel.length, declared: 'image/png', resizedFrom: undefined },
    expect.objectContaining({ agentId: lead.id, name: 'photo.jpg', declared: 'image/jpeg', resizedFrom: BigInt(original) }),
  ]);
  expect(peer.creates[2]!.body.size, 'The resized form is uploaded.').toBeLessThan(original);
  for (const create of peer.creates) expect(create.requestKey).toMatch(/\S/);
  expect(new Set(peer.creates.map((c) => c.requestKey)).size, 'Each file has its own request key.').toBe(3);
  const notesParts = peer.puts.filter((p) => p.attachmentId === 'upload-1');
  expect(notesParts.map((p) => [p.offset, p.length]), 'A file goes in parts of at most 1 mebibyte, in order.')
    .toEqual([[0n, part], [BigInt(part), 500]]);
  expect(peer.uploads.every((u) => u.received === u.size)).toBe(true);
  expect(Buffer.concat(peer.uploads[0]!.bytes).equals(notes)).toBe(true);

  const sent = peer.send.calls[0]!;
  expect(sent.body).toMatchObject({ agentId: lead.id, text: '', attachmentIds: ['upload-1', 'upload-2', 'upload-3'] });
  expect(sent.requestKey).toMatch(/\S/);
  expect(sent.reply({ turn: 3n })).toBe(true);
  await expect(region(page).getByText('notes.txt', exact), 'The sent files leave the message box.').toHaveCount(0);
});

filesTest('a refused upload keeps the files and sends no message', async ({ page, peer }) => {
  await openLead(page, peer, idle(2n), [goal, answer]);
  await region(page).getByRole('textbox', { name: 'Message', ...exact }).fill('Read this.');
  await fileInput(page).setInputFiles([{ name: 'notes.txt', mimeType: 'text/plain', buffer: Buffer.from('notes') }]);
  peer.fault.refusePart = true;
  await sendButton(page).click();
  await expect(page.getByText('The part does not match the upload.', exact).last()).toBeVisible();
  expect(peer.send.calls).toHaveLength(0);
  await expect(region(page).getByText('notes.txt', exact)).toBeVisible();
  await expect(region(page).getByRole('textbox', { name: 'Message', ...exact })).toHaveValue('Read this.');

  peer.fault.refusePart = false;
  await sendButton(page).click();
  await expect.poll(() => peer.send.calls.length).toBe(1);
  expect(peer.send.calls[0]!.body).toMatchObject({ text: 'Read this.', attachmentIds: ['upload-2'] });
});

filesTest('the thread shows pictures and files, reads a picture when it comes into view, and opens it', async ({ page, peer }) => {
  const shot: Stored = { id: 'stored-shot', name: 'shot.png', size: BigInt(pixel.length), mediaType: 'image/png',
    kind: AttachmentKind.IMAGE, resizedFromBytes: 3_500_000n };
  const drawing: Stored = { id: 'stored-drawing', name: 'plan.svg', size: 2048n, mediaType: 'image/svg+xml', kind: AttachmentKind.FILE };
  const page1: Stored = { id: 'stored-page', name: 'a.png', size: 120n, mediaType: 'text/html', kind: AttachmentKind.FILE };
  peer.stored.set(shot.id!, { bytes: pixel, mediaType: 'image/png' });
  const message: Item = { ...text(3n, 2n, ThreadItemKind.USER, ''), attachments: [shot, drawing, page1] };
  const later = Array.from({ length: 30 }, (_, i) =>
    text(BigInt(4 + i), 2n, ThreadItemKind.AGENT, `Line ${i + 1} of a long answer that pushes the message out of view.\n`.repeat(3)));
  await openLead(page, peer, idle(33n), [goal, answer, message, ...later]);

  await expect(region(page).getByText('Line 30 of a long answer', { exact: false }).first()).toBeVisible();
  await page.waitForTimeout(300);
  expect(peer.reads, 'A picture out of view is not read.').toHaveLength(0);

  const files = region(page).locator('.att.sent');
  await files.scrollIntoViewIfNeeded();
  const picture = files.getByRole('link', { name: 'shot.png' });
  await expect(picture.locator('img')).toHaveAttribute('src', /^blob:/);
  expect(new Set(peer.reads.map((r) => r.attachmentId)), 'Only the picture is read.').toEqual(new Set([shot.id]));
  expect(peer.reads.map((r) => Number(r.offset)), 'The page reads the picture in parts.').toEqual([0, 25, 50]);
  await expect(files.getByText(/, resized from 3\.3 MB$/)).toBeVisible();

  await expect(files.getByText('plan.svg', exact)).toBeVisible();
  await expect(files.getByText('a.png', exact)).toBeVisible();
  await expect(files.getByText('2 KB', exact)).toBeVisible();
  await expect(files.locator('img'), 'Only the raster picture is drawn.').toHaveCount(1);

  const [tab] = await Promise.all([page.context().waitForEvent('page'), picture.click()]);
  expect(tab.url(), 'The picture opens in a tab of its own.').toMatch(/^blob:/);
  await tab.close();
});

filesTest('a message that did not reach the lead goes back into the message box with its files and references', async ({ page, peer }) => {
  const notes = Buffer.from('The notes that the lead has to read.');
  const shot: Stored = { id: 'lost-shot', name: 'shot.png', size: BigInt(pixel.length), mediaType: 'image/png', kind: AttachmentKind.IMAGE };
  const file: Stored = { id: 'lost-notes', name: 'notes.txt', size: BigInt(notes.length), mediaType: 'text/plain', kind: AttachmentKind.FILE };
  peer.stored.set(shot.id!, { bytes: pixel, mediaType: 'image/png' });
  peer.stored.set(file.id!, { bytes: notes, mediaType: 'text/plain' });
  const message: Item = {
    ...text(3n, 1n, ThreadItemKind.USER, 'Read these files.'), origin: MessageOrigin.OWNER, attachments: [shot, file],
    references: [{ target: { case: 'taskId', value: 'lost-task' } }],
    delivery: MessageDelivery.NOT_DELIVERED, undeliveredReason: MessageUndeliveredReason.SEND_LIMIT,
  };
  const note: Item = { number: 4n, turn: 1n, threadRevision: 4n, kind: ThreadItemKind.NOTE,
    content: { case: 'note', value: { kind: ThreadNoteKind.MESSAGE_NOT_DELIVERED } } };
  await openLead(page, peer, idle(4n), [goal, answer, message, note]);

  const row = region(page).locator('[data-message-item="3"]');
  await expect(row.getByRole('alert')).toHaveText('Not delivered. The agent’s process died each time it received this message.');
  await expect(region(page).getByText('This message did not reach the agent.'), 'The thread says it once.').toHaveCount(0);
  await row.getByRole('button', { name: 'Put back in the message box' }).click();
  await expect(region(page).getByRole('textbox', { name: 'Message', ...exact })).toHaveValue('Read these files.');
  await expect(region(page).locator('.composer').getByText('notes.txt', exact)).toBeVisible();

  await sendButton(page).click();
  await expect.poll(() => peer.send.calls.length).toBe(1);
  expect(peer.send.calls[0]!.body).toMatchObject({ text: 'Read these files.', attachmentIds: ['upload-1', 'upload-2'],
    references: [{ target: { case: 'taskId', value: 'lost-task' } }] });
  expect(peer.uploads.map((u) => [u.name, Buffer.concat(u.bytes).equals(u.name === 'shot.png' ? pixel : notes)]))
    .toEqual([['shot.png', true], ['notes.txt', true]]);
});

filesTest('a picture that stays in view retries after a failed read', async ({ page, peer }) => {
  const shot: Stored = { id: 'late-shot', name: 'late.png', size: BigInt(pixel.length), mediaType: 'image/png', kind: AttachmentKind.IMAGE };
  const message: Item = { ...text(3n, 2n, ThreadItemKind.USER, ''), attachments: [shot] };
  const later = Array.from({ length: 30 }, (_, i) =>
    text(BigInt(4 + i), 2n, ThreadItemKind.AGENT, `Answer line ${i + 1} that moves the picture out of view.\n`.repeat(3)));
  await openLead(page, peer, idle(33n), [goal, answer, message, ...later]);

  const picture = region(page).locator('.att-pic[title="late.png"]');
  const failure = page.waitForResponse((response) => response.url().endsWith('/ReadAttachmentPart') && response.status() === 404);
  await picture.scrollIntoViewIfNeeded();
  await (await failure).finished();
  await expect(picture.locator('img')).toHaveCount(0);

  await expect(picture).toBeInViewport();
  peer.stored.set(shot.id!, { bytes: pixel, mediaType: 'image/png' });
  await expect(picture.locator('img')).toHaveAttribute('src', /^blob:/);
  await expect(picture).toBeInViewport();
});
