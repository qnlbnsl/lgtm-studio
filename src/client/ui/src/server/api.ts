// The website's side of the contract in src/contracts.
//
// This file is the only one that knows how a call reaches the server. Every screen calls a
// typed client from here.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import { createClient, type Client, type Transport } from '@connectrpc/connect';
import { createConnectTransport } from '@connectrpc/connect-web';
import { ActionService } from '@lgtm/api/actions';
import { AgentFilesService } from '@lgtm/api/agent_files';
import { AddonService, HomeService } from '@lgtm/api/addons';
import { AgentService } from '@lgtm/api/agents';
import { ArchitectureService } from '@lgtm/api/architecture';
import { BrowserService } from '@lgtm/api/browser';
import { ChatService } from '@lgtm/api/chats';
import { FileService, GitService } from '@lgtm/api/checkouts';
import { RunnerService } from '@lgtm/api/runners';
import { DiagnosticsService } from '@lgtm/api/diagnostics';
import { ConnectionService } from '@lgtm/api/connections';
import { HarnessSettingsService } from '@lgtm/api/harness_settings';
import { DesignRoomService } from '@lgtm/api/design_room';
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
import { offersSharedStreams, sharingTransport } from './shared-streams';
import { t } from '../texts';

/** The revision of the contract this website speaks. */
export const CONTRACT = WEB_CONTRACT;
export interface Api {
  session: Client<typeof SessionService>;
  addons: Client<typeof AddonService>;
  home: Client<typeof HomeService>;
  runners: Client<typeof RunnerService>;
  harnessSettings: Client<typeof HarnessSettingsService>;
  architecture: Client<typeof ArchitectureService>;
  designRooms: Client<typeof DesignRoomService>;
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
  diagnostics: Client<typeof DiagnosticsService>;
  connections: Client<typeof ConnectionService>;
}
export interface ServerCandidate { url: string; clients: Api; server: GetServerResponse; reopenWatches?: () => void; onBytes?: () => void }
let current: ServerCandidate | null = null;

export function selectServer(candidate: ServerCandidate | null): void { current = candidate; }

/** True when the selected server names the service in its discovery reply. */
export function offers(typeName: string): boolean { return !!current?.server.services.includes(typeName); }

/** Turns an address the server gave, which may be a path on the server, into a full address. */
export function onServer(address: string, base = current?.url): string { return new URL(address, !base ? location.href : base + '/').href; }


/** Thrown when something answers at the address and it is not a server this website can use. */
export class WrongServer extends Error {}

/** Reports every piece of a streamed reply, so that a large message that is still arriving counts as a sign of life. */
function reportBytes(reply: Response, heard: () => void): Response {
  if (!reply.body || !reply.headers.get('content-type')?.startsWith('application/connect+')) return reply;
  const body = reply.body.pipeThrough(new TransformStream<Uint8Array, Uint8Array>({
    transform(piece, output) { heard(); output.enqueue(piece); },
  }));
  return new Response(body, { status: reply.status, statusText: reply.statusText, headers: reply.headers });
}

/** Validates the server's discovery reply and returns the runners that received it. */
export async function openServer(url: string): Promise<ServerCandidate> {
  // The session is a cookie of the server, so each call sends the server's cookies.
  // A browser keeps six HTTP/1.1 connections to a server, so the watches share one of them when the server offers it.
  let candidate: ServerCandidate | undefined;
  const sharing = sharingTransport(createConnectTransport({
    baseUrl: url,
    fetch: async (input, init) => reportBytes(await fetch(input, { ...init, credentials: 'include' }), () => candidate?.onBytes?.()),
  }));
  const base = sharing.transport;
  let watches = new AbortController();
  const reopenWatches = () => {
    const previous = watches;
    watches = new AbortController();
    previous.abort();
    sharing.reopen();
  };
  const transport: Transport = {
    unary: base.unary,
    stream(method, signal, ...args) {
      const watchSignal = method.name.startsWith('Watch') ?
        (signal ? AbortSignal.any([signal, watches.signal]) : watches.signal) : signal;
      return base.stream(method, watchSignal, ...args);
    },
  };
  const clients: Api = {
    session: createClient(SessionService, transport),
    addons: createClient(AddonService, transport),
    home: createClient(HomeService, transport),
    runners: createClient(RunnerService, transport),
    harnessSettings: createClient(HarnessSettingsService, transport),
    architecture: createClient(ArchitectureService, transport),
    designRooms: createClient(DesignRoomService, transport),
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
    diagnostics: createClient(DiagnosticsService, transport),
    connections: createClient(ConnectionService, transport),
  };
  const server = await clients.session.getServer({}, { timeoutMs: 6000 });
  if (server.product !== 'lgtm-studio') throw new WrongServer(t('server.api.open_server.what_answers_there_is_not_an'));
  if (server.contract !== CONTRACT) throw new WrongServer(t('server.api.open_server.the_server_speaks_revision_contract_of', { contract: server.contract, contract_2: CONTRACT }));
  sharing.enable(offersSharedStreams(server.services));
  return candidate = { url, clients, server, reopenWatches };
}
