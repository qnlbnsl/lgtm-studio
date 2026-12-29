import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { SettingsService, SiteApplyState, UpdateCheck, VaultState } from '@lgtm/api/settings';
import { NotificationService, DeliveryState, NotifyCarrier } from '@lgtm/api/notifications';
import { UsageService } from '@lgtm/api/usage';
import { RequestService } from '@lgtm/api/requests';
import { SignInService } from '@lgtm/api/signins';
import { WorkflowService } from '@lgtm/api/workflows';
import { startWorkspace, waitingStartCall, refusedStartCall } from './start';

/** Fresh invented records; all settings pages offer the same services. */
export function settingsWorkspace(page: string, state = 'default') {
  const server = startWorkspace();
  const initial = server.list<any>(SettingsService.method.watchServiceSettings)[0];
  let stored = { ...initial.settings, publicAddress: 'https://studio.example.com', siteEnabled: true, sitePort: state === 'apply-failed' ? 9090 : 8787, siteCheckIntervalSeconds: 15,
    workspaceFolder: '/sample/workspace', needToKnow: true, removeAgentCredits: true,
    stall: { on: state !== 'off', workerMinutes: 10, leadMinutes: 20, assignedMinutes: 5, wakeOnce: true, replaceAfter: 3, usageWaitMinutes: 5, usageTries: 12, crashRestarts: 1, teamIdleMinutes: 60 } };
  const view = () => ({ ...initial, settings: stored, effectivePublicAddress: stored.publicAddress, effectiveSiteEnabled: stored.siteEnabled, effectiveSiteAddress: '127.0.0.1', effectiveSitePort: state === 'apply-failed' ? 8787 : stored.sitePort, siteApplyState: state === 'apply-failed' && stored.sitePort !== 8787 ? SiteApplyState.FAILED : SiteApplyState.APPLIED });
  server.set(SettingsService.method.watchServiceSettings, [view()])
    .answer(SettingsService.method.setServiceSettings, request => {
      stored = { ...stored, ...request.settings, revision: stored.revision + 1n };
      server.save(SettingsService.method.watchServiceSettings, view());
      return { settings: stored };
    })
    .answer(RequestService.method.setPermissionSettings, request => {
      const next = { ...server.list<any>(RequestService.method.watchPermissionSettings)[0], ...request.settings };
      server.save(RequestService.method.watchPermissionSettings, next); return { settings: next };
    })
    .answer(SignInService.method.checkSignIn, () => ({}))
    .answer(SettingsService.method.getServerStatus, () => ({ version: '0.9.0', startedAt: timestampFromMs(Date.now() - 3600000), databaseOk: true, vault: VaultState.READY, machinesOnline: 2, machines: 3, dataFolder: '/sample/studio', licence: 'Apache License 2.0' }))
    .answer(SettingsService.method.checkForUpdate, () => ({ result: state === 'update' ? UpdateCheck.NEWER : UpdateCheck.UP_TO_DATE, newestVersion: state === 'update' ? '0.10.0' : '0.9.0' }))
    .answer(SettingsService.method.restartServer, () => ({}));
  const notifySettings = server.list<any>(NotificationService.method.watchNotificationSettings)[0];
  server.set(NotificationService.method.watchNotificationSettings, [{ ...notifySettings, email: {}, ntfy: { ...notifySettings.ntfy, server: 'https://notify.example.com' } }]);
  const rows = server.list<any>(NotificationService.method.watchNotifications).map(row => ({ ...row, carrierDeliveries: row.deliveries.map((delivery: any) => ({ ...delivery })) }));
  server.set(NotificationService.method.watchNotifications, rows)
    .answer(NotificationService.method.markNotificationsRead, request => {
      for (const row of server.list<any>(NotificationService.method.watchNotifications)) {
        if (request.all || request.ids.includes(row.id)) {
          row.read = true;
          server.save(NotificationService.method.watchNotifications, row);
        }
      }
      return {};
    })
    .answer(NotificationService.method.retryNotification, request => {
      const row = server.list<any>(NotificationService.method.watchNotifications).find(row => row.id === request.id);
      if (row) {
        const delivery = { carrier: request.carrier || NotifyCarrier.NTFY, state: DeliveryState.SENT, at: timestampFromMs(Date.now()) };
        row.carrierDeliveries = [delivery];
        row.deliveries = [...row.deliveries, delivery];
        row.state = DeliveryState.SENT;
        server.save(NotificationService.method.watchNotifications, row);
      }
      return {};
    });
  if (page === 'notifications') {
    server.set(NotificationService.method.watchNotifications, state === 'empty' ? [] : state === 'failed-delivery' ? rows : rows.filter(row => row.state === DeliveryState.SENT));
    if (state === 'loading') {
      waitingStartCall(server, NotificationService.method.watchNotifications);
      waitingStartCall(server, NotificationService.method.watchNotificationSettings);
    }
  }
  if (page === 'defaults' && state === 'loading') {
    waitingStartCall(server, SettingsService.method.watchServiceSettings);
    waitingStartCall(server, RequestService.method.watchPermissionSettings);
  }
  if (page === 'workflow' && state === 'error') refusedStartCall(server, WorkflowService.method.listDefinitions);
  if (page === 'about' && state === 'checking') waitingStartCall(server, SettingsService.method.checkForUpdate);
  if (page === 'about' && state === 'error') refusedStartCall(server, SettingsService.method.checkForUpdate);
  if (page === 'usage') {
    if (state === 'loading') waitingStartCall(server, UsageService.method.getUsage);
    if (state === 'error') refusedStartCall(server, UsageService.method.getUsage);
    if (state === 'no-accounts') {
      server.set(UsageService.method.watchAccountUsage, []).set(SignInService.method.watchSignIns, [])
        .answer(UsageService.method.getUsage, () => ({ periodTotal: {}, parentTotal: {}, groups: [] }))
        .answer(UsageService.method.listUsageFindings, () => ({ findings: [] }));
    }
    if (state === 'limit-reached') server.set(UsageService.method.watchAccountUsage, server.list<any>(UsageService.method.watchAccountUsage).map(row => ({ ...row, ordinaryUsageAllowed: false, limits: row.limits.map((limit: any) => ({ ...limit, usedBasisPoints: 10000 })) })));
  }
  return server;
}
