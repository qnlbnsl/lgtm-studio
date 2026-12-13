// The signed Windows client owns registration, image verification, isolation
// and guest identity. Electron never invokes a shell or wsl.exe itself.
import { existsSync } from 'node:fs';
import { mkdir } from 'node:fs/promises';
import { dirname, join } from 'node:path';

const prerequisites = 'Use Windows 11 with Windows Subsystem for Linux 2 and mirrored networking enabled. Studio leaves Windows features and network settings unchanged.';
const repair = 'Studio could not verify the dedicated Linux worker. Check whether another Studio client is using it, then check its registration and installed version. Studio will leave existing files and distributions in place.';
const isolation = 'The worker could not reach the local server or isolate its work. Check Windows 11 mirrored networking, Linux user namespaces and Bubblewrap. Keep Windows drive mounts and Windows process access disabled in the worker.';
const mismatch = 'The worker belongs to a different server. Its saved enrollment will be preserved.';
const setupError = 'Windows could not set up the Linux worker. Check the packaged image, available disk space and Windows Subsystem for Linux 2. Studio will preserve any partially imported distribution.';
const upgradeError = 'Studio could not confirm the Linux worker update. Wait for any running worker to finish and check the packaged image and worker registration before retrying. Studio will keep the existing distribution.';
const stillBusy = 'The Linux worker is still in use. Let running work finish or close the other Studio client before retrying.';
const retryError = 'Studio could not confirm that the agents ended and the worker updated. Check for ongoing work before retrying. Some agents may have stopped.';
const locationError = 'Studio needs a private Local AppData folder on a local Windows drive to import the Linux worker.';

export class WorkerCancelled extends Error {
  name = 'WorkerCancelled';
}

async function status(run) {
  const text = await run(['status'], repair);
  let result;
  try { result = JSON.parse(text); } catch { throw new Error(repair); }
  if (!['ready', 'setup_required', 'upgrade_required', 'unavailable'].includes(result?.state) || typeof result.enrolled !== 'boolean') {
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

async function updateWorker(prompt, signal, run, progress, upgradeId) {
  const args = ['upgrade'];
  if (upgradeId !== undefined) {
    if (typeof upgradeId !== 'string' || !/^[a-f0-9]{64}$/.test(upgradeId)) throw new Error(repair);
    args.push('--request', upgradeId);
  }
  progress('Updating the Linux worker. Keep Studio open until the update finishes…');
  const result = await run(args, upgradeError);
  if (result === '') return true;
  const busy = /^worker-busy ([a-f0-9]{64})$/.exec(result);
  if (!upgradeId || !busy) throw new Error(upgradeError);
  if (!await ask(prompt, signal, 'The Linux worker is still in use',
    'You can cancel and let running work finish. Ending all remaining Studio agents in this worker will interrupt their work and may lose unsaved changes. Studio will then retry the update once.',
    'End agents and retry')) return false;
  progress('Ending remaining Studio agents and retrying the Linux worker update…');
  const retry = await run(['upgrade', '--end-agents', busy[1]], retryError);
  if (retry === result) throw new Error(stillBusy);
  if (retry !== '') throw new Error(retryError);
  return true;
}

// Return null only for an explicit server-only choice. A failed check never
// starts a native Windows agent, requests an invitation or replaces the guest.
export async function prepareWorker({ settings, prompt, run, progress, signal }) {
  const image = join(settings.resources, 'worker', 'rootfs.tar');
  const dir = settings.workerDir;
  for (;;) {
    signal.throwIfAborted();
    progress('Checking the Windows Linux worker…');
    let problem;
    try {
      let current = await status(run);
      if (existsSync(join(settings.clientDir, 'identity.json'))) {
        problem = 'This profile already has a Windows client enrollment. Studio will preserve it. Use the original client or a separate installation for the Linux worker.';
      } else if (current.state === 'setup_required' || current.state === 'upgrade_required') {
        const upgrade = current.state === 'upgrade_required';
        if (!upgrade && !dir) throw new Error(locationError);
        if (!upgrade && (existsSync(dir) || existsSync(join(settings.data, 'worker')))) throw new Error(repair);
        if (!existsSync(image) || !existsSync(image + '.sha256')) throw new Error(upgrade ? upgradeError : setupError);
        const consent = upgrade ? await ask(prompt, signal, 'Update the Linux worker for this version of Studio?',
          'Studio will verify the bundled image and replace only the worker client executable. It will keep the existing distribution, enrollment, repositories and Linux home.',
          'Update Linux worker') : await ask(prompt, signal, 'Set up a Linux worker for agents and tests?',
          'Studio will verify the bundled Linux image and import a distribution named LGTM-Studio into your local app data. ' +
          'Its repositories and tools will live in a private Linux home. The worker cannot open Windows drives or launch Windows programs.\n\n' +
          prerequisites, 'Set up Linux worker');
        if (!consent) return null;
        if (upgrade) {
          if (!await updateWorker(prompt, signal, run, progress, current.upgradeId)) return null;
        } else {
          progress('Importing LGTM-Studio. Keep Studio open until setup finishes…');
          await mkdir(dirname(dir), { recursive: true, mode: 0o700 });
          await run(['setup', image, dir], setupError);
        }
        signal.throwIfAborted();
        current = await status(run);
        if (current.state !== 'ready') throw new Error(upgrade ? upgradeError : repair);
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
      problem = [repair, setupError, upgradeError, stillBusy, retryError, locationError, isolation, mismatch].includes(error.message) ? error.message : repair;
    }
    if (!await ask(prompt, signal, 'The Linux worker is unavailable', problem, 'Try again')) return null;
  }
}
