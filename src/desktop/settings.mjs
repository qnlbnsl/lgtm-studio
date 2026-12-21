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
  // The website's files may be published at another address than the server. Without this setting,
  // the desktop takes them from the server it connects to.
  const source = env.LGTM_DESKTOP_WEBSITE_SOURCE || local.websiteSource;
  const websiteSource = source ? website(source) : undefined;
  if (websiteSource) {
    websiteSource.search = websiteSource.hash = '';
    if (!websiteSource.pathname.endsWith('/')) websiteSource.pathname += '/';
  }
  const websiteCopies = join(userData, 'website-copies');
  const legacy = join(userData, 'single-node');
  const compose = existsSync(join(here, '../../deploy/desktop.images')) ||
    ['stack', 'client', 'website.password', 'website.crt'].some(name => existsSync(join(legacy, name)));
  const profile = env.LGTM_DESKTOP_PROFILE || local.profile || (configured ? 'dedicated' : compose ? 'compose' : 'local');
  const bundle = packaged ? resources : env.LGTM_DESKTOP_RESOURCES || resources;
  if (!isAbsolute(bundle)) throw new Error('Choose an absolute path to the Studio resources.');
  if (profile === 'dedicated' || profile === 'client') {
    const url = website(configured);
    const clientURL = website(env.LGTM_DESKTOP_CLIENT_URL || local.clientURL || url.origin).origin;
    const id = createHash('sha256').update(clientURL).digest('hex');
    const clientDir = env.LGTM_DESKTOP_CLIENT_DIR || local.clientDir ||
      (profile === 'client' ? stateDirectory('clients', id) : join(userData, 'clients', id));
    if (!isAbsolute(clientDir)) throw new Error('Choose an absolute path for the enrolled Studio client.');
    return {
      profile, role: profile === 'client' ? 'client' : 'viewer', url, clientURL, clientDir, resources: bundle,
      websiteSource, websiteCopies,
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
    return { profile, role: 'single', url: desktopURL(), data: legacy, clientDir: join(legacy, 'client'),
      passwordFile: join(legacy, 'website.password') };
  }
  if (profile !== 'local') throw new Error('Choose the local, client, dedicated or compose desktop profile.');
  const role = env.LGTM_DESKTOP_ROLE || local.role || 'single';
  if (!['single', 'server', 'both'].includes(role)) throw new Error('Choose the single, server or both role for a local host.');
  const data = stateDirectory('native');
  const root = platform === 'win32' && role !== 'server' && windowsRoot();
  return { profile, role, data, resources: bundle, clientDir: join(data, 'client'), websiteSource, websiteCopies,
    workerDir: root ? join(root, 'worker') : undefined,
    url: new URL('http://127.0.0.1:18878'), serverURL: new URL('http://127.0.0.1:18877') };
}
