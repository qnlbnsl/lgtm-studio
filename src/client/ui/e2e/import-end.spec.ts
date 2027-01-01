// An import ends when nothing is open, or when the owner ends it.
//
// - After a refusal of previews the interface stays open. The decision card and End import name the same paths.
// - A pending end offers no preview decision.
// - Extras opens only its interface choices again.
// - After the move to later, End import names the interface no longer.
import { clone } from '@bufbuild/protobuf';
import { ImportPart } from '@lgtm/api/checkouts';
import { ImportExtraChoice_Timing as Timing, ImportExtrasSchema, ImportStatus, ProjectService, type ImportExtras } from '@lgtm/api/projects';
import { RequestService } from '@lgtm/api/requests';
import { WorkService } from '@lgtm/api/work';
import { expect, type Page } from '@playwright/test';
import { goTo, openStudio, studioTest } from './support/studio/server';
import { importWorkspace } from './support/studio/import-projects';

const shots = process.env.LGTM_IMPORT_SCREENSHOTS;
const shoot = async (page: Page, name: string) => { if (shots) await page.screenshot({ path: `${shots}/${name}.png`, animations: 'disabled' }); };
const test = studioTest(importWorkspace);
test.use({ ignoreHTTPSErrors: true });

const id = 'importlgtm';
const { TESTS, INTERFACE } = ImportPart;
const cells = [
  { component: 'apps/web', part: TESTS, timing: Timing.NOW }, { component: 'apps/web', part: INTERFACE, timing: Timing.NOW },
  { component: 'services/api', part: TESTS, timing: Timing.NOW }, { component: 'packages/ui', part: TESTS, timing: Timing.SKIP },
  { component: 'packages/ui', part: INTERFACE, timing: Timing.SKIP }, { component: 'packages/sdk', part: TESTS, timing: Timing.SKIP },
];

for (const width of [1440, 900]) test(`the owner ends an import or moves a refused interface to later at ${width} pixels`, async ({ page, studio }, info) => {
  test.skip(info.project.name !== 'desktop', 'The case sets its own widths.');
  await page.setViewportSize({ width, height: 900 });
  const { server } = studio;
  let saved = { cells, suites: ['web'] } as unknown as ImportExtras;
  const selected = () => saved.cells.filter(c => c.part === INTERFACE && c.timing === Timing.NOW).map(c => c.component);
  const save = () => server.change(ProjectService.method.watchProjects, id, { importStatus: ImportStatus.IN_PROGRESS, settings: { importExtras: saved } });
  save();
  server.save(WorkService.method.watchProjectStages, { id, phaseId: 'handover' } as { id: string });
  server.answer(WorkService.method.getImportProgress, () => ({ leftOut: selected().map(label => ({ kind: 'interface', label, answer: 'Skip previews' })) }));
  server.answer(RequestService.method.finishImportExtras, ({ extras }) => { saved = clone(ImportExtrasSchema, extras!); save(); return { extras }; });
  server.answer(WorkService.method.endImport, ({ confirmation }) => {
    if (!confirmation) return { confirmation: 'list', interfaces: selected() };
    server.change(ProjectService.method.watchProjects, id, { importStatus: selected().length ? ImportStatus.PARTIAL : ImportStatus.COMPLETE });
    return {};
  });
  await openStudio(page, studio);
  await goTo(page, `/p/${id}/center/import`);
  // The conversation of the lead fills a narrow view until the owner closes it.
  const lead = page.getByRole('button', { name: 'Import lead', exact: true });
  if (width < 1000 && (await lead.getAttribute('aria-pressed')) === 'true') await lead.click();
  const card = page.getByRole('group', { name: 'Previews are skipped' });
  await expect(card).toContainText('apps/web');
  for (const part of await card.getByRole('button').or(card.getByRole('link')).all()) {
    const box = (await part.boundingBox())!;
    expect(box.x + box.width).toBeLessThanOrEqual(width);
  }
  await shoot(page, `preview-decision-${width}`);

  const end = page.getByRole('button', { name: 'End import', exact: true });
  await end.click();
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByRole('listitem')).toHaveText(['User interface · apps/web']);
  await shoot(page, `end-import-${width}`);
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  // The server refuses the decision while the lead owes the report of an end.
  const pending = (importEndRequested: boolean) => server.change(ProjectService.method.watchProjects, id, { importEndRequested });
  pending(true);
  await expect(page.locator('.ic-header')).toContainText('Waiting for the import report');
  await expect(card).toHaveCount(0);
  // A second confirmed end settles the import without a lead that never answers.
  await expect(end).toBeEnabled();
  await shoot(page, `import-ending-${width}`);
  pending(false);

  await card.getByRole('link').click();
  const grid = page.getByRole('table', { name: 'Extras for each component' });
  await expect(grid.getByRole('radio', { name: 'Skip for Tests of apps/web', exact: true })).toBeDisabled();
  await expect(grid.getByRole('radio', { name: 'As you go for User interface of apps/web', exact: true })).toBeEnabled();
  await shoot(page, `extras-again-${width}`);

  await card.getByRole('button').click();
  await expect(card).toHaveCount(0);
  const sent = server.callsOf(RequestService.method.finishImportExtras).at(-1)!.request as { reconsiderPreviews: boolean };
  expect(sent.reconsiderPreviews).toBe(true);
  await end.click();
  await expect(dialog).toBeVisible();
  await expect(dialog.getByRole('listitem')).toHaveCount(0);
  await shoot(page, `end-import-complete-${width}`);
  await dialog.getByRole('button', { name: 'End import', exact: true }).click();
  await expect(page.locator('.ic-header')).toContainText('Import complete');
  await expect(end).toHaveCount(0);
  await shoot(page, `import-ended-${width}`);
});
