import { Code, ConnectError } from '@connectrpc/connect';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { RunnerInvitationState, RunnerService, RunnerState } from '@lgtm/api/runners';
import { expect, type Page } from '@playwright/test';
import { type StudioServer, openStudio, studioTest } from './support/studio/server';
import { workspace } from './support/studio/workspace';

const { method } = RunnerService;
const OPEN = RunnerInvitationState.OPEN, CANCELED = RunnerInvitationState.CANCELED;
const key = new Uint8Array(32).fill(7), otherKey = new Uint8Array(32).fill(8);
const exact = { exact: true };

interface Invitation { id: string; hostName: string; hostKey: Uint8Array; state: RunnerInvitationState }
type Requests = StudioServer & { invitations: Invitation[]; asked: number };
/** A server that keeps the requests as the real one does: one per computer, and a canceled one stays canceled. */
function withRequests(): Requests {
  const server = Object.assign(workspace(), { invitations: [] as Invitation[], asked: 0 });
  const reply = (one: Invitation) => ({ ...one, requestedAt: timestampFromMs(1) });
  server.answer(method.listRunnerInvitations, () => ({ invitations: server.invitations.map(reply) }));
  server.answer(method.requestRunnerInvitation, (request) => {
    server.asked++;
    const found = server.invitations.find((one) => one.hostName === request.hostName);
    if (found && !(found.state === CANCELED && request.again)) return { invitation: reply(found) };
    const made = { id: 'request-' + server.asked, hostName: request.hostName, hostKey: request.hostKey, state: OPEN };
    server.invitations = [...server.invitations.filter((one) => one !== found), made];
    return { invitation: reply(made) };
  });
  server.answer(method.cancelRunnerInvitation, ({ id }) => {
    server.invitations = server.invitations.map((one) => one.id === id ? { ...one, state: CANCELED } : one);
    return {};
  });
  server.answer(method.approveRunnerInvitation, () => ({ token: 'lgtm1_fixture', address: 'http://192.0.2.1:8791' }));
  return server;
}
const studio = studioTest(withRequests);

/** Shows the page as the desktop's window of a server: it calls its own address, which reaches the test server. */
async function asDesktop(page: Page, address: string, replies: { enroll?: { error?: string } } = {}) {
  const enrolled: unknown[] = [];
  await page.exposeFunction('desktopCommand', (action: string, value: unknown) => {
    if (action === 'enroll') { enrolled.push(value); return replies.enroll ?? {}; }
    if (action === 'computer') return { hostName: 'workshop.example', hostKey: Buffer.from(key).toString('base64'), ...(enrolled.length && !replies.enroll && { runnerId: 'machine-1', running: true }) };
    return {};
  });
  await page.addInitScript((address) => {
    const send = window.fetch.bind(window);
    window.fetch = (input, init) => {
      const url = new URL(input instanceof Request ? input.url : String(input), location.href);
      return url.pathname.startsWith('/lgtm.v1.') ? send(address + url.pathname + url.search, init) : send(input, init);
    };
    Object.assign(window, { studioDesktop: { site: 'server', listen: () => () => {},
      command: (action: string, value: unknown) => Reflect.get(window, 'desktopCommand')(action, value) } });
  }, address);
  return { enrolled, replies };
}
const section = (page: Page) => page.getByRole('region', { name: 'Computers', ...exact });

studio('after the sign-in, one Approve adds this computer', async ({ page, studio: site }) => {
  const server = site.server as Requests;
  const { enrolled } = await asDesktop(page, site.address);
  await openStudio(page, site, '/machines');
  const dialog = page.getByRole('dialog', { name: 'Add this computer' });
  await expect(dialog.getByLabel('Name', exact)).toHaveValue('Workshop');
  server.answer(method.approveRunnerInvitation, (request) => {
    expect(request).toMatchObject({ id: 'request-1', name: 'Workshop', runsAgents: true, runsTests: true });
    server.invitations = [];
    server.save(method.watchRunners, { id: 'machine-1', name: 'Workshop', state: RunnerState.ONLINE });
    return { token: 'lgtm1_fixture', address: 'http://192.0.2.1:8791' };
  });
  await dialog.getByRole('button', { name: 'Approve', ...exact }).click();
  await expect(dialog).toHaveCount(0);
  expect(enrolled).toEqual([{ token: 'lgtm1_fixture', address: 'http://192.0.2.1:8791' }]);
  // The reply holds a secret, so the server must not keep it for a repeated call.
  expect(server.callsOf(method.approveRunnerInvitation).map((call) => call.key)).toEqual([null]);
  await expect(page.getByRole('row', { name: /Workshop/ })).toContainText('This computer');
  await expect(section(page)).toHaveCount(0);
});

studio('a canceled request stays canceled after a reload until the owner asks again', async ({ page, studio: site }) => {
  const server = site.server as Requests;
  await asDesktop(page, site.address);
  await openStudio(page, site, '/machines');
  const dialog = page.getByRole('dialog', { name: 'Add this computer' });
  await dialog.getByRole('button', { name: 'Cancel request' }).click();
  await expect(dialog).toHaveCount(0);
  await expect(section(page)).toContainText('Canceled');
  await page.reload();
  await expect(section(page)).toContainText('Canceled');
  await expect.poll(() => server.asked).toBe(2);
  await expect(dialog).toHaveCount(0);
  await section(page).getByRole('button', { name: 'Request again' }).click();
  await expect(section(page).getByRole('button', { name: 'Approve', ...exact })).toBeEnabled();
  expect(server.invitations).toMatchObject([{ id: 'request-3', state: OPEN }]);
});

studio('a computer that could not join keeps its request and says why', async ({ page, studio: site }) => {
  const { enrolled, replies } = await asDesktop(page, site.address, { enroll: { error: 'Studio could not enroll this runner.' } });
  await openStudio(page, site, '/machines');
  const dialog = page.getByRole('dialog', { name: 'Add this computer' });
  await dialog.getByRole('button', { name: 'Approve', ...exact }).click();
  await expect(dialog.getByRole('alert')).toContainText('could not enroll');
  delete replies.enroll;
  await dialog.getByRole('button', { name: 'Approve', ...exact }).click();
  await expect(dialog).toHaveCount(0);
  expect(enrolled).toHaveLength(2);
});

studio('another computer can only be canceled here, and a browser asks for nothing', async ({ page, studio: site }) => {
  const server = site.server as Requests;
  server.invitations = [{ id: 'other', hostName: 'laptop.example', hostKey: otherKey, state: OPEN }];
  await openStudio(page, site, '/machines');
  await expect(section(page)).toContainText('laptop.example');
  await expect(section(page).getByRole('button', { name: 'Approve', ...exact })).toHaveCount(0);
  await section(page).getByRole('button', { name: 'Cancel the request of laptop.example' }).click();
  await expect(section(page)).toContainText('Canceled');
  await expect(section(page).getByRole('button')).toHaveCount(0);
  expect(server.asked).toBe(0);
});

studio('a server that does not permit the request shows its machines as usual', async ({ page, studio: site }) => {
  const server = site.server as Requests;
  server.answer(method.requestRunnerInvitation, () => { throw new ConnectError('refused', Code.FailedPrecondition); });
  await asDesktop(page, site.address);
  await openStudio(page, site, '/machines');
  await expect.poll(() => server.callsOf(method.requestRunnerInvitation).length).toBe(1);
  await expect(page.getByRole('heading', { name: 'Machines', ...exact })).toBeVisible();
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await expect(page.locator('.toast')).toHaveCount(0);
});
