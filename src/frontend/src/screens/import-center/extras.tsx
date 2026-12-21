// The Extras step of the Import center: tests and screens, imported now, as the work goes, or not at all.
// The design is docs/specs/2026-12-20-import-wizard/ (mockups c.png, c-empty.png and c-go.png). The three paths are
// exclusive and the step opens on Choose now. Whether paths can be mixed, and which one the step opens on, are open
// questions of the owner, so both are kept easy to change: the mode is one value, and `INITIAL_MODE` sets the opening.
import { useMemo, useState } from 'preact/hooks';
import type { StepProps } from './index';
import { Icon, cx } from '../../lib';
import { t } from '../../texts';
import { ImportPart } from '@lgtm/api/checkouts';
import { useInventory } from '../repository-import';
import { filesOffered } from '../../server/checkouts';
import {
  CAPS, combine, componentsOf, estimateOf, itemsOf, keyOf, duration, type Cap, type ExtrasComponent,
} from './extras-model';
import { sampleExtras } from './extras-sample';
import { NOTHING, answerLead, scopeOf, storeChoice } from './extras-answers';
import { CAP_ICON, CellPanel, Complexity, GoPanel, Time, absentText, capName, countText } from './extras-parts';
import '../../css/import-extras.css';

type Mode = 'now' | 'go';
const INITIAL_MODE: Mode = 'now';

/** The components of the repository with their estimates: the scan on the server, or a sample repository. */
function useExtras({ s, project }: StepProps): { components: ExtrasComponent[]; offered: boolean; loading: boolean } {
  const repo = s.repos.find(r => r.id === project.repo);
  const folder = (repo?.folderRecords?.find(f => f.clientId === project.machine) ?? repo?.folderRecords?.[0])?.id ?? '';
  const inventory = useInventory(s.server.agentMode ? folder : '');
  const real = inventory.data?.inventory;
  const components = useMemo(() => s.server.agentMode
    ? real ? componentsOf(real.components, real.estimates) : []
    : sampleExtras, [s.server.agentMode, real]);
  return { components, offered: !s.server.agentMode || filesOffered(), loading: !!s.server.agentMode && inventory.loading };
}

export function ExtrasStep(props: StepProps) {
  const { s, project, next } = props;
  const repoName = s.repos.find(r => r.id === project.repo)?.name ?? '';
  const { components, offered, loading } = useExtras(props);
  const [mode, setMode] = useState<Mode>(INITIAL_MODE);
  const [selected, setSelected] = useState<ReadonlySet<string> | undefined>();
  const [focus, setFocus] = useState<{ key: string; cap: Cap; path: string } | undefined>();
  const [goOn, setGoOn] = useState<Record<Cap, boolean>>({ tests: true, ui: true });
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState(false);

  // Until the owner chooses, everything the scan estimated is selected, as the mockup shows.
  const everything = useMemo(() => new Set(components.flatMap(c => CAPS.filter(cap => estimateOf(c[cap])).map(cap => keyOf(c, cap)))), [components]);
  const chosen = selected ?? everything;
  const items = itemsOf(components, chosen);
  const total = combine(items);
  const withScreens = components.filter(c => estimateOf(c.ui)).map(c => c.name);
  const hasGrid = offered && components.length > 0;
  const toggle = (key: string) => {
    const copy = new Set(chosen);
    if (!copy.delete(key)) copy.add(key);
    setSelected(copy);
  };

  const finish = async (go: boolean, skip: boolean) => {
    setBusy(true); setFailed(false);
    const scope = go || skip ? NOTHING : scopeOf(items, withScreens);
    const answered = await answerLead(s, project, scope);
    const picked = go || skip ? new Set<string>() : chosen;
    const cells = components.flatMap(c => CAPS.filter(cap => estimateOf(c[cap])).map(cap =>
      ({ component: c.path, part: cap === 'tests' ? ImportPart.TESTS : ImportPart.INTERFACE, selected: picked.has(keyOf(c, cap)) })));
    const stored = await storeChoice(s, project, go && goOn.tests, go && goOn.ui, cells);
    setBusy(false);
    if (!answered || !stored) { setFailed(true); return; }
    next();
  };

  const shown = focus ?? (components[0] && { key: keyOf(components[0], 'tests'), cap: 'tests' as Cap, path: components[0].path });
  const shownComponent = shown && components.find(c => c.path === shown.path);
  const goNames = (cap: Cap) => components.filter(c => cap === 'tests' ? estimateOf(c.tests) : estimateOf(c.ui)).map(c => c.name);
  const goFocus: Cap = focus?.path === '' ? focus.cap : 'tests';

  const modes: Mode[] = ['now', 'go'];
  return <section class="ic-extras ex-wrap" aria-label={t('import_center.extras.title')}><div class="ex">
    <div class="ex-main">
      <div class="ex-done"><Icon name="circle-check" size={18} /><div>
        <b>{t('import_center.extras.done_title')}</b>
        <span>{t('import_center.extras.done_text')}</span>
      </div></div>
      <div class="ex-bar">
        <h2>{t('import_center.extras.more')}</h2>
        <div class="ex-seg" role="radiogroup" aria-label={t('import_center.extras.path')}>
          {modes.map(m => <button key={m} type="button" role="radio" aria-checked={mode === m} class={cx({ on: mode === m })}
            onClick={() => { setMode(m); setFocus(undefined); }}>{t(m === 'now' ? 'import_center.extras.choose_now' : 'import_center.extras.as_you_go')}</button>)}
        </div>
      </div>

      {mode === 'now' && (hasGrid
        ? <>
          <div class="ex-table" role="table" aria-label={t('import_center.extras.grid')}>
            <div class="ex-tr ex-th" role="row">
              <span role="columnheader">{t('import_center.extras.col_component')}</span>
              {CAPS.map(cap => <span key={cap} role="columnheader"><Icon name={CAP_ICON[cap]} size={13} />{capName(cap)}</span>)}
            </div>
            {components.map(c => <div class="ex-tr" role="row" key={c.path}>
              <div class="ex-name" role="rowheader"><Icon name={c.shared ? 'layers' : 'component'} size={15} />
                <div><b>{c.name}</b><span class="ex-path">{c.path}</span></div>
                {c.shared && <span class="ex-tag info">{t('import_center.extras.shared')}</span>}
              </div>
              {CAPS.map(cap => {
                const cell = c[cap], estimate = estimateOf(cell), key = keyOf(c, cap), on = chosen.has(key);
                const active = shown?.key === key;
                if (!estimate) return <button key={cap} type="button" role="gridcell" class={cx('ex-cell none', { focus: active })}
                  onClick={() => setFocus({ key, cap, path: c.path })}><Icon name="minus" size={13} />{absentText(cap, 'absent' in cell ? cell.absent : 'none')}</button>;
                return <div key={cap} role="gridcell" class={cx('ex-cell', { on, focus: active })}>
                  <label class="ex-check"><input type="checkbox" checked={on} onChange={() => toggle(key)}
                    aria-label={t('import_center.extras.pick', { component: c.name, kind: capName(cap) })} /></label>
                  <button type="button" class="ex-cell-body" aria-pressed={active} onClick={() => setFocus({ key, cap, path: c.path })}>
                    <Complexity level={estimate.level} />
                    <span class="ex-what">{countText(cap, estimate)}</span>
                    <Time low={estimate.low} high={estimate.high} />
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
            </> : <p class="ex-muted">{t('import_center.extras.empty')}</p>}
          </div>
        </>
        : <p class="ex-note">{loading ? t('import_center.extras.scanning') : t('import_center.extras.no_estimates')}</p>)}

      {mode === 'go' && <div class="ex-go">
        {CAPS.map(cap => <div key={cap} class={cx('ex-go-row', { on: goOn[cap], focus: goFocus === cap && !!focus })}>
          <button type="button" role="switch" aria-checked={goOn[cap]} class="ex-switch" aria-label={capName(cap)}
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
        {mode === 'now'
          ? shownComponent && shown ? <CellPanel component={shownComponent} cap={shown.cap} on={chosen.has(shown.key)} repo={repoName} />
            : <p class="ex-note">{t('import_center.extras.no_estimates')}</p>
          : <GoPanel cap={goFocus} on={goOn[goFocus]} repo={repoName} components={goNames(goFocus)} />}
        {mode === 'now' && shownComponent && shown && estimateOf(shownComponent[shown.cap]) && (
          <button type="button" class="btn" onClick={() => toggle(shown.key)}>
            {t(chosen.has(shown.key) ? 'import_center.extras.remove' : 'import_center.extras.add')}</button>)}
      </div>
      <footer class="ex-foot">
        {mode === 'now'
          ? <div class="ex-foot-sum"><b>{t('import_center.extras.selected', { count: items.length })}</b>
            {total && <><Complexity level={total.level} /><Time low={total.low} high={total.high} /></>}</div>
          : <div class="ex-foot-sum"><b>{t('import_center.extras.nothing_up_front')}</b></div>}
        {failed && <p class="ex-error" role="alert">{t('import_center.extras.failed')}</p>}
        <div class="ex-actions">
          {mode === 'now'
            ? <button type="button" class="btn primary" disabled={busy || !items.length} onClick={() => finish(false, false)}>
              {items.length ? t('import_center.extras.start_now', { count: items.length }) : t('import_center.extras.nothing_selected')}</button>
            : <button type="button" class="btn primary" disabled={busy || !(goOn.tests || goOn.ui)} onClick={() => finish(true, false)}>
              {goOn.tests || goOn.ui ? t('import_center.extras.start_go') : t('import_center.extras.nothing_on')}</button>}
          <button type="button" class="btn ghost ex-skip" disabled={busy} onClick={() => finish(false, true)}>{t('import_center.extras.skip')}</button>
        </div>
      </footer>
    </aside>
  </div></section>;
}
