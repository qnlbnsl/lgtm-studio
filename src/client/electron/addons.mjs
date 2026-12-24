// Community add-ons on this device. The server keeps the list, the settings and the approved
// revisions. This device decides whether any of them is used here, and downloads their packages.
import { execFile } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import { readFile, rename, stat, writeFile } from 'node:fs/promises';
import { join } from 'node:path';

/** Page loads in a row that did not reach a working page before the switch turns itself off. */
const FAILED_STARTS = 2;

/** Names the installed copy, so that another copy over the same data folder is noticed. */
export async function installedCopy({ version, appPath, env = process.env }) {
  try {
    const { birthtimeMs, ino } = await stat(env.APPIMAGE || appPath);
    return { version, copy: `${Math.round(birthtimeMs)}-${ino}` };
  } catch { return { version, copy: '' }; }
}

/**
 * The switch, in one private file. It is off on a new device. It turns itself off after an update
 * or a reinstallation, and after two page loads in a row that did not become ready.
 */
export async function openAddons({ file, installed, resources, signal, env = process.env, platform = process.platform, run = execFile }) {
  let saved;
  try { saved = JSON.parse(await readFile(file, 'utf8')); } catch { /* An unreadable switch is off. */ }
  const state = { on: saved?.on === true, reason: undefined, starts: Number.isInteger(saved?.starts) ? saved.starts : 0, ...installed };
  if (typeof saved?.reason === 'string' && !state.on) state.reason = saved.reason;
  // Nothing tells an update from a new installation, so only the copy that was switched on stays on.
  if (state.on && (!installed.copy || saved.version !== installed.version || saved.copy !== installed.copy)) stop('reinstalled');
  let writing = Promise.resolve();
  await save();

  function stop(reason) { Object.assign(state, { on: false, reason, starts: 0 }); }
  function save() {
    const text = JSON.stringify(state) + '\n';
    return writing = writing.catch(() => {}).then(async () => {
      const temp = file + '.' + randomBytes(8).toString('hex');
      await writeFile(temp, text, { flag: 'wx', mode: 0o600, flush: true });
      await rename(temp, file);
    });
  }

  const clean = Object.fromEntries(Object.entries(env).filter(([key]) => !/^LGTM_/i.test(key)));
  if (env.LGTM_ADDONS_URL) clean.LGTM_ADDONS_URL = env.LGTM_ADDONS_URL;
  const program = join(resources, 'bin', 'lgtm-runner' + (platform === 'win32' ? '.exe' : ''));
  const load = args => new Promise(resolve => {
    run(program, ['addon', ...args], { windowsHide: true, env: clean, signal, timeout: 45000, killSignal: 'SIGKILL', maxBuffer: 24 << 20 }, (error, output) => {
      try { return resolve(JSON.parse(output)); } catch { /* The program ended without an answer. */ }
      resolve({ error: 'This desktop could not download the add-on.' });
    });
  });
  const status = () => ({ on: state.on, reason: state.reason });
  const actions = {
    /** Every load of the page asks first. A load that never became ready counts as a failed start. */
    async status() {
      if (state.on) {
        if (state.starts >= FAILED_STARTS) stop('failed'); else state.starts++;
        await save();
      }
      return status();
    },
    async set(on) {
      Object.assign(state, { on: on === true, reason: undefined, starts: 0 });
      await save();
      return status();
    },
    /** The page works, so this start did not fail. */
    async ready() {
      if (state.starts) { state.starts = 0; await save(); }
    },
    list: () => load(['list']),
    package(pin) {
      const { gitLink, commit, sha256 } = pin ?? {};
      if (typeof gitLink !== 'string' || !/^https:\/\/\S{1,2000}$/.test(gitLink)) return { error: 'Choose a public HTTPS repository.' };
      if (commit === undefined && sha256 === undefined) return load(['package', gitLink]);
      if (!/^[a-f0-9]{40}$/.test(commit) || !/^[a-f0-9]{64}$/.test(sha256)) return { error: 'The pinned revision is not complete.' };
      return load(['package', gitLink, commit, sha256]);
    },
  };
  return {
    async command(action, value) {
      if (!Object.hasOwn(actions, action)) return { error: 'This desktop does not know the request.' };
      try { return await actions[action](value) ?? {}; } catch { return { error: 'This desktop could not save the choice.' }; }
    },
    /** The person closed Studio, so an unfinished start is not a failure. */
    async closing() { await actions.ready(); },
  };
}
