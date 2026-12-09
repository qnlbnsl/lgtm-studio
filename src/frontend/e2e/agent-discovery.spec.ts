import { mkdir, writeFile } from 'node:fs/promises';
import { dirname } from 'node:path';

import type { DescMethodUnary, MessageInitShape } from '@bufbuild/protobuf';
import { AgentService } from '@lgtm/api/agents';
import type { WatchClientsResponseSchema } from '@lgtm/api/clients';
import type { WatchRepositoriesResponseSchema } from '@lgtm/api/projects';
import { expect, type Page } from '@playwright/test';
import { controlledAgentUnary, holdDelivery, serveAgentProbe, serveAgentServer } from './support/agent-server';
import {
  controlledWatch, observeWebsite, procedure, serveRepositorySession, serveWebsite, sessionRegistry, test,
} from './support/repository-server';
import { passWelcome } from './support/welcome';

const projectService = 'lgtm.v1.ProjectService';
const agentService = 'lgtm.v1.AgentService';
const watchedRepository = { id: 'discovery-repository', name: 'Watched discovery repository', mainBranch: 'main' };

test.describe('discovery opens agents only with both real services', () => {
  const scenarios = [
    { name: 'both full service names', services: [projectService, agentService], agents: true, repositories: true },
    { name: 'both full names with unknown extras', services: ['lgtm.v1.FutureService', agentService, projectService], agents: true, repositories: true },
    { name: 'ProjectService alone', services: [projectService], agents: false, repositories: true, signIn: true },
    { name: 'AgentService alone', services: [agentService], agents: false, repositories: false },
    { name: 'incorrect AgentService case', services: [projectService, 'lgtm.v1.agentService'], agents: false, repositories: true },
    { name: 'incorrect ProjectService case', services: ['lgtm.v1.projectService', agentService], agents: false, repositories: false },
    { name: 'sample with both full names', services: [projectService, agentService], sample: true, agents: false, repositories: false },
    { name: 'older discovery with no services', services: [], agents: false, repositories: false, signIn: true },
  ];

  for (const scenario of scenarios) {
    test(scenario.name, async ({ page, website }) => {
      const web = await serveWebsite(website);
      const machines = controlledWatch<MessageInitShape<typeof WatchClientsResponseSchema>>();
      const repositories = controlledWatch<MessageInitShape<typeof WatchRepositoriesResponseSchema>>();
      try {
        const server = await serveRepositorySession({
          pageOrigin: web.origin, hostname: '127.0.0.1', listener: 'agent-discovery', registry: sessionRegistry(),
          sample: scenario.sample,
          controlled: {
            services: scenario.services,
            machines: machines.read,
            repositories: repositories.read,
          },
        });
        try {
          const trace = await observeWebsite(page, [web.origin, server.origin]);
          await page.goto(web.origin + '/#/home');
          await passWelcome(page);
          await page.getByLabel('Server address', { exact: true }).fill(server.origin);
          await page.getByRole('button', { name: 'Connect', exact: true }).click();
          const signIn = page.getByRole('button', { name: 'Sign in', exact: true });
          await expect(signIn).toBeVisible();

          const mode = await page.evaluate(() => {
            const server = window.lgtm.store.state.server as { agentMode?: boolean; repositoryMode: boolean };
            return { agents: server.agentMode ?? false, repositories: server.repositoryMode };
          });
          expect(mode.agents, 'The advertised services and sample flag select agent mode.').toBe(scenario.agents);
          expect(mode.repositories).toBe(scenario.repositories);
          expect(trace.calls).toEqual([procedure.discovery]);

          if (scenario.signIn) {
            await page.getByLabel('Password', { exact: true }).fill('browser fixture input');
            await signIn.click();
            await expect.poll(() => machines.attempts.length).toBe(1);
            machines.attempts[0]!.send({ change: { case: 'all', value: { clients: [] } } });
            if (scenario.repositories) {
              await expect.poll(() => repositories.attempts.length).toBe(1);
              repositories.attempts[0]!.send({ change: { case: 'all', value: { repositories: [watchedRepository] } } });
            }
            await expect.poll(() => page.evaluate(() => window.lgtm.store.state.server.synced)).toBe(true);
            if (scenario.repositories) {
              await page.evaluate((id) => { location.hash = '/r/' + id; }, watchedRepository.id);
              const breadcrumbs = page.getByRole('navigation', { name: 'Where you are' });
              await expect(breadcrumbs.getByText(watchedRepository.name, { exact: true })).toBeVisible();
              expect([...trace.calls].sort()).toEqual([procedure.discovery, procedure.machines, procedure.repositories, procedure.signIn].sort());
            } else {
              expect(trace.calls).toEqual([procedure.discovery, procedure.signIn, procedure.machines]);
            }
          }
          expect(trace.errors).toEqual([]);
        } finally {
          await server.stop();
        }
      } finally {
        await web.stop();
      }
    });
  }
});

test('held delivery invokes the captured callback after replacement', () => {
  const calls: string[] = [];
  let activeAttempt = 1;
  let applied = 'initial frame';
  // This double supplies the attempt guard. Items 2 and 5 exercise the actual collection and thread guards.
  const attemptCallback = (attempt: number) => (frame: string) => {
    calls.push(frame);
    if (activeAttempt !== attempt) return false;
    applied = frame;
    return true;
  };
  const retired = holdDelivery(attemptCallback(1), 'late marker');
  expect(calls).toEqual([]);

  activeAttempt = 2;
  const replacement = holdDelivery(attemptCallback(2), 'replacement frame');
  expect(calls).toEqual([]);
  expect.soft(replacement.release()).toBe(true);
  expect.soft(retired.release()).toBe(false);
  expect(calls).toEqual(['replacement frame', 'late marker']);
  expect(applied).toBe('replacement frame');
});

test('the browser probe serves a bundled test entry on loopback', async ({ page }, info) => {
  const entry = info.outputPath('probe.ts');
  await mkdir(dirname(entry), { recursive: true });
  await writeFile(entry, `
    import { SessionService } from '@lgtm/api/session';
    const service: string = SessionService.typeName;
    document.body.dataset.probeService = service;
  `);
  const probe = await serveAgentProbe(entry);
  try {
    expect(probe.origin).toMatch(/^http:\/\/127\.0\.0\.1:\d+$/);
    expect(new URL(probe.origin).port).not.toBe('8787');
    await page.goto(probe.origin);
    await expect(page.locator('body')).toHaveAttribute('data-probe-service', 'lgtm.v1.SessionService');
  } finally {
    await probe.stop();
  }
});

function agentProcedureUrl(origin: string, method: DescMethodUnary) {
  return origin + '/' + method.parent.typeName + '/' + method.name;
}

function sendWithoutTransportRetry(page: Page, origin: string, key: string, body: { agentId: string; text: string }) {
  // Chromium can resend after a dropped connection. The first call must make exactly one attempt.
  return page.request.post(agentProcedureUrl(origin, AgentService.method.sendMessage), {
    data: body,
    headers: { 'Connect-Protocol-Version': '1', 'Lgtm-Request-Key': key },
    maxRetries: 0,
  }).then(() => true, () => false);
}

function callAgentProcedure(page: Page, origin: string, method: DescMethodUnary, key: string, body: object) {
  return page.evaluate(async ({ url, key, body }) => {
    const response = await fetch(url, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        'Connect-Protocol-Version': '1',
        'Lgtm-Request-Key': key,
      },
      body: JSON.stringify(body),
    }).catch(() => undefined);
    if (!response) return undefined;
    const reply: { turn?: string; code?: string; message?: string } | null = await response.json().catch(() => null);
    return { status: response.status, reply };
  }, { url: agentProcedureUrl(origin, method), key, body });
}

test('an overlapping retry replays the committed reply whose connection was lost', async ({ page, website }) => {
  const sendMessage = AgentService.method.sendMessage;
  const send = controlledAgentUnary(sendMessage);
  const key = 'fixture-receipt';
  const message = { agentId: 'lead', text: 'Continue the work.' };
  const web = await serveWebsite(website);
  try {
    const server = await serveAgentServer({ pageOrigin: web.origin, routes: send.register });
    try {
      await page.goto(web.origin + '/#/home');
      const first = sendWithoutTransportRetry(page, server.origin, key, message);
      await expect.poll(() => send.calls.length).toBe(1);
      const retry = callAgentProcedure(page, server.origin, sendMessage, key, {
        text: message.text, agentId: message.agentId,
      });
      await expect.poll(() => send.calls.length).toBe(2);

      const [original, overlapping] = send.calls;
      expect(original!.loseReply({ turn: 2n }), 'The first call commits turn 2 and loses its reply.').toBe(true);
      expect(await first, 'The first connection ends without a response.').toBe(false);
      const released = overlapping!.reply({ turn: 3n });
      const result = await retry;

      expect.soft(released, 'The retry cannot be released as a fresh write.').toBe(false);
      expect.soft(overlapping!.replayed, 'The fixture marks the overlapping call as replayed.').toBe(true);
      expect.soft(result?.status).toBe(200);
      expect(result?.reply?.turn === '2', 'The retry receives the first committed turn.').toBe(true);
    } finally {
      await server.stop();
    }
  } finally {
    await web.stop();
  }
});

test('a different procedure conflicts with the key of a committed reply', async ({ page, website }) => {
  const { sendMessage, cancelReply } = AgentService.method;
  const send = controlledAgentUnary(sendMessage);
  const cancel = controlledAgentUnary(cancelReply);
  const key = 'fixture-receipt';
  const agentId = 'lead';
  const web = await serveWebsite(website);
  try {
    const server = await serveAgentServer({
      pageOrigin: web.origin,
      routes(router) {
        send.register(router);
        cancel.register(router);
      },
    });
    try {
      await page.goto(web.origin + '/#/home');
      const first = sendWithoutTransportRetry(page, server.origin, key, { agentId, text: 'Continue the work.' });
      await expect.poll(() => send.calls.length).toBe(1);
      expect(send.calls[0]!.loseReply({ turn: 2n }), 'The send call commits before the cancellation.').toBe(true);
      expect(await first, 'The first connection ends without a response.').toBe(false);

      const second = callAgentProcedure(page, server.origin, cancelReply, key, { agentId, turn: '2' });
      await expect.poll(() => cancel.calls.length).toBe(1);
      const released = cancel.calls[0]!.reply({});
      const result = await second;

      expect.soft(released, 'The cancellation cannot be released as a fresh write.').toBe(false);
      expect.soft(result?.status, 'The browser receives a conflict.').toBe(409);
      expect.soft(result?.reply?.code === 'already_exists', 'The reply uses the conflict code.').toBe(true);
      expect(
        result?.reply?.message === 'That request key was already used for a different request.',
        'The reply gives the fixed request conflict message.',
      ).toBe(true);
    } finally {
      await server.stop();
    }
  } finally {
    await web.stop();
  }
});
