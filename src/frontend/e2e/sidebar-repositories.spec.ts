// The sidebar with many repositories, after the owner added 149 repositories in a first run on 2026-12-07.
//
// A handful of repositories show as before. More than nine show the open repository and at most eight of those
// with open requests, projects or a working repository agent, then "All repositories (N)", which shows every
// repository and turns into "Show fewer repositories". Each case runs on the sample workspace, at a desk and on a
// phone, where the sidebar is the navigation drawer.
import { expect, type Page } from '@playwright/test';
import { serveWebsite, test } from './support/repository-server';

const exact = { exact: true };

const sampleTest = test.extend<{ web: string }>({
  web: async ({ website }, use) => {
    const served = await serveWebsite(website);
    try { await use(served.origin); } finally { await served.stop(); }
  },
});

const tree = (page: Page) => page.getByRole('navigation', { name: 'Repositories', ...exact });
const repositoryRows = (page: Page) => tree(page).locator('.tree-row.repo');
const repositoryNames = async (page: Page) => (await repositoryRows(page).locator('.label').allTextContents()).map((name) => name.trim());

async function openSample(page: Page, web: string) {
  await page.goto(web + '/?sample=1#/home');
  await page.getByRole('button', { name: 'Use sample data', ...exact }).click();
  await expect(page.getByRole('navigation', { name: 'Where you are', ...exact })).toBeVisible();
}

async function navigate(page: Page, path: string) {
  await page.evaluate(async (path) => {
    if (location.hash === '#' + path) return;
    const changed = new Promise<void>((done) => addEventListener('hashchange', () => done(), { once: true }));
    location.hash = path;
    await changed;
  }, path);
}

/** Opens the navigation drawer on a phone. At a desk the sidebar is always open. */
async function openNavigation(page: Page) {
  const open = page.getByRole('button', { name: 'Open navigation', ...exact });
  if (await open.isVisible() && !await page.locator('.drawer-open').count()) await open.click();
  await expect(tree(page)).toBeVisible();
}

/** Takes a screenshot after the drawer and the rows stop moving. */
async function shoot(page: Page, path: string) {
  // The activity dots keep pulsing for the entire time a team is working.
  await page.evaluate(() => Promise.all(document.getAnimations()
    .filter((animation) => animation.effect?.getTiming().iterations !== Infinity)
    .map((animation) => animation.finished)));
  await page.screenshot({ path });
}

/**
 * Adds repositories named extra-001 and up to the sample, without folders. The first `active` of them get one
 * project each, made after every sample project, so that extra-001 is the oldest of them.
 */
async function addRepositories(page: Page, count: number, active = 0) {
  await page.evaluate(([count, active]) => {
    type Row = { id: string; [key: string]: unknown };
    const { store, act } = window.lgtm as unknown as {
      store: { state: { repos: Row[]; projects: Row[] } }; act: { toggleExpanded(key: string, force?: boolean): void };
    };
    const s = store.state;
    const project = s.projects.find((p) => !p.archived)!;
    const later = Math.max(...s.projects.map((p) => Number(p.createdAt) || 0)) + 60_000;
    for (let i = 1; i <= count; i++) {
      const name = 'extra-' + String(i).padStart(3, '0');
      s.repos.push({ id: 'repo-' + name, name, prefix: 'EX', main: 'main', remote: null, folders: {} });
      if (i <= active) s.projects.push({ ...project, id: 'project-' + name, name: 'Work in ' + name, repo: 'repo-' + name, createdAt: later + i });
    }
    // Any change through an action draws the page again.
    act.toggleExpanded('repo:none', false);
  }, [count, active] as const);
}

sampleTest('a handful of repositories all show, without All repositories', async ({ page, web }) => {
  await openSample(page, web);
  await openNavigation(page);
  const sample = await repositoryNames(page);
  expect(sample.length).toBeGreaterThan(1);
  await addRepositories(page, 9 - sample.length);
  await expect(repositoryRows(page)).toHaveCount(9);
  await expect(tree(page).getByRole('button', { name: /^All repositories/ })).toHaveCount(0);
});

sampleTest('149 repositories show the active ones and the open one, then All repositories (149)', async ({ page, web }, info) => {
  await openSample(page, web);
  await openNavigation(page);
  const sample = await repositoryNames(page);
  await addRepositories(page, 149 - sample.length);

  // The sample's repositories have projects, and the added ones have none, so only the sample's show.
  const all = tree(page).getByRole('button', { name: 'All repositories (149)', ...exact });
  await expect(all).toBeVisible();
  await expect(all).toHaveAttribute('aria-expanded', 'false');
  expect(await repositoryNames(page)).toEqual(sample);
  await shoot(page, info.outputPath(`sidebar-149-${info.project.name}.png`));

  // The open repository shows in its place, even without projects.
  await navigate(page, '/r/repo-extra-120');
  await openNavigation(page);
  await expect(repositoryRows(page)).toHaveCount(sample.length + 1);
  expect(await repositoryNames(page)).toEqual([...sample, 'extra-120']);
  await expect(tree(page).locator('.tree-row.repo[aria-current="page"]')).toContainText('extra-120');

  // All repositories shows every repository, and Show fewer folds them again.
  await all.click();
  await expect(repositoryRows(page)).toHaveCount(149);
  const fewer = tree(page).getByRole('button', { name: 'Show fewer repositories', ...exact });
  await expect(fewer).toHaveAttribute('aria-expanded', 'true');
  await fewer.scrollIntoViewIfNeeded();
  await shoot(page, info.outputPath(`sidebar-149-all-${info.project.name}.png`));
  await fewer.click();
  await expect(repositoryRows(page)).toHaveCount(sample.length + 1);
  await expect(all).toBeVisible();
});

sampleTest('at most eight active repositories show, the most recent first', async ({ page, web }) => {
  await openSample(page, web);
  await openNavigation(page);
  const sample = await repositoryNames(page);
  // Twelve added repositories have a project each, newer than the sample's projects.
  await addRepositories(page, 149 - sample.length, 12);
  await expect(tree(page).getByRole('button', { name: 'All repositories (149)', ...exact })).toBeVisible();
  await expect(repositoryRows(page)).toHaveCount(8);
  const names = await repositoryNames(page);
  // The newest added project's repository shows, and the oldest added one is left for All repositories.
  expect(names).toContain('extra-012');
  expect(names).not.toContain('extra-001');
  expect(names).not.toContain('extra-013');
});
