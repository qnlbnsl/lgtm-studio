import { mkdir, writeFile } from 'node:fs/promises';
import { dirname } from 'node:path';

import type { MessageInitShape } from '@bufbuild/protobuf';
import type { WatchClientsResponseSchema } from '@lgtm/api/clients';
import type { WatchRepositoriesResponseSchema } from '@lgtm/api/projects';
import { expect } from '@playwright/test';
import { holdDelivery, serveAgentProbe } from './support/agent-server';
import {
  controlledWatch, observeWebsite, procedure, serveRepositorySession, serveWebsite, sessionRegistry, test,
} from './support/repository-server';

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
