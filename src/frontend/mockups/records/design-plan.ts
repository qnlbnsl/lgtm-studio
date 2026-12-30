import { ArchitectureService } from '@lgtm/api/architecture';
import { architectureWorkspace, architectureSample, architectureServer, fixtureCalls, waitFor } from './design-map';

export type PlanState = 'plan' | 'change-form' | 'review-form' | 'review' | 'review-stale' | 'combined' | 'combined-flow' | 'finding' | 'focus' | 'earlier';

const SPECIFICATION = '# Meadow shop\nA small shop sells supplies online and tells the customer when an order is ready.\n\n## Shop website\n## Order service\n### Card payments\n## Order records\n';

/** Uses the existing local service to save each version and review before mounting the unchanged website. */
export async function designPlan(state: PlanState) {
  const combined = state === 'combined' || state === 'combined-flow';
  const sample = architectureWorkspace({ stepMs: 0, combined });
  const call = fixtureCalls(sample);
  const scanned = state === 'finding' || state === 'earlier';
  const repositoryId = combined ? architectureSample.storefront.id : scanned ? architectureSample.saved.id : architectureSample.fresh.id;
  localStorage.setItem('lgtm-mock:architecture.toured', JSON.stringify([repositoryId, architectureSample.saved.id]));
  localStorage.setItem('lgtm-mock:architecture.technical', 'false');

  if (!combined && !scanned) {
    const choice = { repositoryId, checkout: { place: { case: 'folderId', value: 'folder-' + repositoryId } }, ...architectureSample.account };
    await call(ArchitectureService.method.startArchitectureBlueprint, { ...choice, specification: SPECIFICATION });
    sample.control.advance(10);
    if (state === 'review' || state === 'review-stale') {
      await call(ArchitectureService.method.startArchitectureReview, { ...choice, version: 1 });
      sample.control.advance(10);
    }
    if (state === 'review-stale') {
      await call(ArchitectureService.method.startArchitectureBlueprint, { ...choice, change: 'Add a customer notices service.' });
      sample.control.advance(10);
    }
  }
  if (state === 'earlier') {
    sample.control.saveSample(repositoryId);
    const earlier = sample.control.state(repositoryId).history[0]!;
    location.hash = `/r/${repositoryId}/design/architecture?graph=${encodeURIComponent(earlier.id)}&list=history`;
  }
  if (combined) {
    // External packages have no path in the reused source fixture. Keep their evidence line numbers.
    const sourceOf = sample.sourceOf;
    const imports: Record<string, Record<number, string>> = {
      'storefront:web/src/checkout.tsx': { 2: "import 'lodash'; import 'react'; import 'stripe';", 5: "import '@acme/sms';" },
      'billing:cmd/worker/main.go': { 6: 'import "github.com/acme/sms-go"' },
      'ledger:cmd/worker/main.go': { 5: 'import "github.com/acme/sms-go"' },
    };
    sample.sourceOf = (repositoryId, path) => {
      const text = sourceOf(repositoryId, path);
      const replacements = imports[repositoryId + ':' + path];
      if (text === undefined || !replacements) return text;
      const lines = text.split('\n');
      for (const [line, value] of Object.entries(replacements)) lines[Number(line) - 1] = value;
      return lines.join('\n');
    };
  }
  Object.assign(window, { architecturePlanMockup: { sample, call, control: sample.control, state } });
  return architectureServer(sample);
}

/** Opens the same product forms and view controls that a visitor can use. */
export async function openPlanState(state: PlanState) {
  document.documentElement.dataset.state = state;
  if (state === 'change-form') (await waitFor('.arch-plan-strip button:nth-of-type(1)')).click();
  if (state === 'review-form') (await waitFor('.arch-plan-strip button:nth-of-type(2)')).click();
  if (state === 'review' || state === 'review-stale') (await waitFor('.arch-review > summary')).click();
  if (state === 'focus') (await waitFor('button[aria-label="Focus on the graph"]')).click();
}
