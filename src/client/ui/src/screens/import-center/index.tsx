// The Import center: the Command center tab of an import project.
//
// The owner decided on 2026-12-20 that an import project's Command center tab is replaced by this wizard.
// The steps are Discover, Products, Extras and Import. Each step lives in its own file in this folder,
// with its own stylesheet and its own block of texts, so the steps can be built side by side.
// The design is docs/specs/2026-12-20-import-wizard/ (plan.md, brief.md and mockups/).
import { ImportStatus } from '@lgtm/api/projects';
import type { Project, State } from '../../types';
import { useEffect, useState } from 'preact/hooks';
import { go, href, Icon, swap } from '../../lib';
import { machineOf } from '../../data';
import { ResourceUsage } from '../resource-usage';
import { confirm } from '../../actions';
import { endImport, projectStage, stageLoaded, workBusy, workOffered } from '../../server/work-records';
import { useRun, WorkflowRunState, type WorkflowRun } from '../../server/workflows';
import { questionSubmission, requestRecordsReady, requestsOffered } from '../../server/requests';
import { captureSession } from '../../server/sync';
import { t } from '../../texts';
import { DiscoverStep, discoveryHeld, discoveryStopped } from './discover';
import { ProductsStep } from './products';
import { skipsProducts as singleProduct } from './products-logic';
import { ExtrasStep } from './extras';
import { PreviewFailures, usePreviewFailures } from './preview-failures';
import { PreviewDecision, useRefusedCells } from './preview-decision';
import { ProgressStep, ImportPercentage } from './progress';
import { ImportStopped, StopWord } from './stopped';
import { ownerWait, type OwnerWait } from './waits';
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

// The work starts only after the scope is approved.
function scopeSettled(s: State, project: Project): boolean {
  const phase = projectStage(project.id)?.phaseId;
  return !!phase && ['import', 'delivery', 'publishing', 'handover'].includes(phase);
}

/** A saved single product can reach Extras before the lead confirms the final scope. */
export function skipsProducts(s: State, project: Project): boolean {
  return productsDecision(s, project) === 'absent'
    && (singleProduct(s, project) || scopeSettled(s, project) || !!project.importScopeReady);
}

export function reachedStep(s: State, project: Project): StepId {
  // The lead writes the deliverables after the owner has saved Extras, and its conversation stands beside the Import step.
  if (scopeSettled(s, project) || project.importExtras) return 'import';
  // The server takes no scope choice before each part has its result or the owner goes on without it.
  if (!project.importDiscoverySettled) return 'discover';
  const decision = productsDecision(s, project);
  if (decision === 'pending') return 'products';
  // The lead still completes its draft.
  if (!project.importFinalized) return 'discover';
  return decision === 'answered' || skipsProducts(s, project) ? 'extras' : 'discover';
}

const stepPath = (project: Project, step: StepId): string => `/p/${project.id}/center/${step}`;

/** Both the tab row and the page use the same interpretation of the address. */
export function importNavigation(s: State, project: Project, requested: string | undefined) {
  const reached = reachedStep(s, project);
  const skipped = skipsProducts(s, project);
  const reachedAt = STEPS.indexOf(reached);
  const enabled = (step: StepId, index: number) => index <= reachedAt && !(step === 'products' && skipped);
  const shown = STEPS.find((step, i) => step === requested && enabled(step, i)) ?? reached;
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
    && !!project.importDiscoverySettled && productsDecision(s, project) === 'absent' && !skipped;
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

/** An import whose lead ended makes no progress, so it does not read as in progress. A lead that stopped has no work left
 * from the delivery on, and a lead that errored shows in every phase. */
const leadEnded = (s: State, project: Project) => discoveryStopped(s, project)
  && (!project.importStatus || project.importStatus === ImportStatus.IN_PROGRESS)
  && (s.agents.find(a => a.id === project.lead)?.state === 'failed'
    || !['delivery', 'publishing', 'handover'].includes(projectStage(project.id)?.phaseId ?? ''));

const waitText = { answer: 'import_center.status.answer', approval: 'import_center.status.approval', decision: 'import_center.status.decision' } as const;

/** What the owner decides in the wizard comes first, because the import has no work before it. */
function importWait(s: State, project: Project): OwnerWait & { step?: StepId } | undefined {
  const step = reachedStep(s, project);
  if (step === 'products' || step === 'extras' && !project.importExtras || step === 'discover' && discoveryHeld(project))
    return { for: 'decision', to: stepPath(project, step), step };
  return ownerWait(s, project);
}

/** Whether the project tree marks an import that waits for the owner. */
export function importWaits(s: State, project: Project): boolean {
  return !project.importEndRequested && (!project.importStatus || project.importStatus === ImportStatus.IN_PROGRESS)
    && !leadEnded(s, project) && !!importWait(s, project);
}

/** Revisiting an earlier step leaves the project's actual state in the tree. */
export function ImportTreeState({ s, project }: Pick<StepProps, 's' | 'project'>) {
  if (project.importEndRequested) return <>{t('import_center.status.ending')}</>;
  const status = project.importStatus;
  if (status && status !== ImportStatus.IN_PROGRESS) return <>{t(statusText[status])}</>;
  if (leadEnded(s, project)) return <StopWord s={s} project={project} />;
  const wait = importWait(s, project);
  if (wait?.step === 'products') return <>{t('import_center.sidebar.products')}</>;
  if (wait?.step === 'extras') return <>{t('import_center.sidebar.extras')}</>;
  const step = reachedStep(s, project);
  if (step === 'import') return <ImportPercentage s={s} project={project} waits={wait && t(waitText[wait.for])} />;
  // The row has room for a short word. The header says what the import waits for.
  if (wait) return <span title={t(waitText[wait.for])}>{t('chats.waiting')}</span>;
  return <>{t(step === 'discover' ? 'import_center.progress.state.found' : statusText[ImportStatus.IN_PROGRESS])}</>;
}

// A queued start belongs to the workflow that requested it, including child runs.
function waitingStarts(run?: WorkflowRun): string[] {
  if (!run || run.state !== WorkflowRunState.OPEN) return [];
  return [...run.queue.map(q => q.reason), ...run.steps.flatMap(step => waitingStarts(step.run))];
}

function ImportState({ s, project }: Pick<StepProps, 's' | 'project'>) {
  const [scope] = useState(captureSession);
  const active = !project.archived && (!project.importStatus || project.importStatus === ImportStatus.IN_PROGRESS);
  const { run } = useRun(active ? scope : null, project.id);
  const starts = active ? waitingStarts(run) : [];
  const runner = active && machineOf(s, project.workerMachine ?? project.machine);
  const wait = active ? importWait(s, project) : undefined;
  return <div class="ic-status" role="status">
    {wait ? <a class="ic-wait" href={href(wait.to)}>{t(waitText[wait.for])}{wait.step && ' · ' + t(STEP_NAMES[wait.step])}</a>
      : runner && runner.status === 'offline' ? t('import_plan.disconnected', { machine: runner.name })
        : !starts.length && t(statusText[project.importStatus ?? ImportStatus.IN_PROGRESS])}
    {starts.length > 0 && <div>{[t('import_center.status.waits', { count: starts.length }), ...new Set(starts.filter(Boolean))].join(' · ')}</div>}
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
  const refused = useRefusedCells(s, project);
  const props: StepProps = { s, project, next };
  const machine = machineOf(s, project.workerMachine ?? project.machine);
  return <div class="ic" data-main>
    <div class="ic-header">
      {project.importEndRequested ? <div class="ic-status" role="status">{t('import_center.status.ending')}</div>
        : project.pause ? <div class="ic-status" role="status">{t('import_center.status.paused')}</div>
        : leadEnded(s, project) ? <ImportStopped s={s} project={project} />
        : <ImportState s={s} project={project} />}
      {machine && project.importExtras && !project.importEndRequested && project.importStatus === ImportStatus.IN_PROGRESS && !project.archived &&
        (shown === 'extras' || shown === 'import' || project.pause) && <ResourceUsage key={project.id} machine={machine} project={project} />}
      {project.importStatus === ImportStatus.IN_PROGRESS && !project.archived &&
        <button type="button" class="btn sm" disabled={workBusy('project:' + project.id) || projectStage(project.id)?.phaseId === 'publishing'}
          onClick={() => void confirmEnd(project.id)}>{t('import_center.end.action')}</button>}
    </div>
    <div class="ic-body">
      <PreviewFailures failures={failures} />
      <PreviewDecision key={project.id} s={s} project={project} cells={refused} selecting={shown === 'extras'} />
      {shown === 'discover' ? <DiscoverStep key={project.id} {...props} nextStep={nextStep} settled={settled} skipped={skipped} />
        : shown === 'products' ? <ProductsStep {...props} />
        : shown === 'extras' ? <ExtrasStep key={project.id} {...props} settled={settled} reconsider={refused.length > 0} />
        : <ProgressStep {...props} settled={settled} blockedSprints={failures.map(f => f.sprintId)} />}
    </div>
  </div>;
}
