import { copyFile, mkdir, stat, symlink, writeFile } from 'node:fs/promises';
import { dirname, join, resolve, sep } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = fileURLToPath(new URL('../../', import.meta.url));
const frontend = join(root, 'src/client/ui');
const wait = 15_000;
const getServer = '/lgtm.v1.SessionService/GetServer';
const signIn = '/lgtm.v1.SessionService/SignIn';
const watchRunners = '/lgtm.v1.RunnerService/WatchRunners';
// The page runs all its watches on one shared stream, and this call starts each of them.
const startStream = '/lgtm.v1.StreamService/StartStream';
const projectService = 'lgtm.v1.ProjectService';
const watchRepositories = '/' + projectService + '/WatchRepositories';

function requireObservation(condition, message) {
  if (!condition) throw new Error(message);
}

async function buildInterface(scratch) {
  const { build } = await import('vite');
  const mirror = join(scratch, 'build');
  const config = join(mirror, 'src/client/ui/vite.config.ts');
  const outDir = join(scratch, 'website');
  // The config creates its development certificate beside itself. Keep that write in scratch.
  await mkdir(dirname(config), { recursive: true });
  await copyFile(join(frontend, 'vite.config.ts'), config);
  for (const from of ['node_modules', 'src/client/ui/node_modules', 'design', 'third_party']) {
    await symlink(join(root, from), join(mirror, from), 'dir');
  }
  process.env.VITE_LGTM_SERVER = '';
  await build({
    root: frontend,
    configFile: config,
    configLoader: 'runner',
    cacheDir: join(scratch, 'vite-cache'),
    build: { outDir },
  });
  return outDir;
}

async function openPage(context, origin, website) {
  const page = await context.newPage();
  page.setDefaultTimeout(wait);
  const answers = new Set();
  page.on('response', response => {
    const address = new URL(response.url());
    if (address.origin === origin && address.pathname.startsWith('/lgtm.v1.') && response.ok()) {
      answers.add(address.pathname);
      if (address.pathname === startStream) {
        // The request names the watch by its path.
        const body = response.request().postDataBuffer()?.toString('latin1') ?? '';
        for (const [watch] of body.matchAll(/\/lgtm\.v1\.\w+\/Watch\w+/g)) answers.add(watch);
      }
    }
  });
  // The server answers calls only. The page comes from this build, at the server's origin so that its cookie applies.
  await page.route(origin + '/**', async route => {
    const { pathname } = new URL(route.request().url());
    if (pathname.startsWith('/lgtm.v1.')) return route.continue();
    const file = resolve(website, '.' + (pathname === '/' ? '/index.html' : pathname));
    if (file.startsWith(website + sep) && await stat(file).then(entry => entry.isFile(), () => false)) {
      return route.fulfill({ path: file });
    }
    return route.fulfill({ status: 404, body: '' });
  });
  await page.goto(origin + '/', { waitUntil: 'domcontentloaded' });
  return { page, answers };
}

async function login(page, password) {
  await page.getByLabel('Password', { exact: true }).fill(password);
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();
}

async function connectRemote(page, origin) {
  await page.getByRole('region', { name: 'Studio server', exact: true })
    .getByRole('button', { name: 'Connect', exact: true }).click();
  const discovery = page.waitForResponse(origin + getServer);
  // Await both promises so a failed form interaction also handles the response wait.
  const [response] = await Promise.all([discovery, (async () => {
    await page.getByLabel('Server address', { exact: true }).fill('/');
    await page.getByRole('button', { name: 'Connect', exact: true }).click();
  })()]);
  requireObservation(response.ok(), 'GetServer did not return a successful reply.');
  return response.json();
}

async function repositories(browser, origin, scratch, website) {
  let status = 25;
  try {
    const { page, answers } = await openPage(await browser.newContext(), origin, website);
    const info = await connectRemote(page, origin);
    requireObservation(info.contract === 4 && info.services?.includes(projectService),
      'The server did not advertise the repository service at web contract revision 4.');
    status = 26;
    await login(page, process.env.LGTM_WEB_PASSWORD);
    await page.waitForFunction(() => {
      const state = window.lgtm?.store.state;
      return state?.server.synced && state.session.status === 'in' && state.projects.length === 0;
    }, undefined, { timeout: wait });
    requireObservation([signIn, watchRunners, watchRepositories].every(path => answers.has(path)),
      'The page did not sign in and open both watches.');
    return 0;
  } catch (error) {
    // The Bash caller keeps this file private and prints a fixed sentence.
    await writeFile(join(scratch, 'browser-stage.log'), String(error));
    return status;
  }
}

async function removal(browser, origin, scratch, website, ids) {
  const context = await browser.newContext();
  const { page } = await openPage(context, origin, website);
  await connectRemote(page, origin);
  await login(page, process.env.LGTM_WEB_PASSWORD);
  const [orphan, shared, primary, secondary, orphanPath, sharedPath, keptPath] = ids;
  const expected = { orphan, shared, primary, secondary, orphanPath, sharedPath, keptPath };
  await page.waitForFunction(fixture => {
    const state = window.lgtm?.store.state;
    if (!state?.server.synced) return false;
    const orphan = state.repos.find(repo => repo.id === fixture.orphan);
    const shared = state.repos.find(repo => repo.id === fixture.shared);
    return orphan?.folders[fixture.primary] === fixture.orphanPath &&
      shared?.folders[fixture.primary] === fixture.sharedPath &&
      shared.folders[fixture.secondary] === fixture.keptPath;
  }, expected, { timeout: wait });
  await writeFile(join(scratch, 'page-ready'), '');
  await page.waitForFunction(fixture => {
    const state = window.lgtm.store.state;
    const shared = state.repos.find(repo => repo.id === fixture.shared);
    return !state.machines.some(machine => machine.id === fixture.primary) &&
      !state.repos.some(repo => repo.id === fixture.orphan) &&
      shared?.folders[fixture.secondary] === fixture.keptPath && !(fixture.primary in shared.folders);
  }, expected, { timeout: 40_000 });
  return 0;
}

const [mode, origin, scratch, ...ids] = process.argv.slice(2);
let status = 20;
let browser;
try {
  const website = await buildInterface(scratch);
  status = 21;
  const { chromium } = await import('@playwright/test');
  browser = await chromium.launch();
  status = mode === 'repositories' ? await repositories(browser, origin, scratch, website) :
    await removal(browser, origin, scratch, website, ids);
} catch (error) {
  await writeFile(join(scratch, 'browser-stage.log'), String(error));
} finally {
  await browser?.close();
}
process.exitCode = status;
