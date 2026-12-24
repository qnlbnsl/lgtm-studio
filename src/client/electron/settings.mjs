import { createHash } from 'node:crypto';
import { existsSync, lstatSync, readFileSync } from 'node:fs';
import { isAbsolute, join } from 'node:path';
import { desktopURL } from './single-node.mjs';

function website(value) {
  let url;
  try { url = new URL(value); } catch { /* Use the same safe diagnostic for every invalid address. */ }
  if (!url || !['http:', 'https:'].includes(url.protocol) || url.username || url.password) {
    throw new Error('Set the Studio website address without a username or password.');
  }
  return url;
}

// An explicit address without a profile keeps the original window-only behavior.
// A legacy stack stays in its original directory, even if native resources appear.
export function readSettings({ here, userData, resources, packaged = false, env = process.env, platform = process.platform }) {
  function windowsRoot() {
    const base = env.LOCALAPPDATA;
    if (!base || !isAbsolute(base) || /^[\\/]{2}/.test(base) ||
        (process.platform === 'win32' && !/^[a-z]:[\\/]/i.test(base))) {
      return;
    }
    return join(base, 'LGTM Studio');
  }
  function stateDirectory(...parts) {
    const previous = join(userData, ...parts);
    if (platform !== 'win32') return previous;
    // An unreadable profile is not evidence of a fresh installation.
    try {
      if (lstatSync(previous, { throwIfNoEntry: false })) return previous;
    } catch {
      throw new Error('Studio could not check its previous data folder. Check access before opening this profile.');
    }
    const root = windowsRoot();
    if (!root) throw new Error('Studio needs a private Local AppData folder on a local Windows drive.');
    return join(root, ...parts);
  }
  const file = [join(userData, 'desktop.json'), join(here, 'local.json')].find(existsSync);
  let local = {};
  if (file) {
    try {
      local = JSON.parse(readFileSync(file, 'utf8'));
      if (!local || typeof local !== 'object' || Array.isArray(local)) throw new Error();
    } catch { throw new Error('Studio could not read its desktop settings. Check the configuration file.'); }
  }
  const configured = env.LGTM_DESKTOP_URL || local.url;
  const legacy = join(userData, 'single-node');
  const compose = existsSync(join(here, '../../../deploy/desktop.images')) ||
    ['stack', 'client', 'runner', 'website.password', 'website.crt'].some(name => existsSync(join(legacy, name)));
  const profile = env.LGTM_DESKTOP_PROFILE || local.profile || (configured ? 'dedicated' : compose ? 'compose' : 'local');
  const bundle = packaged ? resources : env.LGTM_DESKTOP_RESOURCES || resources;
  if (!isAbsolute(bundle)) throw new Error('Choose an absolute path to the Studio resources.');
  if (profile === 'dedicated' || profile === 'client') {
    const url = website(configured);
    const runnerURL = website(env.LGTM_DESKTOP_RUNNER_URL || local.runnerURL || url.origin).origin;
    const id = createHash('sha256').update(runnerURL).digest('hex');
    const runnerDir = env.LGTM_DESKTOP_RUNNER_DIR || local.runnerDir ||
      (profile === 'client' ? stateDirectory('runners', id) : join(userData, 'runners', id));
    if (!isAbsolute(runnerDir)) throw new Error('Choose an absolute path for the enrolled Studio runner.');
    return {
      profile, role: profile === 'client' ? 'client' : 'viewer', url, runnerURL, runnerDir, resources: bundle,
      tokenFile: env.LGTM_DESKTOP_TOKEN_FILE || local.tokenFile,
      certificate: env.LGTM_DESKTOP_CERTIFICATE || local.certificate || '',
      passwordFile: env.LGTM_DESKTOP_PASSWORD_FILE || local.passwordFile || '',
    };
  }
  if (configured) throw new Error('Use the client or dedicated profile to open an existing website.');
  if (profile === 'compose') {
    if (packaged && !existsSync(join(here, 'single-node.sh'))) {
      throw new Error('This profile uses Docker Compose. Open it with the development launcher or configure the dedicated website. Its saved data has been preserved.');
    }
    // A staged app carries the interface, and a checkout builds it into the profile.
    const staged = join(here, '../../..');
    return { profile, role: 'single', url: desktopURL(), data: legacy,
      resources: existsSync(join(staged, 'deploy/desktop.images')) ? join(staged, 'resources') : legacy, runnerDir: join(legacy, 'runner'),
      passwordFile: join(legacy, 'website.password') };
  }
  if (profile !== 'local') throw new Error('Choose the local, client, dedicated or compose desktop profile.');
  const role = env.LGTM_DESKTOP_ROLE || local.role || 'single';
  if (!['single', 'server', 'both'].includes(role)) throw new Error('Choose the single, server or both role for a local host.');
  const data = stateDirectory('native');
  const root = platform === 'win32' && role !== 'server' && windowsRoot();
  // Only a launch without a configured profile or role asks the person which Studio to open.
  const choose = !(env.LGTM_DESKTOP_PROFILE || local.profile || env.LGTM_DESKTOP_ROLE || local.role);
  const runnerFolder = folder => stateDirectory('runners', folder);
  return { profile, role, choose, runnerFolder, choiceFile: join(userData, 'studio.json'), data, resources: bundle, runnerDir: join(data, 'runner'),
    workerDir: root ? join(root, 'worker') : undefined,
    url: new URL('http://127.0.0.1:18878'), serverURL: new URL('http://127.0.0.1:18877') };
}
