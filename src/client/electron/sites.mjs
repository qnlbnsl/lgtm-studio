// The Studio installations that this desktop can show: Personal on this computer, and servers.
// One window shows one of them. Each server has a session and a loopback address of its own, so
// its cookies, storage and requests never reach another installation.
import { createHash, randomBytes } from 'node:crypto';
import { readFile, rename, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { checkContract } from './contract.mjs';
import { limitLocalCookie } from './local-sessions.mjs';
import { needsLoopback, openLoopback } from './loopback.mjs';
import { limitPermissions } from './voice-permissions.mjs';
import { getServer, projectService } from './calls.mjs';

export const PERSONAL = 'personal';

/** The address of a server in the form that names it, or nothing for an address that names none. */
export function serverAddress(address) {
  if (typeof address !== 'string' || address.length > 2048) return;
  const url = URL.parse(address);
  if (!url || !['http:', 'https:'].includes(url.protocol) || url.username || url.password || url.search || url.hash) return;
  if (!url.pathname.endsWith('/')) url.pathname += '/';
  return url.href;
}

export const siteHash = address => createHash('sha256').update(address).digest('hex');

/**
 * The remembered choice, in one private file:
 * `active` is PERSONAL or a server's address, `personal` is true while Personal's services belong to
 * the running set, and `runners` maps a server's address to this computer's enrollment there. A
 * runner that is `on` starts with the desktop.
 */
export function savedChoice(file) {
  let reading, writing = Promise.resolve();
  const empty = () => ({ active: null, personal: false, runners: {} });
  async function load() {
    let saved;
    try { saved = JSON.parse(await readFile(file, 'utf8')); } catch (error) {
      // A damaged file asks again. It never starts a service by guessing.
      if (error.code !== 'ENOENT' && !(error instanceof SyntaxError)) throw new Error('Studio could not read its saved choice. Check access to its data folder.');
    }
    const current = empty();
    if (!saved || typeof saved !== 'object') return current;
    if (saved.active === PERSONAL || serverAddress(saved.active) === saved.active) current.active = saved.active ?? null;
    current.personal = saved.personal === true;
    for (const [address, runner] of Object.entries(saved.runners ?? {})) {
      if (serverAddress(address) === address && serverAddress(runner?.address) && /^[a-f0-9]{64}-[a-f0-9]{16}$/.test(runner?.folder)) {
        current.runners[address] = { address: runner.address, folder: runner.folder, on: runner.on === true };
      }
    }
    return current;
  }
  return {
    /** The saved choice. Every caller shares one object, so no change is lost. */
    read: () => reading ??= load(),
    async change(edit) {
      const current = await (reading ??= load());
      edit(current);
      const text = JSON.stringify(current, null, 2) + '\n';
      writing = writing.catch(() => {}).then(async () => {
        const temp = file + '.' + randomBytes(8).toString('hex');
        await writeFile(temp, text, { flag: 'wx', mode: 0o600, flush: true });
        await rename(temp, file);
      });
      await writing;
    },
  };
}

export const runnerFolder = address => siteHash(address) + '-' + randomBytes(8).toString('hex');

/** Asks a server who it is, without a credential. It throws a sentence for the person. */
async function discover(target, ses, signal) {
  let server;
  try {
    const response = await ses.fetch(new URL('.' + getServer, target).href, {
      method: 'POST', redirect: 'error', credentials: 'omit', signal,
      headers: { 'Content-Type': 'application/json', 'Connect-Protocol-Version': '1' }, body: '{}',
    });
    if (!response.ok) throw new Error();
    server = await response.json();
  } catch {
    throw new Error('Studio could not reach this server. Check the address, including http:// or https:// and the port.');
  }
  checkContract(server);
  if (!server.services?.includes(projectService)) throw new Error('This server does not offer Studio projects.');
}

/**
 * Opens a server as a site. Nothing about the current site changes: a server that does not answer,
 * or that speaks another contract, throws and leaves no session behind.
 */
export async function openServer(address, { session, dialog, macMedia, root, currentWindow, signal }) {
  const target = new URL(address);
  const ses = session.fromPartition('persist:studio-server-' + siteHash(address));
  const timeout = AbortSignal.any([signal, AbortSignal.timeout(12000)]);
  await discover(target, ses, timeout);
  // The files of recorded pages stay in the cache while the site is open, and no longer.
  await ses.clearCache();
  let loopback, url = target;
  if (root || needsLoopback(target)) {
    loopback = openLoopback(target, { root });
    url = new URL(await loopback.local(target.href));
    // The server names its own host in what it hands the page. Those requests go to its loopback ports.
    loopback.route(ses);
  } else if (target.protocol === 'https:') {
    loopback = openLoopback(target);
  }
  const site = {
    key: address, profile: 'server', name: target.host, url, server: target, session: ses, loopback,
    owns: matches(url),
    /** Ends the window's access. The owner's sign-in stays only when the same server opens again. */
    async close({ forget = true } = {}) {
      loopback?.close();
      if (forget) await ses.clearData().catch(() => {});
    },
  };
  site.attachMicrophone = limitPermissions(ses, currentWindow, site.owns, dialog, true, macMedia,
    origin => loopback?.shown(origin) ?? origin);
  limitLocalCookie(ses.webRequest, url);
  return site;
}

/**
 * True for an address of a site's own origin. A page of an agent below /frames/ shares the address
 * of the site and is no part of it, so it never opens in a window of Studio.
 */
export const matches = url => address => {
  const target = URL.parse(address);
  if (target?.origin !== url.origin) return false;
  try { return !/\/frames(\/|$)/.test(decodeURIComponent(target.pathname)); } catch { return false; }
};

export const choiceFile = userData => join(userData, 'studio.json');
