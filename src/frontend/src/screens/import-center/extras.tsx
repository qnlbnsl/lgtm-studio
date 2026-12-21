// The Extras step of the Import center: tests and screens, imported now, as the work goes, or not at all.
// The design is docs/specs/2026-12-20-import-wizard/ (mockups c.png, c-empty.png and c-go.png). The three paths are
// exclusive and the step opens on Choose now. Whether paths can be mixed, and which one the step opens on, are open
// questions of the owner, so both are kept easy to change: the mode is one value, and `INITIAL_MODE` sets the opening.
import { useEffect, useMemo, useState } from 'preact/hooks';
import type { StepProps } from './index';
import { Icon, cx, href } from '../../lib';
import { t } from '../../texts';
import { ImportExtras_Path } from '@lgtm/api/projects';
import { ImportPart } from '@lgtm/api/checkouts';
import { importExtrasInventory } from '../../server/settings';
import {
  CAPS, allowedCaps, partOf, combine, componentsOf, eligible, estimateOf, itemsOf, keyOf, duration, type Cap, type ExtrasComponent,
} from './extras-model';
import { discoveryRunning, discoveryStopped } from './discover';
import { sampleExtras } from './extras-sample';
import { sampleProductScope, storeChoice } from './extras-answers';
import { CAP_ICON, CellPanel, Complexity, GoPanel, Time, absentText, capName, countText } from './extras-parts';
import '../../css/import-extras.css';

type Mode = 'now' | 'go';
const INITIAL_MODE: Mode = 'now';

type Scan = { status: 'ready' | 'pending' | 'failed' | 'loading'; components: ExtrasComponent[]; caps: Cap[] };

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
    const publish = (status: Scan['status'], components: ExtrasComponent[] = [], caps: Cap[] = []) => {
      if (current) setResponse({ key, scan: { status, components, caps } });
    };
    importExtrasInventory(key.id).then(result => {
      if (result.productsPending) return publish('pending');
      if (!result.inventory) return publish('failed');
      publish('ready', componentsOf(result.inventory.components, result.inventory.estimates, {
        paths: new Set(result.componentPaths), shared: new Set(result.sharedPaths), pending: false,
        allowedParts: result.allowedParts,
      }), allowedCaps(result.allowedParts));
    }).catch(() => publish('failed'));
    return () => { current = false; };
  }, [key]);
  if (remote) {
    const scan = response?.key === key ? response.scan : { status: 'loading' as const, components: [], caps: [] };
    return { ...scan, refresh: () => retry(n => n + 1) };
  }
  const scope = sampleProductScope(s, project);
  const components = scope ? sampleExtras.filter(c => scope.paths.has(c.path)).map(c => ({ ...c, shared: scope.shared.has(c.path) })) : sampleExtras;
  return { components, caps: CAPS, status: scope?.pending ? 'pending' as const : 'ready' as const, refresh: undefined };
}

export function ExtrasStep(props: StepProps & { settled: boolean }) {
  const { s, project, next, settled } = props;
  const repoName = s.repos.find(r => r.id === project.repo)?.name ?? '';
  const { components, caps, status, refresh } = useExtras(props);
  const unavailable = status !== 'ready';
  const saved = project.importExtras;
  const [mode, setMode] = useState<Mode>(saved?.path === ImportExtras_Path.AS_YOU_GO ? 'go' : INITIAL_MODE);
  const [selected, setSelected] = useState<ReadonlySet<string> | undefined>();
  const [focus, setFocus] = useState<{ key: string; cap: Cap; path: string } | undefined>();
  const [draftGo, setGoOn] = useState<Record<Cap, boolean>>({ tests: true, ui: true });
  const goOn = {
    tests: caps.includes('tests') && (saved ? !!project.importTestsAsYouGo : draftGo.tests),
    ui: caps.includes('ui') && (saved ? !!project.importScreensAsYouGo : draftGo.ui),
  };
  const [busy, setBusy] = useState(false);
  // The project watch and the save reply can arrive in either order.
  const [confirmed, setConfirmed] = useState(false);
  useEffect(() => {
    if (confirmed && saved && settled) next();
  }, [confirmed, saved, settled, next]);
  const [failed, setFailed] = useState(false);

  // Keep the existing provisional default. Unestimated cells remain available to select.
  const everything = useMemo(() => new Set(components.flatMap(c => caps.filter(cap => estimateOf(c[cap])).map(cap => keyOf(c, cap)))), [components, caps]);
  const chosen = saved ? new Set(saved.cells.filter(c => c.selected).map(c => c.component + ':' + (c.part === ImportPart.TESTS ? 'tests' : 'ui')))
    : selected ?? everything;
  const items = itemsOf(components, chosen);
  const total = combine(items);
  const hasGrid = components.length > 0;
  const toggle = (key: string) => {
    const copy = new Set(chosen);
    if (!copy.delete(key)) copy.add(key);
    setSelected(copy);
  };

  const finish = async (path: ImportExtras_Path) => {
    if (unavailable || busy || saved) return;
    setBusy(true); setFailed(false);
    const go = path === ImportExtras_Path.AS_YOU_GO;
    const picked = path === ImportExtras_Path.CHOOSE_NOW ? chosen : new Set<string>();
    const cells = components.flatMap(c => caps.filter(cap => eligible(c[cap])).map(cap =>
      ({ component: c.path, part: partOf(cap), selected: picked.has(keyOf(c, cap)) })));
    const stored = await storeChoice(s, project, { path, cells, suites: [] }, go && goOn.tests, go && goOn.ui);
    if (!stored) { setBusy(false); setFailed(true); return; }
    setConfirmed(true);
  };

  const first = caps[0];
  const shown = focus && caps.includes(focus.cap) ? focus
    : first && components[0] && { key: keyOf(components[0], first), cap: first, path: components[0].path };
  const shownComponent = shown && components.find(c => c.path === shown.path);
  const goNames = (cap: Cap) => components.filter(c => eligible(c[cap])).map(c => c.name);
  const goFocus = focus?.path === '' && caps.includes(focus.cap) ? focus.cap : first;

  const architecture = project.importDiscovery?.find(part => part.part === 'architecture');
  const stopped = !settled && discoveryStopped(s, project);
  const running = discoveryRunning(project);
  const complete = !stopped && !running && project.importDiscovery?.every(part =>
    part.part === 'architecture' ? part.state === 'mapped' || part.state === 'reused' : part.state === 'reported' || part.state === 'reused');
  const modes: Mode[] = ['now', 'go'];
  return <section class="ic-extras ex-wrap" aria-label={t('import_center.extras.title')}><div class="ex">
    <div class="ex-main">
      {complete ? <div class="ex-done"><Icon name="circle-check" size={18} /><div>
        <b>{t(architecture ? 'import_center.extras.done_title' : 'import_center.extras.discovery_complete')}</b>
        {architecture && <span>{t('import_center.extras.done_text')}</span>}
      </div></div> : <p class="ex-note" role="status">
        {stopped ? t('import_center.discover.stopped', { name: repoName }) : running ? t('import_center.extras.discovery_pending')
          : architecture && !['mapped', 'reused'].includes(architecture.state)
            ? t('import_center.discover.incomplete', { name: repoName }) : t('import_center.extras.discovery_incomplete')}
      </p>}
      <div class="ex-bar">
        <h2>{t('import_center.extras.more')}</h2>
        {first && <div class="ex-seg" role="radiogroup" aria-label={t('import_center.extras.path')}>
          {modes.map(m => <button key={m} type="button" role="radio" disabled={busy || !!saved} aria-checked={mode === m} class={cx({ on: mode === m })}
            onClick={() => { setMode(m); setFocus(undefined); }}>{t(m === 'now' ? 'import_center.extras.choose_now' : 'import_center.extras.as_you_go')}</button>)}
        </div>}
      </div>

      {unavailable && <div class="ex-note" role={status === 'failed' ? 'alert' : 'status'}>
        <p>{t(status === 'failed' ? 'import_center.extras.scan_failed' : status === 'pending' ? 'import_center.extras.products_pending' : 'import_center.extras.scanning')}</p>
        {refresh && status !== 'loading' && <button type="button" class="btn" onClick={refresh}>{t('import_center.extras.retry')}</button>}
      </div>}
      {!unavailable && mode === 'now' && (hasGrid
        ? <>
          <div class={cx('ex-table', { single: caps.length === 1 })} role="table" aria-label={t('import_center.extras.grid')}>
            <div class="ex-tr ex-th" role="row">
              <span role="columnheader">{t('import_center.extras.col_component')}</span>
              {caps.map(cap => <span key={cap} role="columnheader"><Icon name={CAP_ICON[cap]} size={13} />{capName(cap)}</span>)}
            </div>
            {components.map(c => <div class="ex-tr" role="row" key={c.path}>
              <div class="ex-name" role="rowheader"><Icon name={c.shared ? 'layers' : 'component'} size={15} />
                <div><b>{c.name}</b><span class="ex-path">{c.path}</span></div>
                {c.shared && <span class="ex-tag info">{t('import_center.extras.shared')}</span>}
              </div>
              {caps.map(cap => {
                const cell = c[cap], estimate = estimateOf(cell), key = keyOf(c, cap), on = chosen.has(key);
                const active = shown?.key === key;
                if (!eligible(cell)) return <button key={cap} type="button" role="gridcell" class={cx('ex-cell none', { focus: active })}
                  onClick={() => setFocus({ key, cap, path: c.path })}><Icon name="minus" size={13} />{absentText(cap, 'absent' in cell ? cell.absent : 'none')}</button>;
                return <div key={cap} role="gridcell" class={cx('ex-cell', { on, focus: active })}>
                  <label class="ex-check"><input type="checkbox" checked={on} disabled={busy || !!saved} onChange={() => toggle(key)}
                    aria-label={t('import_center.extras.pick', { component: c.name, kind: capName(cap) })} /></label>
                  <button type="button" class="ex-cell-body" aria-pressed={active} onClick={() => setFocus({ key, cap, path: c.path })}>
                    {estimate ? <><Complexity level={estimate.level} />
                    <span class="ex-what">{countText(cap, estimate)}</span>
                    <Time low={estimate.low} high={estimate.high} /></> : <span class="ex-what">{absentText(cap, 'absent' in cell ? cell.absent : 'unknown')}</span>}
                  </button>
                </div>;
              })}
            </div>)}
          </div>
          <div class="ex-sum">
            <h3>{t('import_center.extras.estimate', { count: items.length })}</h3>
            {total ? <>
              <div class="ex-sum-row"><span>{t('import_center.extras.complexity')}</span><Complexity level={total.level} /></div>
              <div class="ex-sum-row"><span>{t('import_center.extras.time')}</span><b>{duration(total.low, total.high)}</b>
                <span class="ex-muted">{t('import_center.extras.agents', { count: total.agents })}</span></div>
              <div class="ex-sum-row"><span>{t('import_center.extras.drives')}</span><span class="ex-drivers">
                {total.drivers.map(d => <span key={keyOf(d.component, d.cap)} class="ex-tag outline">{d.component.name} · {capName(d.cap)}</span>)}</span></div>
            </> : <p class="ex-muted">{t(items.length ? 'import_center.extras.unknown' : 'import_center.extras.empty')}</p>}
          </div>
        </>
        : <p class="ex-note">{t(first ? 'import_center.extras.no_estimates' : 'import_center.extras.outside_update')}</p>)}

      {!unavailable && mode === 'go' && <div class="ex-go">
        {caps.map(cap => <div key={cap} class={cx('ex-go-row', { on: goOn[cap], focus: goFocus === cap && !!focus })}>
          <button type="button" role="switch" disabled={busy || !!saved} aria-checked={goOn[cap]} class="ex-switch" aria-label={capName(cap)}
            onClick={() => setGoOn({ ...goOn, [cap]: !goOn[cap] })}><i /></button>
          <button type="button" class="ex-go-body" onClick={() => setFocus({ key: cap, cap, path: '' })}>
            <b><Icon name={CAP_ICON[cap]} size={14} />{capName(cap)}</b>
            <span class="ex-muted">{t(cap === 'tests' ? 'import_center.extras.go_tests_when' : 'import_center.extras.go_ui_when')}</span>
            <span class="ex-tags">{goNames(cap).map(n => <span key={n} class="ex-tag outline">{n}</span>)}</span>
          </button>
          <span class="ex-muted ex-go-cost">{t(cap === 'tests' ? 'import_center.extras.go_tests_cost' : 'import_center.extras.go_ui_cost')}</span>
        </div>)}
      </div>}
    </div>

    <aside class="ex-side" aria-label={t('import_center.extras.panel')}>
      <div class="ex-side-body">
        {unavailable || !first ? null : mode === 'now'
          ? shownComponent && shown ? <CellPanel component={shownComponent} cap={shown.cap} on={chosen.has(shown.key)} repo={repoName} />
            : <p class="ex-note">{t('import_center.extras.no_estimates')}</p>
          : goFocus && <GoPanel cap={goFocus} on={goOn[goFocus]} repo={repoName} components={goNames(goFocus)} />}
        {mode === 'now' && shownComponent && shown && !saved && eligible(shownComponent[shown.cap]) && (
          <button type="button" class="btn" disabled={busy} onClick={() => toggle(shown.key)}>
            {t(chosen.has(shown.key) ? 'import_center.extras.remove' : 'import_center.extras.add')}</button>)}
      </div>
      <footer class="ex-foot">
        {unavailable || !first ? null : mode === 'now'
          ? <div class="ex-foot-sum"><b>{saved?.path === ImportExtras_Path.SKIP ? t('import_center.extras.skipped') : t('import_center.extras.selected', { count: items.length })}</b>
            {total && <><Complexity level={total.level} /><Time low={total.low} high={total.high} /></>}</div>
          : <div class="ex-foot-sum"><b>{t('import_center.extras.nothing_up_front')}</b></div>}
        {failed && <p class="ex-error" role="alert">{t('import_center.extras.failed')}</p>}
        {saved && !settled && <p role="status">{t(project.importScopeReady ? 'import_center.extras.ready' : 'import_center.extras.waiting')}</p>}
        <div class="ex-actions">
          {saved && !settled ? <a class="btn primary" href={href(`/p/${project.id}/end-result`)}>{t('import_center.extras.requirements')}</a>
            : saved ? <button type="button" class="btn primary" onClick={next}>{t('import_center.extras.progress')}</button>
            : !unavailable && !hasGrid && mode === 'now'
              ? <button type="button" class="btn primary" disabled={busy} onClick={() => finish(ImportExtras_Path.SKIP)}>{t('import_center.extras.skip')}</button>
            : <>
              {mode === 'now'
                ? <button type="button" class="btn primary" disabled={busy || unavailable || !items.length} onClick={() => finish(ImportExtras_Path.CHOOSE_NOW)}>
                  {items.length ? t(s.server.agentMode ? 'import_center.extras.save_now' : 'import_center.extras.start_now', { count: items.length }) : t('import_center.extras.nothing_selected')}</button>
                : <button type="button" class="btn primary" disabled={busy || unavailable || !(goOn.tests || goOn.ui)} onClick={() => finish(ImportExtras_Path.AS_YOU_GO)}>
                  {goOn.tests || goOn.ui ? t(s.server.agentMode ? 'import_center.extras.save_go' : 'import_center.extras.start_go') : t('import_center.extras.nothing_on')}</button>}
              <button type="button" class="btn ghost ex-skip" disabled={busy || unavailable} onClick={() => finish(ImportExtras_Path.SKIP)}>{t('import_center.extras.skip')}</button>
            </>}
        </div>
      </footer>
    </aside>
  </div></section>;
}
