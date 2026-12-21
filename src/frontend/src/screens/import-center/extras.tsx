// Extras keeps one timing per offered component and part, independent of the visible grouping.
import { useEffect, useMemo, useState } from 'preact/hooks';
import { machineOf } from '../../data';
import { selectedProducts } from './products-logic';
import type { StepProps } from './index';
import { Icon, cx, href } from '../../lib';
import { t } from '../../texts';
import { ImportExtraChoice_Timing as Timing } from '@lgtm/api/projects';
import { sampleExtraChoices } from '@lgtm/mock-server/identifiers';
import { importExtrasInventory } from '../../server/settings';
import {
  CAPS, allowedCaps, partOf, combine, offeredComponents, eligible, estimateOf, rowsOf, keyOf, type ExtraRow, duration, type Cap, type ExtrasComponent,
} from './extras-model';
import { discoveryRunning, discoveryStopped } from './discover';
import { sampleExtras } from './extras-sample';
import { sampleProductScope, storeChoice } from './extras-answers';
import { CellPanel, Complexity, Time, capName, firstUse, timingClass, timingIcon, timingName } from './extras-parts';
import { ExtrasGrid } from './extras-grid';
import '../../css/import-extras.css';

type Scan = { status: 'ready' | 'pending' | 'failed' | 'loading'; components: ExtrasComponent[]; caps: Cap[]; guide: boolean };

/** Live request changes trigger a refresh, but never decide which paths are in scope. */
function useExtras({ s, project }: StepProps) {
  const [attempt, retry] = useState(0);
  const remote = s.server.agentMode;
  const products = s.requests.find(r => r.project === project.id && r.importChoice === 'products');
  const key = useMemo(() => ({ id: project.id, remote }), [project.id, remote, products?.id, products?.status, attempt]);
  const [response, setResponse] = useState<{ key: typeof key; scan: Scan }>();
  useEffect(() => {
    if (!key.remote) return;
    let current = true;
    const publish = (status: Scan['status'], components: ExtrasComponent[] = [], caps: Cap[] = [], guide = false) => {
      if (current) setResponse({ key, scan: { status, components, caps, guide } });
    };
    importExtrasInventory(key.id).then(result => {
      const components = offeredComponents(result);
      if (!components) return publish(result.productsPending ? 'pending' : 'failed');
      publish('ready', components, allowedCaps(result.allowedParts), !!result.inventory?.repositoryGuide);
    }).catch(() => publish('failed'));
    return () => { current = false; };
  }, [key]);
  if (remote) {
    const scan = response?.key === key ? response.scan : { status: 'loading' as const, components: [], caps: [], guide: false };
    return { ...scan, refresh: () => retry(n => n + 1) };
  }
  const scope = sampleProductScope(s, project);
  const components = scope ? sampleExtras.filter(c => scope.paths.has(c.path)).map(c => ({ ...c, shared: scope.shared.has(c.path) })) : sampleExtras;
  return { components, caps: CAPS, guide: true, status: scope?.pending ? 'pending' as const : 'ready' as const, refresh: undefined };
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

export function ExtrasStep(props: StepProps & { settled: boolean }) {
  const { s, project, next, settled } = props;
  const repoName = s.repos.find(r => r.id === project.repo)?.name ?? '';
  const { components, caps, guide, status, refresh } = useExtras(props);
  const unavailable = status !== 'ready';
  const saved = project.importExtras;
  const [draft, setDraft] = useState(() => new Map<string, Timing>());
  const [focus, setFocus] = useState<string>();
  const [busy, setBusy] = useState(false);
  // The project watch and the save reply can arrive in either order.
  const [confirmed, setConfirmed] = useState(false);
  useEffect(() => {
    if (confirmed && saved && settled) next();
  }, [confirmed, saved, settled, next]);
  const [failed, setFailed] = useState(false);

  const locked = busy || !!saved;
  const initial = saved?.cells ?? (s.server.agentMode ? [] : sampleExtraChoices);
  const rows = rowsOf(components, caps, initial, saved ? undefined : draft);
  const available = rows.filter(r => eligible(r.component[r.cap]));
  const matching = (value: Timing) => available.filter(r => r.timing === value);
  const items = matching(Timing.NOW).map(r => ({ ...r, estimate: estimateOf(r.component[r.cap]) }));
  const total = combine(items);
  const later = matching(Timing.AS_YOU_GO);
  const skipped = matching(Timing.SKIP);
  const shown = rows.find(r => r.key === focus) ?? available.find(r => r.cap === 'ui') ?? available[0];
  const choose = (targets: ExtraRow[], value: Timing) => {
    if (locked) return;
    setDraft(previous => {
      const next = new Map(previous);
      for (const row of targets) next.set(row.key, value);
      return next;
    });
  };
  const finish = async () => {
    if (unavailable || locked) return;
    setBusy(true); setFailed(false);
    const cells = available.map(r => ({ component: r.component.path, part: partOf(r.cap), timing: r.timing }));
    const stored = await storeChoice(s, project, { cells, suites: [] });
    if (!stored) { setBusy(false); setFailed(true); return; }
    setConfirmed(true);
  };
  const chip = (value: Timing) => <span class={cx('ex-chip', timingClass(value))}>
    <Icon name={timingIcon(value)} size={12} />{timingName(value)} <b>{matching(value).length}</b>
  </span>;
  const action = s.server.agentMode ? t('import_center.extras.save')
    : items.length ? t('import_center.extras.start_now', { count: items.length })
    : later.length ? t('import_center.extras.start_go') : t('import_center.extras.start_skip');

  const architecture = project.importDiscovery?.find(part => part.part === 'architecture');
  const stopped = !settled && discoveryStopped(s, project);
  const running = discoveryRunning(project);
  const complete = !stopped && !running && project.importDiscovery?.every(part =>
    part.part === 'architecture' ? part.state === 'mapped' || part.state === 'reused' : part.state === 'reported' || part.state === 'reused');
  return <section class="ic-extras ex-wrap" aria-label={t('import_center.extras.title')}><div class="ex">
    <div class="ex-main">
      {complete && architecture && <BasicImport s={s} project={project} guide={guide} />}
      {complete && !architecture && <div class="ex-done"><Icon name="circle-check" size={18} /><b>{t('import_center.extras.discovery_complete')}</b></div>}
      {!complete && <p class="ex-note" role="status">
        {stopped ? t('import_center.discover.stopped', { name: repoName }) : running ? t('import_center.extras.discovery_pending')
          : architecture && !['mapped', 'reused'].includes(architecture.state)
            ? t('import_center.discover.incomplete', { name: repoName }) : t('import_center.extras.discovery_incomplete')}
      </p>}
      {unavailable && <div class="ex-note" role={status === 'failed' ? 'alert' : 'status'}>
        <p>{t(status === 'failed' ? 'import_center.extras.scan_failed' : status === 'pending' ? 'import_center.extras.products_pending' : 'import_center.extras.scanning')}</p>
        {refresh && status !== 'loading' && <button type="button" class="btn" onClick={refresh}>{t('import_center.extras.retry')}</button>}
      </div>}
      {!unavailable && (available.length ? <>
          <ExtrasGrid components={components} caps={caps} rows={rows} focus={shown?.key} show={setFocus} choose={choose} locked={locked} />
          <div class="ex-sum">
            <h3>{t('import_center.extras.estimate', { count: items.length })}</h3>
            {total ? <>
              <div class="ex-sum-row"><span>{t('import_center.extras.complexity')}</span><Complexity level={total.level} /></div>
              <div class="ex-sum-row"><span>{t('import_center.extras.time')}</span><b>{duration(total.low, total.high)}</b>
                <span class="ex-muted">{t('import_center.extras.agents', { count: total.agents })}</span></div>
              <div class="ex-sum-row"><span>{t('import_center.extras.drives')}</span><span class="ex-drivers">
                {total.drivers.map(d => <span key={keyOf(d.component, d.cap)} class="ex-tag outline">{d.component.name} · {capName(d.cap)}</span>)}</span></div>
            </> : <p class="ex-muted">{t(items.length ? 'import_center.extras.unknown' : 'import_center.extras.empty')}</p>}
            {[later, skipped].map(group => group.length > 0 && <div key={group[0].timing} class="ex-list">
              <b>{timingName(group[0].timing)}</b>
              {group.map(row => <div key={row.key}><span>{capName(row.cap)} · {row.component.name}</span>
                {row.timing === Timing.AS_YOU_GO && <span class="ex-muted">{firstUse(row.cap)}</span>}</div>)}
            </div>)}
          </div>
        </> : <p class="ex-note">{t(caps.length ? 'import_center.extras.no_estimates' : 'import_center.extras.outside_update')}</p>)}
    </div>
    <aside class="ex-side" aria-label={t('import_center.extras.panel')}>
      {shown && <div class="ex-side-body" key={shown.key}>
        <CellPanel component={shown.component} cap={shown.cap} timing={shown.timing} repo={repoName}
          locked={locked} choose={value => choose([shown], value)} />
      </div>}
      <footer class="ex-foot">
        {!unavailable && <>
          <div class="ex-foot-sum">
            {chip(Timing.NOW)}
            {total ? <><Complexity level={total.level} /><Time low={total.low} high={total.high} /></>
              : <span>{t(items.length ? 'import_center.extras.unknown' : saved && !later.length ? 'import_center.extras.skipped' : 'import_center.extras.nothing_up_front')}</span>}
          </div>
          <div class="ex-foot-sum">{chip(Timing.AS_YOU_GO)}{chip(Timing.SKIP)}</div>
        </>}
        {failed && <p class="ex-error" role="alert">{t('import_center.extras.failed')}</p>}
        {saved && !settled && <p role="status">{t(project.importScopeReady ? 'import_center.extras.ready' : 'import_center.extras.waiting')}</p>}
        <div class="ex-actions">
          {saved && !settled ? <a class="btn primary" href={href(`/p/${project.id}/end-result`)}>{t('import_center.extras.requirements')}</a>
            : saved ? <button type="button" class="btn primary" onClick={next}>{t('import_center.extras.progress')}</button>
            : <>
              <button type="button" class="btn primary" disabled={locked || unavailable} onClick={finish}>{action}</button>
              {available.length > 0 && <button type="button" class="btn ghost" disabled={locked || skipped.length === available.length}
                onClick={() => choose(available, Timing.SKIP)}>{t('import_center.extras.skip_all')}</button>}
            </>}
        </div>
      </footer>
    </aside>
  </div></section>;
}
