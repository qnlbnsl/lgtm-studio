import { workspace as sampleWorkspace } from '../../../client/ui/e2e/support/studio/workspace';
import { RunnerService } from '@lgtm/api/runners';
import { FileService } from '@lgtm/api/checkouts';
import { RequestService } from '@lgtm/api/requests';
import { SignInService } from '@lgtm/api/signins';
import { TerminalService } from '@lgtm/api/terminals';
import { UsageService } from '@lgtm/api/usage';
import { WorkService } from '@lgtm/api/work';
import { SettingsService } from '@lgtm/api/settings';
export function workspace() {
  // This invented workspace has no pending machine invitations or session reports.
  const server = sampleWorkspace()
    .answer(RunnerService.method.listRunnerInvitations, () => ({}))
    .answer(SettingsService.method.listSessionReports, () => ({}));
  // Account rows reuse the fixture's sign-ins and limits on each of their machines.
  const accounts = server.list<any>(SignInService.method.watchSignIns).flatMap(signIn => signIn.machines.map(({ runnerId }: { runnerId: string }) => ({
    id: runnerId + '-' + signIn.harness, runnerId, harness: signIn.harness,
    accountId: signIn.id, signInId: signIn.id, signedIn: true,
    observedAt: signIn.limits[0]?.observedAt, limits: signIn.limits,
  })));
  server.set(UsageService.method.watchAccountUsage, accounts);
  // These collections are intentionally empty in the shared workspace.
  return server
    .set(FileService.method.watchFileLabels, [])
    .set(RequestService.method.watchRules, [])
    .set(SignInService.method.watchSignInMethods, [])
    .set(TerminalService.method.watchTerminals, [])
    .set(WorkService.method.watchReviews, []);
}
