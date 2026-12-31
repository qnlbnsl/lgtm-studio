import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { AgentService } from '@lgtm/api/agents';
import {
  HarnessSettingsService, HarnessUpdateState as State, HarnessUpdateStep as Step,
  type FollowHarnessUpdateResponseSchema, type HarnessMachineUpdateSchema,
} from '@lgtm/api/harness_settings';
import { ProjectService } from '@lgtm/api/projects';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { controlledWatch } from '../repository-server';
import { StudioServer } from './server';

const { method } = HarnessSettingsService;
const at = (seconds: number) => timestampFromMs((1000 + seconds) * 1000);
const versions = { fromVersion: '0.171.0', toVersion: '0.172.0' };
const machine = (machineName: string) => ({ machineName, runnerId: machineName.toLowerCase().replaceAll(' ', '-'), ...versions });
const finished = (name: string, seconds: number, agents = 0) => ({
  ...machine(name), state: State.UPDATED, startedAt: at(41 - seconds), endedAt: at(41), agentsTotal: agents, agentsRestarted: agents,
});
const restarting = (agentsRestarted: number) => ({
  ...machine('Buildserver'), state: State.RUNNING, step: Step.RESTART_AGENTS, startedAt: at(0),
  downloadedAt: at(6), modelsCheckedAt: at(17), agentsTotal: 8, agentsRestarted,
});
const downloading = { ...machine('MacBook'), state: State.RUNNING, step: Step.DOWNLOAD, startedAt: at(0), downloadPercent: 45 };
const errored = { ...downloading, state: State.ERRORED, endedAt: at(41) };
const mini = finished('Mac mini', 19);
export const updating = [restarting(3), downloading, mini];
export const withError = [finished('Buildserver', 124, 8), errored, mini];
export const complete = [withError[0], finished('MacBook', 58, 1), mini];
export const eight = [
  restarting(5), finished('Build 2', 72, 3), finished('Build 3', 22), { ...errored, ...machine('Build 4') },
  { ...downloading, ...machine('Build 5') },
  { ...downloading, step: Step.CHECK_MODELS, startedAt: at(28), downloadedAt: at(37) },
  mini, finished('Mac Studio', 49, 2),
];

/** The server keeps the latest snapshot even while the dialog is closed. */
export function harnessUpdateServer() {
  const feed = controlledWatch<MessageInitShape<typeof FollowHarnessUpdateResponseSchema>>();
  const followed: string[] = [];
  let machines: MessageInitShape<typeof HarnessMachineUpdateSchema>[] = updating;
  const snapshot = () => ({ machines, serverTime: at(41) });
  const show = (next: typeof machines) => {
    machines = next;
    for (const attempt of feed.attempts) if (!attempt.aborted) attempt.send(snapshot());
  };
  const retry = Promise.withResolvers<void>();
  const server = new StudioServer([ProjectService, AgentService, HarnessSettingsService])
    .set(RunnerService.method.watchRunners, updating.map(({ runnerId, machineName }) => ({
      id: runnerId, name: machineName, state: RunnerState.ONLINE, harnessesScanned: true, runsAgents: true,
      harnesses: [{ harness: 'codex', version: versions.fromVersion }],
    })))
    .answer(method.updateHarness, () => ({ updateId: 'update-codex' }))
    .answer(method.retryHarnessUpdate, async ({ runnerId }) => {
      await retry.promise;
      show(machines.map((row) => row.runnerId === runnerId ? {
        ...row, state: State.RUNNING, step: Step.DOWNLOAD, startedAt: at(41), endedAt: undefined, downloadPercent: 0,
      } : row));
      return {};
    })
    .use((router) => {
      router.rpc(method.followHarnessUpdate, ({ updateId }, { signal }) => {
        followed.push(updateId);
        const stream = feed.read(signal);
        feed.attempts.at(-1)!.send(snapshot());
        return stream;
      });
      return [method.followHarnessUpdate];
    });
  return Object.assign(server, { updates: feed, followed, show, acceptRetry: retry.resolve });
}
