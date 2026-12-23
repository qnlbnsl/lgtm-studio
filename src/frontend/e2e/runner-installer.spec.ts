import type { MessageInitShape } from '@bufbuild/protobuf';
import { Code } from '@connectrpc/connect';
import { RunnerState, type WatchRunnersResponseSchema } from '@lgtm/api/runners';
import { ProjectService, type WatchRepositoriesResponseSchema } from '@lgtm/api/projects';
import { expect, type Page } from '@playwright/test';
import { enrollmentCommand } from '../src/server/runner-installer';
import { controlledWatch, observeWebsite, serveRepositorySession, serveWebsite, sessionRegistry, test } from './support/repository-server';
import { passWelcome } from './support/welcome';

const exact = { exact: true };
const digest = 'a'.repeat(64);
const proxy = 'https://studio.example.test/proxy';
const local = 'https://192.168.1.10:8787';
const other = 'https://192.168.3.4:8787';
// A synthetic self-signed certificate for the two fixture addresses, with its public key pin.
const tls = {
  certificatePem: `-----BEGIN CERTIFICATE-----
MIIBtDCCAVqgAwIBAgIUcrV1R3o7fu8GcpUtry23QOUU91owCgYIKoZIzj0EAwIw
JDEiMCAGA1UEAwwZU3R1ZGlvIGVucm9sbG1lbnQgZml4dHVyZTAeFw0yNjEyMTMw
MDQ5NThaFw0yNzEyMTMwMDQ5NThaMCQxIjAgBgNVBAMMGVN0dWRpbyBlbnJvbGxt
ZW50IGZpeHR1cmUwWTATBgcqhkjOPQIBBggqhkjOPQMBBwNCAAREZqtJrp7YyWWM
z9dT4W0TsGhVfkV8QRs8xObzzBTaa4HPlgMrYCwD5po0D0DJWnb7bATh/xuWvMVX
DGTZtTRxo2owaDAdBgNVHQ4EFgQU5MhJxy9ISGvIA2VwxxmKEHYdXhwwHwYDVR0j
BBgwFoAU5MhJxy9ISGvIA2VwxxmKEHYdXhwwDwYDVR0TAQH/BAUwAwEB/zAVBgNV
HREEDjAMhwTAqAEKhwTAqAMEMAoGCCqGSM49BAMCA0gAMEUCIQDjEp+6aoNg0s1L
GnsSWcQHO1smTVcO8+iTUS9EC6O9uwIgdAY48VoLIM2Q6BJPggeGtAL5Mzpsfq96
oJeuxGls0Ts=
-----END CERTIFICATE-----
`,
  publicKeyPin: 'NnFktsOkuCpz4ravKXdpMaYfTh+5Z5ypr9jfha4SVvE=',
};
const fake = 'fixture-private-invitation';
const guide = 'https://github.com/qnlbnsl/lgtm-studio/releases/latest/download/server-setup.md';
const standard = { installerSha256: digest, addresses: [proxy] };

test.use({ timezoneId: 'UTC' });

async function open(page: Page, website: string, enrollment: Parameters<typeof serveRepositorySession>[0]['enrollment'] = standard,
  tokenAddress?: string) {
  const web = await serveWebsite(website);
  const machines = controlledWatch<MessageInitShape<typeof WatchRunnersResponseSchema>>();
  const repositories = controlledWatch<MessageInitShape<typeof WatchRepositoriesResponseSchema>>();
  const server = await serveRepositorySession({
    pageOrigin: web.origin, hostname: '127.0.0.1', listener: 'runner-installer', registry: sessionRegistry(), tokenAddress, enrollment,
    controlled: { services: [ProjectService.typeName], machines: machines.read, repositories: repositories.read },
  });
  const stop = async () => { await server.stop(); await web.stop(); };
  try {
    const trace = await observeWebsite(page, [web.origin, server.origin]);
    const copied: string[] = [];
    await page.exposeFunction('fixtureClipboard', (text: string) => copied.push(text));
    await page.addInitScript(() => {
      Object.defineProperty(navigator, 'clipboard', { value: { writeText: Reflect.get(window, 'fixtureClipboard') } });
    });
    await page.goto(web.origin + '/#/home');
    await passWelcome(page);
    await page.getByLabel('Server address', exact).fill(server.origin);
    await page.getByRole('button', { name: 'Connect', ...exact }).click();
    await page.getByLabel('Password', exact).fill('browser fixture input');
    await page.getByRole('button', { name: 'Sign in', ...exact }).click();
    await expect.poll(() => machines.attempts.length).toBe(1);
    await expect.poll(() => repositories.attempts.length).toBe(1);
    machines.attempts[0]!.send({ change: { case: 'all', value: { runners: [
      { id: 'host', name: 'Service host', state: RunnerState.ONLINE, hostsServer: true },
    ] } }, position: { value: 1n } });
    repositories.attempts[0]!.send({ change: { case: 'all', value: { repositories: [] } }, position: { value: 1n } });
    await expect(page.getByRole('button', { name: 'Connection: Live', ...exact })).toBeVisible();
    await page.evaluate(() => { location.hash = '/machines'; });
    const add = page.getByRole('button', { name: 'Add runner', ...exact });
    await add.click();
    const dialog = page.getByRole('dialog', { name: 'Add a runner', ...exact });
    await expect(dialog).toBeVisible();
    const button = (name: string) => dialog.getByRole('button', { name, ...exact });
    const requests = () => server.calls().map(({ method }) => method).filter((method) => ['access', 'create', 'revoke', 'approve'].includes(method));
    return { add, button, dialog, requests, copied, trace, stop, watch: machines.attempts[0]!, server };
  } catch (error) {
    await stop();
    throw error;
  }
}

test('a dedicated server confirms the proxy prefix and keeps the invitation out of the command and page', async ({ page, website }) => {
  const { button, dialog, requests, copied, trace, stop, watch } = await open(page, website);
  try {
    await expect(dialog.getByLabel('Server address for the new runner')).toHaveValue(proxy);
    await dialog.getByLabel('Runner platform').selectOption('darwin-arm64');
    expect(requests()).toEqual([]);
    await button('Confirm address').click();
    const command = enrollmentCommand(proxy, digest, 'darwin-arm64');
    await expect(dialog.locator('code')).toHaveText(command);
    expect(requests()).toEqual(['create']);
    await button('Copy the command').click();
    await button('Copy private invitation').click();
    await expect.poll(() => copied).toEqual([command, fake]);
    expect(await page.content()).not.toContain(fake);
    expect(await page.evaluate(() => JSON.stringify([localStorage, sessionStorage]))).not.toContain(fake);
    watch.send({ change: { case: 'saved', value: {
      id: 'new-runner', name: 'runner.example', state: RunnerState.WAITING_FOR_APPROVAL, tokenId: 'pair-1',
    } }, position: { value: 2n } });
    await expect(button('Confirm Runner')).toBeEnabled();
    await expect(button('Copy private invitation')).toHaveCount(0);
    await expect(dialog.locator('code')).toHaveCount(0);
    await button('Confirm Runner').click();
    await expect(dialog).toHaveCount(0);
    await expect.poll(requests).toEqual(['create', 'approve', 'revoke']);
    expect(trace.errors).toEqual([]);
  } finally { await stop(); }
});

test('a local invitation enables only the selected interface, persists on cancel and disconnects on confirmation', async ({ page, website }) => {
  const { add, button, dialog, requests, stop, server } = await open(page, website, { ...standard, ...tls, local: true, addresses: [local, other] });
  try {
    await button('This computer').click();
    await expect(dialog.getByRole('link')).toHaveAttribute('href', guide);
    await button('Keep SQLite').click();
    await expect(dialog).toContainText('The website stays local.');
    await expect(dialog).toContainText('use HTTPS');
    await dialog.getByLabel('Server address for the new runner').selectOption(other);
    await dialog.getByLabel('Runner platform').selectOption('linux-arm64');
    expect(requests()).toEqual([]);
    await button('Enable runner access').click();
    await expect(dialog.locator('code')).toHaveText(enrollmentCommand(other, digest, 'linux-arm64', tls));
    await expect(dialog.locator('code')).toContainText('--pinnedpubkey sha256//' + tls.publicKeyPin);
    await expect(dialog.locator('code')).toContainText('--cacert');
    expect(server.calls().slice(-4).map((c) => c.method)).toEqual(['enrollment', 'access', 'enrollment', 'create']);
    expect(requests()).toEqual(['access', 'create']);
    await button('Cancel').click();
    await expect.poll(requests).toEqual(['access', 'create', 'revoke']);
    // Let the dialog release the page before clicking it again on the paused clock.
    await page.clock.runFor(64);
    await add.click();
    await expect(dialog).toContainText(other);
    await button('This computer').click();
    await button('Keep SQLite').click();
    const address = dialog.getByLabel('Server address for the new runner');
    await expect(address).toBeDisabled();
    await expect(address).toHaveValue(other);
    await button('Confirm address').click();
    await expect(dialog.locator('code')).toHaveText(enrollmentCommand(other, digest, 'linux-amd64', tls));
    await button('Cancel').click();
    await expect.poll(requests).toEqual(['access', 'create', 'revoke', 'create', 'revoke']);
    await page.clock.runFor(64);
    await add.click();
    await button('Disable runner access').click();
    await expect(dialog).toContainText('may interrupt');
    expect(requests().filter((m) => m === 'access')).toHaveLength(1);
    await button('Disconnect clients').click();
    await expect(dialog).toHaveCount(0);
    await page.clock.runFor(3700); // Dismiss the toast over the button.
    await add.click();
    await button('This computer').click();
    await button('Keep SQLite').click();
    await expect(address).toBeEnabled();
    expect(requests().filter((m) => m === 'access')).toHaveLength(2);
  } finally { await stop(); }
});

test('a missing interface never switches to another one, and the saved address can be disabled', async ({ page, website }) => {
  const { button, dialog, requests, stop } = await open(page, website, { local: true, configuredAddress: local, addresses: [other] });
  try {
    await button('This computer').click();
    await button('Keep SQLite').click();
    await expect(dialog).toContainText(local);
    await expect(button('Enable runner access')).toHaveCount(0);
    await button('Disable runner access').click();
    expect(requests()).toEqual([]);
    await button('Disconnect clients').click();
    await expect(dialog).toHaveCount(0);
    expect(requests()).toEqual(['access']);
  } finally { await stop(); }
});

test('choosing a separate server uses the connection page and leaves enrollment untouched', async ({ page, website }) => {
  const { button, dialog, requests, stop } = await open(page, website, { local: true });
  try {
    await button('Another computer').click();
    await expect(dialog.getByRole('link')).toHaveAttribute('href', guide);
    await expect(dialog).toContainText('separate workspace');
    await button('Choose another server').click();
    await expect(page.getByLabel('Server address', exact)).toBeVisible();
    expect(requests()).toEqual([]);
  } finally { await stop(); }
});

test('without a dedicated address the owner can open Remote access', async ({ page, website }) => {
  const { dialog, requests, stop } = await open(page, website, {});
  try {
    await dialog.getByRole('link', { name: /Remote access/ }).click();
    await expect(page).toHaveURL(/settings\?section=remote/);
    await expect(dialog).toHaveCount(0);
    expect(requests()).toEqual([]);
  } finally { await stop(); }
});

test('a mismatched invitation is revoked immediately without revealing either value', async ({ page, website }) => {
  const { button, dialog, requests, stop } = await open(page, website, standard, other);
  try {
    await button('Confirm address').click();
    await expect(dialog.getByRole('alert')).toContainText('did not match');
    await expect.poll(requests).toEqual(['create', 'revoke']);
    await expect(dialog.locator('code')).toHaveCount(0);
    await expect(button('Copy private invitation')).toHaveCount(0);
    expect(await page.content()).not.toContain(fake);
  } finally { await stop(); }
});

test('a server without downloads offers a build and hidden stdin join, and an expired invitation disappears', async ({ page, website }) => {
  const { button, dialog, requests, stop } = await open(page, website, { addresses: [proxy] });
  try {
    await expect(dialog).toContainText('no installer');
    await button('Confirm address').click();
    const command = dialog.locator('code');
    await expect(command).toContainText('go build');
    await expect(command).toContainText('stty -echo');
    await expect(command).toContainText('lgtm-runner join "$1" -');
    await expect(command).toContainText(proxy);
    await expect(command).not.toContainText(fake);
    await expect(button('Copy private invitation')).toBeVisible();
    await page.clock.runFor(62_000);
    await expect(dialog.getByRole('alert')).toContainText('no longer available');
    await expect(button('Copy private invitation')).toHaveCount(0);
    await button('Check addresses again').click();
    await expect(button('Confirm address')).toBeVisible();
    await expect.poll(requests).toEqual(['create', 'revoke']);
  } finally { await stop(); }
});

test('retrying an inactive address requires confirmation and a failed bind never issues an invitation', async ({ page, website }) => {
  const { server, button, dialog, requests, stop } = await open(page, website, {
    ...standard, local: true, addresses: [other, local], configuredAddress: local,
  });
  try {
    server.refuse('access', Code.FailedPrecondition);
    await button('This computer').click();
    await button('Keep SQLite').click();
    await expect(dialog.getByLabel('Server address for the new runner')).toHaveValue(local);
    expect(requests()).toEqual([]);
    await button('Enable runner access').click();
    await expect(dialog.getByRole('alert')).toBeVisible();
    expect(requests()).toEqual(['access']);
    await expect(button('Copy private invitation')).toHaveCount(0);
  } finally { await stop(); }
});

test('a canceled request revokes the invitation when the server replies late', async ({ page, website }) => {
  const { server, button, dialog, requests, stop } = await open(page, website);
  try {
    const pending = server.hold('create');
    await button('Confirm address').click();
    await pending.arrived;
    await button('Cancel').click();
    await expect(dialog).toHaveCount(0);
    pending.release();
    await expect.poll(requests).toEqual(['create', 'revoke']);
    expect(await page.content()).not.toContain(fake);
  } finally { await stop(); }
});

test('the sample runner still arrives for approval without a real address or installation command', async ({ page, website }) => {
  const web = await serveWebsite(website);
  try {
    const trace = await observeWebsite(page, [web.origin]);
    await page.goto(web.origin + '/#/machines');
    await passWelcome(page);
    await page.getByRole('button', { name: 'Use sample data', ...exact }).click();
    await page.getByRole('button', { name: 'Add runner', ...exact }).click();
    const dialog = page.getByRole('dialog', { name: 'Add a runner', ...exact });
    await expect(dialog).toContainText('sample runner');
    await expect(dialog.locator('code')).toHaveCount(0);
    await page.clock.runFor(3500);
    await expect(dialog.getByText('Code matched', exact)).toBeVisible();
    expect(trace.errors).toEqual([]);
  } finally { await web.stop(); }
});

test('using loopback requires opting in to the server computer and confirming its address', async ({ page, website }) => {
  const hostAddress = 'http://127.0.0.1:8787';
  const { button, dialog, requests, stop } = await open(page, website, { hostAddress, installerSha256: digest });
  try {
    await expect(button('Install on the server computer')).toBeVisible();
    await expect(button('Confirm address')).toHaveCount(0);
    await expect(dialog.getByRole('link', { name: /Remote access/ })).toBeVisible();
    await button('Install on the server computer').click();
    const address = dialog.getByLabel('Server address for the new runner');
    await expect(address).toHaveValue(hostAddress);
    await expect(address).toBeDisabled();
    await expect(dialog).toContainText('only on the computer running the server');
    expect(requests()).toEqual([]);
    await button('Confirm address').click();
    await expect(dialog.locator('code')).toHaveText(enrollmentCommand(hostAddress, digest, 'linux-amd64'));
    expect(requests()).toEqual(['create']);
  } finally { await stop(); }
});

test('a changed local address between enabling access and reading the certificate stops enrollment', async ({ page, website }) => {
  const { button, dialog, requests, stop, server } = await open(page, website, { ...standard, ...tls, local: true, addresses: [local, other] });
  try {
    await button('This computer').click();
    await button('Keep SQLite').click();
    const refresh = server.hold('enrollment');
    await button('Enable runner access').click();
    await refresh.arrived;
    server.changeRunnerAccess(other);
    refresh.release();
    await expect(dialog.getByRole('alert')).toContainText('could not confirm the selected address');
    await expect(dialog.locator('code')).toHaveCount(0);
    await expect(button('Copy private invitation')).toHaveCount(0);
    expect(requests()).toEqual(['access']);
    await button('Check addresses again').click();
    await expect(dialog).toContainText(other);
    await expect(button('Disable runner access')).toBeVisible();
  } finally { await stop(); }
});

for (const [label, metadata] of [
  ['a missing certificate', { certificatePem: '' }],
  ['an invalid pin', { publicKeyPin: 'broken' }],
] as const) {
  test('a local listener with ' + label + ' never falls back to unpinned downloads', async ({ page, website }) => {
    const { button, dialog, requests, stop } = await open(page, website, { ...standard, ...tls, ...metadata, local: true, addresses: [local] });
    try {
      await button('This computer').click();
      await button('Keep SQLite').click();
      await button('Enable runner access').click();
      await expect(dialog.getByRole('alert')).toContainText('valid server certificate');
      await expect(button('Confirm address')).toHaveCount(0);
      await expect(button('Disable runner access')).toBeVisible();
      await expect(dialog.locator('code')).toHaveCount(0);
      expect(requests()).toEqual(['access']);
    } finally { await stop(); }
  });
}

test('local manual enrollment requires HTTPS even without installer downloads', async ({ page, website }) => {
  const { button, dialog, requests, stop } = await open(page, website, {
    ...tls, local: true, addresses: [local.replace('https:', 'http:'), local],
  });
  try {
    await button('This computer').click();
    await button('Keep SQLite').click();
    await expect(dialog.getByRole('alert')).toContainText('HTTPS');
    await expect(button('Enable runner access')).toHaveCount(0);
    expect(requests()).toEqual([]);
    await dialog.getByLabel('Server address for the new runner').selectOption(local);
    await button('Enable runner access').click();
    await expect(dialog.locator('code')).toContainText('go build');
    await expect(dialog.locator('code')).toContainText(local);
    expect(requests()).toEqual(['access', 'create']);
  } finally { await stop(); }
});

test('a dedicated plain HTTP address still offers enrollment with the trusted network warning', async ({ page, website }) => {
  const address = 'http://studio.example.test:8787';
  const { button, dialog, requests, stop } = await open(page, website, { ...standard, addresses: [address] });
  try {
    await expect(dialog).toContainText('Plain HTTP does not encrypt traffic.');
    await button('Confirm address').click();
    await expect(dialog.locator('code')).toHaveText(enrollmentCommand(address, digest, 'linux-amd64'));
    expect(requests()).toEqual(['create']);
  } finally { await stop(); }
});

test('losing the local installer during setup requires a new confirmation before a manual build', async ({ page, website }) => {
  const enrollment = { ...standard, ...tls, local: true, addresses: [local] };
  const { button, dialog, requests, stop } = await open(page, website, enrollment);
  try {
    await button('This computer').click();
    await button('Keep SQLite').click();
    await expect(dialog.getByLabel('Runner platform')).toBeVisible();
    enrollment.installerSha256 = '';
    await button('Enable runner access').click();
    await expect(dialog.getByRole('alert')).toContainText('installation method changed');
    await expect(dialog).toContainText('no installer');
    expect(requests()).toEqual(['access']);
    await button('Confirm address').click();
    await expect(dialog.locator('code')).toContainText('go build');
    expect(requests()).toEqual(['access', 'create']);
  } finally { await stop(); }
});
