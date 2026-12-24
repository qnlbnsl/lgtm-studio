// Live acceptance test. Run from the checkout with Docker Compose and Playwright Chromium.
// It opens the provider login in the Studio interface and stops before personal consent.
import { chromium } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { existsSync } from 'node:fs';
import { mkdtemp, mkdir, readFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { localWebsite, startSingleNode } from '../../src/client/electron/single-node.mjs';
import { openLoopback } from '../../src/client/electron/loopback.mjs';

async function signInFromInterface(browser, origin, password, harness, method, provider, registryID) {
  const context = await browser.newContext();
  try {
    const session = await context.request.post(origin + '/lgtm.v1.SessionService/SignIn', {
      headers: { origin, 'connect-protocol-version': '1' }, data: { password },
    });
    if (!session.ok()) throw new Error('The browser could not open a local Studio session.');
    const page = await context.newPage();
    if (registryID) {
      await page.goto(origin + '/#/harnesses');
      const picker = page.locator('#registry-agent');
      await picker.selectOption(registryID, { timeout: 60000 });
      await picker.locator('..').getByRole('button', { name: 'Sign in', exact: true }).click({ timeout: 60000 });
    } else {
      await page.goto(origin);
      await page.waitForURL('**/#/setup', { timeout: 60000 });
      await page.getByRole('button', { name: 'Start', exact: true }).click({ timeout: 60000 });
      const card = page.locator('.gs-agc').filter({ has: page.getByText(harness, { exact: true }) }).getByRole('button');
      const row = page.locator('.gs-row').filter({ has: page.getByText(harness, { exact: true }) }).getByRole('button', {name: 'Sign in', exact: true});
      await card.or(row).first().click({ timeout: 60000 });
    }
    const dialog = page.getByRole('dialog');
    await dialog.locator('#registry-account-name').fill(harness + ' browser test');
    await dialog.getByRole('button', { name: 'Sign in', exact: true }).click();
    const choice = dialog.getByRole('button', { name: method });
    const approval = dialog.getByRole('link', {name: /Open the sign-in page/});
    // An agent that advertises one method can open the provider directly.
    await choice.first().or(approval).first().waitFor({ timeout: 180000 });
    if (!(await approval.isVisible())) await choice.first().click();
    await approval.waitFor({ timeout: 120000 });
    const address = new URL(await approval.getAttribute('href'));
    if (address.protocol !== 'https:' || !provider.test(address.hostname)) throw new Error('Unexpected provider approval destination.');
    await dialog.getByRole('button', { name: 'Stop', exact: true }).click();
    console.log(harness + ' reached its provider approval page from the Studio interface.');
  } finally {
    await context.close();
  }
}

const data = await mkdtemp(join(tmpdir(), 'lgtm-registry-desktop-'));
const project = 'lgtm-desktop-' + createHash('sha256').update(data).digest('hex').slice(0,12);
const stop = new AbortController();
const compose = ['compose', '-p', project, '-f', resolve('deploy/compose.yaml')];
const privateHome = join(data, 'home');
await mkdir(privateHome, {mode: 0o700});
try {
  const verify = await startSingleNode(resolve('src/client/electron'), data, stop.signal, () => stop.abort(), {
    HOME: privateHome, PATH: process.env.PATH, LANG: 'C.UTF-8',
    ...(process.env.XDG_RUNTIME_DIR && {XDG_RUNTIME_DIR:process.env.XDG_RUNTIME_DIR}),
  });
  const password = (await readFile(join(data, 'website.password'), 'utf8')).trim();
  // The same forwarder and interface that the desktop's own window uses.
  const server = new URL(localWebsite);
  const bridge = openLoopback(server, { root: join(data, 'web'), trust: certificate => verify({ data: certificate.toString() }) });
  const { origin } = new URL(await bridge.local(server.href));
  const browser = await chromium.launch();
  try {
    await signInFromInterface(browser, origin, password, 'Codex', /device/i, /(^|\.)(openai\.com|chatgpt\.com)$/, 'codex-acp');
    await signInFromInterface(browser, origin, password, 'Claude Code', /Claude.*(account|subscription|Pro|Max)|Claude\.ai/i, /(^|\.)(claude\.(ai|com)|anthropic\.com)$/);
  } finally { await browser.close(); await bridge.close(); }
} finally {
  stop.abort();
  const env = {...process.env, LGTM_STACK_STATE_DIR: join(data, 'stack')};
  try {
    // The prepare container owns some private directories. Return only this test's
    // temporary tree to its creator before removing it.
    if (existsSync(env.LGTM_STACK_STATE_DIR)) {
      execFileSync('docker', [...compose, '--profile', 'setup', 'run', '--rm', '--no-deps', '-T', '--entrypoint', 'chown', 'prepare', '-R',
        process.getuid() + ':' + process.getgid(), '/state'], {env, stdio:'ignore'});
    }
  } finally {
    execFileSync('docker', [...compose, 'down', '--volumes'], {env, stdio:'ignore'});
    // Installed distribution directories are intentionally read-only.
    execFileSync('chmod', ['-R', 'u+rwX', data], {stdio:'ignore'});
    await rm(data, {recursive:true, force:true});
  }
}
