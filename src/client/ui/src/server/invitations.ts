// The requests to add a computer to a server. The desktop makes one for its own computer after the
// sign-in. An approval hands the desktop a token, and the desktop enrolls the computer with it.
import { timestampMs } from '@bufbuild/protobuf/wkt';
import { type RunnerInvitation, RunnerInvitationState } from '@lgtm/api/runners';
import { desktop, desktopSite, type DesktopComputer } from '../desktop';
import { store, update } from '../lib';
import type { ComputerRequest } from '../types';
import { captureSession, machineCall, reason, type RunnerRoles, type SessionScope } from './sync';
import { t } from '../texts';

const base64 = (bytes: Uint8Array) => btoa(String.fromCharCode(...bytes));
const toRequest = (record: RunnerInvitation): ComputerRequest => ({
  id: record.id, host: record.hostName, key: base64(record.hostKey), open: record.state === RunnerInvitationState.OPEN,
  at: record.requestedAt ? timestampMs(record.requestedAt) : 0,
});

/** Reads the list again. A server without requests keeps the list empty. */
export async function loadRequests(scope = captureSession()): Promise<void> {
  if (!scope) return;
  try {
    const { invitations } = await scope.clients.runners.listRunnerInvitations({}, { signal: scope.signal });
    if (scope.isCurrent()) update((s) => { s.requestsToAdd = invitations.map(toRequest); });
  } catch { /* The next change of the machines reads it again. */ }
}

async function readComputer(scope: SessionScope): Promise<DesktopComputer> {
  const computer: DesktopComputer = await desktop('computer');
  if (scope.isCurrent()) update((s) => { s.computer = computer; });
  return computer;
}

/** Asks to add this computer. Without `again`, a request that the owner canceled stays canceled. */
export async function requestComputer(scope: SessionScope, again = false): Promise<ComputerRequest | undefined> {
  const computer = await readComputer(scope);
  if (!scope.isCurrent()) return;
  if (!computer.hostName || !computer.hostKey) throw new Error(computer.error || t('server.invitations.request_computer.this_computer_has_no_identity_of'));
  const reply = await machineCall(scope, (clients) => clients.requestRunnerInvitation({
    hostName: computer.hostName, again, hostKey: Uint8Array.from(atob(computer.hostKey!), (c) => c.charCodeAt(0)),
  }, { signal: scope.signal }));
  if (!scope.isCurrent()) return;
  if (reply.runnerId) update((s) => { s.computer = { ...computer, runnerId: reply.runnerId }; });
  await loadRequests(scope);
  return reply.invitation && toRequest(reply.invitation);
}

/** After the sign-in on a server, asks for this computer once and offers the open request. */
export async function offerComputer(scope: SessionScope): Promise<void> {
  if (desktopSite() !== 'server') return;
  try {
    const request = await requestComputer(scope);
    if (request?.open && scope.isCurrent() && !store.state.dialog) update((s) => { s.dialog = { type: 'add-computer' }; });
  } catch { /* The server does not permit it, or the computer has no identity. Machines says more when the owner asks. */ }
}

/** Approves the request and enrolls this computer. It returns the reason when the computer did not join. */
export async function approveComputer(scope: SessionScope, id: string, name: string, roles: RunnerRoles): Promise<string | undefined> {
  try {
    const { token, address } = await machineCall(scope, (clients) => clients.approveRunnerInvitation({ id, name, ...roles }, { signal: scope.signal }));
    const { error } = await desktop('enroll', { token, address });
    if (error) return error;
  } catch (e) { return reason(e); }
  await Promise.all([readComputer(scope), loadRequests(scope)]);
  return undefined;
}

export async function cancelRequest(scope: SessionScope, id: string): Promise<void> {
  await machineCall(scope, (clients) => clients.cancelRunnerInvitation({ id }, { signal: scope.signal }));
  await loadRequests(scope);
}
