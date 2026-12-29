import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { StudioServer, prepare, website } from '../host/runtime';
import { startSteps } from './start-steps';
import { Code, ConnectError } from '@connectrpc/connect';
import { AgentService } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { SettingsService } from '@lgtm/api/settings';
import { SignInService, SignInKind, SignInMachineState } from '@lgtm/api/signins';
import { ConnectionService, GithubMode, GithubAccountKind, GithubSignInState } from '@lgtm/api/connections';
import { sampleModels } from '../../../client/ui/e2e/support/studio/models';
import { waitingStartCall, refusedStartCall } from './start';

/** Fresh invented server; no existing repositories, projects or agent activity. */
export function setupWorkspace(page: string, state = 'default') {
  const server = new StudioServer([AgentService, ProjectService, SettingsService, SignInService, ConnectionService]);
  const settingsPage = page === 'settings-models';
  const signed = state !== 'none-signed-in';
  const approving = state === 'machine-approving' || state === 'approval-failed';
  const models = sampleModels(signed ? ['claude', 'codex'] : []);
  const settings = { revision: 1n, firstRunDone: settingsPage, phoneOfferDismissed: true };
  server.set(RunnerService.method.watchRunners, approving ? [{ id: 'sample-pending', name: 'Sample workstation', hostsServer: true, state: RunnerState.WAITING_FOR_APPROVAL }] : [{ id: 'studio', name: 'Sample workstation', state: RunnerState.ONLINE, hostsServer: true, workspace: '~/sample-work', os: 'Linux', agentLimit: 4, harnessesScanned: true, harnesses: [{ harness: 'claude', version: '2.4.1' }, { harness: 'codex', version: '0.172.0' }] }])
    .set(ProjectService.method.watchRepositories, [])
    .set(ProjectService.method.watchProjects, [])
    .set(AgentService.method.watchAgents, [])
    .set(AgentService.method.watchHarnessChoices, [])
    .set(SignInService.method.watchSignInMethods, [])
    .set(SignInService.method.watchSignIns, signed && !approving ? ['claude', 'codex'].map(harness => ({ id: harness + '-sample', harness, name: 'Sample account', enabled: true, kind: SignInKind.KEY, machines: [{ runnerId: 'studio', state: SignInMachineState.WORKS }] })) : [])
    .set(SettingsService.method.watchServiceSettings, [{ settings }])
    .answer(SettingsService.method.setServiceSettings, ({ settings: next }) => { server.save(SettingsService.method.watchServiceSettings, { settings: next }); return { settings: next }; })
    .answer(SettingsService.method.listSessionReports, () => ({ reports: [], suggestions: [] }))
    .answer(RunnerService.method.listRunnerInvitations, () => ({ invitations: [] }))
    .answer(SignInService.method.listRegistryAgents, () => ({ agents: [{ id: 'claude-acp', name: 'Claude Code', version: '2.4.1' }, { id: 'codex-acp', name: 'Codex', version: '0.172.0' }] }))
    .answer(ProjectService.method.scanFolders, ({ folders }) => ({ folders: folders.map(path => ({ path, resolvedPath: '/sample/work', repositories: [{ path: '/sample/work/orchard', name: 'orchard', branch: 'main', clean: true }, { path: '/sample/work/meadow', name: 'meadow', branch: 'main', clean: true }] })) }))
    .answer(ProjectService.method.listFolders, () => ({ resolvedPath: '/sample/work', folders: [{ name: 'orchard', isRepository: true }, { name: 'meadow', isRepository: true }] }))
    .answer(ProjectService.method.addRepository, ({ path }) => {
      if (state === 'failed' && path.endsWith('meadow')) throw new ConnectError('The sample folder is unavailable.', Code.PermissionDenied);
      const name = path.split('/').pop()!;
      const repository = { id: name, name, mainBranch: 'main', tracked: true, folders: [{ id: name + '-folder', runnerId: 'studio', resolvedPath: path }] };
      server.save(ProjectService.method.watchRepositories, repository);
      return { repository, folder: repository.folders[0] };
    })
    .answer(ProjectService.method.trackRepository, ({ link }) => { const repository = { id: 'sample-clone', name: link.split('/').pop()!.replace(/\.git$/, ''), tracked: true, cloneLink: link }; server.save(ProjectService.method.watchRepositories, repository); return { repository }; })
    .answer(ProjectService.method.setUpRepository, ({ repositoryId, name }) => { server.change(ProjectService.method.watchRepositories, repositoryId, { mainBranch: 'main', folders: [{ id: repositoryId + '-folder', runnerId: 'studio', resolvedPath: '/sample/work/' + name }] }); return {}; })
    .answer(ConnectionService.method.listGitHubAccounts, () => ({ accounts: state === 'github-list' ? [{ login: 'sample-orchard', connectedBy: GithubMode.SIGN_IN, kind: GithubAccountKind.ORGANIZATION, repositoryCount: 1 }] : [], modeInUse: GithubMode.SIGN_IN }))
    .answer(ConnectionService.method.searchGitHubRepositories, () => ({ repositories: [{ login: 'sample-orchard', fullName: 'sample-orchard/orchard', description: 'Invented sample repository', defaultBranch: 'main', httpsLink: 'https://code.invalid/sample-orchard/orchard' }] }))
    .answer(ConnectionService.method.startGitHubSignIn, () => ({ signInId: '11111111-1111-4111-8111-111111111111', userCode: 'SAMP-LEAF', verificationUri: 'https://code.invalid/device', expiresAt: timestampFromMs(Date.now() + 900000), intervalSeconds: 30 }))
    .answer(ConnectionService.method.getGitHubSignIn, () => ({ state: GithubSignInState.WAITING }))
    .answer(ConnectionService.method.cancelGitHubSignIn, () => ({}));
  if (approving) {
    if (state === 'machine-approving') waitingStartCall(server, RunnerService.method.approveRunner);
    else refusedStartCall(server, RunnerService.method.approveRunner, Code.PermissionDenied);
  }
  if (state === 'registry-error') refusedStartCall(server, SignInService.method.listRegistryAgents);
  if (state === 'github-failed') refusedStartCall(server, ConnectionService.method.startGitHubSignIn);
  if (state === 'adding') waitingStartCall(server, ProjectService.method.addRepository);
  if (state === 'loading') waitingStartCall(server, SettingsService.method.watchModelDefaults);
  else if (state === 'error') refusedStartCall(server, SettingsService.method.watchModelDefaults);
  else server.use(router => { models.register(router, () => {}); return [SettingsService.method.watchModelDefaults, SettingsService.method.setModelDefaults]; });
  return { server, models };
}

export async function mount(page: string, state = 'default') {
  const settings = page === 'settings-models';
  prepare('light', settings ? '/settings?section=models' : '/setup');
  sessionStorage.setItem('lgtm:welcome-passed', '1');
  sessionStorage.setItem('lgtm:welcome-path', 'personal');
  const step = page === 'start-setup-done' ? 'repositories' : page.replace('start-setup-', '');
  history.replaceState({ studioSetup: { server: new URL('/', location.href).href.replace(/\/$/, ''), step, reach: 3, tab: state.startsWith('github') ? 'github' : ['link', 'name-error'].includes(state) ? 'link' : 'folders', machine: 'studio' } }, '');
  const { server, models } = setupWorkspace(page, state);
  await website(server);
  if (state === 'none-signed-in') await startSteps([{ selector: '.gs-foot .primary', action: 'click' }]);
  if (state === 'sign-in-dialog') await startSteps([{ selector: '.gs-row:nth-child(2)[data-installed] .btn', action: 'click' }]);
  if (state === 'github-code' || state === 'github-failed') await startSteps([{ selector: '#gs-panel-github .gs-row .btn', action: 'click' }]);
  if (state === 'name-error') await startSteps([{ selector: '#gs-link', action: 'type', value: 'https://code.invalid/sample/orchard.git' }, { selector: '#gs-clone-name', action: 'type', value: '..' }]);
  if (page === 'start-setup-done') {
    await startSteps([{ selector: '.gs-pick-row:nth-child(1)', action: 'click' }, { selector: '.gs-pick-row:nth-child(2)', action: 'click' }, { selector: '.gs-foot .primary', action: 'click' }]);
    await startSteps([{ selector: '.gs-steps li:nth-child(4)[aria-current=step] .mark', action: 'click' }]);
    await startSteps([{ selector: '.gs-foot .primary', action: 'click' }, { selector: '.gs-steps li:nth-child(5)[aria-current=step] .mark', action: 'click' }]);
  }
  if (state === 'compare-dialog') await startSteps([{ selector: '.model-secondary-actions .model-text-action:first-of-type', action: 'click' }]);
  if (state === 'reset-dialog') await startSteps([{ selector: '.model-reset-all', action: 'click' }]);
  if (state === 'changed-elsewhere') {
    await startSteps([{ selector: '.model-reset-all', action: 'click' }, { selector: '[role=dialog] .primary', action: 'click' }]);
    await startSteps([{ selector: '.model-save-actions .ghost:not(:disabled)' }]);
    models.setHarnesses(['claude']);
  }
}

/** Optional reproducible click walk, exercised only by the observation query. */
export async function walkSetupHome() {
  await startSteps([
    { selector: '.gs-foot .primary', action: 'click' },
    { selector: '.model-save-actions .btn:first-child', action: 'click' },
    { selector: '.gs-foot .primary', action: 'click' },
    { selector: '.model-save-actions .primary', action: 'click' },
    { selector: '#gs-tab-folders', action: 'focus' },
    { selector: '.gs-foot button:nth-of-type(2)', action: 'click' },
    { selector: '.gs-steps li:nth-child(4)[aria-current] .mark', action: 'focus' },
    { selector: '.gs-foot .ghost:first-child', action: 'click' },
    { selector: '#gs-tab-folders', action: 'focus' },
    { selector: '.gs-foot button:nth-of-type(2)', action: 'click' },
    { selector: '.gs-steps li:nth-child(4)[aria-current] .mark', action: 'focus' },
    { selector: '.gs-foot .primary', action: 'click' },
    { selector: '.gs-steps li:nth-child(5)[aria-current] .mark', action: 'focus' },
    { selector: '.gs-foot .ghost:last-child', action: 'click' },
  ]);
}
