// The Import center: the Command center tab of an import project.
//
// The owner decided on 2026-12-20 that an import project's Command center tab is replaced by this wizard.
// The steps are Discover, Products, Extras and Import. Each step lives in its own file in this folder,
// with its own stylesheet and its own block of texts, so the steps can be built side by side.
// The design is docs/specs/2026-12-20-import-wizard/ (plan.md, brief.md and mockups/).
import { ImportStatus } from '@lgtm/api/projects';
import type { Project, State } from '../../types';
import { useEffect, useState } from 'preact/hooks';
import { go, Icon, swap } from '../../lib';
import { confirm } from '../../actions';
import { endImport, projectStage, stageLoaded, workBusy, workOffered } from '../../server/work-records';
import { useRun } from '../../server/workflows';
import { questionSubmission, requestRecordsReady, requestsOffered } from '../../server/requests';
import { captureSession } from '../../server/sync';
import { t } from '../../texts';
import { DiscoverStep, discoveryRunning, discoveryStopped } from './discover';
import { ProductsStep } from './products';
import { skipsProducts as singleProduct } from './products-logic';
import { ExtrasStep } from './extras';
import { PreviewFailures, usePreviewFailures } from './preview-failures';
import { ProgressStep, ImportPercentage } from './progress';
import { ImportStopped, StopWord } from './stopped';
import '../../css/import-center.css';

export type StepId = 'discover' | 'products' | 'extras' | 'import';
export const STEPS: StepId[] = ['discover', 'products', 'extras', 'import'];
const STEP_NAMES = { discover: 'import_center.step.discover', products: 'import_center.step.products', extras: 'import_center.step.extras', import: 'import_center.step.import' } as const;

/** What every step receives. */
export interface StepProps { s: State; project: Project; next: () => void }

/** Whether a project is the repository's import project. */
export function isImportProject(project: Project): boolean {
  return project.kind === 'import';
}

// A cancelled form waits for a replacement checklist or an explicit single-product finding.
// The project keeps this distinction even when the request watch drops an old form.
function productsDecision(s: State, project: Project) {
  const saved = project.importChoices?.find(c => c.kind === 'products');
  const forms = s.requests.filter(r => r.project === project.id && r.importChoice === 'products');
  const open = forms.find(r => r.status === 'open');
  if (open) {
    // An answer from either Products or Questions can be saved before the request watch catches up.
    const scope = captureSession();
    return scope && questionSubmission(scope, open.id)?.submitted ? 'answered' : 'pending';
  }
  if (saved?.answered || forms.some(r => r.status === 'answered')) return 'answered';
  // The request watch can retain cancelled forms after the project has superseded them.
  if (!saved && singleProduct(s, project)) return 'absent';
  return saved || forms.length ? 'pending' : 'absent';
}

// The Import step opens only after the owner has approved the confirmed scope.
function scopeSettled(s: State, project: Project): boolean {
  const phase = projectStage(project.id)?.phaseId;
  return !!phase && ['import', 'delivery', 'publishing', 'handover'].includes(phase);
}

/** A saved single product can reach Extras before the lead confirms the final scope. */
export function skipsProducts(s: State, project: Project): boolean {
  if (productsDecision(s, project) !== 'absent') return false;
  if (singleProduct(s, project) || scopeSettled(s, project)) return true;
  return !!project.importScopeReady && !discoveryRunning(project) && !discoveryStopped(s, project);
}

export function reachedStep(s: State, project: Project): StepId {
  if (scopeSettled(s, project)) return 'import';
  const decision = productsDecision(s, project);
  // The lead asks about products as soon as their scout reports; the other scouts can still run.
  if (decision === 'pending') return 'products';
  if (decision === 'answered' || project.importExtras) return 'extras';
  if (discoveryRunning(project) || discoveryStopped(s, project)) return 'discover';
  if (skipsProducts(s, project)) return 'extras';
  return 'discover';
}

const stepPath = (project: Project, step: StepId): string => `/p/${project.id}/center/${step}`;

/** Both the tab row and the page use the same interpretation of the address. */
export function importNavigation(s: State, project: Project, requested: string | undefined) {
  const reached = reachedStep(s, project);
  const skipped = skipsProducts(s, project);
  const reachedAt = STEPS.indexOf(reached);
  const enabled = (step: StepId, index: number) => index <= reachedAt && !(step === 'products' && skipped);
  // While the scouts still run, the center opens on Discover and its live map; later steps that
  // are already reached stay one click away.
  const landing: StepId = discoveryRunning(project) && reached !== 'import' ? 'discover' : reached;
  const shown = STEPS.find((step, i) => step === requested && enabled(step, i)) ?? landing;
  const open = (step: StepId) => go(stepPath(project, step));
  // Discover offers only reached steps. The forms call next after saving, using the callback
  // from before the save unlocked the following step. The destination still checks its own route.
  const nextStep = STEPS.find((step, i) => i > STEPS.indexOf(shown) && (shown !== 'discover' || enabled(step, i)));
  const next = () => { if (nextStep) open(nextStep); };
  // A deep link can arrive before either watch has sent its first snapshot.
  const scope = captureSession();
  const ready = ((!workOffered() || stageLoaded(project.id))
    && (!requestsOffered() || !!scope && requestRecordsReady(scope)));
  // A completed report and the lead's selection question are separate writes.
  // Keep a Products deep link while the decision is still unknown.
  const awaitingProducts = requested === 'products' && reached === 'discover' && !discoveryStopped(s, project)
    && !discoveryRunning(project) && productsDecision(s, project) === 'absent' && !skipped;
  const replacement = ready && !awaitingProducts && requested && requested !== shown ? stepPath(project, shown) : undefined;
  return { reachedAt, skipped, shown, open, next, nextStep, replacement, settled: scopeSettled(s, project) };
}

type Navigation = ReturnType<typeof importNavigation>;

export function ImportSteps({ navigation }: { navigation: Navigation }) {
  // The stepper stays mounted when the lead's conversation fills the view.
  const { reachedAt, skipped, shown, open, replacement } = navigation;
  useEffect(() => { if (replacement) swap(replacement); }, [replacement]);
  return <ol class="ic-steps" aria-label={t('import_center.steps')}>
    {STEPS.map((id, i) => {
      const skip = id === 'products' && skipped;
      const state = id === shown ? 'on' : skip ? 'skipped' : reachedAt > i ? 'done' : '';
      return <li key={id} class={state}>
        <button type="button" disabled={reachedAt < i || skip} aria-current={id === shown ? 'step' : undefined} onClick={() => open(id)}>
          <span class="ic-step-n">{state === 'done' ? <Icon name="check" size={11} /> : i + 1}</span>{t(STEP_NAMES[id])}
          {skip && <span class="ic-skipped">{t('import_center.step.skipped')}</span>}
        </button>
        {i < STEPS.length - 1 && <span class="ic-sep" aria-hidden="true" />}
      </li>;
    })}
  </ol>;
}

const statusText = {
  [ImportStatus.UNSPECIFIED]: 'import_center.status.active',
  [ImportStatus.IN_PROGRESS]: 'import_center.status.active',
  [ImportStatus.COMPLETE]: 'import_center.status.complete',
  [ImportStatus.PARTIAL]: 'import_center.status.partial',
  [ImportStatus.NEEDS_REFRESH]: 'import_center.status.refresh',
} as const;

/** An import whose lead ended makes no progress before its delivery, so it does not read as in progress. */
const leadEnded = (s: State, project: Project) => discoveryStopped(s, project)
  && (!project.importStatus || project.importStatus === ImportStatus.IN_PROGRESS)
  && !['delivery', 'publishing', 'handover'].includes(projectStage(project.id)?.phaseId ?? '');

/** Revisiting an earlier step leaves the project's actual state in the tree. */
export function ImportTreeState({ s, project }: Pick<StepProps, 's' | 'project'>) {
  if (project.importEndRequested) return <>{t('import_center.status.ending')}</>;
  const status = project.importStatus;
  if (status && status !== ImportStatus.IN_PROGRESS) return <>{t(statusText[status])}</>;
  if (leadEnded(s, project)) return <StopWord s={s} project={project} />;
  switch (reachedStep(s, project)) {
    case 'discover': return <>{t('import_center.progress.state.found')}</>;
    case 'products': return <>{t('import_center.sidebar.products')}</>;
    case 'extras': return <>{t('import_center.sidebar.extras')}</>;
    case 'import': return <ImportPercentage s={s} project={project} />;
  }
}

/** The state of an import that has not stopped. A lead that waits for its start says what it waits for. */
function ImportState({ s, project }: Pick<StepProps, 's' | 'project'>) {
  const [scope] = useState(captureSession);
  const starts = s.agents.find((a) => a.id === project.lead)?.state === 'starting';
  const { run } = useRun(starts ? scope : null, project.id);
  const waits = starts && run?.queue[0]?.reason;
  return <div class="ic-status" role="status">
    {waits ? t('import_center.status.waits') + ' · ' + waits : t(statusText[project.importStatus ?? ImportStatus.IN_PROGRESS])}
  </div>;
}

async function confirmEnd(projectId: string) {
  const session = captureSession();
  const preview = await endImport(projectId);
  if (!preview?.confirmation || !session?.isCurrent()) return;
  const left = [
    ...(preview.architecture ? [t('import_center.discover.part.architecture')] : []),
    ...preview.assignments,
    ...preview.interfaces.map(path => t('import_center.extras.cap_ui') + ' · ' + path),
    ...preview.tests.map(path => t('import_center.extras.cap_tests') + ' · ' + path),
    ...(preview.delivery ? [t('import_center.end.delivery')] : []),
  ];
  confirm({
    title: t('import_center.end.action'),
    body: left.length ? t('import_center.end.remaining') : t('import_center.status.complete'),
    lost: left, action: t('import_center.end.action'), waitForReply: true,
    onConfirm: () => session.isCurrent() && endImport(projectId, preview.confirmation),
  });
}

export function ImportCenter({ s, project, navigation }: { s: State; project: Project; navigation: Navigation }) {
  const { shown, next, nextStep, settled, skipped } = navigation;
  const failures = usePreviewFailures(project.id)
    .filter(f => !f.sprintId || !s.sprints.some(sp => sp.id === f.sprintId && sp.phaseId === 'done'));
  const props: StepProps = { s, project, next };
  return <div class="ic" data-main>
    <div class="ic-header">
      {project.importEndRequested ? <div class="ic-status" role="status">{t('import_center.status.ending')}</div>
        : leadEnded(s, project) ? <ImportStopped s={s} project={project} />
        : <ImportState s={s} project={project} />}
      {project.importStatus === ImportStatus.IN_PROGRESS && !project.archived &&
        <button type="button" class="btn sm" disabled={workBusy('project:' + project.id) || projectStage(project.id)?.phaseId === 'publishing'}
          onClick={() => void confirmEnd(project.id)}>{t('import_center.end.action')}</button>}
    </div>
    <div class="ic-body">
      <PreviewFailures failures={failures} />
      {shown === 'discover' ? <DiscoverStep key={project.id} {...props} nextStep={nextStep} settled={settled} skipped={skipped} />
        : shown === 'products' ? <ProductsStep {...props} />
        : shown === 'extras' ? <ExtrasStep key={project.id} {...props} settled={settled} />
        : <ProgressStep {...props} blockedSprints={failures.map(f => f.sprintId)} />}
    </div>
  </div>;
}
