// The Architecture page against the sample workspace of the mock server.
//
// The website is the real build. The server is `architectureWorkspace` of src/mock-server, which answers every method
// of ArchitectureService in memory together with the runners, the repositories, the checkouts, the source files, the
// accounts and the dedicated conversation. It runs inside the test process, so a spec steers it directly through
// `site.control`: it moves a job by one step, fails the next job, takes the runner offline and reports changed files.
//
// The owner decided on 2026-12-15 that no analysis starts unless a person asks for it on the Architecture page.
// The specs prove that by counting: `site.calls()` lists every Architecture call that the page sent, as the browser
// saw it, and `site.control.calls` lists every call that the server received.
import { mkdirSync } from 'node:fs';
import { join } from 'node:path';
import type { Locator, Page, TestInfo } from '@playwright/test';
import { architectureSample, architectureWorkspace, type ArchitectureWorkspace } from '../../../../mock-server/src/architecture-workspace';
import { serveAgentServer } from './agent-server';
import { serveWebsite, test } from './repository-server';

export { architectureSample };

export interface ArchitectureSite {
  /** The address of the website. */
  origin: string;
  /** The address of the sample server. */
  server: string;
  workspace: ArchitectureWorkspace;
  control: ArchitectureWorkspace['control'];
  /** The Architecture methods that the page called, in order, such as `WatchArchitecture`. */
  calls(): string[];
  /** Every call of the page to the server, as `Service/Method`. */
  allCalls(): string[];
  /** The address of the Architecture page of a repository, with the place that a query names. */
  page(repositoryId?: string, query?: string): string;
  /** The address of another page of a repository, such as `files`. */
  other(repositoryId: string, path: string): string;
}

const ARCHITECTURE = '/lgtm.v1.ArchitectureService/';

/** A test with the website and the sample workspace. Jobs stand still until the spec calls `site.control.advance()`. */
export const architectureTest = test.extend<{ site: ArchitectureSite; sample: { combined?: boolean } }>({
  // A spec sets `sample` with `architectureTest.use` to add the repositories of a combined view with deployable parts.
  sample: [{}, { option: true }],
  // The sample server signs its own certificate. The option is set here and not with `use`, because `use` in a shared
  // file reaches only the first spec that a worker loads.
  ignoreHTTPSErrors: true,
  site: async ({ page, website, sample }, use) => {
    const web = await serveWebsite(website);
    try {
      const workspace = architectureWorkspace({ stepMs: 0, combined: !!sample.combined });
      const peer = await serveAgentServer({ pageOrigin: web.origin, tls: true, routes: workspace.routes });
      try {
        const allowed = new Set([web.origin, peer.origin]);
        const sent: string[] = [];
        page.on('request', (request) => {
          const url = new URL(request.url());
          if (url.origin === peer.origin && url.pathname.startsWith('/lgtm.v1.') && request.method() !== 'OPTIONS') sent.push(url.pathname.slice('/lgtm.v1.'.length));
        });
        await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
        // The person of these tests closed the conversation beside the views, so the page has the whole width.
        await page.addInitScript(({ origin, ids }) => {
          localStorage.setItem('lgtm:server', origin);
          if (localStorage.getItem('lgtm-mock:panelOpen') === null) localStorage.setItem('lgtm-mock:panelOpen', 'false');
          // The person has seen the tour of each sample repository. The test of the first visit empties the list.
          if (localStorage.getItem('lgtm-mock:architecture.toured') === null) localStorage.setItem('lgtm-mock:architecture.toured', JSON.stringify(ids));
        }, { origin: peer.origin, ids: [architectureSample.saved.id, architectureSample.fresh.id, architectureSample.small.id, architectureSample.notices.id, architectureSample.fixture.id,
          architectureSample.storefront.id, architectureSample.billing.id, architectureSample.ledger.id] });
        await use({
          origin: web.origin, server: peer.origin, workspace, control: workspace.control,
          calls: () => sent.filter((path) => path.startsWith('ArchitectureService/')).map((path) => path.slice('ArchitectureService/'.length)),
          allCalls: () => [...sent],
          page: (repositoryId = architectureSample.saved.id, query = '') => `${web.origin}/#/r/${repositoryId}/design/architecture${query ? '?' + query : ''}`,
          other: (repositoryId, path) => `${web.origin}/#/r/${repositoryId}/${path}`,
        });
      } finally {
        await peer.stop();
      }
    } finally {
      await web.stop();
    }
  },
});

/** True when a request of the browser is a call of ArchitectureService. */
export const isArchitectureCall = (address: string): boolean => new URL(address).pathname.startsWith(ARCHITECTURE);

/**
 * Saves a picture of a main state as an artefact of the test, and attaches it to the report.
 * LGTM_ARCHITECTURE_SHOTS names a folder that keeps the pictures after the run. Nothing is written into the repository.
 */
/**
 * Opens the summary, the commit and the analysis of the graph under the path at the top left of the map, and returns the
 * card that holds them. A click elsewhere closes the card, so a test opens it again before it reads it again.
 */
export async function graphDetails(page: Page): Promise<Locator> {
  const toggle = page.locator('.arch-head-more > button[aria-expanded]');
  if ((await toggle.getAttribute('aria-expanded')) !== 'true') await toggle.click();
  return page.locator('.arch-head-pop');
}

/** Closes the summary, the commit and the analysis under the path, if they are open, so the rail under them is free. */
export async function closeGraphDetails(page: Page): Promise<void> {
  const toggle = page.locator('.arch-head-more > button[aria-expanded]');
  if ((await toggle.count()) && (await toggle.getAttribute('aria-expanded')) === 'true') await toggle.click();
}

/** A phone shows the conversation over the board. This closes it there, so the board and its cards can be used. */
export async function boardOnPhone(page: Page, info: TestInfo): Promise<void> {
  if (info.project.name !== 'phone') return;
  await page.getByRole('complementary', { name: 'Architecture conversation', exact: true }).getByRole('button', { name: 'Hide the Architecture conversation', exact: true }).click();
}

/** Opens the Architecture conversation from the chat button of the rail, unless it is open, and returns its question form. */
export async function openConversation(page: Page): Promise<Locator> {
  const button = page.locator('[data-arch-ask]');
  if ((await button.getAttribute('aria-pressed')) !== 'true') await button.click();
  return page.getByRole('form', { name: 'Ask the Architecture agent', exact: true });
}

export async function shot(page: Page, info: TestInfo, name: string): Promise<void> {
  const folder = process.env.LGTM_ARCHITECTURE_SHOTS;
  const file = `${info.project.name}-${name}.png`;
  if (folder) mkdirSync(folder, { recursive: true });
  const path = folder ? join(folder, file) : info.outputPath(file);
  await page.screenshot({ path, animations: 'disabled' });
  await info.attach(file, { path, contentType: 'image/png' });
}
