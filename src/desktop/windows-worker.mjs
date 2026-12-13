// The signed Windows client owns registration, image verification, isolation
// and guest identity. Electron never invokes a shell or wsl.exe itself.
import { existsSync } from 'node:fs';
import { join } from 'node:path';

const prerequisites = 'Use Windows 11 with Windows Subsystem for Linux 2 and mirrored networking enabled. Studio leaves Windows features and network settings unchanged.';
const repair = 'Studio could not verify the dedicated Linux worker. Check its registration and installed version. Studio will leave existing files and distributions in place.';
const isolation = 'The worker could not reach the local server or isolate its work. Check Windows 11 mirrored networking, Linux user namespaces and Bubblewrap. Keep Windows drive mounts and Windows process access disabled in the worker.';
const mismatch = 'The worker belongs to a different server. Its saved enrollment will be preserved.';
const setupError = 'Windows could not set up the Linux worker. Check the packaged image, available disk space and Windows Subsystem for Linux 2. Studio will preserve any partially imported distribution.';

export class WorkerCancelled extends Error {
  name = 'WorkerCancelled';
}

async function status(run) {
  const text = await run(['status'], repair);
  let result;
  try { result = JSON.parse(text); } catch { throw new Error(repair); }
  if (!['ready', 'setup_required', 'unavailable'].includes(result?.state) || typeof result.enrolled !== 'boolean') {
    throw new Error(repair);
  }
  if (result.enrolled && (result.state !== 'ready' || !result.address ||
      !/^[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}$/.test(result.machineId))) throw new Error(repair);
  if (!result.enrolled && (result.address || result.machineId)) throw new Error(repair);
  return result;
}

async function ask(prompt, signal, message, detail, action) {
  signal.throwIfAborted();
  const { response } = await prompt({
    signal, type: action === 'Try again' ? 'warning' : 'question', title: 'LGTM Studio', message,
    detail: detail + '\n\n“Open server only” skips local agents and tests for this launch.',
    buttons: ['Cancel', 'Open server only', action], defaultId: 0, cancelId: 0, noLink: true,
  });
  signal.throwIfAborted();
  if (response !== 1 && response !== 2) throw new WorkerCancelled();
  return response === 2;
}

// Return null only for an explicit server-only choice. A failed check never
// starts a native Windows agent, requests an invitation or replaces the guest.
export async function prepareWorker({ settings, prompt, run, progress, signal }) {
  const image = join(settings.resources, 'worker', 'rootfs.tar');
  const dir = join(settings.data, 'worker');
  for (;;) {
    signal.throwIfAborted();
    progress('Checking the Windows Linux worker…');
    let problem;
    try {
      let current = await status(run);
      if (existsSync(join(settings.clientDir, 'identity.json'))) {
        problem = 'This profile already has a Windows client enrollment. Studio will preserve it. Use the original client or a separate installation for the Linux worker.';
      } else if (current.state === 'setup_required') {
        if (existsSync(dir)) throw new Error(repair);
        if (!existsSync(image) || !existsSync(image + '.sha256')) throw new Error(setupError);
        const consent = await ask(prompt, signal, 'Set up a Linux worker for agents and tests?',
          'Studio will verify the bundled Linux image and import a distribution named LGTM-Studio into your local app data. ' +
          'Its repositories and tools will live in a private Linux home. The worker cannot open Windows drives or launch Windows programs.\n\n' +
          prerequisites, 'Set up Linux worker');
        if (!consent) return null;
        progress('Importing LGTM-Studio. Keep Studio open until setup finishes…');
        await run(['setup', image, dir], setupError);
        signal.throwIfAborted();
        current = await status(run);
      }
      if (!problem && current.state === 'ready') {
        if (current.enrolled && current.address !== settings.serverURL.origin) {
          throw new Error(mismatch);
        }
        progress('Checking isolation for Linux agents and test jobs…');
        await run(['check', settings.serverURL.origin], isolation);
        return {
          enrolled: current.enrolled,
          identity: async () => current.enrolled ? current : status(run),
        };
      }
      if (!problem) {
        problem = /registration|incompatible|private state/i.test(current.message) ? repair : prerequisites;
      }
    } catch (error) {
      if (error instanceof WorkerCancelled || signal.aborted) throw error;
      problem = [repair, setupError, isolation, mismatch].includes(error.message) ? error.message : repair;
    }
    if (!await ask(prompt, signal, 'The Linux worker is unavailable', problem, 'Try again')) return null;
  }
}
