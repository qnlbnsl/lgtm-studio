import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { website } from '../host/runtime';
import { startWorkspace, waitingStartCall, refusedStartCall } from './start';
import { setupWorkspace } from './start-setup';
import { startSteps } from './start-steps';
import { AddonService } from '@lgtm/api/addons';
import { BrowserService } from '@lgtm/api/browser';
import { ConnectionService, GithubMode, GithubAccountKind } from '@lgtm/api/connections';
import { SettingsService } from '@lgtm/api/settings';
import { Code, ConnectError } from '@connectrpc/connect';

const backup = { version: 1, siteCheckIntervalSeconds: 20, checklist: { harnesses: ['claude', 'codex'], repositories: [{ letters: 'LS', tracked: true }] } };
export async function mount(page: string, state = 'default') {
  const setup = page === 'start-setup-addons';
  const section = page.replace('settings-', '');
  if (setup) {
    sessionStorage.setItem('lgtm:welcome-passed', '1');
    sessionStorage.setItem('lgtm:welcome-path', 'personal');
    history.replaceState({ studioSetup: { server: new URL('/', location.href).href.replace(/\/$/, ''), step: 'addons', reach: 3, machine: 'studio', tab: 'folders' } }, '');
  }
  const server = setup ? setupWorkspace('start-setup-addons').server : startWorkspace();
  const discovery = server as unknown as { services: any[] };
  for (const service of [AddonService, BrowserService]) if (!discovery.services.includes(service)) discovery.services = [...discovery.services, service];
  let address = state === 'connected' ? '127.0.0.1:9222' : '';
  let local = false, remembered = 2;
  if (section === 'chrome') window.studioBrowserAgent = { canOpen: true, connected: state === 'remote', async command(action, value) {
    if (action === 'connect') {
      if (typeof value !== 'string' || !/^(127\.0\.0\.1|\[::1\]):[0-9]{1,5}$/.test(value) || Number(value.slice(value.lastIndexOf(':') + 1)) < 1 || Number(value.slice(value.lastIndexOf(':') + 1)) > 65535) return { error: 'Use a loopback Chrome debugging address and port.' };
      if (state === 'error') return { error: 'Could not connect to the selected browser.' };
      address = value;
    }
    if (action === 'disconnect') address = '';
    if (action === 'trust-local') local = !!value;
    if (action === 'forget') remembered = 0;
    return { address, local, remembered, tabs: [] };
  } };
  // Small invented catalog. The live watch publishes every approved mutation.
  // Built-ins follow builtins.go and voice.go; only the declarative widget is community content.
  const usageView = { from: 'usage', groupBy: 'project', sort: [{ field: 'tokens', direction: 'desc' }], small: { drawing: { case: 'figure', value: { aggregate: { case: 'sum', value: 'tokens' }, line: 'Tokens in 7 days' } } }, medium: { drawing: { case: 'bars', value: { label: 'group', value: 'tokens', limit: 5 } } }, large: { drawing: { case: 'bars', value: { label: 'group', value: 'tokens', limit: 12 } } } };
  const communityWidget = (id: string, name: string) => ({ id, listed: true, manifest: { schema: 1, id, name, kind: 'widget', version: '1.0.0', studio: '>=0.1.0', by: 'Sample team', line: 'Show the latest project requests.', may: ['requests.read'], provides: { widgets: [{ id: 'requests', name, sizes: ['M'], size: 'M', view: { from: 'requests', medium: { drawing: { case: 'list', value: { text: '{title}', end: '{asked}' } } } } }] } } });
  const addons: any[] = [
    { id: 'studio-usage', shipped: true, manifest: { schema: 1, id: 'studio-usage', name: 'Usage', kind: 'widget', version: '1.0.0', by: 'LGTM Studio', studio: '>=0.1.0', line: 'Compare token usage by project over the last seven days.', may: ['usage.read'], provides: { widgets: [{ id: 'usage', name: 'Usage', sizes: ['S', 'M', 'L'], size: 'M', view: usageView }] } }, installed: { desired: 'off', effective: 'off', version: '1.0.0', origin: 'shipped', sourceLabel: 'Ships with Studio', runsOn: { where: 'browser' } } },
    { id: 'studio-chatgpt-voice', shipped: true, listed: true, manifest: { schema: 1, id: 'studio-chatgpt-voice', name: 'GPT Live', kind: 'voice', version: '1.0.0', by: 'LGTM Studio', studio: '>=0.1.0', line: 'Talk to a lead and hear its answers.', may: ['microphone', 'conversation.read', 'agents.message'], network: [{ host: 'api.openai.com', to: 'OpenAI', sends: 'Call audio, transcripts, authorized agent messages and work status' }], key: { label: 'OpenAI API key', vendor: 'OpenAI', pattern: '^\\S+$' }, run: { where: 'browser' }, provides: { composer: [{ id: 'talk', does: 'talk', speaks: true, voices: ['marin', 'cedar', 'coral', 'ash', 'ballad', 'alloy', 'sage'] }] } } },
    communityWidget('sample-status', 'Sample status'),
  ];
  const approved = new Set(['studio-usage']);
  const sources = new Map<string, any>();
  const listeners = new Set<(frame: any) => void>();
  const publish = (row: any) => { for (const send of listeners) send({ change: { case: 'saved', value: row } }); };
  const planFor = (row: any) => ({ digest: 'sample-approval-' + row.id, version: row.manifest.version, activations: [{ id: row.id, name: row.manifest.name }], newPermissions: row.manifest.may, newNetwork: row.manifest.network ?? [], keysNeeded: row.manifest.key ? [row.id] : [] });
  const activate = (request: any) => {
    const row = addons.find(a => a.id === request.id) ?? sources.get(request.id);
    if (!row) throw new ConnectError('The sample add-on is unavailable.', Code.NotFound);
    const approval = request.on !== false && !approved.has(row.id) && (row.manifest.key || sources.has(row.id));
    if (approval && !request.approve) return { staged: planFor(row) };
    if (approval && request.approve !== planFor(row).digest) throw new ConnectError('The add-on approval has changed. Review it again.', Code.FailedPrecondition);
    const on = request.on !== false;
    row.installed = { ...row.installed, desired: on ? 'on' : 'off', effective: !on ? 'off' : row.manifest.key && !row.installed?.key?.has ? 'needs_key' : 'on', version: row.manifest.version, origin: row.shipped ? 'shipped' : sources.has(row.id) ? 'git' : 'index', sourceLabel: row.shipped ? 'Ships with Studio' : sources.has(row.id) ? 'https://addons.example.com/sample-source.git' : 'Add-on list', runsOn: { where: 'browser' }, ...(row.manifest.key ? { key: row.installed?.key ?? { has: false } } : {}) };
    if (on) approved.add(row.id);
    if (sources.has(row.id)) { addons.push(row); sources.delete(row.id); }
    publish(row); return {};
  };
  const answerAddon = (method: any, reply: any) => server.use(router => { router.rpc(method, reply); return [method]; });
  server.use(router => { router.rpc(AddonService.method.watchAddons, async function* (_, { signal }) {
    const queue: any[] = [{ change: { case: 'all', value: { addons, recommended: ['sample-status'], index: { state: 'current' } } } }];
    let wake = () => {}; const send = (frame: any) => { queue.push(frame); wake(); };
    listeners.add(send); signal.addEventListener('abort', () => wake(), { once: true });
    try { while (!signal.aborted) { if (queue.length) yield queue.shift(); else await new Promise<void>(resolve => { wake = resolve; }); } } finally { listeners.delete(send); }
  }); return [AddonService.method.watchAddons]; })
;
  answerAddon(AddonService.method.addAddon, activate); answerAddon(AddonService.method.setAddonOn, activate);
  answerAddon(AddonService.method.reportAddonCatalog, () => ({}));
  answerAddon(AddonService.method.removeAddon, (request: any) => { const i = addons.findIndex(a => a.id === request.id); if (i >= 0) { addons[i].installed = undefined; publish(addons[i]); } return {}; });
  answerAddon(AddonService.method.addAddonFromSource, () => {
    if (addons.some(row => row.id === 'sample-source')) throw new ConnectError('An add-on with this identifier already exists.', Code.FailedPrecondition);
    const row = { ...communityWidget('sample-source', 'Sample source'), listed: false };
    sources.set(row.id, row); return { id: row.id, staged: planFor(row) };
  });
  answerAddon(AddonService.method.saveAddonKey, (request: any) => {
    const row = addons.find(row => row.id === request.id);
    if (!row?.installed || !row.manifest.key || !/^\S+$/.test(request.value)) throw new ConnectError('Enter a valid add-on key.', Code.InvalidArgument);
    row.installed.key = { has: true, hint: '…' + request.value.slice(-4) };
    row.installed.effective = row.installed.desired === 'on' ? 'on' : 'off'; publish(row); return {};
  });
  answerAddon(AddonService.method.removeAddonKey, (request: any) => {
    const row = addons.find(row => row.id === request.id);
    if (!row?.installed) throw new ConnectError('The sample add-on is unavailable.', Code.NotFound);
    row.installed.key = { has: false }; row.installed.effective = row.installed.desired === 'on' ? 'needs_key' : 'off'; publish(row); return {};
  });
  if ((setup || section === 'addons') && state === 'loading') waitingStartCall(server, AddonService.method.watchAddons);
  if (section === 'addons' && state === 'load-error') refusedStartCall(server, AddonService.method.watchAddons);
  if ((setup || section === 'addons') && state === 'not-offered') server.withdraw(AddonService);
  let accounts: any[] = state === 'empty' ? [] : [{ login: 'sample-orchard', connectedBy: GithubMode.TOKEN, kind: GithubAccountKind.ORGANIZATION, connectedAt: timestampFromMs(Date.now() - 86400000), refused: state === 'refused' }];
  server.answer(ConnectionService.method.listGitHubAccounts, () => ({ accounts, modeInUse: GithubMode.TOKEN }))
    .answer(ConnectionService.method.connectGitHub, () => { const account = { login: 'sample-meadow', connectedBy: GithubMode.TOKEN, kind: GithubAccountKind.PERSONAL, connectedAt: timestampFromMs(Date.now()) }; accounts.push(account); return { account }; })
    .answer(ConnectionService.method.disconnectGitHub, request => { accounts = accounts.filter(a => a.login !== request.login); return {}; });
  refusedStartCall(server, ConnectionService.method.startGitHubApp, Code.Unavailable);
  if (section === 'connections' && state === 'error') refusedStartCall(server, ConnectionService.method.listGitHubAccounts, Code.Unavailable);
  server.answer(SettingsService.method.getPortableSetup, () => ({ setup: backup }))
    .answer(SettingsService.method.restorePortableSetup, request => {
      const record = server.list<any>(SettingsService.method.watchServiceSettings)[0];
      if ((request.clearChecklist && (request.setup || request.replaceChecklist)) || (!request.clearChecklist && !request.setup)) throw new ConnectError('Choose a valid setup change.', Code.InvalidArgument);
      if (request.baseRevision !== record.settings.revision || !!record.settings.setupChecklist !== (request.replaceChecklist || request.clearChecklist)) throw new ConnectError('Settings changed during review.', Code.Aborted);
      const settings = { ...record.settings, revision: record.settings.revision + 1n, siteCheckIntervalSeconds: request.setup?.siteCheckIntervalSeconds ?? record.settings.siteCheckIntervalSeconds, setupChecklist: request.clearChecklist ? undefined : request.setup!.checklist };
      server.save(SettingsService.method.watchServiceSettings, { ...record, settings }); return { revision: settings.revision };
    });
  await website(server);
  if (state === 'no-match') await startSteps([{ selector: setup ? '.gs-search' : '.addons-search input', action: 'type', value: 'No sample matches' }]);
  if (section === 'addons' && ['panel', 'approval'].includes(state)) {
    await startSteps([{ selector: '.addons-row-button[title^="GPT Live"]', action: 'click' }]);
    if (state === 'approval') await startSteps([{ selector: '.addons-panel-actions .primary', action: 'click' }]);
  }
  if (setup && state === 'approval-dialog') await startSteps([{ selector: '.ad-kinds button:nth-child(4)', action: 'click' }, { selector: '.ad-cards .btn[aria-label="Add GPT Live"]', action: 'click' }]);
  if (section === 'chrome' && state === 'error') await startSteps([{ selector: '.external-chrome form button[type=submit]', action: 'click' }]);
  if (state === 'source-dialog') await startSteps([{ selector: setup ? '.gs-agents-foot .btn' : '.addons-head-actions > button:nth-child(2)', action: 'click' }]);
  if (section === 'connections' && state === 'connect-dialog') await startSteps([{ selector: '.cn-head .btn', action: 'click' }]);
  if (section === 'backup' && state !== 'default') {
    await startSteps([{ selector: '#setup-file:not(:disabled)' }]);
    const transfer = new DataTransfer();
    transfer.items.add(new File([state === 'invalid-file' ? '{invalid sample' : JSON.stringify(backup)], 'sample-backup.json', { type: 'application/json' }));
    const input = document.querySelector<HTMLInputElement>('#setup-file')!; input.files = transfer.files; input.dispatchEvent(new Event('change', { bubbles: true }));
    if (state === 'changed') { await startSteps([{ selector: '.portable-backup .svc-card h2' }]); const record = server.list<any>(SettingsService.method.watchServiceSettings)[0]; server.save(SettingsService.method.watchServiceSettings, { ...record, settings: { ...record.settings, revision: record.settings.revision + 1n } }); }
  }

}
