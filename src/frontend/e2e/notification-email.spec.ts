import { WEB_CONTRACT } from '@lgtm/api/revision';
import { create } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError, type ConnectRouter } from '@connectrpc/connect';
import {
  DeliveryState, EmailCarrierSchema, NotificationSchema, NotificationService, NotificationSettingsSchema, NotifyCarrier,
  NotifyEvent, SmtpTls, type RetryNotificationRequest, type SetNotificationSettingsRequest,
} from '@lgtm/api/notifications';
import { ClientService } from '@lgtm/api/clients';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { expect } from '@playwright/test';
import { serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

function untilAborted(signal: AbortSignal): Promise<void> {
  return new Promise((done) => {
    if (signal.aborted) done();
    else signal.addEventListener('abort', () => done(), { once: true });
  });
}

const nightlyRoute = '/p/nightly-project/actions?run=nightly-run';
const exact = { exact: true };

function emailFixture() {
  let settings = create(NotificationSettingsSchema, { revision: 1n, email: create(EmailCarrierSchema) });
  const saves: { body: SetNotificationSettingsRequest; key: string | null }[] = [];
  const retries: RetryNotificationRequest[] = [];
  const tests: NotifyCarrier[] = [];
  const routes = (router: ConnectRouter) => {
    router.rpc(SessionService.method.getServer, () => ({
      // A server's notifications page needs the repository mode that the project service opens.
      product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, NotificationService.typeName],
    }));
    router.rpc(ClientService.method.watchClients, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { clients: [] } } };
      await untilAborted(signal);
    });
    router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { repositories: [] } } };
      await untilAborted(signal);
    });
    router.service(NotificationService, {
      watchNotificationSettings: async function* (_, { signal }) {
        yield { change: { case: 'all', value: { settings: [settings] } } };
        await untilAborted(signal);
      },
      setNotificationSettings(body, context) {
        const key = context.requestHeader.get('Lgtm-Request-Key');
        saves.push({ body, key });
        if (body.baseRevision !== settings.revision) throw new ConnectError('Notification settings changed.', Code.Aborted);
        if (!body.settings?.email) throw new ConnectError('Email settings required.', Code.InvalidArgument);
        const credentialsSet = body.clearSmtpCredentials ? false : !!(body.smtpUsername && body.smtpPassword) || !!settings.email?.credentialsSet;
        settings = create(NotificationSettingsSchema, {
          ...body.settings,
          revision: settings.revision + 1n,
          email: { ...body.settings.email, credentialsSet, enabled: !body.clearSmtpCredentials && body.settings.email.enabled },
        });
        return { settings };
      },
      sendTestNotification(body) {
        tests.push(body.carrier);
        return { accepted: true };
      },
      watchNotifications: async function* (_, { signal }) {
        const at = timestampFromMs(Date.now());
        yield { change: { case: 'all', value: { notifications: [
          create(NotificationSchema, {
            id: 'nightly-note', title: 'Nightly full run passed.', event: NotifyEvent.NIGHTLY_RUN, state: DeliveryState.FAILED,
            route: nightlyRoute, createdAt: at,
            carrierDeliveries: [
              { carrier: NotifyCarrier.NTFY, state: DeliveryState.SENT, at },
              { carrier: NotifyCarrier.EMAIL, state: DeliveryState.FAILED, reason: 'The relay rejected the message.', at },
            ],
          }),
          create(NotificationSchema, {
            id: 'uncertain-note', title: 'Another notification', event: NotifyEvent.QUESTION, state: DeliveryState.UNCERTAIN, createdAt: at,
            carrierDeliveries: [{ carrier: NotifyCarrier.EMAIL, state: DeliveryState.UNCERTAIN, at }],
          }),
        ] } } };
        await untilAborted(signal);
      },
      retryNotification(body) {
        retries.push(body);
        return {};
      },
    });
  };
  return { routes, saves, retries, tests };
}

test.use({ ignoreHTTPSErrors: true });
test('Email settings send write-only credentials and show carrier-specific outcomes', async ({ page, website }) => {
  const web = await serveWebsite(website);
  try {
    const fixture = emailFixture();
    const peer = await serveAgentServer({ pageOrigin: web.origin, tls: true, routes: fixture.routes });
    try {
      const urls = new Set([web.origin, peer.origin]);
      await page.route('**/*', (route) => urls.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
      await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
      await page.goto(web.origin + '/#/notifications');
      const form = page.getByRole('form', { name: 'Email delivery', ...exact });
      const user = form.getByLabel('Mail user name', exact);
      const password = form.getByLabel('Password or app key', exact);
      const sendTest = form.getByRole('button', { name: 'Send a test', ...exact });
      await expect(sendTest).toBeDisabled();
      await form.getByLabel('SMTP host', exact).fill('smtp.example.invalid');
      await form.getByLabel('SMTP port', exact).fill('587');
      await form.getByLabel('Connection security', exact).selectOption(String(SmtpTls.STARTTLS));
      await user.fill('fixture-user');
      await password.fill('fixture-password');
      await form.getByLabel('Sender address', exact).fill('studio@example.invalid');
      await form.getByLabel('Recipient address', exact).fill('owner@example.invalid');
      const save = form.getByRole('button', { name: 'Save email', ...exact });
      await save.click();
      await expect(sendTest).toBeEnabled();
      expect(fixture.saves[0]).toMatchObject({
        key: expect.stringMatching(/^[0-9a-f]{32}$/),
        body: {
          baseRevision: 1n, smtpUsername: 'fixture-user', smtpPassword: 'fixture-password',
          settings: { email: { host: 'smtp.example.invalid', port: 587, tls: SmtpTls.STARTTLS } },
        },
      });
      await page.reload();
      await expect(user).toHaveValue('');
      await expect(password).toHaveValue('');
      await expect(form.getByText('Credentials stored', exact)).toBeVisible();
      await sendTest.click();
      await expect(page.locator('.toasts')).toContainText('Your mail server accepted the test email.');
      expect(fixture.tests).toEqual([NotifyCarrier.EMAIL]);

      await user.fill('fixture-user-new');
      await password.fill('fixture-password-new');
      await save.click();
      await expect(password).toHaveValue('');
      expect(fixture.saves.at(-1)?.body.smtpPassword).toBe('fixture-password-new');
      const enabled = form.getByRole('switch', { name: 'Email enabled', ...exact });
      await enabled.click();
      await expect(enabled).toHaveAttribute('aria-checked', 'false');
      await enabled.click();
      await expect(enabled).toHaveAttribute('aria-checked', 'true');
      const nightly = page.locator('.svc-note', { hasText: 'Nightly full run passed.' });
      await expect(nightly.getByRole('link', { name: 'Nightly full run passed.', ...exact })).toHaveAttribute('href', '#' + nightlyRoute);
      await expect(nightly).toContainText('ntfy Sent');
      await expect(nightly).toContainText('Email Failed');
      await nightly.getByRole('button', { name: 'Retry Email', ...exact }).click();
      await expect.poll(() => fixture.retries.map(({ id, carrier }) => ({ id, carrier }))).toEqual([
        { id: 'nightly-note', carrier: NotifyCarrier.EMAIL },
      ]);
      const uncertain = page.locator('.svc-note', { hasText: 'Another notification' });
      await expect(uncertain).toContainText('Email Uncertain');
      await expect(uncertain.getByRole('button', { name: 'Retry Email', ...exact })).toHaveCount(0);

      await form.getByRole('button', { name: 'Clear password', ...exact }).click();
      await expect(sendTest).toBeDisabled();
      await expect(enabled).toHaveAttribute('aria-checked', 'false');
      await expect(nightly.getByRole('button', { name: 'Retry Email', ...exact })).toBeDisabled();
      expect(fixture.saves.at(-1)?.body.clearSmtpCredentials).toBe(true);
    } finally {
      await peer.stop();
    }
  } finally {
    await web.stop();
  }
});
