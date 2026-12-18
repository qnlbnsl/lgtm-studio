// The repository's Design page: the whole design file on a near full-screen canvas under
// one thin bar. The two menus follow the Design lead's proposed standard, saved as
// design/mock/feedback/2026-11-10-design-categories.md. The owner has not approved it.
import { useState, useEffect, useLayoutEffect, useMemo, useRef } from 'preact/hooks';
import { DesignGroup, type DesignFile, type DesignFlow } from '@lgtm/api/mockups';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import { Icon, cx, update, go, swap, href, ago, useNow, clamp, FRAMED, live, refuse, uid } from '../lib';
import { ICONS } from '../icons';
import { byId, agentOf, projectOf, routeForAgent } from '../data';
import * as act from '../actions';
import * as mocks from '../live/mocks';
import { Menu, Avatar, Dialog, registerDialog } from '../ui';
import { createDesignFile, openDesignEditor, openDesignFlowFrame, openMockFrame, useDesignFile, useMockAction, type MockupPlace, type MockPage } from '../server/mockups';
import { reason } from '../server/sync';
import tokensCss from '../css/tokens.css?url';
import type { ComponentChildren } from 'preact';
import type { Id, Ms, Route, State } from '../types';
import { t as tx } from '../texts';

/** A component the engine recorded in a repository's design file. Live mode only. */
export interface DesignComponentRecord { id: string; name: string; reference: string; variants: ComponentChildren; available: boolean; preview?: boolean }
/** A repository's design file: the sample's description of it, or the engine's record in live mode. */
export interface RepoDesignRecord {
  file: string; size?: string; pages?: number; frames?: number; changedAt: Ms; changedBy: Id | null; commit?: string | null;
  available?: boolean; projectId?: Id; revisionId?: string; worktreeId?: Id;
  components?: DesignComponentRecord[]; tokens?: { name: string; value: string }[];
}

// ---- the canvas ------------------------------------------------------------------------
// A world drawn at its real size and scaled by the zoom. Fit scales the whole world into
// the window. The Mocks tab uses the same canvas for its large preview.
const ZOOMS = [0.05, 0.1, 0.15, 0.2, 0.25, 0.33, 0.5, 0.67, 0.75, 1, 1.25, 1.5, 2];
export function useCanvas({ initial = 'fit' as 'fit' | number | null, min = 0.05 } = {}) {
  const view = useRef<HTMLDivElement>(null); const world = useRef<HTMLDivElement>(null);
  const [z, setZ] = useState<number | null>(null); const size = useRef({ w: 0, h: 0, cw: 0, ch: 0 });
  const fitZ = () => { const { w, h, cw, ch } = size.current; if (!w || !cw) return 1; return clamp(Math.min((cw - 64) / w, (ch - 64) / h), min, 2); };
  useLayoutEffect(() => {
    const measure = () => {
      if (!view.current || !world.current) return;
      size.current = { w: world.current.offsetWidth, h: world.current.offsetHeight, cw: view.current.clientWidth, ch: view.current.clientHeight };
      setZ((cur) => cur ?? (initial === 'fit' ? fitZ() : typeof initial === 'number' ? Math.min(1, Math.max(fitZ(), initial)) : Math.min(1, fitZ())));
    };
    measure(); const ro = new ResizeObserver(measure); if (view.current) ro.observe(view.current); if (world.current) ro.observe(world.current); return () => ro.disconnect();
  }, []);
  const zoom = z ?? 1;
  const step = (d: number) => { const i = ZOOMS.findIndex((x) => x >= zoom - 1e-6); setZ(ZOOMS[clamp((i < 0 ? ZOOMS.length - 1 : i) + d, 0, ZOOMS.length - 1)]!); };
  const fit = () => { setZ(fitZ()); requestAnimationFrame(() => view.current?.scrollTo({ left: 0, top: 0 })); };
  // Zoom to one rectangle of the world, given in world pixels.
  const focus = (x: number, y: number, w: number, h: number) => { const { cw, ch } = size.current; const nz = clamp(Math.min((cw - 64) / w, (ch - 96) / h), min, 2); setZ(nz);
    requestAnimationFrame(() => view.current?.scrollTo({ left: Math.max(0, x * nz + 32 - (cw - w * nz) / 2), top: Math.max(0, y * nz + 32 - (ch - h * nz) / 2), behavior: 'smooth' })); };
  return { view, world, zoom, ready: z != null, step, fit, focus, setZ };
}
export type CanvasState = ReturnType<typeof useCanvas>;
interface CanvasProps { c: CanvasState; children?: ComponentChildren; label?: ComponentChildren; empty?: boolean }
export function Canvas({ c, children, label, empty }: CanvasProps) {
  return <div class={cx('dz-canvas', empty && 'nofile')} ref={c.view} data-main>
    {label && <div class="dz-label">{label}</div>}
    <div class="dz-sizer" style={{ width: `calc(${(c.world.current?.offsetWidth || 0) * c.zoom}px + 64px)`, height: `calc(${(c.world.current?.offsetHeight || 0) * c.zoom}px + 64px)` }}>
      <div class="dz-world" ref={c.world} style={{ transform: `scale(${c.zoom})`, '--z': c.zoom, visibility: c.ready ? null : 'hidden' }}>
        {children}
      </div>
    </div>
  </div>;
}
export function ZoomControls({ c }: { c: CanvasState }) {
  return <div class="dz-zoom" role="group" aria-label={tx('design.zoom_controls.zoom')}>
    <button type="button" class="icon-btn sm" aria-label={tx('design.zoom_controls.zoom_out')} onClick={() => c.step(-1)}><Icon name="minus" size={14} /></button>
    <span class="num" aria-live="polite">{Math.round(c.zoom * 100)}%</span>
    <button type="button" class="icon-btn sm" aria-label={tx('design.zoom_controls.zoom_in')} onClick={() => c.step(1)}><Icon name="plus" size={14} /></button>
    <button type="button" class="btn sm ghost" onClick={c.fit}>{tx('design.zoom_controls.fit')}</button>
  </div>;
}

// ---- the file's content ------------------------------------------------------------------
// Screens are drawn from the mock's own addresses, as the standard allows for frames that
// come from code. A frame with no address opens from the screen above it, so it is drawn as
// a dashed frame with its name.
interface FlowFrame { screen: string; state: string | null; addr: string | null }
const F = (screen: string, state: string | null, addr: string | null): FlowFrame => ({ screen, state, addr });
const FLOWS: [string, FlowFrame[]][] = [
  [tx('design.flows.sign_in_and_setup'), [F(tx('design.flows.login'), null, '/login'), F(tx('design.flows.login'), tx('design.flows.rejected'), '/login?session=rejected'), F(tx('design.flows.login'), tx('design.flows.session_expired'), '/login?session=expired'), F(tx('design.flows.login'), tx('design.flows.service_unavailable'), '/login?session=unavailable'), F(tx('design.flows.login'), tx('design.flows.insecure_connection'), '/login?insecure=1'),
    F(tx('design.flows.first_run'), tx('design.flows.harnesses'), '/setup'), F(tx('design.flows.first_run'), tx('design.flows.repository'), null), F(tx('design.flows.first_run'), tx('design.flows.first_project'), null)]],
  [tx('design.flows.home'), [F(tx('design.flows.home'), null, '/home'), F(tx('design.flows.home'), tx('design.flows.questions'), '/home/questions'), F(tx('design.flows.all_projects'), null, '/projects'), F(tx('design.flows.bell_menu'), null, null), F(tx('design.flows.switcher'), null, null)]],
  [tx('design.flows.project'), [F(tx('design.flows.board'), null, '/p/console/board'), F(tx('design.flows.board'), tx('design.flows.table'), '/p/console/board/table'), F(tx('design.flows.board'), tx('design.flows.roadmap'), '/p/console/board/roadmap'), F(tx('design.flows.board'), tx('design.flows.empty'), '/p/phone/board'),
    F(tx('design.flows.sprint'), null, '/p/console/sprint/sp1'), F(tx('design.flows.task'), null, '/p/console/task/t15'), F(tx('design.flows.team'), null, '/p/console/team/console-shell'), F(tx('design.flows.new_project'), null, null), F(tx('design.flows.project_settings'), null, '/p/console/settings')]],
  [tx('design.flows.workflow'), [F(tx('design.flows.phases'), null, '/p/console/status'), F(tx('design.flows.phases'), tx('design.flows.no_agents'), '/p/phone/status'), F(tx('design.flows.review_rounds'), null, '/p/console/status/review'), F(tx('design.flows.actions'), null, '/p/console/actions'), F(tx('design.flows.actions'), tx('design.flows.empty'), '/p/phone/actions'),
    F(tx('design.flows.end_result'), null, '/p/console/end-result'), F(tx('design.flows.workflow_settings'), null, '/p/console/settings/workflow')]],
  [tx('design.flows.design'), [F(tx('design.flows.screens'), null, '/p/phone/design'), F(tx('design.flows.screen'), null, '/p/phone/design/screen/requests'), F(tx('design.flows.changes'), null, '/p/phone/design/changes'), F(tx('design.flows.data'), null, '/p/phone/design/data'), F(tx('design.flows.components'), null, '/p/phone/design/components')]],
  [tx('design.flows.conversations'), [F(tx('design.flows.chat'), null, '/p/console/conversation'), F(tx('design.flows.chat'), tx('design.flows.another_agent'), '/p/console/conversation/shell-lead'), F(tx('design.flows.messages'), null, '/p/console/message-board'), F(tx('design.flows.messages'), tx('design.flows.waiting_for_a_reply'), '/p/console/message-board/waiting'), F(tx('design.flows.agents'), null, '/p/console/agents')]],
  [tx('design.flows.code'), [F(tx('design.flows.terminal'), null, '/p/console/terminal'), F(tx('design.flows.git'), tx('design.flows.changes'), '/p/console/git'), F(tx('design.flows.git'), tx('design.flows.history'), null), F(tx('design.flows.git'), tx('design.flows.conflicts'), null), F(tx('design.flows.merge_review'), null, null)]],
  [tx('design.flows.repository'), [F(tx('design.flows.repository'), null, '/r/lgtm'), F(tx('design.flows.repository_design'), null, '/r/lgtm/design/palette/colour')]],
  [tx('design.flows.service'), [F(tx('design.flows.machines'), null, '/machines'), F(tx('design.flows.pair_machine'), null, null), F(tx('design.flows.add_repository'), null, null), F(tx('design.flows.subscriptions'), null, '/subscriptions'), F(tx('design.flows.add_subscription'), null, null), F(tx('design.flows.notifications'), null, '/notifications'), F(tx('design.flows.service_settings'), null, '/settings')]],
];
// Components by group. "file" marks the components that are in design/lgtm.fig today,
// with their variants as rows by columns.
/** A component variant grid: rows by columns, and the property each axis sets. */
interface VariantGrid { rows: string[]; cols: string[]; prop: [string, string] }
interface DesignComponent { name: string; demo: string; file?: VariantGrid | null; group?: string }
const C = (name: string, demo: string, file?: VariantGrid): DesignComponent => ({ name, demo, file });
const GROUPS: [string, DesignComponent[]][] = [
  [tx('design.groups.actions'), [C(tx('design.groups.button'), 'button', { rows: [tx('design.groups.primary'), tx('design.groups.secondary')], cols: [tx('design.groups.default'), tx('design.groups.hover'), tx('design.groups.disabled')], prop: [tx('design.groups.kind'), tx('design.groups.state')] }), C(tx('design.groups.icon_button'), 'iconbtn'), C(tx('design.groups.inline_link'), 'link', { rows: [''], cols: [tx('design.groups.default'), tx('design.groups.hover')], prop: ['', tx('design.groups.state')] })]],
  [tx('design.groups.inputs'), [C(tx('design.groups.text_input'), 'input'), C(tx('design.groups.text_area'), 'textarea'), C(tx('design.groups.select'), 'select'), C(tx('design.groups.switch'), 'switch'), C(tx('design.groups.checkbox'), 'checkbox'), C(tx('design.groups.segmented_control'), 'seg', { rows: [''], cols: [tx('design.groups.first')], prop: ['', tx('design.groups.selected')] }), C(tx('design.groups.search_field'), 'search')]],
  [tx('design.groups.navigation'), [C(tx('design.groups.sidebar_row'), 'navrow'), C(tx('design.groups.tree_row'), 'treerow'), C(tx('design.groups.tabs'), 'tabs'), C(tx('design.groups.breadcrumbs'), 'crumbs'), C(tx('design.groups.top_bar'), 'topbar')]],
  [tx('design.groups.overlays'), [C(tx('design.groups.menu'), 'menu'), C(tx('design.groups.dialog'), 'dialog'), C(tx('design.groups.toast'), 'toast'), C(tx('design.groups.tooltip'), 'tooltip')]],
  [tx('design.groups.status'), [C(tx('design.groups.status_dot'), 'dot', { rows: [''], cols: [tx('design.groups.working'), tx('design.groups.waiting'), tx('design.groups.idle'), tx('design.groups.errored'), tx('design.groups.stopped')], prop: ['', tx('design.groups.status')] }), C(tx('design.groups.task_state'), 'taskstate', { rows: [''], cols: [tx('design.groups.up_next'), tx('design.groups.in_progress'), tx('design.groups.in_review'), tx('design.groups.done'), tx('design.groups.blocked')], prop: ['', tx('design.groups.state')] }),
    C(tx('design.groups.connection_status'), 'conn', { rows: [''], cols: [tx('design.groups.live'), tx('design.groups.waiting'), tx('design.groups.offline')], prop: ['', tx('design.groups.status')] }), C(tx('design.groups.attention_number'), 'count', { rows: [''], cols: [''], prop: ['', ''] }),
    C(tx('design.groups.badge'), 'badge'), C(tx('design.groups.tag'), 'tag'), C(tx('design.groups.meter'), 'meter'), C(tx('design.groups.progress'), 'progress'), C(tx('design.groups.callout'), 'callout'), C(tx('design.groups.empty_state'), 'empty')]],
  [tx('design.groups.data'), [C(tx('design.groups.table'), 'table'), C(tx('design.groups.list_row'), 'listrow'), C(tx('design.groups.description_list'), 'dl'), C(tx('design.groups.keyboard_key'), 'kbd')]],
  [tx('design.groups.agents'), [C(tx('design.groups.avatar'), 'avatar'), C(tx('design.groups.agent_row'), 'agentrow', { rows: [''], cols: [tx('design.groups.waiting'), tx('design.groups.running'), tx('design.groups.idle')], prop: ['', tx('design.groups.status')] }), C(tx('design.groups.agent_line'), 'agentline'), C(tx('design.groups.message'), 'message'), C(tx('design.groups.composer'), 'composer'), C(tx('design.groups.request_block'), 'request'), C(tx('design.groups.tool_line'), 'toolline')]],
  [tx('design.groups.code'), [C(tx('design.groups.diff'), 'diff'), C(tx('design.groups.terminal_line'), 'term')]],
];
// The colours that design/lgtm.fig holds today, and the two whose values still agree.
const FILE_COLORS = new Set(['bg', 'surface', 'raised', 'sidebar', 'text', 'muted', 'primary', 'primary-contrast', 'accent', 'success', 'warn', 'error', 'focus', 'line', 'selected']);
const AGREE = new Set(['surface', 'primary-contrast']);
const COLOUR_GROUPS: [string, RegExp][] = [[tx('design.colour_groups.surfaces'), /^(sidebar|bg|surface|raised|sunken|line|line-strong|scrim)$/], [tx('design.colour_groups.text'), /^(text|muted|faint)$/], [tx('design.colour_groups.action'), /^(primary|focus|selected|accent)/], [tx('design.colour_groups.states'), /^(success|warn|error|info)/], [tx('design.colour_groups.diff'), /^(add|del)-/], [tx('design.colour_groups.terminal'), /^term-/]];
const PALETTE = [tx('design.palette.colour'), tx('design.palette.type'), tx('design.palette.space_and_density'), tx('design.palette.shape'), tx('design.palette.motion'), tx('design.palette.icons')];
const slug = (t: string): string => t.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '');

// Field and Dusk values, read from the token file the page itself uses.
/** The token values of each mode, read from tokens.css. */
interface TokenModes { field: Record<string, string>; dusk: Record<string, string>; regular: Record<string, string> }
let tokenCache: TokenModes | null = null;
function useTokens(): TokenModes | null {
  const [t, setT] = useState(tokenCache);
  useEffect(() => {
    if (tokenCache) return;
    fetch(tokensCss).then((r) => r.text()).then((txt) => {
      const block = (sel: string): Record<string, string> => { const i = txt.indexOf(sel); if (i < 0) return {}; const body = txt.slice(txt.indexOf('{', i) + 1, txt.indexOf('}', i)); const o: Record<string, string> = {};
        for (const m of body.matchAll(/--([a-z0-9-]+):\s*([^;]+);/g)) o[m[1]!] = m[2]!.trim(); return o; };
      tokenCache = { field: block(':root {'), dusk: block(':root[data-theme="dark"]'), regular: block(':root[data-density="regular"]') }; setT(tokenCache);
    }).catch(() => setT({ field: {}, dusk: {}, regular: {} }));
  }, []);
  return t;
}

// ---- component demos, drawn with the page's own styles -------------------------------------
function Variant({ kind, v }: { kind: string; v: { r: string; c: string } }) {
  switch (kind) {
    case 'button': return v.r === 'Primary' ? <button type="button" tabindex={-1} class="btn primary" disabled={v.c === 'Disabled'} style={v.c === 'Hover' ? 'background:var(--color-primary-hover)' : ''}>
      {tx('design.variant.allow')}
    </button>
      : <button type="button" tabindex={-1} class="btn" disabled={v.c === 'Disabled'} style={v.c === 'Hover' ? 'background:var(--color-raised);border-color:var(--color-line-strong)' : ''}>
        {tx('design.variant.deny')}
      </button>;
    case 'link': return <span class="link" style={v.c === 'Hover' ? 'text-decoration:underline' : ''}>{tx('design.variant.open_thread')}</span>;
    case 'seg': return <span class="seg">
      <button type="button" tabindex={-1} aria-pressed="true">{tx('design.variant.all')}</button>
      <button type="button" tabindex={-1} aria-pressed="false">{tx('design.variant.open')}</button>
      <button type="button" tabindex={-1} aria-pressed="false">{tx('design.variant.fixed')}</button>
    </span>;
    case 'dot': return <span class="row" style="gap:6px">
      <i class={cx('dot', ({ Working: 'working', Waiting: 'waiting', Idle: 'idle', Errored: 'failed', Stopped: 'stopped' } as Record<string, string>)[v.c])} />
      {v.c}
    </span>;
    case 'taskstate': return <span class={cx('badge', ({ 'In progress': 'info', 'In review': 'info', Done: 'success', Blocked: 'warn' } as Record<string, string>)[v.c])}>{v.c}</span>;
    case 'conn': return <span class="row" style="gap:6px">
      <i class={cx('dot', v.c === 'Live' ? 'working' : v.c === 'Waiting' ? 'waiting' : 'stopped')} />
      {v.c}
    </span>;
    case 'count': return <span class="count warn">3</span>;
    case 'agentrow': return <span class="dz-agentrow">
      <span class="avatar sm">
        <Icon name="hammer" size={12} />
        <i class={cx('dot', v.c === 'Waiting' ? 'waiting' : v.c === 'Running' ? 'working' : 'idle')} />
      </span>
      <span class="grow">{tx('design.variant.builder_1')}</span>
      <span class={cx(v.c === 'Waiting' ? 'warn-text' : 'muted')}>
        {v.c === 'Waiting' ? tx('design.variant.approval') : v.c === 'Running' ? tx('design.variant.editing_sidebar_tsx') : tx('design.variant.idle')}
      </span>
    </span>;
    default: return null;
  }
}
function Demo({ kind }: { kind: string }) {
  switch (kind) {
    case 'iconbtn': return <span class="row" style="gap:4px">
      <span class="icon-btn"><Icon name="search" size={15} /></span>
      <span class="icon-btn"><Icon name="bell" size={15} /></span>
      <span class="icon-btn"><Icon name="ellipsis" size={15} /></span>
    </span>;
    case 'input': return <input class="input" tabindex={-1} placeholder="Search" style="width:220px" />;
    case 'textarea': return <textarea class="textarea" tabindex={-1} rows={2} placeholder="Message the project lead…" style="width:260px" />;
    case 'select': return <select class="select" tabindex={-1} style="width:200px"><option>Opus 5.5</option></select>;
    case 'switch': return <span class="row"><span class="switch" aria-checked="true" /><span class="switch" aria-checked="false" /></span>;
    case 'checkbox': return <label class="row" style="gap:6px"><input type="checkbox" checked tabindex={-1} />Show answered</label>;
    case 'search': return <span class="search" style="width:220px">
      <Icon name="search" size={14} class="faint" />
      <input class="input" tabindex={-1} placeholder="Search" style="padding-left:30px" />
    </span>;
    case 'navrow': return <span class="nav-item" style="width:220px"><Icon name="house" size={15} /><span>Home</span><span class="count warn">6</span></span>;
    case 'treerow': return <span class="dz-tree">
      <Icon name="chevron-down" size={12} class="faint" />
      <Icon name="users" size={13} class="faint" />
      <span class="grow">Build team · Shell</span>
      <span class="warn-text">1</span>
    </span>;
    case 'tabs': return <span class="dz-tabs"><span class="on">Board</span><span>Workflow</span><span>Chat</span><span>Git</span></span>;
    case 'crumbs': return <span class="row" style="gap:6px">
      <span class="mono muted">lgtm</span>
      <Icon name="chevron-right" size={12} class="faint" />
      <b style="font-weight:var(--weight-medium)">Agent console</b>
    </span>;
    case 'topbar': return <span class="dz-topbar">
      <span class="mono muted">lgtm</span>
      <b>Agent console</b>
      <span class="grow" />
      <Icon name="bell" size={15} />
      <i class="dot working" />
      <span>Live</span>
    </span>;
    case 'menu': return <span class="dz-menu"><span>Rename</span><span>Archive</span><span class="sep" /><span class="error-text">Delete</span></span>;
    case 'dialog': return <span class="dz-dialog">
      <b>Archive Agent console?</b>
      <span class="muted">Its agents stop. Nothing is deleted.</span>
      <span class="row" style="justify-content:flex-end;gap:6px">
        <span class="btn sm">Cancel</span>
        <span class="btn sm primary">Archive</span>
      </span>
    </span>;
    case 'toast': return <span class="dz-toast"><Icon name="circle-check" size={14} class="success-text" />Project archived<span class="link">Undo</span></span>;
    case 'tooltip': return <span class="dz-tip">New project</span>;
    case 'badge': return <span class="row" style="gap:4px">
      <span class="badge warn">Waiting</span>
      <span class="badge success">Passed</span>
      <span class="badge info">Build</span>
      <span class="badge error">Failed</span>
      <span class="badge outline">Default</span>
    </span>;
    case 'tag': return <span class="row" style="gap:4px"><span class="tag">LS-A01-3</span><span class="tag">a41c0d2</span></span>;
    case 'meter': return <span class="dz-meter"><i style="width:41%" /></span>;
    case 'progress': return <span class="progress" style="width:180px;height:6px;display:flex;gap:2px">
      <i style="flex:1" />
      <i style="flex:1" />
      <i class="active" style="flex:1" />
      <i style="flex:1;background:transparent" />
    </span>;
    case 'callout': return <span class="callout" style="width:300px"><Icon name="info" size={14} /><span>Saved to .lgtm/config.</span></span>;
    case 'empty': return <span class="dz-empty">No findings</span>;
    case 'table': return <table class="table" style="width:300px">
      <thead><tr><th>Finding</th><th>Severity</th></tr></thead>
      <tbody><tr><td class="mono muted">F-09</td><td>Major</td></tr><tr><td class="mono muted">F-10</td><td>Minor</td></tr></tbody>
    </table>;
    case 'listrow': return <span class="list-row" style="width:300px">
      <i class="dot waiting" />
      <b style="font-weight:var(--weight-medium)">Build lead</b>
      <span class="muted grow truncate">Waiting for your answer</span>
    </span>;
    case 'dl': return <dl class="dl" style="width:280px">
      <dt>Remote</dt>
      <dd class="mono">github.com/mayaokafor/lgtm-studio</dd>
      <dt>Base branch</dt>
      <dd class="mono">master</dd>
    </dl>;
    case 'kbd': return <span class="row" style="gap:4px"><kbd>Ctrl</kbd><kbd>K</kbd><kbd>Esc</kbd></span>;
    case 'avatar': return <span class="row" style="gap:6px">
      <span class="avatar lead"><Icon name="crown" size={13} /></span>
      <span class="avatar"><Icon name="flag" size={13} /></span>
      <span class="avatar"><Icon name="hammer" size={13} /></span>
      <span class="avatar"><Icon name="eye" size={13} /></span>
    </span>;
    case 'agentline': return <span class="row" style="gap:6px">
      <span class="avatar sm"><Icon name="flag" size={12} /></span>
      <b style="font-weight:var(--weight-medium)">Build lead</b>
      <span class="muted">· Shell</span>
    </span>;
    case 'message': return <span class="dz-msgs">
      <span class="mine">Use the main view.</span>
      <span class="peer">Done. The thread opens in the main view.</span>
    </span>;
    case 'composer': return <span class="dz-composer">
      <span class="muted">Message the project lead…</span>
      <span class="row" style="gap:8px;font-size:var(--text-sm)">
        <span class="muted">Opus 5.5</span>
        <span class="muted">High</span>
        <span class="grow" />
        <span class="icon-btn sm"><Icon name="arrow-up" size={13} /></span>
      </span>
    </span>;
    case 'request': return <span class="dz-req">
      <span class="warn-text" style="font-weight:var(--weight-medium)">Question</span>
      <b>Where should an agent's thread open?</b>
      <span class="row" style="gap:6px">
        <span class="btn sm"><Icon name="check" size={12} />Accept recommendation</span>
        <span class="btn sm ghost">Open thread</span>
      </span>
    </span>;
    case 'toolline': return <span class="dz-tool">
      <Icon name="wrench" size={13} class="faint" />
      Read 14 files · searched 3 times
      <Icon name="chevron-right" size={13} class="faint" />
    </span>;
    case 'diff': return <span class="dz-diff">
      <span class="del">{'- .sidebar.folded { width: 56px; }'}</span>
      <span class="add">{'+ .rail { width: 48px; }'}</span>
    </span>;
    case 'term': return <span class="dz-term"><span class="g">~/studio-test/lgtm-studio</span> <span>pnpm test</span></span>;
    default: return null;
  }
}
function ComponentBlock({ c }: { c: DesignComponent }) {
  const f = c.file;
  return <section class={cx('dz-comp', !f && 'code')}>
    <header><b>{c.name}</b>{f ? <span class="dz-flag in">{tx('design.component_block.in_the_file')}</span> : <span class="dz-flag">{tx('design.component_block.only_in_code')}</span>}</header>
    {f ? <div class="dz-variants" style={{ gridTemplateColumns: `${f.rows.some(Boolean) ? 'auto ' : ''}repeat(${f.cols.length}, auto)` }}>
      {f.rows.some(Boolean) && <span />}
      {f.cols.map((col) => <span key={col} class="axis">{f.prop[1] && col ? `${f.prop[1]}=${col}` : ''}</span>)}
      {f.rows.map((r) => <>
        {r && <span class="axis">{f.prop[0]}={r}</span>}
        {f.cols.map((col) => <span key={r + col} class="cell"><Variant kind={c.demo} v={{ r, c: col }} /></span>)}
      </>)}
    </div> : <div class="dz-demo"><Demo kind={c.demo} /></div>}
  </section>;
}

// ---- the sheets that the canvas shows ---------------------------------------------------------
const FW = 1440, FH = 900, GX = 120, GY = 180;
function flowLayout(frames: FlowFrame[]) {
  const screens: { name: string; frames: FlowFrame[] }[] = []; for (const f of frames) { let row = screens.find((x) => x.name === f.screen); if (!row) screens.push(row = { name: f.screen, frames: [] }); row.frames.push(f); }
  const cols = Math.max(1, ...screens.map((x) => x.frames.length));
  return { screens, w: cols * FW + (cols - 1) * GX, h: screens.length * FH + (screens.length - 1) * GY };
}
// A frame loads a live copy of the website only when the owner opens it, and one frame at a time (issue 616).
// The other frames show their name, so a flow of eight frames starts one copy, not eight.
function FlowSheet({ frames, c, page, recorded }: { frames: FlowFrame[]; c: CanvasState; page: string; recorded?: { repositoryId: string; commit: string; frameVersion: number } }) {
  const { screens, w, h } = flowLayout(frames.length ? frames : [F(page, null, null)]);
  const [opened, setOpened] = useState<{ cell: string; attempt: number } | null>(null);
  return <div class="dz-flow" style={{ width: w + 'px', height: h + 'px' }}>
    {screens.map((row, ri) => row.frames.map((f, ci) => { const x = ci * (FW + GX), y = ri * (FH + GY); const name = f.state ? tx('design.flow.screen_and_state', { screen: f.screen, state: f.state }) : f.screen;
      const cell = recorded ? JSON.stringify([f.screen, f.state]) : `${ri}:${ci}`;
      return <button type="button" key={cell} class={cx('dz-frame', !f.addr && 'dashed')} style={{ left: x + 'px', top: y + 'px', width: FW + 'px', height: FH + 'px' }} aria-label={name} onClick={() => { setOpened({ cell, attempt: (opened?.attempt ?? 0) + 1 }); c.focus(x, y - 60, FW, FH + 60); }}>
        <span class="dz-fname"><b>{frames.length ? name : page}</b>{f.addr && <span class="mono">{f.addr}</span>}</span>
        {f.addr && !recorded && !FRAMED && opened?.cell === cell ? <iframe src={'./#' + f.addr} title={name} tabindex={-1} aria-hidden="true" inert />
          : recorded && opened?.cell === cell && f.addr ? <ServerDesignFrame key={JSON.stringify([opened.attempt, recorded.commit, recorded.frameVersion, f.addr])} title={name}
            flow={{ repositoryId: recorded.repositoryId, commit: recorded.commit, screen: f.screen, state: f.state ?? '', path: f.addr }} />
          : <span class="dz-ph">
            {frames.length ? (f.addr ? name : tx('design.flow_sheet.opens_from_screen', { screen: row.frames[0] === f && ri > 0 ? screens[ri - 1]!.name : f.screen })) : tx('design.flow_sheet.create_the_page', { page })}
          </span>}
      </button>; }))}
  </div>;
}
function ComponentSheet({ items, overview, group }: { items: DesignComponent[]; overview: boolean; group: string }) {
  const list = overview ? GROUPS.flatMap(([g, cs]) => cs.map((x) => ({ ...x, file: null, group: g }))) : items;
  if (!list.length) return <div class="dz-sheet">
    <h2>{group}</h2>
    <div class="dz-comp dashed"><span class="dz-ph">{tx('design.component_sheet.create_the_page_components_group', { group })}</span></div>
  </div>;
  return <div class="dz-sheet">
    {overview ? GROUPS.map(([g, cs]) => <div key={g} class="dz-ovgroup">
      <h3>{g}</h3>
      <div class="dz-comps">
        {cs.map((x) => <div key={x.name} class="dz-ov">
      <span class="dz-ovname">{x.name}</span>
      {x.file ? <Variant kind={x.demo} v={{ r: x.file.rows[0]!, c: x.file.cols[0]! }} /> : <Demo kind={x.demo} />}
    </div>)}
      </div>
    </div>)
    : <div class="dz-comps">{list.map((x) => <ComponentBlock key={x.name} c={x} />)}</div>}
  </div>;
}
function Only() { return <span class="dz-flag">{tx('design.only.only_in_code')}</span>; }
function PaletteSheet({ item, t, hasFile }: { item: string; t: TokenModes | null; hasFile: boolean }) {
  if (!t) return <div class="dz-sheet"><p class="muted">{tx('design.palette_sheet.reading_the_tokens')}</p></div>;
  const f: Record<string, string> = hasFile ? t.field : {}; const d: Record<string, string> = hasFile ? t.dusk : {}; const reg: Record<string, string> = hasFile ? t.regular : {};
  const keys = (re: RegExp) => Object.keys(f).filter((k) => re.test(k));
  if (item === 'Colour') {
    const colours = keys(/^color-/).map((k) => k.slice(6));
    return <div class="dz-sheet wide">
      <table class="table dz-tokens">
        <thead><tr><th /><th>{tx('design.palette_sheet.token')}</th><th>{tx('design.palette_sheet.field')}</th><th>{tx('design.palette_sheet.dusk')}</th><th>{tx('design.palette_sheet.css_variable')}</th><th>{tx('design.palette_sheet.design_file')}</th></tr></thead>
        {COLOUR_GROUPS.map(([g, re]) => { const rows = colours.filter((n) => re.test(n)); return rows.length > 0 && <tbody key={g}>
        <tr class="grp"><td colspan={6}>{g}</td></tr>
        {rows.map((n) => <tr key={n}>
          <td>
            <span class="dz-sw">
              <i style={{ background: f['color-' + n] }} />
              <i style={{ background: d['color-' + n] || f['color-' + n] }} />
            </span>
          </td>
          <td class="mono">color/{g}/{n}</td>
          <td class="mono muted">{f['color-' + n]}</td>
          <td class="mono muted">{d['color-' + n] || tx('design.palette_sheet.same_as_field')}</td>
          <td class="mono muted">--color-{n}</td>
          <td>
            {!FILE_COLORS.has(n) ? <Only /> : AGREE.has(n) ? <span class="dz-flag in">{tx('design.palette_sheet.matches')}</span> : <span class="dz-flag warn">{tx('design.palette_sheet.retuned_in_code')}</span>}
          </td>
        </tr>)}
      </tbody>; })}
        {!colours.length && <tbody><tr><td colspan={6} class="muted" data-empty>{tx('design.palette_sheet.no_colour_variables')}</td></tr></tbody>}
      </table>
    </div>;
  }
  if (item === 'Type') {
    const sizes = ['xs', 'sm', 'md', 'lg', 'xl', 'input'].filter((k) => f['text-' + k]);
    return <div class="dz-sheet wide">
      <table class="table dz-tokens">
        <thead><tr><th>{tx('design.palette_sheet.token')}</th><th>{tx('design.palette_sheet.value')}</th><th>{tx('design.palette_sheet.sample')}</th><th>{tx('design.palette_sheet.design_file')}</th></tr></thead>
        <tbody>
          {sizes.map((k) => <tr key={k}>
        <td class="mono">text/{k}</td>
        <td class="mono muted">{f['text-' + k]}</td>
        <td style={{ fontSize: `var(--text-${k})`, fontWeight: k === 'xl' || k === 'lg' ? 'var(--weight-strong)' : null }}>
          {tx('design.palette_sheet.where_should_an_agent_s_thread')}
        </td>
        <td><Only /></td>
      </tr>)}
          {['body', 'medium', 'strong'].filter((k) => f['weight-' + k]).map((k) => <tr key={k}>
        <td class="mono">weight/{k}</td>
        <td class="mono muted">{f['weight-' + k]}</td>
        <td style={{ fontWeight: `var(--weight-${k})` }}>{tx('design.palette_sheet.project_lead')}</td>
        <td><Only /></td>
      </tr>)}
          {['body', 'tight'].filter((k) => f['leading-' + k]).map((k) => <tr key={k}>
        <td class="mono">leading/{k}</td>
        <td class="mono muted">{f['leading-' + k]}</td>
        <td class="muted">{(k === 'body') ? tx('design.palette_sheet.line_height_for_reading') : tx('design.palette_sheet.line_height_for_headings')}</td>
        <td><Only /></td>
      </tr>)}
          {f.measure && <tr>
        <td class="mono">measure</td>
        <td class="mono muted">{f.measure}</td>
        <td class="muted">{tx('design.palette_sheet.the_longest_reading_line')}</td>
        <td><Only /></td>
      </tr>}
          {['display', 'body', 'mono'].filter((k) => f['font-' + k]).map((k) => <tr key={k}>
        <td class="mono">font/{k}</td>
        <td class="mono muted truncate" style="max-width:260px">{f['font-' + k]!.split(',')[0]}</td>
        <td style={{ fontFamily: `var(--font-${k})` }}>{tx('design.palette_sheet.feat_agent_console_4be2d65')}</td>
        <td><Only /></td>
      </tr>)}
          {!sizes.length && <tr><td colspan={4} class="muted" data-empty>{tx('design.palette_sheet.no_type_variables')}</td></tr>}
        </tbody>
      </table>
    </div>;
  }
  if (item === tx('design.palette.space_and_density')) {
    const sp = keys(/^space-/); const dens = ['row', 'control', 'control-lg', 'inset', 'gap-group', 'topbar', 'tabrow'].filter((k) => f[k]);
    return <div class="dz-sheet wide">
      <div class="dz-ruler">
        {sp.map((k) => <div key={k}><span class="mono">{k}</span><i style={{ width: f[k] }} /><span class="mono muted">{f[k]}</span></div>)}
        {!sp.length && <p class="muted" data-empty>{tx('design.palette_sheet.no_space_variables')}</p>}
      </div>
      <table class="table dz-tokens">
        <thead><tr><th>{tx('design.palette_sheet.token')}</th><th>{tx('design.palette_sheet.compact')}</th><th>{tx('design.palette_sheet.regular')}</th><th>{tx('design.palette_sheet.design_file')}</th></tr></thead>
        <tbody>
          {dens.map((k) => <tr key={k}><td class="mono">{k}</td><td class="mono">{f[k]}</td><td class="mono">{reg[k] || f[k]}</td><td><Only /></td></tr>)}
          {!dens.length && <tr><td colspan={4} class="muted" data-empty>{tx('design.palette_sheet.no_density_variables')}</td></tr>}
        </tbody>
      </table>
    </div>;
  }
  if (item === 'Shape') {
    const r = keys(/^radius-/); const sh = keys(/^shadow-/);
    return <div class="dz-sheet">
      <div class="dz-tiles">
        {r.map((k) => <div key={k} class="dz-tile">
      <i style={{ borderRadius: f[k] }} />
      <span class="mono">{k}</span>
      <span class="mono muted">{f[k]}</span>
    </div>)}
        {sh.map((k) => <div key={k} class="dz-tile">
        <i style={{ boxShadow: `var(--${k})`, border: 0 }} />
        <span class="mono">{k}</span>
        <span class="muted">{tx('design.palette_sheet.shadow')}</span>
      </div>)}
        {!r.length && !sh.length && <div class="dz-tile dashed"><i /><span class="muted">{tx('design.palette_sheet.no_shape_variables')}</span></div>}
      </div>
      {r.length > 0 && <p class="dz-note"><Only /></p>}
    </div>;
  }
  if (item === 'Motion') {
    const m = ['motion-fast', 'motion-slow', 'ease'].filter((k) => f[k]);
    return <div class="dz-sheet wide">
      <table class="table dz-tokens">
        <thead><tr><th>{tx('design.palette_sheet.token')}</th><th>{tx('design.palette_sheet.value')}</th><th>{tx('design.palette_sheet.preview')}</th><th>{tx('design.palette_sheet.design_file')}</th></tr></thead>
        <tbody>
          {m.map((k) => <tr key={k}>
        <td class="mono">{k}</td>
        <td class="mono muted">{f[k]}</td>
        <td><span class="dz-move" style={{ '--dur': k === 'ease' ? 'var(--motion-slow)' : `var(--${k})` }}><i /></span></td>
        <td><Only /></td>
      </tr>)}
          {!m.length && <tr><td colspan={4} class="muted" data-empty>{tx('design.palette_sheet.no_motion_variables')}</td></tr>}
        </tbody>
      </table>
    </div>;
  }
  const names = hasFile ? Object.keys(ICONS) : [];
  return <div class="dz-sheet wide">
    <div class="dz-icons">
      {names.map((n) => <div key={n}><Icon name={n} size={20} /><span class="mono">{n}</span></div>)}
      {!names.length && <div class="dashed"><span class="muted">{tx('design.palette_sheet.create_the_page_palette_icons')}</span></div>}
    </div>
  </div>;
}

// ---- the page ----------------------------------------------------------------------------
interface PickItem { name: string; n: number | null }
function itemsOf(cat: string, hasFile: boolean, t: TokenModes | null, design: RepoDesignRecord | undefined): PickItem[] {
  if (live.on) return [{ name: cat === 'Screens' ? tx('design.sections.no_flows') : tx('design.sections.overview'), n: cat === 'Components' ? design?.components!.length || 0 : cat === 'Palette' ? design?.tokens!.length || 0 : 0 }];
  if (cat === 'Screens') return hasFile ? FLOWS.map(([name, fr]) => ({ name, n: fr.length })) : [{ name: tx('design.sections.no_flows'), n: 0 }];
  if (cat === 'Components') return [{ name: tx('design.sections.overview'), n: hasFile ? GROUPS.reduce((a, [, cs]) => a + cs.length, 0) : 0 }, ...GROUPS.map(([g, cs]) => ({ name: g, n: hasFile ? cs.length : 0 }))];
  const f: Record<string, string> = (hasFile && t) ? t.field : {}; const count = (re: RegExp) => Object.keys(f).filter((k) => re.test(k)).length;
  const n: Record<string, number> = { Colour: count(/^color-/), Type: count(/^(text|weight|leading|font)-|^measure$/), [tx('design.palette.space_and_density')]: count(/^(space-|row$|control|inset$|gap-group$|topbar$|tabrow$)/), Shape: count(/^(radius|shadow)-/), Motion: count(/^(motion-|ease$)/), Icons: hasFile ? Object.keys(ICONS).length : 0 };
  return PALETTE.map((name) => ({ name, n: n[name] }));
}
const CATS = [tx('design.sections.screens'), tx('design.sections.components'), tx('design.sections.palette')];
const UNIT = {
  Screens: 'design.pick_menu.frame',
  Components: 'design.pick_menu.component',
  Palette: 'design.pick_menu.token',
} as const;
interface PickMenuProps { label: string; value: string; items: PickItem[]; onPick: (name: string) => void; unit?: typeof UNIT[keyof typeof UNIT] }
function PickMenu({ label, value, items, onPick, unit }: PickMenuProps) {
  return <Menu class="btn sm filter-btn dz-pick" label={label} width={260} trigger={<><b>{value}</b><Icon name="chevron-down" size={12} /></>} items={items.map((x) => ({ label: x.name, sub: x.n == null ? '' : unit ? tx(unit, { count: x.n }) : String(x.n), checked: x.name === value, onSelect: () => onPick(x.name) }))} />;
}
/** `within` puts the design file inside a project's Design view: no repository tabs, and its own addresses. */
export function RepoDesign({ s, repoId, route, within }: { s: State; repoId: Id; route?: Route; within?: { base: string; cat?: string; item?: string } }) {
  useEffect(() => { if (live.on) void mocks.loadDesign(repoId); }, [repoId, s.boardRevision]);
  const r = byId(s.repos, repoId); const now = useNow(); const t = useTokens();
  s.design = s.design || {}; const d = r && s.design[r.id]; const hasFile = !!d;
  const catSlug = within ? within.cat : route?.parts[3]; const itemSlug = within ? within.item : route?.parts[4];
  const cat = CATS.find((x) => slug(x) === catSlug) || tx('design.sections.screens');
  const items = itemsOf(cat, hasFile, t, d);
  const item = (items.find((x) => slug(x.name) === itemSlug) || items[0]!).name;
  const key = useMemo(() => uid('design'), [s, repoId, cat, item, !!t]);
  // Inside a project a pick is a choice, so it takes the place of the last one in the browser's history.
  const to = (c: string, i: string) => (within ? swap(`${within.base}/${slug(c)}/${slug(i)}`) : go(`/r/${r!.id}/design/${slug(c)}/${slug(i)}`));
  const ps = r ? s.projects.filter((p) => p.repo === r.id && !p.archived) : [];
  if (!r) return <div class="view-body"><div class="page"><p class="muted">{tx('design.repo_design.this_repository_is_not_known')}</p></div></div>;
  const create = () => { if (live.on) { refuse(); return; } update(() => { s.design[r.id] = { file: `design/${r.name}.fig`, size: '12 kilobytes', pages: 1, frames: 0, changedAt: Date.now(), changedBy: null, commit: null }; r.design = true; }); act.toast(tx('design.repo_design.created', { name: r.name })); };
  const by = d && agentOf(s, d.changedBy);
  const page = cat === 'Palette' ? (item === 'Icons' ? tx('design.sections.palette_icons') : tx('design.repo_design.variables_item', { item })) : cat === 'Screens' && item === tx('design.sections.no_flows') ? tx('design.sections.screens_onboarding') : tx('design.page.category_and_item', { category: cat, item });
  const flow = cat === 'Screens' ? (FLOWS.find(([n]) => n === item)?.[1] || []) : null;
  return <DesignCanvas key={key} cat={cat} item={item} page={page} flow={flow} t={t} hasFile={hasFile} design={d} repoId={repoId}
    bar={(c) => <div class={cx('dz-bar', within ? 'dz-in' : 'tabrow')} role={within ? undefined : 'tablist'}>
      {!within && <>
        <a class="tab" role="tab" aria-selected="false" href={href('/r/' + r.id)}>{tx('design.repo_design.projects_ps', { ps: <span class="count">{ps.length}</span> })}</a>
        <a class="tab" role="tab" aria-selected="true" href={href(`/r/${r.id}/design`)}>{tx('design.repo_design.design')}</a>
        <span class="dz-sep" />
      </>}
      <PickMenu label={tx('design.repo_design.category')} value={cat} items={CATS.map((c) => ({ name: c, n: null }))} onPick={(c) => to(c, itemsOf(c, hasFile, t, d)[0]!.name)} />
      <Icon name="chevron-right" size={13} class="faint" />
      <PickMenu label={cat} value={item} items={items} unit={UNIT[cat as keyof typeof UNIT]} onPick={(i) => to(cat, i)} />
      <span class="grow" />
      {d && <span class="dz-file muted not-phone" title={d.file}>
        {(ago(d.changedAt, now) === 'now') ? tx('design.repo_design.file_just_now', { file: <span class="mono">{d.file}</span> }) : tx('design.repo_design.file_ago', { file: <span class="mono">{d.file}</span>, ago: ago(d.changedAt, now) })}
        {by ? ` · ${by.name}` : live.on && d.changedBy ? (d.changedBy === 'owner' ? ' ' + tx('design.repo_design.owner') : ` · ${d.changedBy}`) : ''}
      </span>}
      {live.on && <button type="button" class="icon-btn sm" aria-label={tx('design.repo_design.refresh_design')} disabled={mocks.busy('read-design:' + repoId)} onClick={() => mocks.loadDesign(repoId)}>
        <Icon name="refresh-cw" size={13} />
      </button>}
      <ZoomControls c={c} />
      {d ? <button type="button" class="btn sm primary" disabled={live.on && (!d.available || mocks.busy('read-design:' + r.id))} onClick={() => live.on ? mocks.openDisplay({ _tag: 'editor', repoId: r.id, projectId: d.projectId, revisionId: d.revisionId }, tx('design.repo_design.repository_design_editor')) : act.toast(tx('design.repo_design.opening_page_in_openpencil', { page }))}>
        <Icon name="pencil-ruler" size={13} />
        <span class="not-phone">{tx('design.repo_design.open_in_openpencil')}</span>
      </button>
        : <button type="button" class="btn sm primary" disabled={live.on && mocks.busy('read-design:' + r.id)} onClick={create}>
          <Icon name="plus" size={13} />
          {tx('design.repo_design.create_design_file')}
        </button>}
    </div>} />;
}

interface DesignCanvasProps {
  cat: string; item: string; page: string; flow: FlowFrame[] | null; t: TokenModes | null; hasFile: boolean;
  design: RepoDesignRecord | undefined; repoId: Id; bar: (c: CanvasState) => ComponentChildren;
}
function DesignCanvas({ cat, item, page, flow, t, hasFile, design, repoId, bar }: DesignCanvasProps) {
  const c = useCanvas({ initial: cat === 'Screens' ? 0.2 : 1 });
  const label = <><b>{page}</b>{cat === 'Screens' && hasFile && !live.on && <Only />}</>;
  return <div class="view dz" aria-busy={live.on && mocks.busy('read-design:' + repoId)}>
    {bar(c)}
    <Canvas c={c} label={label} empty={!hasFile}>
      {live.on ? <RecordedDesign cat={cat} design={design} repoId={repoId} /> : cat === 'Screens' ? <FlowSheet frames={hasFile ? flow! : []} c={c} page={page} />
        : cat === 'Components' ? <ComponentSheet items={hasFile ? (GROUPS.find(([g]) => g === item)?.[1] || []) : []} overview={hasFile && item === 'Overview'} group={item} />
        : <PaletteSheet item={item} t={t} hasFile={hasFile} />}
    </Canvas>
  </div>;
}

// Registered design records have no flow grid, token modes or component groups.
// Keep the canvas and tables, with only the evidence the service returned.
function RecordedDesign({ cat, design, repoId }: { cat: string; design: RepoDesignRecord | undefined; repoId: Id }) {
  if (cat === 'Screens') return <p class="muted" data-empty>{tx('design.recorded_design.no_flows')}</p>;
  if (cat === 'Components') return <div class="table-wrap">
    <table class="table">
      <thead><tr><th>{tx('design.recorded_design.component')}</th><th>{tx('design.recorded_design.reference')}</th><th>{tx('design.recorded_design.variants')}</th><th>{tx('design.recorded_design.current_evidence')}</th><th>{tx('design.recorded_design.preview')}</th></tr></thead>
      <tbody>
        {(design?.components || []).map((c) => <tr key={c.id}>
      <td>{c.name}</td>
      <td class="mono">{c.reference}</td>
      <td>{c.variants}</td>
      <td>{c.available ? tx('design.recorded_design.matches_recorded_fingerprint') : tx('design.recorded_design.unavailable_or_changed')}</td>
      <td>
        {c.preview && <button type="button" class="btn sm" disabled={!design!.available || !c.available} onClick={() => mocks.openDisplay({ _tag: 'component', repoId, revisionId: design!.revisionId, componentId: c.id }, tx('design.component_preview.title', { name: c.name }))}>
        {tx('design.recorded_design.view_component')}
      </button>}
      </td>
    </tr>)}
        {!design?.components!.length && <tr><td colspan={5} class="muted" data-empty>{tx('design.recorded_design.no_components')}</td></tr>}
      </tbody>
    </table>
  </div>;
  return <div class="table-wrap">
    <table class="table">
      <thead><tr><th>{tx('design.recorded_design.token')}</th><th>{tx('design.recorded_design.value')}</th></tr></thead>
      <tbody>
        {(design?.tokens || []).map((t) => <tr key={t.name}><td class="mono">{t.name}</td><td class="mono">{t.value}</td></tr>)}
        {!design?.tokens!.length && <tr><td colspan={2} class="muted" data-empty>{tx('design.recorded_design.no_tokens')}</td></tr>}
      </tbody>
    </table>
  </div>;
}

// A display address is leased to this frame. Closing it also releases an address whose reply was still in flight.
type DesignFrameTarget = { place: MockupPlace; page?: MockPage; flow?: never }
  | { place?: never; page?: never; flow: { repositoryId: string; commit: string; screen: string; state: string; path: string } };
export function ServerDesignFrame({ place, page, flow, title, width = '100%', height = '100%', interactive = false }: DesignFrameTarget & {
  title: string; width?: number | string; height?: number | string; interactive?: boolean;
}) {
  const [url, setUrl] = useState('');
  const [error, setError] = useState('');
  const [attempt, retry] = useState(0);
  useEffect(() => {
    let closed = false;
    let release: (() => Promise<void>) | undefined;
    void (async () => {
      try {
        const frame = await (flow ? openDesignFlowFrame(flow.repositoryId, flow.commit, { screen: flow.screen, state: flow.state, path: flow.path })
          : page ? openMockFrame(place, page) : openDesignEditor(place));
        if (closed) { void frame.release(); return; }
        release = frame.release;
        setUrl(frame.url);
      } catch (e) { if (!closed) setError(reason(e)); }
    })();
    return () => { closed = true; void release?.(); };
  }, [attempt]);
  if (error && flow) return <span class="dz-ph" role="alert">{error}</span>;
  if (error) return <div class="row" style={{ flexWrap: 'wrap' }} role="alert">
    <span>{error}</span>
    <button type="button" class="btn sm" onClick={() => { setError(''); retry((n) => n + 1); }}>{tx('mocks.server.retry')}</button>
  </div>;
  if (!url) return flow ? <span class="dz-ph" role="status">{tx('app.app.loading')}</span>
    : <p class="muted" role="status">{tx('app.app.loading')}</p>;
  return <iframe
    title={title} src={url} referrerPolicy="no-referrer"
    sandbox={page ? 'allow-scripts allow-popups allow-forms' : flow ? 'allow-scripts allow-popups' : 'allow-scripts allow-popups allow-forms allow-same-origin allow-downloads'}
    tabindex={interactive ? 0 : -1}
    style={{
      width: typeof width === 'number' ? `${width}px` : width,
      height: typeof height === 'number' ? `${height}px` : height,
      display: 'block', border: 0, pointerEvents: interactive ? undefined : 'none',
    }}
  />;
}

export const showDesignEditor = (place: MockupPlace, title: string) => act.openDialog({ type: 'server-design-editor', place, title });

registerDialog('server-design-editor', ({ d }) =>
  <Dialog title={d.title} onClose={act.closeDialog} size="wide" closeOnNavigation>
    <ServerDesignFrame place={d.place} title={d.title} height="min(72vh, 760px)" interactive />
  </Dialog>);

const VALUE_GROUPS = [DesignGroup.PALETTE, DesignGroup.TYPE, DesignGroup.SPACE, DesignGroup.SHAPE, DesignGroup.MOTION, DesignGroup.ICONS];

export function RefreshDesignButton({ pending, refresh }: { pending: boolean; refresh: () => void }) {
  const label = tx('mocks.design_tab.refresh_the_design');
  return <button type="button" class="icon-btn sm" aria-label={label} data-tip={label} disabled={pending} onClick={refresh}>
    <Icon name="refresh-cw" size={13} />
  </button>;
}

function serverItems(cat: string, file?: DesignFile | null): PickItem[] {
  if (cat === 'Screens') {
    const counts = new Map<string, number>();
    for (const flow of file?.flows ?? []) counts.set(flow.screen, (counts.get(flow.screen) ?? 0) + 1);
    return counts.size ? [...counts].map(([name, n]) => ({ name, n })) : [{ name: tx('design.recorded_design.no_flows'), n: 0 }];
  }
  if (cat === 'Components') {
    const counts = new Map<string, number>();
    for (const component of file?.components ?? []) {
      if (component.group) counts.set(component.group, (counts.get(component.group) ?? 0) + 1);
    }
    return [{ name: tx('design.sections.overview'), n: file?.components.length ?? 0 }, ...[...counts].map(([name, n]) => ({ name, n }))];
  }
  return PALETTE.map((name, i) => ({ name, n: file?.values.filter((v) => v.group === VALUE_GROUPS[i]).length ?? 0 }));
}

export function ServerRepoDesign({ repositoryId, base, catSlug, itemSlug }: {
  repositoryId: Id; base: string; catSlug?: string; itemSlug?: string;
}) {
  const { value: file, error, pending, frameVersion, refresh } = useDesignFile(repositoryId, true, true);
  const creation = useMockAction();
  const requestFile = async (importExisting: boolean) => {
    if (await creation.run(() => createDesignFile(repositoryId, importExisting))) {
      act.toast(tx(importExisting ? 'design.server.import_requested' : 'design.server.creation_requested'));
    }
  };
  const waiting = file === undefined || creation.busy;
  const now = useNow();
  const cat = CATS.find((name) => slug(name) === catSlug) ?? CATS[0]!;
  const items = serverItems(cat, file);
  const item = (items.find((value) => slug(value.name) === itemSlug) ?? items[0]!).name;
  const to = (category: string, choice: string) => swap(`${base}/${slug(category)}/${slug(choice)}`);
  const changed = file?.modifiedAt ? timestampMs(file.modifiedAt) : null;
  const age = changed === null ? '' : ago(changed, now);
  return <div class="view dz dz-recorded">
    <div class="dz-bar dz-in" style={{ flexWrap: 'wrap', height: 'auto', minHeight: 44 }}>
      <PickMenu label={tx('design.repo_design.category')} value={cat} items={CATS.map((name) => ({ name, n: null }))} onPick={(name) => to(name, serverItems(name, file)[0]!.name)} />
      <Icon name="chevron-right" size={13} class="faint" />
      <PickMenu label={cat} value={item} items={items} unit={UNIT[cat as keyof typeof UNIT]} onPick={(name) => to(cat, name)} />
      <span class="grow" />
      <RefreshDesignButton pending={pending} refresh={refresh} />
      {file?.exists && <span class="dz-file muted" title={file.path}>
        <span class="mono">{file.path}</span>
        {file.commit && <>{' · '}<span class="mono" title={file.commit}>{file.commit.slice(0, 7)}</span></>}
      </span>}
      {file?.uncommitted && <span class="dz-flag warn">{tx('design.server.uncommitted_changes')}</span>}
      {file?.exists && changed !== null && <time class="muted dz-file" dateTime={new Date(changed).toISOString()}>
        {age === 'now' ? tx('design.server.file_changed_now') : tx('design.server.file_changed_ago', { ago: age })}
      </time>}
      {file?.exists ? <button type="button" class="btn sm primary" onClick={() => showDesignEditor({ repositoryId }, tx('design.repo_design.repository_design_editor'))}>
        <Icon name="pencil-ruler" size={13} />
        {tx('design.repo_design.open_in_openpencil')}
      </button> : <>
        <button type="button" class="btn sm" disabled={waiting} onClick={() => requestFile(false)}>
          <Icon name="plus" size={13} />
          {tx('design.repo_design.create_design_file')}
        </button>
        <button type="button" class="btn sm primary" disabled={waiting} onClick={() => requestFile(true)}>
          {tx('design.server.import_existing')}
        </button>
      </>}
    </div>
    {file?.exists && file.sourcePaths?.length > 0 && <details class="dz-in dz-sources">
      <summary>{tx('design.server.source_paths')} ({file.sourcePaths.length})</summary>
      <ul>{file.sourcePaths.map((path) => <li key={path}><code>{path}</code></li>)}</ul>
    </details>}
    {file?.exists && file.missingFontFamilies.length > 0 && <div class="dz-bar dz-in" style={{ height: 'auto', overflowWrap: 'anywhere' }}>
      <span class="warn-text" role="status">
        {tx('design.server.missing_font_families', { families: file.missingFontFamilies.join(', ') })}
      </span>
    </div>}
    {(error || creation.error) && <p role="alert" class="page warn-text">{creation.error || error}</p>}
    {pending && file !== undefined && <p class="page muted" role="status">{tx('mocks.server.refreshing')}</p>}
    {file === undefined && !error ? <p class="page muted" role="status">{tx('app.app.loading')}</p>
      : <ServerDesignCanvas key={JSON.stringify([repositoryId, cat, item])} repositoryId={repositoryId} cat={cat} item={item} file={file} frameVersion={frameVersion} />}
  </div>;
}

export function RecordedRepositoryFlows({ repositoryId, file, frameVersion }: { repositoryId: string; file: DesignFile; frameVersion: number }) {
  const [selection, select] = useState<string>();
  const flowKey = (flow: DesignFlow) => JSON.stringify([flow.screen, flow.state]);
  const opened = file.flows.find((flow) => flowKey(flow) === selection);
  const title = (flow: DesignFlow) => flow.state ? tx('design.flow.screen_and_state', { screen: flow.screen, state: flow.state }) : flow.screen;
  return <section class="page" aria-label={tx('design.server.recorded_flows')}>
    <h3>{tx('design.server.recorded_flows')}</h3>
    <div class="row" style={{ flexWrap: 'wrap' }}>
      {file.flows.map((flow, i) => <button key={i} type="button" class="btn sm" aria-pressed={opened === flow}
        onClick={() => select(opened === flow ? undefined : flowKey(flow))}>{title(flow)}</button>)}
    </div>
    {opened && <ServerDesignFrame key={JSON.stringify([selection, opened.path, file.commit, frameVersion])}
      title={title(opened)} flow={{ ...opened, repositoryId, commit: file.commit }} height="min(65vh, 640px)" interactive />}
  </section>;
}

function ServerDesignCanvas({ repositoryId, cat, item, file, frameVersion }: { repositoryId: string; cat: string; item: string; file?: DesignFile | null; frameVersion: number }) {
  const c = useCanvas({ initial: cat === 'Screens' && file?.flows.length ? 0.2 : 1 });
  const flows = (file?.flows ?? []).filter((flow) => flow.screen === item).map((flow) => F(flow.screen, flow.state || null, flow.path));
  const components = (file?.components ?? []).filter((component) => item === 'Overview' || component.group === item);
  const values = (file?.values ?? []).filter((value) => value.group === VALUE_GROUPS[PALETTE.indexOf(item)]);
  return <>
    <div class="dz-bar" style={{ justifyContent: 'end' }}><ZoomControls c={c} /></div>
    <Canvas c={c} empty={!file?.exists} label={<b>{cat} / {item}</b>}>
      {cat === 'Screens' ? (file && flows.length ? <FlowSheet frames={flows} c={c} page={item} recorded={{ repositoryId, commit: file.commit, frameVersion }} />
        : <p class="muted" data-empty>{tx('design.recorded_design.no_flows')}</p>)
        : cat === 'Components' ? <div class="dz-sheet">
          {components.length ? <div class="dz-comps">
            {components.map((component, index) => <section class="dz-comp" key={index}>
              <header><b>{component.name}</b>{component.group && <span class="dz-flag">{component.group}</span>}</header>
              {(component.rows.length > 0 || component.columns.length > 0) && <table class="table">
                <thead><tr><th>{component.property}</th>{component.columns.map((column, i) => <th key={i}>{column}</th>)}</tr></thead>
                <tbody>{component.rows.map((row, i) => <tr key={i}><th scope="row">{row}</th>{component.columns.map((_, j) => <td key={j} />)}</tr>)}</tbody>
              </table>}
              {component.demoPath && <p class="mono muted">{component.demoPath}</p>}
            </section>)}
          </div> : <p class="muted" data-empty>{tx('design.recorded_design.no_components')}</p>}
        </div> : <div class="dz-sheet wide">
          <table class="table dz-tokens">
            <thead><tr><th>{tx('design.recorded_design.token')}</th><th>{tx('design.palette_sheet.design_file')}</th><th>{tx('design.server.website')}</th></tr></thead>
            <tbody>{values.map((value, index) => <tr key={index}><td class="mono">{value.name}</td><td class="mono">{value.designValue}</td><td class="mono">{value.websiteValue}</td></tr>)}
              {!values.length && <tr><td colspan={3} class="muted" data-empty>{tx('design.recorded_design.no_tokens')}</td></tr>}
            </tbody>
          </table>
        </div>}
    </Canvas>
  </>;
}
