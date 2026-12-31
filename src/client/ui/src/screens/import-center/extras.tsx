// Extras keeps one timing per offered component and part, independent of the visible grouping.
import { useEffect, useMemo, useState } from 'preact/hooks';
import { ResourceUsage } from '../resource-usage';
import { importLevels, parallelism } from '../../resource-usage';
import { machineOf } from '../../data';
import { ReviewDeliverables } from './review-deliverables';
import { selectedProducts } from './products-logic';
import type { StepProps } from './index';
import { Icon } from '../../lib';
import { t } from '../../texts';
import { ImportExtraChoice_Timing as Timing } from '@lgtm/api/projects';
import type { ImportTestSuite } from '@lgtm/api/requests';
import { importExtrasInventory } from '../../server/settings';
import {
  allowedCaps, partOf, combine, offeredComponents, eligible, estimateOf, rowsOf, type ExtraRow, type Cap, type ExtrasComponent,
} from './extras-model';
import { discoveryRunning, discoveryStopped, hasResult } from './discover';
import { storeChoice } from './extras-answers';
import { CellPanel, options, RunningSuites, Summary } from './extras-parts';
import { ExtrasGrid } from './extras-grid';
import '../../css/import-extras.css';

type Scan = { status: 'ready' | 'pending' | 'failed' | 'loading'; components: ExtrasComponent[]; caps: Cap[]; guide: boolean; suites: ImportTestSuite[]; definition: string };
const nothing = { components: [], caps: [], guide: false, suites: [], definition: '' };

/** Live request changes trigger a refresh, but never decide which paths are in scope. */
function useExtras({ s, project }: StepProps) {
  const [attempt, retry] = useState(0);
  const products = s.requests.find(r => r.project === project.id && r.importChoice === 'products');
  const key = useMemo(() => ({ id: project.id }), [project.id, products?.id, products?.status, attempt]);
  const [response, setResponse] = useState<{ key: typeof key; scan: Scan }>();
  useEffect(() => {
    let current = true;
    const publish = (status: Scan['status'], found: Partial<Scan> = {}) => {
      if (current) setResponse({ key, scan: { ...nothing, ...found, status } });
    };
    importExtrasInventory(key.id).then(result => {
      const components = offeredComponents(result);
      if (!components) return publish(result.productsPending ? 'pending' : 'failed');
      publish('ready', { components, caps: allowedCaps(result.allowedParts), guide: !!result.inventory?.repositoryGuide,
        suites: result.testSuites, definition: result.testDefinitionSha256 });
    }).catch(() => publish('failed'));
    return () => { current = false; };
  }, [key]);
  const scan = response?.key === key ? response.scan : { ...nothing, status: 'loading' as const };
  return { ...scan, refresh: () => retry(n => n + 1) };
}

function BasicImport({ s, project, guide }: Pick<StepProps, 's' | 'project'> & { guide: boolean }) {
  const machine = machineOf(s, project.machine)?.name;
  const items = [
    t('import_center.extras.map'),
    guide && t('import_center.extras.guide'),
    machine && t('import_center.extras.workspace', { machine }),
    selectedProducts(s, project),
  ];
  return <div class="ex-done">
    <span class="ex-check"><Icon name="check" size={20} /></span>
    <div>
      <b>{t('import_center.extras.done_title')}</b>
      <ul>{items.map(item => item && <li key={item}><Icon name="circle-check" size={13} />{item}</li>)}</ul>
    </div>
  </div>;
}

export function ExtrasStep(props: StepProps & { settled: boolean; reconsider?: boolean }) {
  const { s, project, next, settled } = props;
  const repoName = s.repos.find(r => r.id === project.repo)?.name ?? '';
  const { components, caps, guide, status, suites, definition, refresh } = useExtras(props);
  const unavailable = status !== 'ready';
  const saved = project.importExtras;
  const [draft, setDraft] = useState(() => new Map<string, Timing>());
  const [focus, setFocus] = useState<string>();
  const machine = machineOf(s, project.workerMachine ?? project.machine);
  const [level, setLevel] = useState('');
  const resourceUsage = saved?.resourceUsage ?? importLevels(machine?.resourceUsage).find(l => l.level === level)?.level ?? '';
  const capacity = parallelism(machine, resourceUsage);
  const [busy, setBusy] = useState(false);
  // The project watch and the save reply can arrive in either order.
  const [confirmed, setConfirmed] = useState(false);
  // The saved choice opens the progress, where the lead writes the deliverables and asks its questions.
  useEffect(() => {
    if (confirmed && saved) next();
  }, [confirmed, saved, next]);
  // A later refusal opens the interface choices once more.
  useEffect(() => { if (!props.reconsider) setConfirmed(false); }, [props.reconsider]);
  const [failed, setFailed] = useState(false);
  // The definition that a refused save confirmed. The refresh shows the one that replaced it.
  const [refused, setRefused] = useState<string>();

  // After a refusal of previews the owner can choose the interface again. Every other saved choice stays.
  const reconsider = !!props.reconsider && !!saved && !confirmed;
  const locked = busy || !!saved && !reconsider;
  const fixed = (row: ExtraRow) => locked || reconsider && row.cap !== 'ui';
  const initial = saved?.cells ?? [];
  const rows = rowsOf(components, caps, initial, saved && !reconsider ? undefined : draft);
  const available = rows.filter(r => eligible(r.component[r.cap]));
  const matching = (value: Timing) => available.filter(r => r.timing === value);
  const items = matching(Timing.NOW).map(r => ({ ...r, estimate: estimateOf(r.component[r.cap]) }));
  const skipped = matching(Timing.SKIP);
  const now = new Set(matching(Timing.NOW).filter(r => r.cap === 'tests').map(r => r.component.path));
  const runs = (suite: ImportTestSuite) => saved ? saved.suites.includes(suite.key)
    : suite.components.length > 0 && suite.components.every(path => now.has(path));
  const running = suites.filter(runs);
  // The save confirms exactly these suites of this definition, so all of their commands were on the screen before.
  const offer = JSON.stringify([definition, running.map(suite => suite.key)]);
  const [seen, setSeen] = useState<string>();
  const unread = running.length > 0 && seen !== offer;
  const shown = rows.find(r => r.key === focus) ?? available.find(r => r.cap === 'ui') ?? available[0];
  const choose = (targets: ExtraRow[], value: Timing) => {
    setDraft(previous => {
      const next = new Map(previous);
      for (const row of targets) if (!fixed(row)) next.set(row.key, value);
      return next;
    });
  };
  const finish = async () => {
    if (unavailable || locked || unread) return;
    setBusy(true); setFailed(false); setRefused(undefined);
    // A changed selection keeps exactly the cells of the saved one.
    const cells = reconsider
      ? saved!.cells.map(c => ({ ...c, timing: available.find(r => r.component.path === c.component && partOf(r.cap) === c.part)?.timing ?? c.timing }))
      : available.map(r => ({ component: r.component.path, part: partOf(r.cap), timing: r.timing }));
    const stored = await storeChoice(s, project, { cells, suites: [], resourceUsage }, definition, reconsider);
    if (!stored) { setBusy(false); setFailed(true); setRefused(definition); refresh(); return; }
    setConfirmed(true);
  };
  // A later selection of the interface joins an import that has started.
  const action = t(settled ? 'import_center.extras.save' : 'import_center.extras.start');

  const architecture = project.importDiscovery?.find(part => part.part === 'architecture');
  const stopped = !settled && discoveryStopped(s, project);
  const discovering = discoveryRunning(project);
  const complete = !stopped && !discovering && project.importDiscovery?.every(hasResult);
  return <section class="ic-extras ex-wrap" aria-label={t('import_center.extras.title')}><div class="ex">
    <div class="ex-main">
      {complete && architecture && <BasicImport s={s} project={project} guide={guide} />}
      {complete && !architecture && <div class="ex-done"><Icon name="circle-check" size={18} /><b>{t('import_center.extras.discovery_complete')}</b></div>}
      {!complete && <p class="ex-note" role="status">
        {stopped ? t('import_center.discover.stopped', { name: repoName }) : discovering ? t('import_center.extras.discovery_pending')
          : architecture && !['mapped', 'reused'].includes(architecture.state)
            ? t('import_center.discover.incomplete', { name: repoName }) : t('import_center.extras.discovery_incomplete')}
      </p>}
      {unavailable && <div class="ex-note" role={status === 'failed' ? 'alert' : 'status'}>
        <p>{t(status === 'failed' ? 'import_center.extras.scan_failed' : status === 'pending' ? 'import_center.extras.products_pending' : 'import_center.extras.scanning')}</p>
        {refresh && status !== 'loading' && <button type="button" class="btn" onClick={refresh}>{t('import_center.extras.retry')}</button>}
      </div>}
      {!unavailable && (available.length
        ? <ExtrasGrid components={components} caps={caps} rows={rows} focus={shown?.key} show={setFocus} choose={choose} locked={rows => rows.every(fixed)} />
        : <p class="ex-note">{t(caps.length ? 'import_center.extras.no_estimates' : 'import_center.extras.outside_update')}</p>)}
    </div>
    <aside class="ex-side" aria-label={t('import_center.extras.panel')}>
      {shown && <div class="ex-side-body" key={shown.key}>
        <CellPanel component={shown.component} cap={shown.cap} timing={shown.timing} repo={repoName}
          locked={fixed(shown)} choose={value => choose([shown], value)} suites={suites} runs={runs} />
      </div>}
      <footer class="ex-foot">
        {machine && !saved && <ResourceUsage machine={machine} project={project} draft={{ level: resourceUsage, busy, choose: setLevel }} />}
        {!unavailable && available.length > 0 && <Summary groups={options.map(value => ({ timing: value, items: matching(value) }))}
          caps={caps.filter(cap => available.some(r => r.cap === cap))} time={combine(items, capacity)} />}
        {!unavailable && running.length > 0 && <>
          <p class="ex-foot-sum">{t('import_center.extras.suites_run', { count: running.length, suites: running.map(suite => suite.key).join(', ') })}</p>
          <RunningSuites key={offer} suites={running} replaced={failed} unread={unread} onSeen={() => setSeen(offer)} />
        </>}
        {failed && <p class="ex-error" role="alert">{t(status === 'ready' && refused !== undefined && refused !== definition
          ? 'import_center.extras.definition_changed' : 'import_center.extras.failed')}</p>}
        {saved && !settled && !reconsider && <p role="status">{t(project.importScopeReady ? 'import_center.extras.ready' : 'import_center.extras.waiting')}</p>}
        <div class="ex-actions">
          {saved && !settled && !reconsider ? <ReviewDeliverables project={project} />
            : saved && !reconsider ? <button type="button" class="btn primary" onClick={next}>{t('import_center.extras.progress')}</button>
            : <>
              <button type="button" class="btn primary" disabled={locked || unavailable || unread} onClick={finish}>{action}</button>
              {available.length > 0 && !reconsider && <button type="button" class="btn ghost" disabled={locked || skipped.length === available.length}
                onClick={() => choose(available, Timing.SKIP)}>{t('import_center.extras.skip_all')}</button>}
            </>}
        </div>
      </footer>
    </aside>
  </div></section>;
}
