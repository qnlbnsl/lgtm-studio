import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { RunnerService, RunnerState, RunnerInvitationState, FailedRunnerRequestKind } from '@lgtm/api/runners';
import { SignInService, SignInKind, SignInMachineState } from '@lgtm/api/signins';
import { HarnessSettingsService, RunMode, InteractiveSupport } from '@lgtm/api/harness_settings';
import { AgentService } from '@lgtm/api/agents';
import { TestService } from '@lgtm/api/tests';
import { PreviewService } from '@lgtm/api/preview';
import { startWorkspace, refusedStartCall } from './start';

/** Invented machine records, served through the unchanged product contract. */
export function startMachines(state = 'default') {
  const server = startWorkspace();
  const machines = server.list<any>(RunnerService.method.watchRunners).map((m, index) => ({ ...m,
    runsTests: true, runsPreviews: true, testSlots: 4, arch: 'amd64', testMemoryCap: true,
    ...(index === 2 && state !== 'offline' ? { cpuPercent: 12, memoryPercent: 28, connectedAt: timestampFromMs(Date.now() - 3600000) } : {}),
    address: ['desk.example.com', 'builder.example.com', 'notebook.example.com'][index],
    state: state === 'offline' && index === 2 ? RunnerState.OFFLINE : RunnerState.ONLINE,
    lastSeen: timestampFromMs(Date.now() - (state === 'offline' && index === 2 ? 120000 : 0)),
  }));
  if (state === 'waiting' || state === 'start-late') machines.push({ id: 'sample-new', name: state === 'waiting' ? 'sapling.example.com' : 'Sapling',
    state: state === 'waiting' ? RunnerState.WAITING_FOR_APPROVAL : RunnerState.JOINING,
    address: 'sapling.example.com', os: 'Linux', cores: 8, memoryGigabytes: 16, runsAgents: true,
    ...(state === 'start-late' ? { start: { hostName: 'sapling.example.com', approvedAt: timestampFromMs(Date.now() - 120000) } } : {}),
  });
  if (state === 'failed-request') machines[1].failedRequests = [{ id: 'sample-scan', kind: FailedRunnerRequestKind.SCAN_HARNESSES, failedAt: timestampFromMs(Date.now() - 60000) }];
  let invitations = state === 'computer-request' ? [{ id: 'sample-computer', hostName: 'seedling.example.com', hostKey: new Uint8Array(32).fill(9), state: RunnerInvitationState.OPEN, requestedAt: timestampFromMs(Date.now() - 60000) }] : [];
  server.set(RunnerService.method.watchRunners, machines)
    .answer(RunnerService.method.listRunnerInvitations, () => ({ invitations }))
    .answer(RunnerService.method.cancelRunnerInvitation, r => { const invitation = invitations.find(invitation => invitation.id === r.id); if (invitation) invitation.state = RunnerInvitationState.CANCELED; return {}; })
    .answer(RunnerService.method.getRunnerEnrollment, () => ({ local: false, addresses: ['https://orchard.example.com'], activeAddress: 'https://orchard.example.com', installerSha256: 'a'.repeat(64) }))
    .answer(RunnerService.method.renameRunner, r => { server.change(RunnerService.method.watchRunners, r.id, { name: r.name }); return {}; })
    .answer(RunnerService.method.removeRunner, r => { server.remove(RunnerService.method.watchRunners, r.id); return {}; })
    .answer(RunnerService.method.approveRunner, r => { server.change(RunnerService.method.watchRunners, r.id, { name: r.name, state: RunnerState.JOINING, start: { hostName: 'sapling.example.com', approvedAt: timestampFromMs(Date.now()) } }); return {}; })
    .answer(RunnerService.method.scanRunnerHarnesses, () => ({}))
    .answer(SignInService.method.listRegistryAgents, () => ({ agents: [{"id": "claude-acp", "name": "Claude Agent", "version": "0.117.0"}, {"id": "codex-acp", "name": "Codex", "version": "2.14.0"}, {"id": "antigravity-acp", "name": "Google Antigravity", "version": "1.5.2"}, {"id": "cursor", "name": "Cursor", "version": "2026.12.10"}] }));
  server.set(AgentService.method.watchAgents, server.list<any>(AgentService.method.watchAgents).map(agent => ({ ...agent, worktreePath: '/work/sample-trees/' + agent.id, signInId: agent.harness + '-work' })));
  server.set(SignInService.method.watchSignIns, server.list<any>(SignInService.method.watchSignIns).map(x => ({ ...x, kind: SignInKind.SUBSCRIPTION, machines: machines.filter(m => m.id !== 'sample-new').map(m => ({ runnerId: m.id, state: m.id === 'laptop' ? SignInMachineState.NO_SESSION : SignInMachineState.WORKS })) })));
  server.set(SignInService.method.watchSignInMethods, [{ harness: 'claude', kinds: [SignInKind.SUBSCRIPTION] }, { harness: 'codex', kinds: [SignInKind.SUBSCRIPTION] }]);
  (server as any).services = [...(server as any).services, HarnessSettingsService, TestService, PreviewService];
  server.set(HarnessSettingsService.method.watchHarnessSettings, [{ harnesses: ['claude', 'codex', 'antigravity', 'cursor', 'opencode'].map(harness => ({ harness, runMode: RunMode.ACP, interactiveSupport: InteractiveSupport.AVAILABLE })) }])
    .answer(HarnessSettingsService.method.setHarnessSettings, r => { server.save(HarnessSettingsService.method.watchHarnessSettings, r.settings!); return { settings: r.settings }; });
  server.set(TestService.method.watchTestRuns, []).set(TestService.method.watchTestBell, []).set(PreviewService.method.watchPreviews, []);
  server.answer(RunnerService.method.setRunnerRoles, r => { server.change(RunnerService.method.watchRunners, r.id, { runsAgents: r.runsAgents, runsTests: r.runsTests, runsPreviews: r.runsPreviews, testSlots: r.testSlots }); return {}; });
  if (state === 'registry-error') refusedStartCall(server, SignInService.method.listRegistryAgents);
  return server;
}
