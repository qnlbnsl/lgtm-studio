// The Design view of a project, which was the Mocks tab until 2026-11-23. It follows the Workflow tab's pattern: one secondary tab row,
// the same page padding, and the same structure when there is nothing in it yet.
// A mock screen here is drawn from the same tokens and parts as the page itself.
import { useState, useEffect, useRef, useLayoutEffect } from 'preact/hooks';
import { Fragment, type ComponentChildren } from 'preact';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import { FieldMatch, MockStatus, ScreenKind, type DesignFile, type MockComment as RecordedComment, type MockupState } from '@lgtm/api/mockups';
import { live, refuse, Icon, cx, href, go, ago, clock, useNow, useQuery, update, uid, MIN, HOUR, DAY } from '../lib';
import { byId, agentOf, projectOf, repoOf, leadOf, threadOf, routeForAgent, placePath, isMain, MAIN } from '../data';
import * as act from '../actions';
import * as mocks from '../live/mocks';
import { Avatar, Back, OwnerAvatar, Dialog, registerDialog, Empty, NotConnected } from '../ui';
import { useCanvas, Canvas, ZoomControls, RepoDesign, ServerRepoDesign, RecordedRepositoryFlows, RefreshDesignButton, ServerDesignFrame, showDesignEditor, type CanvasState } from './design';
import { browserTabs, designPage } from './browser';
import { designPages, designTool } from './architecture/design-pages';
import type { ComponentType } from 'preact';
import type { DisplaySelection } from '../live/mocks';
import type { Id, Ms, Project, Route, State } from '../types';
import type { SeededSlices } from '../data';
import type { RepoDesignRecord } from './design';
import { t } from '../texts';
import { approveDesign, approveScreen, feedbackFits, markSeen, mockupsOffered, sendFeedback, useDesignFile, useMockAction, useMockups, type MockupPlace } from '../server/mockups';

// A comment of the Go server has its identifier, and a reply names the comment it answers and may name a revision.
interface MockComment { from: Id; ts: Ms; text: string; id?: string; replyTo?: string; rev?: number }
/** One drawn screen of a project's mocks. */
export interface MockScreen {
  id: Id; name: string; kind: string; status: 'draft' | 'changed' | 'approved' | string; rev: number; updatedAt: Ms; note: string;
  comments: MockComment[]; replying?: boolean; selection?: DisplaySelection; states?: string[];
}
interface MockChange { id: Id; screen: Id; from: number; to: number; ts: Ms; by: Id; seen: boolean; compare?: boolean; text: string; name?: string }
interface MockField { field: string; on: string; sample: string; schema: 'matches' | 'differs' | 'new' | 'unavailable' | string; note?: string }
interface MockComponent { source?: string; screenIds?: string[]; name: string; real: boolean; uses: number; on: string[]; demo: string; note?: string }
/** A project's mocks: the Mocks tab's slice of the store, for one project. Live mode adds the engine's revision fields. */
export interface Mocks {
  approvedAt: Ms | null; screens: MockScreen[]; changes: MockChange[]; data: MockField[]; components: MockComponent[];
  revisionId?: string; designRevision?: string; sources?: unknown[]; artifacts?: unknown[];
  uses?: Map<Id, Id[]>;
  note?: string;
  comments?: MockComment[];
}

const VIEWPORTS: Record<string, [number, number]> = { phone: [390, 780], desktop: [1180, 780] };
const STATUS: Record<string, [string, string]> = { draft: ['', t('mocks.status.draft_draft')], changed: ['warn', t('mocks.status.changed_changed')], approved: ['success', t('mocks.status.approved_approved')] };

// ---- the drawn screens ---------------------------------------------------------------
const ROWS = [
  [t('mocks.rows.question'), t('mocks.rows.where_should_an_agent_s_thread'), t('mocks.rows.build_lead_agent_console'), t('mocks.rows.18_min')],
  [t('mocks.rows.approval'), t('mocks.rows.run_the_web_tests'), t('mocks.rows.builder_2_agent_console'), t('mocks.rows.6_min')],
  [t('mocks.rows.approval'), t('mocks.rows.read_the_review_trace'), t('mocks.rows.reviewer_agent_console'), t('mocks.rows.2_min')],
  [t('mocks.rows.merge'), t('mocks.rows.merge_docs_api_reference_into_main'), t('mocks.rows.project_lead_api_reference'), t('mocks.rows.1_hr_25_min')],
  [t('mocks.rows.question'), t('mocks.rows.statement_7_is_stuck_keep_change'), t('mocks.rows.planning_lead_standing_permission_rules'), t('mocks.rows.34_min')],
];
function PhoneTabs({ at }: { at: string }) {
  return <nav class="mu-tabs">
    {[['bell', t('mocks.phone_tabs.requests')], ['kanban', t('mocks.phone_tabs.projects')], ['settings', t('mocks.phone_tabs.settings')]].map(([i, l]) => <span key={l} class={cx(at === l && 'on')}><Icon name={i} size={18} />{l}</span>)}
  </nav>;
}
function RequestBody({ before }: { before?: boolean }) {
  return <div class="mu-req">
    <span class="mu-kind">{t('mocks.request_body.approval')}</span>
    <h4>{t('mocks.request_body.run_the_web_tests')}</h4>
    <dl>
      <dt>{t('mocks.request_body.command')}</dt>
      <dd>{t('mocks.request_body.pnpm_filter_lgtm_web_test')}</dd>
      <dt>{t('mocks.request_body.folder')}</dt>
      <dd>{t('mocks.request_body.projects_lgtm_studio_worktrees_agent_console')}</dd>
    </dl>
    <p class="mu-agent">
      <span class="avatar sm"><Icon name="hammer" size={12} /></span>
      <b>{t('mocks.request_body.builder_2')}</b>
      <span>{t('mocks.request_body.build_team_shell')}</span>
      <span class="grow" />
      <span>{t('mocks.request_body.waiting_6_min')}</span>
    </p>
    <div class="mu-actions">
      <span class="btn primary lg">{t('mocks.request_body.allow')}</span>
      {!before && <span class="btn lg">{t('mocks.request_body.always_allow')}</span>}
      <span class="btn lg ghost">{t('mocks.request_body.deny')}</span>
    </div>
  </div>;
}
function ListUI({ before }: { before?: boolean }) {
  return <div class="mu mu-split">
    <div class="mu-main">
      <header class="mu-bar"><b>{t('mocks.list_ui.requests')}</b><span class="count warn">5</span><span class="grow" /><Icon name="search" size={18} /></header>
      {!before && <div class="mu-chips"><span class="on">{t('mocks.list_ui.all_5')}</span><span>{t('mocks.list_ui.questions_2')}</span><span>{t('mocks.list_ui.approvals_2')}</span><span>{t('mocks.list_ui.merges_1')}</span></div>}
      <ul class="mu-list">
        {ROWS.map((r, i) => <li key={i} class={cx(i === 1 && 'sel')}>
        <span class="mu-kind">{r[0]}</span>
        {!before && <time>{r[3]}</time>}
        <b>{r[1]}</b>
        <span>{r[2]}</span>
      </li>)}
      </ul>
      <PhoneTabs at={t('mocks.phone_tabs.requests')} />
    </div>
    <div class="mu-side"><RequestBody before={before} /></div>
  </div>;
}
function RequestUI({ before }: { before?: boolean }) {
  return <div class="mu">
    <div class="mu-main">
      <header class="mu-bar">
        <Icon name="chevron-left" size={20} />
        <b>{t('mocks.request_ui.request')}</b>
        <span class="grow" />
        <span class="mu-of">{t('mocks.request_ui.2_of_5')}</span>
      </header>
      <RequestBody before={before} />
      <PhoneTabs at={t('mocks.phone_tabs.requests')} />
    </div>
  </div>;
}
function SettingsUI() {
  const rows: [string, string, boolean][] = [[t('mocks.settings_ui.an_agent_asks_you_a_question'), t('mocks.settings_ui.sent_at_once'), true], [t('mocks.settings_ui.an_approval_has_waited_10_minutes'), t('mocks.settings_ui.one_alert_for_each_approval'), true], [t('mocks.settings_ui.a_stalled_agent_reached_you'), t('mocks.settings_ui.only_after_its_lead_could_not'), true], [t('mocks.settings_ui.a_full_run_failed'), t('mocks.settings_ui.nightly_runs_are_in_the_morning'), false]];
  return <div class="mu">
    <div class="mu-main">
      <header class="mu-bar"><b>{t('mocks.settings_ui.notifications')}</b></header>
      <div class="mu-form">
        <h5>{t('mocks.settings_ui.alerts_on_this_phone')}</h5>
        {rows.map(([t, h, on]) => <div class="mu-set" key={t}><div><b>{t}</b><span>{h}</span></div><span class="switch" aria-checked={on} /></div>)}
        <h5>{t('mocks.settings_ui.quiet_hours')}</h5>
        <div class="mu-set">
          <div><b>{t('mocks.settings_ui.22_00_to_07_00')}</b><span>{t('mocks.settings_ui.failed_starts_still_come_through')}</span></div>
          <Icon name="chevron-right" size={16} />
        </div>
        <h5>{t('mocks.settings_ui.server')}</h5>
        <div class="mu-set">
          <div><b>{t('mocks.settings_ui.ntfy_example_net')}</b><span>{t('mocks.settings_ui.topic_lgtm_owner_last_alert_6')}</span></div>
          <span class="badge success">{t('mocks.settings_ui.connected')}</span>
        </div>
      </div>
      <PhoneTabs at={t('mocks.phone_tabs.settings')} />
    </div>
  </div>;
}
function BoardUI() {
  const cols: [string, [string, string][]][] = [[t('mocks.board_ui.planned'), [['LS-A01-5', t('mocks.board_ui.cols.project_board')], ['LS-A01-6', t('mocks.board_ui.cols.git_and_merge_review')]]], [t('mocks.board_ui.in_progress'), [['LS-A01-9', t('mocks.board_ui.cols.fix_the_flaky_reconnect_test')], ['LS-A01-3', t('mocks.board_ui.cols.sidebar_and_attention')], ['LS-A01-2', t('mocks.board_ui.cols.thread_view')]]], [t('mocks.board_ui.review'), [['LS-A01-4', t('mocks.board_ui.cols.narrow_screen_pass')]]], [t('mocks.board_ui.done'), [['LS-A01-1', t('mocks.board_ui.cols.navigation_foundation')]]]];
  return <div class="mu">
    <div class="mu-main">
      <header class="mu-bar">
        <b>{t('mocks.board_ui.agent_console')}</b>
        <span class="badge info">{t('mocks.board_ui.build')}</span>
        <span class="grow" />
        <Icon name="message-square" size={18} />
      </header>
      <div class="mu-board">
        {cols.map(([c, cards]) => <section key={c}>
      <h5>{c} <span>{cards.length}</span></h5>
      {cards.map(([l, n], i) => <div class="mu-card" key={l}>
      <span class="tag">{l}</span>
      <b>{n}</b>
      <div class="progress"><i style={{ width: (c === 'Done' ? 100 : c === 'Planned' ? 0 : 30 + i * 22) + '%' }} /></div>
    </div>)}
    </section>)}
      </div>
      <PhoneTabs at={t('mocks.phone_tabs.projects')} />
    </div>
  </div>;
}
function ChatUI() {
  return <div class="mu">
    <div class="mu-main">
      <header class="mu-bar">
        <Icon name="chevron-left" size={20} />
        <span class="avatar sm lead"><Icon name="crown" size={12} /></span>
        <b>{t('mocks.chat_ui.project_lead')}</b>
        <span class="grow" />
        <span class="mu-of">{t('mocks.chat_ui.waiting_on_3')}</span>
      </header>
      <div class="mu-thread">
        <p class="me">{t('mocks.chat_ui.good_start_the_shell_and_threads')}</p>
        <p>{t('mocks.chat_ui.started_build_team_shell_and_build', { b: (children) => <b>{children}</b>, b_2: (children) => <b>{children}</b> })}</p>
        <p>{t('mocks.chat_ui.three_things_need_you_before_the')}</p>
        <div class="mu-mini"><span class="mu-kind">{t('mocks.chat_ui.question')}</span><b>{t('mocks.chat_ui.where_should_an_agent_s_thread')}</b></div>
        <div class="mu-mini"><span class="mu-kind">{t('mocks.chat_ui.approval')}</span><b>{t('mocks.chat_ui.run_the_web_tests')}</b></div>
      </div>
      <div class="mu-compose"><span>{t('mocks.chat_ui.message_the_project_lead')}</span><i><Icon name="arrow-up" size={15} /></i></div>
    </div>
  </div>;
}
const DRAW: Record<string, ComponentType<{ before?: boolean }>> = { list: ListUI, request: RequestUI, settings: SettingsUI, board: BoardUI, chat: ChatUI };

// A screen at its real size, scaled to fit the space it is given.
interface FrameProps { kind: string; viewport?: string; before?: boolean; fit?: 'width' | 'both'; max?: number }
function Frame({ kind, viewport = 'phone', before, fit = 'width', max = 1 }: FrameProps) {
  const UI = DRAW[kind] || ListUI;
  return <ScaledFrame viewport={viewport} fit={fit} max={max}><UI before={before} /></ScaledFrame>;
}
function ScaledFrame({ viewport, fit = 'width', max = 1, children, show = false }: {
  viewport: string; fit?: 'width' | 'both'; max?: number; children: ComponentChildren; show?: boolean;
}) {
  const box = useRef<HTMLDivElement>(null); const [k, setK] = useState(0); const [w, h] = VIEWPORTS[viewport]!;
  useLayoutEffect(() => {
    const el = box.current!; const measure = () => { const r = el.getBoundingClientRect(); if (r.width) setK(Math.max(.05, Math.min(max, r.width / w, fit === 'both' ? r.height / h : 9))); };
    measure(); const ro = new ResizeObserver(measure); ro.observe(el); return () => ro.disconnect();
  }, [w, h, fit, max]);
  return <div ref={box} class={cx('mk-box', fit)}>
    <div class="mk-fit" style={{ width: w * k + 'px', height: h * k + 'px', visibility: k ? undefined : 'hidden' }}>
      <div class={cx('mk-frame', viewport)} style={{ width: w + 'px', height: h + 'px', transform: `scale(${k})` }} aria-hidden={show ? undefined : 'true'} inert={!show}>
        {children}
      </div>
    </div>
  </div>;
}

// ---- sample records ------------------------------------------------------------------
function blank(): Mocks { return { approvedAt: null, screens: [], changes: [], data: [], components: [] }; }
// The live website gives every project an empty record until the engine holds one.
export const emptyMocks = () => blank();
function ensure(s: State, p: Project): Mocks {
  s.mocks = s.mocks || {};
  if (!s.mocks[p.id]) { const m = blank(); if (p.hasMocks) m.screens.push({ id: 'first', name: 'First screen', kind: 'list', status: 'draft', rev: 1, updatedAt: Date.now(), note: 'The Designer is drawing this screen now.', comments: [] }); s.mocks[p.id] = m; }
  return s.mocks[p.id];
}
const COMPONENTS: MockComponent[] = [
  { name: 'Request block', real: true, uses: 9, on: ['Requests', 'Request'], demo: 'req' },
  { name: 'Button', real: true, uses: 14, on: ['Request', 'Notification settings'], demo: 'button' },
  { name: 'Switch', real: true, uses: 4, on: ['Notification settings'], demo: 'switch' },
  { name: 'Role avatar', real: true, uses: 7, on: ['Requests', 'Request'], demo: 'avatar' },
  { name: 'Badge', real: true, uses: 6, on: ['Requests', 'Notification settings'], demo: 'badge' },
  { name: 'Filter chips', real: false, uses: 1, on: ['Requests'], demo: 'chips', note: 'New in revision 3. Not in the repository yet.' },
  { name: 'Bottom tab bar', real: false, uses: 3, on: ['Requests', 'Request', 'Notification settings'], demo: 'tabs', note: 'The page has no phone tab bar today.' },
];
export function seedMocks(state: Omit<State, SeededSlices> & { mocks?: Record<Id, Mocks>; design?: Record<Id, RepoDesignRecord> }): void {
  const T = state.T; const at = (ms: number) => T - ms; const D = 'design-d1';
  state.mocks = {};
  state.mocks.phone = {
    approvedAt: null,
    screens: [
      { id: 'requests', name: 'Requests', kind: 'list', status: 'changed', rev: 3, updatedAt: at(52 * MIN), note: 'Filter chips above the list, and the wait on every row.', comments: [
        { from: 'owner', ts: at(2 * HOUR), text: 'I cannot tell which request has waited longest.' },
        { from: D, ts: at(52 * MIN), text: 'Revision 3 puts the wait on every row and sorts the oldest first. I also added filter chips, so a long list stays short.' }] },
      { id: 'request', name: 'Request', kind: 'request', status: 'changed', rev: 2, updatedAt: at(3 * HOUR), note: 'A third choice, Always allow.', comments: [
        { from: D, ts: at(3 * HOUR), text: 'Revision 2 adds Always allow. It makes a standing rule, so it depends on the Standing permission rules project.' }] },
      { id: 'notify', name: 'Notification settings', kind: 'settings', status: 'draft', rev: 1, updatedAt: at(4 * HOUR), note: 'The four alerts, quiet hours, and the server.', comments: [] },
    ],
    changes: [
      { id: 'c1', screen: 'requests', from: 2, to: 3, ts: at(52 * MIN), by: D, seen: false, compare: true, text: 'Added filter chips for questions, approvals and merges. Every row now shows how long it has waited.' },
      { id: 'c2', screen: 'request', from: 1, to: 2, ts: at(3 * HOUR), by: D, seen: false, compare: true, text: 'Added Always allow between Allow and Deny.' },
      { id: 'c3', screen: 'notify', from: 0, to: 1, ts: at(4 * HOUR), by: D, seen: true, text: 'First drawing of the screen.' },
    ],
    data: [
      { field: 'request.title', on: 'Requests, Request', sample: t('mocks.seed_mocks.data.sample'), schema: 'matches' },
      { field: 'request.kind', on: 'Requests, Request', sample: 'approval', schema: 'matches' },
      { field: 'request.createdAt', on: 'Requests, Request', sample: '6 min ago', schema: 'matches' },
      { field: 'request.command', on: 'Request', sample: 'pnpm --filter @lgtm/web test', schema: 'matches' },
      { field: 'request.folder', on: 'Request', sample: '~/studio-test/lgtm-studio/.worktrees/…', schema: 'matches' },
      { field: 'agent.role', on: 'Requests, Request', sample: 'Builder 2', schema: 'differs', note: 'The schema has no number. The mock adds one to tell builders apart.' },
      { field: 'request.rule', on: 'Request', sample: 'always', schema: 'new', note: 'Needs the Standing permission rules project.' },
      { field: 'alerts.stalledAgent', on: 'Notification settings', sample: 'on', schema: 'new', note: 'Phone alerts are not stored yet.' },
      { field: 'alerts.quietHours', on: 'Notification settings', sample: '22:00 to 07:00', schema: 'new', note: 'Phone alerts are not stored yet.' },
      { field: 'ntfy.lastAlert', on: 'Notification settings', sample: '6 min ago', schema: 'unavailable', note: 'No review was supplied for this field.' },
    ],
    components: COMPONENTS,
  };
  state.mocks.console = {
    approvedAt: at(3 * DAY + 2 * HOUR),
    screens: [
      { id: 'home', name: 'Home', kind: 'list', status: 'approved', rev: 4, updatedAt: at(3 * DAY + 3 * HOUR), note: 'Requests across every project, oldest first, with the wait on every row.', comments: [{ from: 'owner', ts: at(3 * DAY + 5 * HOUR), text: 'Put the wait on every row. I want to see the oldest request first.' }, { from: 'console-lead', ts: at(3 * DAY + 3 * HOUR), text: 'Done in revision 4. Every row shows its wait, and the oldest is first.' }] },
      { id: 'board', name: 'Project board', kind: 'board', status: 'approved', rev: 3, updatedAt: at(3 * DAY + 4 * HOUR), note: 'Sprints in four columns, with the lead beside them.', comments: [] },
      { id: 'thread', name: 'Agent thread', kind: 'chat', status: 'approved', rev: 2, updatedAt: at(3 * DAY + 6 * HOUR), note: 'One thread for each agent, with requests in line.', comments: [] },
      { id: 'request', name: 'Request', kind: 'request', status: 'approved', rev: 2, updatedAt: at(3 * DAY + 6 * HOUR), note: 'One block for questions, approvals, merges and errored starts.', comments: [] },
    ],
    changes: [
      { id: 'c1', screen: 'home', from: 3, to: 4, ts: at(3 * DAY + 3 * HOUR), by: 'console-lead', seen: true, compare: true, text: 'Request rows show their wait, and filters sit above the list.' },
      { id: 'c2', screen: 'board', from: 2, to: 3, ts: at(3 * DAY + 4 * HOUR), by: 'console-lead', seen: true, text: 'The lead chat moved into a panel on the right. The Board row left the tree.' },
    ],
    data: [
      { field: 'request.title', on: 'Home, Request', sample: t('mocks.seed_mocks.data.sample'), schema: 'matches' },
      { field: 'request.createdAt', on: 'Home, Request', sample: '6 min ago', schema: 'matches' },
      { field: 'sprint.column', on: t('mocks.seed_mocks.data.on'), sample: t('mocks.seed_mocks.data.sample_2'), schema: 'matches' },
      { field: 'sprint.progress', on: 'Project board', sample: '2 of 4', schema: 'differs', note: 'The engine counts tasks. The mock shows a share.' },
      { field: 'agent.contextUse', on: 'Agent thread', sample: '34%', schema: 'unavailable', note: 'Some harnesses do not report it.' },
    ],
    components: COMPONENTS.slice(0, 5).map((c) => ({ ...c, on: ['Home', 'Request'] })),
  };
  // The main checkout of a repository holds every screen that is drawn in it. A project holds
  // only the screens it draws or changes.
  const merged = at(3 * DAY + 2 * HOUR);
  state.mocks[MAIN + 'lgtm'] = { approvedAt: merged, changes: [], data: [], components: [], screens: [
    { id: 'home', name: 'Home', kind: 'list', status: 'approved', rev: 4, updatedAt: merged, note: 'Requests across every project, oldest first, with the wait on every row.', comments: [] },
    { id: 'board', name: 'Project board', kind: 'board', status: 'approved', rev: 3, updatedAt: merged, note: 'Sprints in four columns, with the lead beside them.', comments: [] },
    { id: 'thread', name: 'Agent thread', kind: 'chat', status: 'approved', rev: 2, updatedAt: merged, note: 'One thread for each agent, with requests in line.', comments: [] },
    { id: 'request', name: 'Request', kind: 'request', status: 'approved', rev: 1, updatedAt: at(9 * DAY), note: 'One block for questions, approvals, merges and errored starts.', comments: [] },
    { id: 'messages', name: 'Message board', kind: 'chat', status: 'approved', rev: 2, updatedAt: at(11 * DAY), note: 'One channel for each team, and one for the whole project.', comments: [] },
    { id: 'settings', name: 'Service settings', kind: 'settings', status: 'approved', rev: 1, updatedAt: at(14 * DAY), note: 'Appearance, defaults and remote access.', comments: [] },
  ] };
  state.design = {
    lgtm: { file: 'design/lgtm.fig', size: '4.8 megabytes', pages: 6, frames: 41, changedAt: at(52 * MIN), changedBy: D, commit: '4f9ae0a' },
  };
}

// ---- actions -------------------------------------------------------------------------
const designerOf = (s: State, p: Project) => s.agents.find((a) => a.project === p.id && a.role === 'designer') || leadOf(s, p);
function comment(s: State, p: Project, sc: MockScreen, text: string): void {
  if (live.on) { refuse(); return; }
  const d = designerOf(s, p);
  update(() => { sc.comments.push({ from: 'owner', ts: Date.now(), text }); sc.replying = true; });
  act.sampleLater(() => update(() => {
    sc.replying = false; if (ensure(s, p).approvedAt) { sc.comments.push({ from: d.id, ts: Date.now(), text: t('mocks.comment.the_design_is_approved_so_i') }); return; }
    const from = sc.rev; sc.rev += 1; sc.status = 'changed'; sc.updatedAt = Date.now(); sc.note = t('mocks.comment.changed_after_your_comment');
    sc.comments.push({ from: d.id, ts: Date.now(), text: t('mocks.comment.done_in_revision_rev_open_changes', { rev: sc.rev, from }) });
    ensure(s, p).changes.unshift({ id: uid('c'), screen: sc.id, from, to: sc.rev, ts: Date.now(), by: d.id, seen: false, text: t('mocks.comment.changed_after_your_comment_text', { text }) });
  }), 1800);
}
function approveAll(s: State, p: Project): void {
  if (live.on) return mocks.approveMocks(p);
  const m = ensure(s, p);
  act.confirm({ title: t('mocks.approve_all.approve_the_design'), danger: false, action: t('mocks.approve_all.approve_design'),
    body: t('mocks.approve_all.count_screens_become_the_reference_for', { count: m.screens.length, name: p.name }),
    onConfirm: () => { update((st) => {
      m.approvedAt = Date.now(); for (const sc of m.screens) sc.status = 'approved'; for (const c of m.changes) c.seen = true;
      const pr = projectOf(st, p.id); pr.stage = 'Plan'; pr.phase = 'design';
      for (const a of st.agents) if (a.project === p.id && a.team && byId(st.teams, a.team)?.stage === 'Design') { a.state = 'idle'; a.activity = ''; a.workState = 'done'; }
      const tid = p.id + '-plan';
      if (!byId(st.teams, tid)) {
        st.teams.push({ id: tid, project: p.id, stage: 'Plan', area: null, branch: pr.branch + '/plan', needToKnow: false });
        const mk = (id: Id, role: string, name: string, activity: string) => ({ id, project: p.id, team: tid, role, name, harness: 'claude', subscription: 'sub-max', model: role === 'team-lead' ? 'Opus 5.5' : 'Sonnet 5.5', effort: 'High', permission: 'Edit files without asking', state: 'working', activity, task: null, context: 4, turns: 1, tokens: 0.1, workState: 'working', stalled: false, startedAt: Date.now() });
        st.agents.push(mk(tid + '-lead', 'team-lead', 'Planning lead', 'Reading the approved design'), mk(tid + '-p1', 'planner', 'Planner 1', 'Listing the fields each screen uses'));
        st.channels.push({ id: 'ch-' + tid, project: p.id, kind: 'team', team: tid, name: 'planning', members: [tid + '-lead', tid + '-p1'] });
        st.expanded['team:' + tid] = true;
      }
      const lead = leadOf(st, pr); lead.state = 'working'; lead.activity = t('mocks.approve_all.splitting_the_work_into_sprints');
      threadOf(st, lead.id).push({ id: uid('m'), type: 'note', ts: Date.now(), text: t('mocks.approve_all.owner_approved') }, { id: uid('m'), type: 'agent', ts: Date.now() + 1, text: t('mocks.approve.design_note', { count: m.screens.length }) });
    }); act.toast(t('mocks.approve_all.design_approved_the_project_moved_to')); go(`/p/${p.id}/design`); } });
}
registerDialog('mock-changes', ({ d, s }) => {
  const p = projectOf(s, d.project); const m = ensure(s, p); const des = designerOf(s, p);
  const [text, setText] = useState(''); const [sid, setSid] = useState(d.screen || '');
  const send = () => { if (!text.trim()) return; const sc = byId(m.screens, sid); if (live.on) return mocks.requestChanges(p, sc, text, des); act.closeDialog();
    if (sc) comment(s, p, sc, text.trim());
    act.sendMessage(des.id, sc ? t('live.mocks.request_changes.change_the_name_screen_text', { name: sc.name, text: text.trim() }) : t('live.mocks.request_changes.change_the_mocks_text', { text: text.trim() }));
    act.toast(t('mocks.change_dialog.sent', { name: des.name })); };
  return <Dialog title={t('mocks.design_tab.request_changes')} onClose={act.closeDialog} onSubmit={send} foot={<>
      <span class="why">{t('mocks.change_dialog.destination', { name: des.name })}</span>
      <button type="button" class="btn" onClick={act.closeDialog}>{t('mocks.change_dialog.cancel')}</button>
      <button type="submit" class="btn primary" disabled={!text.trim() || live.on && mocks.busy('mock-changes:' + p.id)}>
        {live.on && mocks.busy('mock-changes:' + p.id) ? t('mocks.change_dialog.sending') : t('mocks.change_dialog.send')}
      </button>
    </>}>
    <div class="field">
      <label for="mc-screen">{t('mocks.change_dialog.screen')}</label>
      <select id="mc-screen" class="select" value={sid} onChange={(e) => setSid((e.target as HTMLSelectElement).value)}>
        <option value="">{t('mocks.change_dialog.all_screens')}</option>
        {m.screens.map((x) => <option key={x.id} value={x.id}>{x.name}</option>)}
      </select>
    </div>
    <div class="field">
      <label for="mc-text">{t('mocks.change_dialog.requested_change')}</label>
      <textarea id="mc-text" class="textarea" rows={4} autofocus placeholder={t('mocks.change_dialog.placeholder')} value={text} onInput={(e) => setText((e.target as HTMLTextAreaElement).value)} />
    </div>
  </Dialog>;
});

// ---- views ---------------------------------------------------------------------------
function Status({ sc }: { sc: MockScreen }) { const [tone, word] = STATUS[sc.status]!; return <span class={cx('badge', tone)}>{sc.status === 'approved' && <Icon name="check" size={11} />}{word}</span>; }
const since = (ts: Ms, now: Ms): string => (ago(ts, now) === 'now' ? t('mocks.since.just_now') : t('mocks.since.ago', { age: ago(ts, now) }));

interface MocksViewProps { s: State; p: Project; m: Mocks; server?: MockupPlace; frameVersion?: number }
// The projects of a repository that are changing a screen of its main checkout.
const changing = (s: State, p: Project, id: Id): Project[] => s.projects.filter((x) => x.repo === p.repo && !x.archived && s.mocks?.[x.id]?.screens.some((sc: MockScreen) => sc.id === id && sc.status !== 'approved'));
function projectsChanging(s: State, p: Project, id: Id, uses?: Mocks['uses']): Project[] {
  if (!uses) return changing(s, p, id);
  const projects = new Set(uses.get(id));
  return s.projects.filter((x) => x.repo === p.repo && projects.has(x.id));
}
function ChangingIn({ projects, id }: { projects: Project[]; id: Id }) {
  return <>{projects.map((x, n) => <Fragment key={x.id}>{n > 0 && ', '}<a class="link" href={href(`/p/${x.id}/design/screen/${id}`)} onClick={(e) => e.stopPropagation()}>{x.name}</a></Fragment>)}</>;
}
function Screens({ s, p, m, server, frameVersion }: MocksViewProps) {
  const now = useNow(); const main = isMain(p);
  const [thumbnail, setThumbnail] = useState<Id | null>(null);
  return <div class="table-wrap">
    <table class="table mk-screens">
      <thead>
        <tr>
          <th class="mk-th-thumb" />
          <th>{t('mocks.screens.screen')}</th>
          <th>{main ? t('mocks.screens.changing_in') : t('mocks.screens.status')}</th>
          <th class="num">{t('mocks.screens.revision')}</th>
          {!main && <th class="num">{t('mocks.screens.comments')}</th>}
          <th class="num">{t('mocks.screens.updated')}</th>
        </tr>
      </thead>
      <tbody>
        {m.screens.length === 0 && <tr><td /><td colspan={main ? 4 : 5} class="muted" data-empty>{t('mocks.screens.no_screens')}</td></tr>}
        {m.screens.map((sc) => <tr key={sc.id} class={cx('click', sc.status === 'changed' && 's-warn')} onClick={() => go(`${placePath(p)}/design/screen/${sc.id}`)}>
      <td class="mk-td-thumb">
        {server ? thumbnail === sc.id
          ? <div class="mk-mini"><ScaledFrame viewport={sc.kind} fit="both" max={.12} show>
            <ServerDesignFrame key={`${m.revisionId}:${frameVersion}`} place={server} page={{ screenId: sc.id }} title={t('mocks.screen_view.name_preview', { name: sc.name })} />
          </ScaledFrame></div>
          : <button type="button" class="icon-btn sm" aria-label={t('mocks.screen_view.name_preview', { name: sc.name })} onClick={(e) => {
            e.stopPropagation(); setThumbnail(sc.id);
          }}><Icon name={sc.kind === 'phone' ? 'smartphone' : 'monitor'} size={14} /></button>
          : <span class="mk-mini">{!live.on && <Frame kind={sc.kind} fit="both" max={.12} />}</span>}
      </td>
      <td class="wrap mk-note">
        <a href={href(`${placePath(p)}/design/screen/${sc.id}`)} style="font-weight:var(--weight-medium)">{sc.name}</a>
        {sc.note && <small class="mk-small">{sc.note}</small>}
      </td>
      <td>{main ? <ChangingIn projects={projectsChanging(s, p, sc.id, m.uses)} id={sc.id} /> : (server || sc.status !== 'approved') && <Status sc={sc} />}</td>
      <td class="num">{sc.rev}</td>
      {!main && <td class="num muted">{sc.comments.length || ''}</td>}
      <td class="num muted">{sc.updatedAt ? since(sc.updatedAt, now) : ''}</td>
    </tr>)}
      </tbody>
    </table>
  </div>;
}

interface PreviewStage { c: CanvasState | null; listeners: Set<() => void> }

function ScreenView({ s, p, m, id, server, frameVersion }: MocksViewProps & { id: Id | undefined }) {
  const now = useNow(); const sc = byId(m.screens, id); const [pickedViewport, setVp] = useState('');
  const [text, setText] = useState(''); const [pickedState, setState] = useState(''); const des = designerOf(s, p); const main = isMain(p);
  const feedback = useMockAction(); const approval = useMockAction();
  const stage = useRef<PreviewStage>({ c: null, listeners: new Set() }).current;
  if (!sc) return <div class="page">
    <Empty title={t('mocks.screen_view.this_screen_does_not_exist')}><a class="link" href={href(`${placePath(p)}/design`)}>{t('mocks.screen_view.screens')}</a></Empty>
  </div>;
  const vp = pickedViewport || (server ? sc.kind : 'phone');
  const state = sc.states?.includes(pickedState) ? pickedState : '';
  const i = m.screens.indexOf(sc); const prev = m.screens[i - 1], next = m.screens[i + 1];
  const send = async (e: Event) => {
    e.preventDefault();
    if (server) {
      if (feedbackFits(text) && await feedback.run(() => sendFeedback(p.id, sc.id, text.trim()))) setText('');
    } else if (text.trim()) { comment(s, p, sc, text.trim()); setText(''); }
  };
  const approve = async () => {
    if (server) {
      await approval.run(() => approveScreen(p.id, sc.id, sc.rev));
    } else if (live.on) refuse();
    else {
      update(() => { sc.status = 'approved'; for (const c of m.changes) if (c.screen === sc.id) c.seen = true; });
      act.toast(t('mocks.screen_view.approved', { screen: sc.name }));
    }
  };
  const related = m.components.filter((c) => c.screenIds?.includes(sc.id));
  const frameTitle = t('mocks.screen_view.name_preview', { name: sc.name });
  const projects = main ? projectsChanging(s, p, sc.id, m.uses) : [];
  return <div class="mk-detail">
    <div class="mk-stagecol">
      <div class="mk-stagebar" style={server ? { flexWrap: 'wrap' } : undefined}>
        <Back path={`${placePath(p)}/design`} or={<a class="icon-btn" aria-label={t('mocks.screen_view.screens')} href={href(`${placePath(p)}/design`)}><Icon name="arrow-left" size={15} /></a>} />
        <b class="mk-name">{sc.name}</b>
        {!main && <Status sc={sc} />}
        <span class="muted">{t('mocks.screen_view.revision_rev', { rev: sc.rev })}</span>
        <span class="grow" />
        {server && !!sc.states?.length && <select class="select" aria-label={t('mocks.server.state')} value={state} onChange={(e) => setState(e.currentTarget.value)}>
          <option value="">{t('mocks.server.default_state')}</option>
          {sc.states.map((name) => <option value={name} key={name}>{name}</option>)}
        </select>}
        <div class="seg">
          {[['phone', 'smartphone', t('mocks.viewports.phone')], ['desktop', 'monitor', t('mocks.viewports.desktop')]].map(([v, ic, l]: string[]) => <button type="button" key={v} aria-pressed={vp === v} aria-label={l} data-tip={l} onClick={() => setVp(v!)}>
          <Icon name={ic!} size={13} />
        </button>)}
        </div>
        {!live.on && <StageZoom stage={stage} />}
        <a class="icon-btn" aria-label={t('mocks.screen_view.previous_screen')} aria-disabled={!prev} href={prev ? href(`${placePath(p)}/design/screen/${prev.id}`) : undefined}>
          <Icon name="chevron-left" size={16} />
        </a>
        <a class="icon-btn" aria-label={t('mocks.screen_view.next_screen')} aria-disabled={!next} href={next ? href(`${placePath(p)}/design/screen/${next.id}`) : undefined}>
          <Icon name="chevron-right" size={16} />
        </a>
      </div>
      {server ? <Stage key={vp} stage={stage} kind={sc.kind} vp={vp}>
        <ServerDesignFrame key={JSON.stringify([sc.id, m.revisionId, state, frameVersion])} place={server} page={{ screenId: sc.id, ...(state ? { state } : {}) }} title={frameTitle} interactive width={VIEWPORTS[vp]![0]} height={VIEWPORTS[vp]![1]} />
      </Stage> : live.on ? <mocks.Display key={sc.id + sc.rev} selection={sc.selection} viewport={vp} title={frameTitle} /> : <Stage key={vp + sc.id + sc.rev} stage={stage} kind={sc.kind} vp={vp} />}
    </div>
    {/* A screen of the main checkout is changed in a project, so it has no approval and no comments here. */}
    {main ? <aside class="mk-aside">
      <section>
        <p class="note">{sc.note}</p>
        {projects.length > 0 && <dl class="kv"><dt>{t('mocks.screen_view.changing_in')}</dt><dd><ChangingIn projects={projects} id={sc.id} /></dd></dl>}
      </section>
    </aside> : <aside class="mk-aside">
      <section>
        <p class="note">{sc.note}</p>
        <div class="row" style="flex-wrap:wrap">
          {sc.status !== 'approved' && <button type="button" class="btn primary" disabled={approval.busy} onClick={approve}>
            <Icon name="check" size={14} />
            {t('mocks.screen_view.approve')}
          </button>}
          {server ? <button type="button" class="btn ghost" onClick={() => showDesignEditor(server, t('mocks.screen_view.mock_design_editor'))}>
            <Icon name="pencil-ruler" size={14} />
            {t('mocks.screen_view.edit_design')}
          </button> : live.on ? <mocks.Display key={m.designRevision} title={t('mocks.screen_view.mock_design_editor')} action="Edit design" disabled={!m.designRevision} selection={m.designRevision ? { _tag: 'editor', repoId: p.repo, projectId: p.id, revisionId: m.designRevision } : null} /> : <button type="button" class="btn ghost" onClick={() => act.toast(t('mocks.screen_view.opening_name_in_openpencil', { name: sc.name }))}>
            <Icon name="pencil-ruler" size={14} />
            {t('mocks.screen_view.edit_design')}
          </button>}
        </div>
        {approval.error && <p class="warn-text" role="alert">{approval.error}</p>}
      </section>
      {server && !!related.length && <section class="mk-related">
        <h3>{t('mocks.server.components')}</h3>
        {related.map((c) => <div key={c.demo || c.name}>
          <a class="link" href={href(`${placePath(p)}/design/components${c.demo ? '?demo=' + encodeURIComponent(c.demo) : ''}`)}>{c.name}</a>
          {c.source && <SourceLink project={p.id} source={c.source} />}
        </div>)}
      </section>}
      <section class="mk-comments">
        <h3>{t('mocks.screen_view.comments')}</h3>
        {sc.comments.length === 0 && !sc.replying && <p class="muted" data-empty>{t('mocks.screen_view.no_comments')}</p>}
        <ol>
          <CommentItems s={s} comments={sc.comments} now={now} server={server} sc={sc} fallback={des} />
          {sc.replying && <li><Avatar agent={des} s={s} size="sm" status={false} /><div><span class="typing"><i /><i /><i /></span></div></li>}
        </ol>
        <form class="mk-say" onSubmit={send}>
          <input class="input" placeholder={t('mocks.screen_view.request_a_change_from_the_name', { name: des?.name.toLowerCase() ?? t('mocks.server.designer') })} aria-label={t('mocks.screen_view.comment')} value={text} disabled={feedback.busy} onInput={(e) => setText((e.target as HTMLInputElement).value)} />
          <button type="submit" class="btn" disabled={feedback.busy || (server ? !feedbackFits(text) : !text.trim())}>{t('mocks.screen_view.send')}</button>
        </form>
        {feedback.error && <p class="warn-text" role="alert">{feedback.error}</p>}
        {server && text.trim() && !feedbackFits(text) && <p class="warn-text" role="alert">{t('mocks.server.feedback_too_long')}</p>}
      </section>
    </aside>}
  </div>;
}
// The large preview uses the Design page's canvas: the screen at its real size, with zoom and Fit.
// A reply sits under the comment it answers. A reply that names a revision opens it beside the one before.
function CommentItems({ s, comments, now, server, sc, fallback }: {
  s: State; comments: MockComment[]; now: Ms; server?: MockupPlace; sc?: MockScreen; fallback?: ReturnType<typeof designerOf>;
}) {
  const [open, setOpen] = useState('');
  return <>{comments.map((c, n) => {
    const owner = c.from === 'owner'; const a = owner ? null : agentOf(s, c.from) ?? fallback; const key = c.id || String(n);
    const compare = !!server && !!sc && !!c.rev && c.rev > 1; const shown = compare && open === key;
    return <li key={key} class={cx(c.replyTo && 'mk-reply')}>
      {owner ? <OwnerAvatar s={s} size="sm" /> : <Avatar agent={a} s={s} size="sm" status={false} />}
      <div>
        <p class="who"><b>{owner ? t('mocks.screen_view.you') : a?.name ?? t('mocks.changes.designer')}</b>{!!c.ts && <time>{since(c.ts, now)}</time>}</p>
        <p>{c.text}</p>
        {!!c.rev && <p class="row muted" style={{ flexWrap: 'wrap' }}>
          <span>{t('mocks.screen_view.revision_rev', { rev: c.rev })}</span>
          {compare && <button type="button" class="btn sm ghost" aria-expanded={shown} onClick={() => setOpen(shown ? '' : key)}>
            {shown ? t('mocks.changes.hide') : t('mocks.changes.compare')}
          </button>}
        </p>}
        {shown && <div class="mk-pair">
          {[c.rev! - 1, c.rev!].map((rev) => <figure key={rev}>
            <figcaption>{t('mocks.screen_view.revision_rev', { rev })}</figcaption>
            <div class="mk-thumb"><ComparisonFrame place={server!} screenId={sc!.id} sc={sc} rev={rev} /></div>
          </figure>)}
        </div>}
      </div>
    </li>;
  })}</>;
}

function StageZoom({ stage }: { stage: PreviewStage }) {
  const [, force] = useState(0);
  useLayoutEffect(() => { const f = () => force((n) => n + 1); stage.listeners.add(f); return () => { stage.listeners.delete(f); }; }, []);
  return stage.c ? <ZoomControls c={stage.c} /> : null;
}
function Stage({ stage, kind, vp, children }: { stage: PreviewStage; kind: string; vp: string; children?: ComponentChildren }) {
  const c = useCanvas({ initial: 'fit' }); stage.c = c;
  useLayoutEffect(() => { for (const f of stage.listeners) f(); });
  const [w, h] = VIEWPORTS[vp]!; const UI = DRAW[kind] || ListUI;
  return <Canvas c={c}>
    <div class={cx('mk-frame flat', vp)} style={{ width: w + 'px', height: h + 'px' }} aria-hidden={children ? undefined : 'true'} inert={!children}>{children || <UI />}</div>
  </Canvas>;
}

function Changes({ s, p, m, server, frameVersion }: MocksViewProps) {
  const now = useNow(); const [open, setOpen] = useQuery('change');
  return <div class="table-wrap">
    <table class="table mk-changes">
      <thead><tr><th>{t('mocks.changes.screen')}</th><th>{t('mocks.changes.revision')}</th><th>{t('mocks.changes.change')}</th><th>{t('mocks.changes.by')}</th><th class="num">{t('mocks.changes.date')}</th></tr></thead>
      <tbody>
        {m.changes.length === 0 && <tr><td colspan={5} class="muted" data-empty>{t('mocks.changes.no_changes')}</td></tr>}
        {m.changes.map((c) => { const sc = byId(m.screens, c.screen); const by = agentOf(s, c.by); if (!sc && !live.on && !server) return null; const ex = open === c.id;
      return <Fragment key={c.id}>
        <tr class={cx(c.compare && 'click', !live.on && !c.seen && 's-warn')} onClick={() => c.compare && setOpen(ex ? null : c.id)}>
          <td class="state-cell">
            <a class="link" href={href(sc ? `${placePath(p)}/design/screen/${sc.id}` : `/p/${p.id}/design`)} onClick={(e) => e.stopPropagation()}>
              {sc ? sc.name : c.name || c.screen}
            </a>
            {!live.on && !c.seen && <> <span class="badge warn">{t('mocks.changes.new')}</span></>}
          </td>
          <td class="mono muted">{live.on ? c.to : c.from ? t('mocks.changes.rename', { from: c.from, to: c.to }) : '1'}</td>
          <td class="wrap">{c.text}{c.compare && (server
            ? <button type="button" class="btn sm ghost" aria-expanded={ex} onClick={(e) => { e.stopPropagation(); setOpen(ex ? null : c.id); }}>
              {ex ? t('mocks.changes.hide') : t('mocks.changes.compare')}
            </button> : <> <span class="link mk-cmp">{ex ? t('mocks.changes.hide') : t('mocks.changes.compare')}</span></>)}</td>
          <td class="muted">{by ? by.name : live.on ? (c.by === 'owner' ? t('mocks.changes.owner') : c.by) : t('mocks.changes.designer')}</td>
          <td class="num muted">{c.ts ? since(c.ts, now) : ''}</td>
        </tr>
        {ex && <tr class="mk-cmprow">
          <td colspan={5}>
            <div class="mk-pair">
              <figure>
                <figcaption>{t('mocks.changes.revision_from', { from: c.from })}</figcaption>
                <div class="mk-thumb">{server ? <ComparisonFrame key={frameVersion} place={server} screenId={c.screen} sc={sc} rev={c.from} />
                  : <Frame kind={sc!.kind} before={true} max={.42} />}</div>
              </figure>
              <figure>
                <figcaption>{t('mocks.changes.revision_to', { to: c.to })}</figcaption>
                <div class="mk-thumb">{server ? <ComparisonFrame key={frameVersion} place={server} screenId={c.screen} sc={sc} rev={c.to} />
                  : <Frame kind={sc!.kind} max={.42} />}</div>
              </figure>
            </div>
          </td>
        </tr>}
      </Fragment>; })}
      </tbody>
    </table>
  </div>;
}

function ComparisonFrame({ place, screenId, sc, rev }: { place: MockupPlace; screenId: Id; sc?: MockScreen; rev: number }) {
  return <ScaledFrame viewport={sc?.kind ?? 'phone'} max={.42} show>
    <ServerDesignFrame place={place} page={{ screenId, rev }} title={t('mocks.server.revision_preview', { name: sc?.name ?? screenId, rev })} />
  </ScaledFrame>;
}

const SCHEMA: Record<string, [string, string]> = { matches: ['success', t('mocks.schema.matches')], differs: ['warn', t('mocks.schema.differs')], new: ['info', t('mocks.schema.new')], unavailable: ['', t('mocks.schema.unavailable')] };
function Data({ m }: { m: Mocks }) {
  const [filter, setFilter] = useQuery('filter'); const f = filter && Object.hasOwn(SCHEMA, filter) ? filter : 'all'; const rows = m.data.filter((d) => f === 'all' || d.schema === f);
  return <>
    <div class="wf-bar">
      <div class="seg">
        {['all', 'new', 'differs', 'matches', 'unavailable'].map((k) => <button type="button" key={k} aria-pressed={f === k} onClick={() => setFilter(k === 'all' ? null : k)}>
    {k === 'all' ? t('mocks.data.all') : SCHEMA[k]![1]}
    <span class="faint num">{k === 'all' ? m.data.length : m.data.filter((d) => d.schema === k).length}</span>
  </button>)}
      </div>
    </div>
    <div class="table-wrap">
      <table class="table">
        <thead><tr><th>{t('mocks.data.field')}</th><th>{t('mocks.data.schema')}</th><th>{t('mocks.data.sample_value')}</th><th>{t('mocks.data.shown_on')}</th><th>{t('mocks.data.note')}</th></tr></thead>
        <tbody>
          {rows.length === 0 && <tr><td colspan={5} class="muted" data-empty>{t('mocks.data.no_fields')}</td></tr>}
          {rows.map((d) => <tr key={d.field} class={cx(d.schema === 'differs' && 's-warn')}>
        <td class="state-cell mono">{d.field}</td>
        <td><span class={cx('badge', SCHEMA[d.schema]![0])}>{SCHEMA[d.schema]![1]}</span></td>
        <td class="mono muted truncate" style="max-width:220px">{d.sample}</td>
        <td class="muted">{d.on}</td>
        <td class="wrap muted mk-note">{d.note || ''}</td>
      </tr>)}
        </tbody>
      </table>
    </div>
  </>;
}
function Demo({ kind }: { kind: string }) {
  if (kind === 'button') return <span class="row"><span class="btn sm primary">{t('mocks.demo.allow')}</span><span class="btn sm">{t('mocks.demo.deny')}</span></span>;
  if (kind === 'switch') return <span class="row"><span class="switch" aria-checked="true" /><span class="switch" aria-checked="false" /></span>;
  if (kind === 'avatar') return <span class="row" style="gap:4px">
    <span class="avatar sm lead"><Icon name="crown" size={12} /></span>
    <span class="avatar sm"><Icon name="flag" size={12} /></span>
    <span class="avatar sm"><Icon name="hammer" size={12} /></span>
  </span>;
  if (kind === 'badge') return <span class="row" style="gap:4px"><span class="badge warn">{t('mocks.demo.waiting')}</span><span class="badge success">{t('mocks.demo.connected')}</span></span>;
  if (kind === 'chips') return <span class="mu-chips demo"><span class="on">{t('mocks.demo.all_5')}</span><span>{t('mocks.demo.questions_2')}</span></span>;
  if (kind === 'tabs') return <span class="row muted" style="gap:10px">
    <Icon name="bell" size={15} />
    <Icon name="kanban" size={15} />
    <Icon name="settings" size={15} />
  </span>;
  return <span class="mk-reqdemo"><b>{t('mocks.demo.approval')}</b><i /><i /></span>;
}
function SourceLink({ project, source }: { project: string; source: string }) {
  return <a class="mk-source link mono" href={href(`/p/${project}/files?f=${encodeURIComponent(source)}`)}>{source}</a>;
}

function Components({ m, server, frameVersion }: Pick<MocksViewProps, 'm' | 'server' | 'frameVersion'>) {
  const [preview, setPreview] = useQuery('demo');
  return <div class="table-wrap">
    <table class="table mk-comps">
      <thead><tr><th>{t('mocks.components.component')}</th><th>{t('mocks.components.source')}</th><th>{t('mocks.components.preview')}</th><th class="num">{t('mocks.components.uses')}</th><th>{t('mocks.components.screens')}</th></tr></thead>
      <tbody>
        {m.components.length === 0 && <tr><td colspan={5} class="muted" data-empty>{t('mocks.components.no_components')}</td></tr>}
        {m.components.map((c) => <tr key={c.demo || c.name} class={cx(!c.real && 's-warn')}>
        <td class="state-cell wrap">
          <b style="font-weight:var(--weight-medium)">{c.name}</b>
          {c.note && <small class="mk-small">{c.note}</small>}
        </td>
        <td><span class={cx('badge', c.real ? 'success' : 'warn')}>{c.real ? t('mocks.components.real') : t('mocks.components.draft')}</span>
          {server?.projectId && c.source && <SourceLink project={server.projectId} source={c.source} />}</td>
        <td>{server ? c.demo && <>
          <button type="button" class="btn sm ghost" aria-label={t('mocks.screen_view.name_preview', { name: c.name })} aria-expanded={preview === c.demo} onClick={() => setPreview(preview === c.demo ? null : c.demo)}>
            {preview === c.demo ? t('mocks.changes.hide') : t('mocks.components.preview')}
          </button>
          {preview === c.demo && <ServerDesignFrame key={JSON.stringify([m.revisionId, c.demo, frameVersion])} place={server} page={{ componentId: c.demo }} title={t('mocks.screen_view.name_preview', { name: c.name })} width="min(100%, 420px)" height={180} interactive />}
        </> : !live.on && <Demo kind={c.demo} />}</td>
        <td class="num">{c.uses}</td>
        <td class="muted">{server?.projectId && c.screenIds ? c.screenIds.map((id) => <div key={id}>
          <a class="link" href={href(`/p/${server.projectId}/design/screen/${id}`)}>{m.screens.find((sc) => sc.id === id)?.name ?? id}</a>
        </div>) : c.on.join(', ')}</td>
      </tr>)}
      </tbody>
    </table>
  </div>;
}

/** The drawn screens of a repository's main checkout: all of them, or the one that is open. */
export const mocksOf = (s: State, p: Project): Mocks => ensure(s, p);
export function RepoScreens({ s, project: p, open }: { s: State; project: Project; open?: Id | null }) {
  const m = ensure(s, p);
  return open ? <ScreenView key={open} s={s} p={p} m={m} id={open} /> : <div class="wf-body"><Screens s={s} p={p} m={m} /></div>;
}
// ---- the Design view on a server ----------------------------------------------------------
const statusFromServer: Partial<Record<MockStatus, MockScreen['status']>> = {
  [MockStatus.DRAFT]: 'draft', [MockStatus.CHANGED]: 'changed', [MockStatus.APPROVED]: 'approved',
};
const matchFromServer: Partial<Record<FieldMatch, MockField['schema']>> = {
  [FieldMatch.MATCHES]: 'matches', [FieldMatch.DIFFERS]: 'differs', [FieldMatch.NEW]: 'new', [FieldMatch.UNCHECKED]: 'unavailable',
};
// The owner's comments in the order written, each followed by the replies under it.
function threaded(list: RecordedComment[]): MockComment[] {
  const one = (c: RecordedComment): MockComment => ({
    from: c.agentId || 'owner', ts: c.at ? timestampMs(c.at) : 0, text: c.text, id: c.id,
    ...(c.replyTo ? { replyTo: c.replyTo } : {}), ...(c.rev !== undefined ? { rev: c.rev } : {}),
  });
  return list.filter((c) => !c.replyTo).flatMap((root) => [one(root), ...list.filter((c) => !!root.id && c.replyTo === root.id).map(one)]);
}
function recordedMocks(record: MockupState): Mocks {
  const names = new Map(record.screens.map((screen) => [screen.id, screen.name]));
  const screenNames = (ids: string[]) => ids.map((id) => names.get(id) || id);
  return {
    revisionId: String(record.revision), note: record.note, approvedAt: record.approvedAt ? timestampMs(record.approvedAt) : null,
    screens: record.screens.map((sc) => ({
      id: sc.id, name: sc.name, kind: sc.kind === ScreenKind.DESKTOP ? 'desktop' : 'phone', status: statusFromServer[sc.status] ?? 'draft',
      rev: sc.rev, states: sc.states, note: sc.note, updatedAt: sc.updatedAt ? timestampMs(sc.updatedAt) : 0,
      comments: threaded(sc.comments),
    })),
    comments: threaded(record.comments),
    changes: record.changes.map((change) => ({
      id: change.id, screen: change.screenId, from: change.fromRev, to: change.toRev, ts: change.at ? timestampMs(change.at) : 0,
      seen: change.seen, by: change.agentId, compare: change.fromRev > 0 && change.toRev > 0, text: '',
    })),
    components: record.components.map((c) => ({
      source: c.sourcePath, screenIds: c.screenIds, name: c.name, real: c.real, uses: c.screenIds.length, on: screenNames(c.screenIds), demo: c.hasDemo ? c.id : '', note: c.note,
    })),
    data: record.fields.map((f) => ({
      field: [f.entity, f.name].filter(Boolean).join('.'), schema: matchFromServer[f.match] ?? 'unavailable', sample: f.sample,
      on: screenNames(f.screenIds).join(', '), note: f.note,
    })),
    uses: new Map(record.uses.map((use) => [use.screenId, use.projectIds])),
  };
}

registerDialog('server-mock-feedback', ({ d }) => {
  const [text, setText] = useState('');
  const [screenId, setScreenId] = useState('');
  const feedback = useMockAction();
  const close = () => { if (!feedback.busy) act.closeDialog(); };
  const send = async () => {
    if (feedbackFits(text) && await feedback.run(() => sendFeedback(d.projectId, screenId || undefined, text.trim()))) act.closeDialog();
  };
  return <Dialog title={t('mocks.design_tab.request_changes')} onClose={close} onSubmit={send} foot={<>
    <button type="button" class="btn" disabled={feedback.busy} onClick={close}>{t('ui.confirm_dialog.cancel')}</button>
    <button type="submit" class="btn primary" disabled={feedback.busy || !feedbackFits(text)}>{t('mocks.screen_view.send')}</button>
  </>}>
    <div class="field">
      <label for="server-feedback-screen">{t('mocks.screens.screen')}</label>
      <select id="server-feedback-screen" class="select" disabled={feedback.busy} value={screenId} onChange={(e) => setScreenId(e.currentTarget.value)}>
        <option value="">{t('mocks.server.all_screens')}</option>
        {(d.screens as MockScreen[]).map((sc) => <option key={sc.id} value={sc.id}>{sc.name}</option>)}
      </select>
    </div>
    <div class="field">
      <label for="server-feedback-text">{t('mocks.server.requested_change')}</label>
      <textarea id="server-feedback-text" class="textarea" rows={4} autofocus disabled={feedback.busy} value={text} onInput={(e) => setText(e.currentTarget.value)} />
    </div>
    {feedback.error && <p class="warn-text" role="alert">{feedback.error}</p>}
    {text.trim() && !feedbackFits(text) && <p class="warn-text" role="alert">{t('mocks.server.feedback_too_long')}</p>}
  </Dialog>;
});

registerDialog('server-approve-design', ({ d }) => {
  const approval = useMockAction();
  const close = () => { if (!approval.busy) act.closeDialog(); };
  const approve = async () => {
    if (await approval.run(() => approveDesign(d.projectId, d.rev))) {
      act.closeDialog();
      act.toast(t('mocks.approve_all.owner_approved'));
    }
  };
  return <Dialog title={t('mocks.approve_all.approve_the_design')} onClose={close} onSubmit={approve} size="narrow" foot={<>
    <button type="button" class="btn" disabled={approval.busy} onClick={close}>{t('ui.confirm_dialog.cancel')}</button>
    <button type="submit" class="btn primary" disabled={approval.busy}>{approval.busy ? t('mocks.design_tab.approving') : t('mocks.design_tab.approve_design')}</button>
  </>}>
    <p>{d.name} · {t('mocks.screen_view.revision_rev', { rev: d.rev })}</p>
    {approval.error && <p class="warn-text" role="alert">{approval.error}</p>}
  </Dialog>;
});

function ServerMockPages({ s, p, m, server, view, revision, frameVersion, design }: MocksViewProps & { server: MockupPlace; view: string; revision: number; design: ReturnType<typeof useDesignFile> }) {
  const now = useNow();
  const seen = useMockAction();
  const unseen = m.changes.filter((c) => !c.seen);
  const main = isMain(p);
  const file = design.value;
  const showFlows = main && view === 'screens' && file?.exists && file.flows.length > 0;
  const approved = m.screens.filter((sc) => sc.status === 'approved').length;
  return <div class="wf-body" data-main>
    {!main && <div class="wf-status" style={{ flexWrap: 'wrap' }}>
      {m.approvedAt ? <><span class="badge success"><Icon name="check" size={11} />{t('mocks.design_tab.approved')}</span><span>{since(m.approvedAt, now)}</span></>
        : <span>{t('mocks.design_tab.open_of_count_screens_approved', { count: m.screens.length, open: <b class="num">{approved}</b> })}</span>}
      {unseen.length > 0 && <span class="warn-text">{t('mocks.design_tab.count_changes_not_seen', { count: unseen.length })}</span>}
      <span class="grow" />
      {view === 'changes' && unseen.length > 0 && <button type="button" class="btn sm ghost" disabled={seen.busy} onClick={() => seen.run(() => markSeen(p.id, unseen.map((c) => c.id)))}>
        <Icon name="check" size={13} />
        {t('mocks.design_tab.mark_seen')}
      </button>}
      <button type="button" class="btn sm" disabled={!revision} onClick={() => act.openDialog({ type: 'server-mock-feedback', projectId: p.id, screens: m.screens })}>
        <Icon name="message-square" size={13} />
        {t('mocks.design_tab.request_changes')}
      </button>
      {!m.approvedAt && <button type="button" class="btn sm primary" disabled={!revision} onClick={() => act.openDialog({
        type: 'server-approve-design', projectId: p.id, rev: revision, name: p.name,
      })}>
        <Icon name="check" size={13} />
        {t('mocks.design_tab.approve_design')}
      </button>}
    </div>}
    {seen.error && <p class="warn-text" role="alert">{seen.error}</p>}
    {m.note && view === 'screens' && <p class="note">{m.note}</p>}
    {view === 'changes' ? <Changes s={s} p={p} m={m} server={server} frameVersion={frameVersion} /> : view === 'components' ? <Components m={m} server={server} frameVersion={frameVersion} />
      : view === 'data' ? <Data m={m} /> : (!showFlows || m.screens.length > 0) && <Screens s={s} p={p} m={m} server={server} frameVersion={frameVersion} />}
    {showFlows && <RecordedRepositoryFlows key={p.repo} repositoryId={p.repo} file={file} frameVersion={design.frameVersion} />}
    {!main && view === 'screens' && !!m.comments?.length && <section class="mk-comments page">
      <h3>{t('mocks.screen_view.comments')}</h3>
      <ol><CommentItems s={s} comments={m.comments} now={now} fallback={leadOf(s, p)} /></ol>
    </section>}
  </div>;
}

// The row shows the pages advertised by the server. The bare Design address opens the first page.
// The pages that are whole tools, such as Browser and Architecture, come from the list in ./architecture/design-pages.
export function ServerDesignTab({ s, place, base, route, back = false }: { s: State; place: Project; base: string; route: Route; back?: boolean }) {
  const offered = mockupsOffered();
  const main = isMain(place);
  const tools = designPages(place);
  const part = designPage(route);
  const legacyFile = main && (part === 'palette' || part === 'components' && !!route.parts[4]);
  const view = legacyFile ? 'file' : part || (offered ? 'screens' : tools[0]?.id ?? 'architecture');
  const mockupView = (main ? ['screens', 'screen'] : ['screens', 'screen', 'changes', 'components', 'data']).includes(view);
  const watchDesignFile = offered && main && view === 'screens';
  const scope: MockupPlace = main ? { repositoryId: place.repo } : { projectId: place.id };
  const watched = useMockups(scope, offered && mockupView);
  const design = useDesignFile(place.repo, watchDesignFile);
  const pending = watched.pending || design.pending;
  const refresh = () => {
    watched.refresh();
    if (watchDesignFile) design.refresh();
  };
  const m = watched.value ? recordedMocks(watched.value) : blank();
  const tabs: [string, string, number?][] = [];
  const groups = new Map<string, string>();
  if (offered) {
    tabs.push(['screens', t('mocks.screen_view.screens'), m.screens.length]);
    if (!main) tabs.push(['changes', t('mocks.server.changes'), m.changes.filter((c) => !c.seen).length],
      ['components', t('mocks.server.components'), m.components.length], ['data', t('mocks.server.data'), m.data.length]);
    tabs.push(['file', t('repo.pages.design_file')]);
  }
  for (const tool of tools) {
    tabs.push([tool.id, tool.label()]);
    groups.set(tool.id, tool.group);
  }
  const row = useRef<HTMLElement>(null);
  useEffect(() => { row.current?.querySelector('[aria-current="page"]')?.scrollIntoView({ block: 'nearest', inline: 'nearest' }); }, [view]);
  const nav = <nav class="wf-nav mk-nav" aria-label={t('mocks.design_tab.design_views')} ref={row}>
    {back && <Back path={base} class="wf-back" />}
    {offered && mockupView && <RefreshDesignButton pending={pending} refresh={refresh} />}
    {tabs.flatMap(([id, label, n], i) => [
      i > 0 && groups.has(id) && groups.get(id) !== groups.get(tabs[i - 1]![0]) && <span key={id + '-sep'} class="mk-sep" aria-hidden="true" />,
      <a key={id} class="wf-tab" aria-current={(view === 'screen' ? 'screens' : view) === id ? 'page' : undefined} href={href(id === 'screens' ? base : `${base}/${id}`)}>
        {label}{!!n && <span class={cx('count', id === 'changes' && 'warn')}>{n}</span>}
      </a>,
    ])}
  </nav>;
  const tool = tools.find((item) => item.id === view);
  const page = tool ? tool.render({ s, place, route, base })
    : offered && view === 'file' ? <ServerRepoDesign key={place.repo} repositoryId={place.repo} base={`${base}/file`} catSlug={route.parts[legacyFile ? 3 : 4]} itemSlug={route.parts[legacyFile ? 4 : 5]} />
    : offered && mockupView ? <>
      {watched.error && <p class="page warn-text" role="alert">{watched.error}</p>}
      {pending && watched.value !== undefined && <p class="page muted" role="status">{t('mocks.server.refreshing')}</p>}
      {watched.value === undefined ? (!watched.error && <p class="page muted" role="status">{t('app.app.loading')}</p>)
        : view === 'screen' ? <ScreenView key={JSON.stringify([place.id, route.parts[4]])} s={s} p={place} m={m} id={route.parts[4]} server={scope} frameVersion={watched.frameVersion} />
        : <ServerMockPages key={place.id} s={s} p={place} m={m} view={view} server={scope} revision={watched.value?.revision ?? 0} frameVersion={watched.frameVersion} design={design} />}
      {main && view === 'screens' && design.error && <p class="page warn-text" role="alert">{design.error}</p>}
    </> : null;
  return <div class="wf mk-full">{!(tool?.hidesRowInFocus && s.ui.focus) && nav}{page ?? <NotConnected what="Design" />}</div>;
}

export function DesignTab({ s, project: p, route }: { s: State; project: Project; route: Route }) {
  const m = ensure(s, p); const now = useNow();
  useEffect(() => { if (live.on) void mocks.loadMocks(p.id); }, [p.id, s.boardRevision]);
  const view = designPage(route) || 'screens';
  const browsers = browserTabs();
  const unseen = live.on ? 0 : m.changes.filter((c) => !c.seen).length;
  // The first four pages are the drawn design. The design file is the whole file on a canvas. The
  // browser shows the product as it runs, and the architecture is the map of its code.
  const tabs: [string, string, number, string?][] = [['screens', 'Screens', m.screens.length], ['changes', 'Changes', unseen, 'warn'], ['components', 'Components', m.components.length], ['data', 'Data', m.data.length],
    ...(live.on ? [] : [['file', 'Design file', 0], ...browsers.map(([id, label]) => [id, label, 0]), ['architecture', t('mocks.repository_tabs.architecture'), 0]] as [string, string, number][])];
  const open = m.screens.filter((x) => x.status !== 'approved').length;
  const row = useRef<HTMLElement>(null);
  useEffect(() => { row.current?.querySelector('[aria-current="page"]')?.scrollIntoView({ block: 'nearest', inline: 'nearest' }); }, [view]);
  const nav = <nav class="wf-nav mk-nav" aria-label={t('mocks.design_tab.design_views')} ref={row}>
    <Back path={`/p/${p.id}/design`} class="wf-back" />
    {tabs.flatMap(([id, label, n, tone]) => [
      (id === browsers[0]?.[0] || id === 'architecture') && <span key={id + '-sep'} class="mk-sep" aria-hidden="true" />,
      <a key={id} class="wf-tab" aria-current={(view === 'screen' ? 'screens' : view) === id ? 'page' : undefined} href={href(`/p/${p.id}/design${id === 'screens' ? '' : '/' + id}`)}>
        {label}
        {n > 0 && <span class={cx('count', tone)}>{n}</span>}
      </a>,
    ])}
  </nav>;
  if (view === 'screen') return <div class="wf mk-full">{nav}<ScreenView key={route.parts[4]} s={s} p={p} m={m} id={route.parts[4]} /></div>;
  // Browser, Previews and Architecture are mounted from the one list of such pages, as the server's Design view does.
  const tool = !live.on && (view === 'architecture' || browsers.some(([id]) => id === view)) ? designTool(view) : undefined;
  if (tool) return <div class="wf mk-full">{!(tool.hidesRowInFocus && s.ui.focus) && nav}{tool.render({ s, place: p, route, base: `/p/${p.id}/design` })}</div>;
  if (!live.on && view === 'file') return <div class="wf mk-full">{nav}<RepoDesign s={s} repoId={p.repo} within={{ base: `/p/${p.id}/design/file`, cat: route.parts[4], item: route.parts[5] }} /></div>;
  const body = view === 'changes' ? <Changes s={s} p={p} m={m} /> : view === 'data' ? <Data m={m} /> : view === 'components' ? <Components m={m} /> : <Screens s={s} p={p} m={m} />;
  return <div class="wf" data-main aria-busy={live.on && mocks.busy('read-mocks:' + p.id)}>
    {nav}
    <div class="wf-body">
      <div class="wf-status">
        {m.approvedAt ? <><span class="badge success"><Icon name="check" size={11} />{t('mocks.design_tab.approved')}</span><span>{since(m.approvedAt, now)}</span></>
          : <span>{t('mocks.design_tab.open_of_count_screens_approved', { count: m.screens.length, open: <b class="num">{m.screens.length - open}</b> })}</span>}
        {unseen > 0 && <span class="warn-text">{t('mocks.design_tab.count_changes_not_seen', { count: unseen })}</span>}
        <span class="grow" />
        {live.on && <button type="button" class="icon-btn sm" aria-label={t('mocks.design_tab.refresh_the_design')} disabled={mocks.busy('read-mocks:' + p.id)} onClick={() => mocks.loadMocks(p.id)}>
          <Icon name="refresh-cw" size={13} />
        </button>}
        {view === 'changes' && unseen > 0 && <button type="button" class="btn sm ghost" onClick={() => update(() => { for (const c of m.changes) c.seen = true; })}>
          <Icon name="check" size={13} />
          {t('mocks.design_tab.mark_seen')}
        </button>}
        <button type="button" class="btn sm" disabled={!m.screens.length} onClick={() => act.openDialog({ type: 'mock-changes', project: p.id, screen: '' })}>
          <Icon name="message-square" size={13} />
          {t('mocks.design_tab.request_changes')}
        </button>
        {!m.approvedAt && <button type="button" class="btn sm primary" disabled={!m.screens.length || live.on && mocks.busy('approve-mocks:' + p.id)} onClick={() => approveAll(s, p)}>
          <Icon name="check" size={13} />
          {live.on && mocks.busy('approve-mocks:' + p.id) ? t('mocks.design_tab.approving') : t('mocks.design_tab.approve_design')}
        </button>}
      </div>
      {body}
    </div>
  </div>;
}
