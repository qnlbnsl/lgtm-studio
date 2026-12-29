import { Code, ConnectError } from '@connectrpc/connect';
import { SessionService, SignInResult } from '@lgtm/api/session';
import { RunnerService } from '@lgtm/api/runners';
import { startWorkspace, waitingStartCall, refusedStartCall } from './start';

export function entryWorkspace(kind = 'default') {
  const server = startWorkspace();
  server.signedIn = !['welcome', 'connect', 'connecting', 'connection-error', 'fixed-connection-error', 'sign-in', 'busy', 'rejected', 'unavailable', 'caps-lock'].includes(kind);
  if (kind === 'connecting') waitingStartCall(server, SessionService.method.getServer);
  if (kind === 'connection-error') refusedStartCall(server, SessionService.method.getServer);
  if (kind === 'fixed-connection-error') {
    let calls = 0;
    server.use(router => {
      router.rpc(SessionService.method.getServer, async () => {
        if (calls++ > 0) await new Promise(resolve => setTimeout(resolve, 1500));
        throw new ConnectError('Invented sample refusal', Code.Unavailable);
      });
      return [SessionService.method.getServer];
    });
  }
  if (kind === 'busy') waitingStartCall(server, SessionService.method.signIn);
  if (kind === 'rejected') server.use(router => {
    router.rpc(SessionService.method.signIn, () => ({ result: SignInResult.REJECTED }));
    return [SessionService.method.signIn];
  });
  if (kind === 'unavailable') refusedStartCall(server, SessionService.method.signIn);
  if (kind === 'sign-out-unconfirmed') refusedStartCall(server, SessionService.method.signOut);
  if (kind === 'loading') waitingStartCall(server, RunnerService.method.watchRunners);
  if (kind === 'records-failed') refusedStartCall(server, RunnerService.method.watchRunners);
  if (kind === 'expired') server.use(router => {
    router.rpc(RunnerService.method.watchRunners, async function* () {
      yield { change: { case: 'all', value: { runners: server.list(RunnerService.method.watchRunners) } } };
      await new Promise(resolve => setTimeout(resolve, 1000));
      throw new ConnectError('The invented sample session expired.', Code.Unauthenticated);
    });
    return [RunnerService.method.watchRunners];
  });
  return server;
}
