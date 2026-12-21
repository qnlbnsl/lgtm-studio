// The website's side of the contract in src/contracts.
//
// This file is the only one that knows how a call reaches the server. Every screen calls a
// typed client from here, and the server may be the real one, the mock server on a port, or
// the sample engine inside this page.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import { createClient, createRouterTransport, type Client, type Transport } from '@connectrpc/connect';
import { createConnectTransport } from '@connectrpc/connect-web';
import { ActionService } from '@lgtm/api/actions';
import { AgentFilesService } from '@lgtm/api/agent_files';
import { AddonService, HomeService } from '@lgtm/api/addons';
import { AgentService } from '@lgtm/api/agents';
import { ArchitectureService } from '@lgtm/api/architecture';
import { BrowserService } from '@lgtm/api/browser';
import { ChatService } from '@lgtm/api/chats';
import { FileService, GitService } from '@lgtm/api/checkouts';
import { ClientService } from '@lgtm/api/clients';
import { ConnectionService } from '@lgtm/api/connections';
import { HarnessSettingsService } from '@lgtm/api/harness_settings';
import { MapService } from '@lgtm/api/map';
import { MockupService } from '@lgtm/api/mockups';
import { NotificationService } from '@lgtm/api/notifications';
import { PreviewService } from '@lgtm/api/preview';
import { ProjectService } from '@lgtm/api/projects';
import { RequestService } from '@lgtm/api/requests';
import { SessionService, type GetServerResponse } from '@lgtm/api/session';
import { SettingsService } from '@lgtm/api/settings';
import { SignInService } from '@lgtm/api/signins';
import { TerminalService } from '@lgtm/api/terminals';
import { TestService } from '@lgtm/api/tests';
import { UsageService } from '@lgtm/api/usage';
import { WorkService } from '@lgtm/api/work';
import { WorkflowService } from '@lgtm/api/workflows';
import { SAMPLE } from './address';
import { offersSharedStreams, sharingTransport } from './shared-streams';
import { t } from '../texts';

/** The revision of the contract this website speaks. */
export const CONTRACT = WEB_CONTRACT;
export interface Api {
  session: Client<typeof SessionService>;
  addons: Client<typeof AddonService>;
  home: Client<typeof HomeService>;
  clients: Client<typeof ClientService>;
  harnessSettings: Client<typeof HarnessSettingsService>;
  maps: Client<typeof MapService>;
  architecture: Client<typeof ArchitectureService>;
  mockups: Client<typeof MockupService>;
  notifications: Client<typeof NotificationService>;
  previews: Client<typeof PreviewService>;
  projects: Client<typeof ProjectService>;
  agents: Client<typeof AgentService>;
  browser: Client<typeof BrowserService>;
  chats: Client<typeof ChatService>;
  usage: Client<typeof UsageService>;
  work: Client<typeof WorkService>;
  requests: Client<typeof RequestService>;
  files: Client<typeof FileService>;
  git: Client<typeof GitService>;
  signIns: Client<typeof SignInService>;
  settings: Client<typeof SettingsService>;
  tests: Client<typeof TestService>;
  agentFiles: Client<typeof AgentFilesService>;
  workflows: Client<typeof WorkflowService>;
  terminals: Client<typeof TerminalService>;
  actions: Client<typeof ActionService>;
  connections: Client<typeof ConnectionService>;
}
export interface ServerCandidate { url: string; clients: Api; server: GetServerResponse; reopenWatches?: () => void; setModelHarnesses?: (harnesses: string[]) => void }
let current: ServerCandidate | null = null;

export function selectServer(candidate: ServerCandidate | null): void { current = candidate; }

export function sampleModelHarnesses(harnesses: string[]): void { current?.setModelHarnesses?.(harnesses); }

/** True when the selected server names the service in its discovery reply. */
export function offers(typeName: string): boolean { return !!current?.server.services.includes(typeName); }

/** Turns an address the server gave, which may be a path on the server, into a full address. */
export function onServer(address: string, base = current?.url): string { return new URL(address, base === SAMPLE || !base ? location.href : base + '/').href; }

/** The typed clients of the server the website is connected to. */
export function api(): Api {
  if (!current) throw new Error(t('server.api.labels.the_website_has_no_server_yet'));
  return current.clients;
}

/** Thrown when something answers at the address and it is not a server this website can use. */
export class WrongServer extends Error {}

/** Validates the server's discovery reply and returns the clients that received it. */
export async function openServer(url: string, sample: { signedIn: boolean }): Promise<ServerCandidate> {
  let transport: Transport;
  let sharing: ReturnType<typeof sharingTransport> | undefined;
  let reopenWatches: (() => void) | undefined;
  let setModelHarnesses: ((harnesses: string[]) => void) | undefined;
  if (url === SAMPLE) {
    // The sample engine is loaded only when it is used, so a website for a real server does not carry it.
    const { createEngine } = await import('@lgtm/mock-server/engine');
    const freshAddons = !sample.signedIn || (typeof location !== 'undefined' && /^#\/?setup(?:[/?]|$)/.test(location.hash));
    const engine = createEngine({ inPage: true, signedIn: sample.signedIn, freshAddons });
    setModelHarnesses = engine.setModelHarnesses;
    transport = createRouterTransport(engine.routes);
  } else {
    // The session is a cookie of the server, so each call sends the server's cookies.
    // A browser keeps six HTTP/1.1 connections to a server, so the watches share one of them when the server offers it.
    sharing = sharingTransport(createConnectTransport({ baseUrl: url, fetch: (input, init) => fetch(input, { ...init, credentials: 'include' }) }));
    const base = sharing.transport;
    let watches = new AbortController();
    reopenWatches = () => {
      const previous = watches;
      watches = new AbortController();
      previous.abort();
      sharing?.reopen();
    };
    transport = {
      unary: base.unary,
      stream(method, signal, ...args) {
        const watchSignal = method.name.startsWith('Watch') ?
          (signal ? AbortSignal.any([signal, watches.signal]) : watches.signal) : signal;
        return base.stream(method, watchSignal, ...args);
      },
    };
  }
  const clients: Api = {
    session: createClient(SessionService, transport),
    addons: createClient(AddonService, transport),
    home: createClient(HomeService, transport),
    clients: createClient(ClientService, transport),
    harnessSettings: createClient(HarnessSettingsService, transport),
    maps: createClient(MapService, transport),
    architecture: createClient(ArchitectureService, transport),
    mockups: createClient(MockupService, transport),
    notifications: createClient(NotificationService, transport),
    previews: createClient(PreviewService, transport),
    projects: createClient(ProjectService, transport),
    agents: createClient(AgentService, transport),
    browser: createClient(BrowserService, transport),
    chats: createClient(ChatService, transport),
    usage: createClient(UsageService, transport),
    work: createClient(WorkService, transport),
    requests: createClient(RequestService, transport),
    files: createClient(FileService, transport),
    git: createClient(GitService, transport),
    signIns: createClient(SignInService, transport),
    settings: createClient(SettingsService, transport),
    tests: createClient(TestService, transport),
    agentFiles: createClient(AgentFilesService, transport),
    workflows: createClient(WorkflowService, transport),
    terminals: createClient(TerminalService, transport),
    actions: createClient(ActionService, transport),
    connections: createClient(ConnectionService, transport),
  };
  const server = await clients.session.getServer({}, { timeoutMs: 6000 });
  if (server.product !== 'lgtm-studio') throw new WrongServer(t('server.api.open_server.what_answers_there_is_not_an'));
  if (server.contract !== CONTRACT) throw new WrongServer(t('server.api.open_server.the_server_speaks_revision_contract_of', { contract: server.contract, contract_2: CONTRACT }));
  sharing?.enable(offersSharedStreams(server.services));
  return { url, clients, server, reopenWatches, setModelHarnesses };
}
