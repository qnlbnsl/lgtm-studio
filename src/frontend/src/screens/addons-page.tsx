import type { ComponentChildren } from 'preact';
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'preact/hooks';
import { timestampDate } from '@bufbuild/protobuf/wkt';
import { Icon, cx, useMedia } from '../lib';
import { Dialog, Menu } from '../ui';
import { t as tx } from '../texts';
import {
  addAddon, addAddonFromSource, addonFailure, addonsOffered, checkForAddonUpdates, createFromTemplate,
  refreshFolderAddon, removeAddon, saveAddonKey, setAddonOn, updateAddon, watchAddons,
  type Addon, type AddonCatalog, type Manifest, type Staged,
} from '../server/addons';
import { reconnectNow } from '../server/sync';
import type { State } from '../types';
import '../css/addons-page.css';

const kinds = ['control', 'voice', 'widget', 'dashboard'] as const;
type Kind = typeof kinds[number];
const kindIcons = { control: 'plug', voice: 'megaphone', widget: 'component', dashboard: 'layout-dashboard' };
const filters = ['all', 'on', 'setup', 'mine'] as const;
type Filter = typeof filters[number];
type KindFilter = 'all' | Kind;
type ById = ReadonlyMap<string, Addon>;
const emptyAddons: readonly Addon[] = [];
const perPage = 40;
const list = (items: string[]) => new Intl.ListFormat(undefined, { type: 'conjunction' }).format(items);
const isKind = (kind: string | undefined): kind is Kind => kinds.some((entry) => entry === kind);
const kindName = (kind: string | undefined) => isKind(kind) ? tx(`addons.page.${kind}`) : tx('addons.page.unknown_kind');
const kindIcon = (kind: string | undefined) => isKind(kind) ? kindIcons[kind] : 'package';
const nameOf = (addon: Addon) => addon.manifest?.name || addon.id;
const authorOf = (addon: Addon) => addon.installed?.madeByMe ? tx('addons.page.you') : addon.manifest?.by;
const inSetup = (addon: Addon) => addon.installed?.effective === 'needs_key' || addon.installed?.effective === 'needs';
const isBlocked = (addon: Addon | undefined) =>
  addon?.installed?.effective === 'blocked' || addon?.removal?.level === 'critical' || !!addon?.needsStudio;

export function addonStateWord(addon: Addon): string {
  if (isBlocked(addon)) return tx('addons.page.blocked');
  switch (addon.installed?.effective) {
    case 'on': return tx('addons.page.on');
    case 'needs_key': return tx('addons.page.needs_key');
    case 'needs': {
      const names = addon.installed.missingNeeds.map(({ id, name }) => name || id);
      return names.length ? tx('addons.page.needs', { names: list(names) }) : tx('addons.page.setup');
    }
    case 'errored': return tx('addons.page.errored');
    default: return tx(addon.installed ? 'addons.page.off' : 'addons.page.available');
  }
}

export function catalogCounts(addons: readonly Addon[]) {
  const counts = { on: 0, keys: 0, available: 0 };
  for (const addon of addons) {
    if (addon.installed?.effective === 'on') counts.on++;
    if (addon.installed?.effective === 'needs_key') counts.keys++;
    if (addon.listed && !addon.installed) counts.available++;
  }
  return counts;
}

export function addonFilters(addons: readonly Addon[], query: string, filter: Filter, kind: KindFilter) {
  const search = query.trim().toLocaleLowerCase();
  const stateCounts = { all: 0, on: 0, setup: 0, mine: 0 };
  const kindCounts = { all: 0, control: 0, voice: 0, widget: 0, dashboard: 0 };
  const added: Addon[] = [], available: Addon[] = [];
  for (const addon of addons) {
    if (!addon.installed && !addon.listed) continue;
    const manifest = addon.manifest;
    const addonKind = manifest?.kind;
    if (search && ![nameOf(addon), manifest?.line, manifest?.by, addonKind, kindName(addonKind), authorOf(addon)]
      .some((field) => field?.toLocaleLowerCase().includes(search))) continue;

    const state = { all: true, on: addon.installed?.effective === 'on', setup: inSetup(addon), mine: !!addon.installed?.madeByMe };
    const matchesKind = kind === 'all' || kind === addonKind;
    if (matchesKind) for (const key of filters) if (state[key]) stateCounts[key]++;
    if (!state[filter]) continue;
    kindCounts.all++;
    if (isKind(addonKind)) kindCounts[addonKind]++;
    if (matchesKind) (addon.installed ? added : available).push(addon);
  }
  return { stateCounts, kindCounts, added, available };
}

export function activationDependencies(root: Addon, byId: ById) {
  const seen = new Set([root.id]);
  const dependencies: { id: string; name: string }[] = [];
  function visit(addon: Addon) {
    for (const { id } of addon.manifest?.needs ?? []) {
      if (seen.has(id)) continue;
      seen.add(id);
      const next = byId.get(id);
      if (next?.installed?.effective === 'on') continue;
      dependencies.push({ id, name: next ? nameOf(next) : id });
      if (next) visit(next);
    }
  }
  visit(root);
  return dependencies;
}

const reads = [
  ['projects.read', 'addons.page.read_projects'], ['sprints.read', 'addons.page.read_sprints'],
  ['tasks.read', 'addons.page.read_tasks'], ['requests.read', 'addons.page.read_requests'],
  ['agents.read', 'addons.page.read_agents'], ['runs.read', 'addons.page.read_runs'], ['usage.read', 'addons.page.read_usage'],
] as const;
const permissionEntries = [
  ['requests.answer', 'addons.page.answer_requests'], ['agents.message', 'addons.page.message_agents'],
  ['agents.control', 'addons.page.control_agents'], ['tasks.write', 'addons.page.write_tasks'], ['runs.start', 'addons.page.start_runs'],
  ['microphone', 'addons.page.microphone'], ['conversation.read', 'addons.page.read_conversation'],
] as const;
const permissions = new Map<string, (typeof permissionEntries)[number][1]>(permissionEntries);

export function permissionLines(grants: readonly string[]) {
  const remaining = new Set(grants);
  const reading = reads.filter(([grant]) => remaining.delete(grant)).map(([, key]) => tx(key));
  const lines = reading.length ? [tx('addons.page.read', { items: list(reading) })] : [];
  for (const grant of remaining) {
    const key = permissions.get(grant);
    lines.push(key ? tx(key) : tx('addons.page.unknown_permission', { permission: grant }));
  }
  return lines;
}

function contributionLines(provides: Manifest['provides']) {
  if (!provides) return [];
  return [
    ...provides.centers.map(({ name }) => tx('addons.page.adds_center', { name })),
    ...provides.widgets.map(({ name }) => tx('addons.page.adds_widget', { name })),
    ...provides.services.map(({ id, type, tools }) => type === 'mcp'
      ? tx('addons.page.adds_mcp', { count: tools.length })
      : tools.length ? tx('addons.page.adds_service', { name: id, count: tools.length })
        : tx('addons.page.adds_service_no_tools', { name: id })),
    ...provides.bots.map(({ name }) => tx('addons.page.adds_bot', { name })),
    ...provides.composer.flatMap(({ does, speaks }) => [
      tx(does === 'dictate' ? 'addons.page.adds_dictate' : 'addons.page.adds_talk'),
      ...(speaks ? [tx('addons.page.adds_speech')] : []),
    ]),
  ];
}

function networkLine(network: NonNullable<Manifest['network']>[number], hasKey: boolean) {
  return tx(hasKey ? 'addons.page.send_with_key' : 'addons.page.send', { sends: network.sends, to: network.to });
}

function grantLines(addon: Addon | undefined, dependencies: ReturnType<typeof activationDependencies>, byId: ById, plan?: Staged) {
  const activationIds = plan?.activations.map(({ id }) => id) ?? [addon?.id, ...dependencies.map(({ id }) => id)];
  const members = activationIds.flatMap((id) => id === undefined ? [] : byId.get(id) ?? []);
  const usesKey = (host: string) => members.some(({ manifest }) => manifest?.key?.inject?.host === host);
  const machine = (name?: string) => tx('addons.page.program', { machine: name || tx('addons.page.client_machine') });
  const lines = plan ? [
    ...permissionLines(plan.newPermissions),
    ...plan.newNetwork.map((network) => networkLine(network, usesKey(network.host))),
    ...plan.newProcesses.map(({ machineName }) => machine(machineName)),
  ] : [
    ...permissionLines(members.flatMap(({ manifest }) => manifest?.may ?? [])),
    ...members.flatMap(({ manifest }) => (manifest?.network ?? []).map((network) => networkLine(network, manifest?.key?.inject?.host === network.host))),
    ...members.flatMap(({ manifest, installed }) => manifest?.run?.where === 'machine' ? [machine(installed?.runsOn?.machineName)] : []),
  ];
  return [...new Set(lines)];
}

function StateWord({ addon }: { addon: Addon }) {
  return <span class="addons-state" data-state={isBlocked(addon) ? 'blocked' : addon.installed?.effective} title={addonStateWord(addon)}>
    <i aria-hidden="true" />{addonStateWord(addon)}
  </span>;
}

function GroupRows({ label, rows, page, setPage, selected, narrow, busy, open }: {
  label: string; rows: Addon[]; page: number; setPage: (index: number) => void;
  selected: string | undefined; narrow: boolean; busy: boolean;
  open: (addon: Addon, trigger: HTMLElement, add: boolean) => void;
}) {
  if (!rows.length) return null;
  const columns = narrow ? 3 : 5;
  const start = Math.min(page, Math.ceil(rows.length / perPage) - 1) * perPage;
  return <tbody>
    <tr class="addons-group"><th scope="rowgroup" colSpan={columns}>{tx('addons.page.group', { name: label, count: rows.length })}</th></tr>
    {rows.slice(start, start + perPage).map((addon) => {
      const name = nameOf(addon);
      const description = addon.manifest?.line;
      const adds = narrow ? undefined : contributionLines(addon.manifest?.provides)[0];
      const update = addon.offer && tx('addons.page.update_available', { version: addon.offer.version });
      const by = authorOf(addon);
      return <tr key={addon.id} class="addons-row" data-selected={selected === addon.id}
        onClick={(event) => {
          if (busy || (event.target as HTMLElement).closest('button')) return;
          const trigger = event.currentTarget.querySelector('button');
          if (trigger) open(addon, trigger, false);
        }}>
        <td><button type="button" class="addons-row-button"
          aria-expanded={selected === addon.id} title={description ? `${name} · ${description}` : name} disabled={busy}
          onClick={(event) => open(addon, event.currentTarget, false)}>
          <span class="addons-kind-icon"><Icon name={kindIcon(addon.manifest?.kind)} size={14} /></span>
          <span class="addons-row-text"><strong>{name}</strong>{description && <> <small>{description}</small></>}</span>
        </button></td>
        <td class="addons-kind-cell" title={kindName(addon.manifest?.kind)}>{kindName(addon.manifest?.kind)}</td>
        {!narrow && <><td class="addons-table-secondary" title={adds}>{adds}</td><td class="addons-table-secondary" title={by}>{by}</td></>}
        <td class="addons-row-action">{addon.installed || isBlocked(addon) ? <div class="addons-row-state">
          {update && <span role="img" aria-label={update} title={update}><Icon name="download" size={13} /></span>}
          <StateWord addon={addon} />
        </div>
          : <button type="button" class="btn" aria-label={tx('addons.page.add_named', { name })} disabled={busy}
            onClick={(event) => open(addon, event.currentTarget, true)}><Icon name="plus" size={13} />{tx('addons.page.add')}</button>}</td>
      </tr>;
    })}
    {rows.length > perPage && <tr><td colSpan={columns}>
      <nav class="addons-pagination" aria-label={tx('addons.page.page_group', { group: label })}>
        <button type="button" class="btn" disabled={start === 0} onClick={() => setPage(start / perPage - 1)}>{tx('addons.page.previous')}</button>
        <span role="status">{tx('addons.page.page_range', { start: start + 1, end: Math.min(rows.length, start + perPage), count: rows.length })}</span>
        <button type="button" class="btn" disabled={start + perPage >= rows.length} onClick={() => setPage(start / perPage + 1)}>{tx('addons.page.next')}</button>
      </nav>
    </td></tr>}
  </tbody>;
}

type CreateChoice = { kind: Kind } | 'source';
type ApprovalAction = 'add' | 'enable' | 'update';
type Approval = { id: string; action: ApprovalAction; plan: Staged };
type Selected = { id: string; waitingForRecord?: boolean };
type Toggle = (props: { on: boolean; onChange: (value: boolean) => unknown; label: string; disabled?: boolean }) => ComponentChildren;

function SourceDialog({ choice, machines, onClose, onDone }: {
  choice: CreateChoice; machines: State['machines']; onClose: () => void;
  onDone: (id: string, fromSource: boolean, plan?: Staged) => void;
}) {
  const [sourceType, setSourceType] = useState<'git' | 'folder'>('git');
  const [name, setName] = useState('');
  const [machine, setMachine] = useState(machines.length === 1 ? machines[0]!.id : '');
  const [folder, setFolder] = useState('');
  const [git, setGit] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const template = choice === 'source' ? undefined : choice.kind;
  const needsFolder = !!template || sourceType === 'folder';
  const limit = template === 'dashboard' ? 24 : template === 'widget' ? 32 : 40;
  const valid = (!template || !!name.trim()) && (needsFolder ? !!machine && !!folder.trim() : !!git.trim());
  const close = () => { if (!busy) onClose(); };
  async function submit() {
    if (!valid || busy) return;
    if (!needsFolder) {
      try {
        const url = new URL(git.trim());
        if (url.protocol !== 'https:' || url.username || url.password || url.pathname === '/' || url.search || url.hash) throw new Error();
      } catch {
        setError(tx('addons.page.git_https'));
        return;
      }
    }
    setBusy(true);
    setError('');
    try {
      if (template) {
        const result = await createFromTemplate({ kind: template, name: name.trim(), machineId: machine, folder: folder.trim() });
        onDone(result.id, false);
      } else {
        const result = await addAddonFromSource(needsFolder ? { machineId: machine, folder: folder.trim() } : { gitLink: git.trim() });
        onDone(result.id, true, result.staged);
      }
    } catch (failure) {
      setError(tx('addons.page.operation_failed', { reason: addonFailure(failure) }));
    } finally {
      setBusy(false);
    }
  }
  return <Dialog title={template ? tx('addons.page.template_title', { kind: kindName(template) }) : tx('addons.page.source')}
    size="narrow" onClose={close} onSubmit={submit} initialFocus={template ? '#addons-template-name' : '#addons-source-git'} foot={<>
      <button type="button" class="btn" onClick={close} disabled={busy}>{tx('addons.page.cancel')}</button>
      <button type="submit" class="btn primary" disabled={!valid || busy}>
        {tx(busy ? 'addons.page.working' : template ? 'addons.page.create' : 'addons.page.find')}
      </button>
    </>}>
    <div class="addons-source-fields">
      {!template && <div class="seg" role="group" aria-label={tx('addons.page.source_label')}>
        <button type="button" aria-pressed={sourceType === 'git'} disabled={busy} onClick={() => { setError(''); setSourceType('git'); }}>{tx('addons.page.git')}</button>
        <button type="button" aria-pressed={sourceType === 'folder'} disabled={busy} onClick={() => { setError(''); setSourceType('folder'); }}>{tx('addons.page.folder')}</button>
      </div>}
      {template && <label>{tx('addons.page.name')}<input id="addons-template-name" class="input" value={name} maxLength={limit}
        readOnly={busy} onInput={(event) => setName(event.currentTarget.value)} /></label>}
      {needsFolder ? <>
        <label>{tx('addons.page.machine')}<select class="input" value={machine} disabled={busy} onChange={(event) => setMachine(event.currentTarget.value)}>
          <option value="">{tx('addons.page.choose_machine')}</option>
          {machines.map((item) => <option key={item.id} value={item.id}>{item.name}</option>)}
        </select></label>
        {!machines.length && <p class="muted">{tx('addons.page.no_machines')}</p>}
        <label>{tx('addons.page.folder_path')}<input class="input mono" value={folder} readOnly={busy}
          onInput={(event) => setFolder(event.currentTarget.value)} /></label>
      </> : <label>{tx('addons.page.git')}<input id="addons-source-git" class="input" type="url" value={git}
        readOnly={busy} aria-invalid={!!error} aria-describedby={error ? 'addons-source-error' : undefined}
        onInput={(event) => { setGit(event.currentTarget.value); setError(''); }} /></label>}
      {error && <p id="addons-source-error" class="addons-error" role="alert">{error}</p>}
    </div>
  </Dialog>;
}

function PanelSection({ title, children }: { title: string; children: ComponentChildren }) {
  return <section class="addons-panel-section"><h3>{title}</h3>{children}</section>;
}

function PanelLines({ lines, icon, empty }: { lines: string[]; icon: string; empty: string }) {
  return lines.length ? <ul>{lines.map((line, index) => <li key={index}><Icon name={icon} size={14} /><span>{line}</span></li>)}</ul>
    : <p class="muted">{empty}</p>;
}

function KeyField({ addon, busy, save, cancel }: { addon: Addon; busy: boolean; save: (key: string) => Promise<boolean>; cancel: () => void }) {
  const [value, setValue] = useState('');
  const [error, setError] = useState('');
  const [saved, setSaved] = useState(false);
  const key = addon.manifest?.key;
  if (!key) return null;
  const hasKey = addon.installed?.key?.has;
  const hint = addon.installed?.key?.hint;
  const get = key.get?.startsWith('https://') ? key.get : undefined;
  async function submit(event: Event) {
    event.preventDefault();
    if (busy || !value.trim() || !key) return;
    if (key.pattern) {
      try {
        if (!new RegExp(key.pattern).test(value)) {
          setError(tx('addons.page.key_invalid', { vendor: key.vendor }));
          return;
        }
      } catch { /* The server owns the manifest's pattern validation. */ }
    }
    const pending = save(value);
    setValue('');
    setError('');
    if (await pending) setSaved(true);
    else setError(tx('addons.page.key_save_failed'));
  }
  return <form class="addons-key" onSubmit={submit} autocomplete="off">
    <label htmlFor="addons-key">{key.label}</label>
    {get && <a class="link" href={get} target="_blank" rel="noreferrer">{tx('addons.page.get_key')} <Icon name="external-link" size={12} /></a>}
    <div class="addons-key-input">
      <input id="addons-key" class="input mono" type="password" autocomplete="new-password" placeholder={tx('addons.page.paste_key')}
        value={value} readOnly={busy} aria-invalid={!!error} aria-describedby={error ? 'addons-key-error' : undefined}
        onInput={(event) => { setValue(event.currentTarget.value); setSaved(false); setError(''); }} />
      <button type="submit" class={cx('btn', !hasKey && 'primary')} disabled={busy || !value.trim()}>
        {tx(hasKey ? 'addons.page.replace' : 'addons.page.save_key')}
      </button>
    </div>
    <span class="addons-key-note" role="status">{saved ? tx('addons.page.key_saved') : hint ? tx('addons.page.key_hint', { hint }) : ''}</span>
    {error && <p id="addons-key-error" class="addons-error" role="alert">{error}</p>}
    {addon.installed?.effective === 'needs_key' && <button type="button" class="btn ghost addons-key-cancel" disabled={busy}
      onClick={() => { setValue(''); setError(''); cancel(); }}>{tx('addons.page.cancel')}</button>}
  </form>;
}

function AddonDetails({ addon }: { addon: Addon }) {
  const source = addon.installed?.sourceLabel || tx(addon.shipped ? 'addons.page.shipped' : 'addons.page.index_source');
  const where = addon.installed?.runsOn?.where ?? addon.manifest?.run?.where ?? 'browser';
  const runsOn = where === 'machine' ? addon.installed?.runsOn?.machineName || tx('addons.page.client_machine')
    : tx(where === 'server' ? 'addons.page.server' : 'addons.page.browser');
  return <PanelSection title={tx('addons.page.details')}>
    <dl>
      <dt>{tx('addons.page.version')}</dt><dd>{addon.installed?.version || addon.manifest?.version}</dd>
      {!addon.shipped && <><dt>{tx('addons.page.source_label')}</dt><dd>{source}</dd></>}
      <dt>{tx('addons.page.runs_on')}</dt><dd>{runsOn}</dd>
      {addon.published && <><dt>{tx('addons.page.published')}</dt><dd>{addon.published}</dd></>}
      {addon.offer?.notes && <><dt>{tx('addons.page.update_notes')}</dt><dd>{addon.offer.notes}</dd></>}
    </dl>
    {addon.installed?.problem && <p class="addons-error">{addon.installed.problem}</p>}
    {addon.installed?.status && <p>{addon.installed.status}</p>}
    {addon.removal?.reason && <p>{addon.removal.reason}</p>}
    {addon.needsStudio && <p>{tx('addons.page.requires_studio', { version: addon.needsStudio })}</p>}
  </PanelSection>;
}

function approvalLabel(action: ApprovalAction, names: string[], version?: string, plan?: Staged) {
  if (action === 'update') return plan || !version ? tx('addons.page.update_allow') : tx('addons.page.update_to', { version });
  if (action === 'enable') return names.length ? tx('addons.page.turn_on_with', { names: list(names) }) : tx('addons.page.turn_on');
  return names.length ? tx('addons.page.add_with', { names: list(names) }) : tx('addons.page.add');
}

interface PanelProps {
  selected: Selected; addon: Addon | undefined; byId: ById; approval?: Approval;
  phone: boolean; busy: boolean; error: string; feedback: string; Switch: Toggle;
  close: () => void; cancelApproval: () => void; openDependency: (id: string) => void;
  activate: (action: ApprovalAction) => void; turnOff: () => void; refresh: () => void;
  remove: () => void; saveKey: (value: string) => Promise<boolean>;
}

function AddonPanel({ selected, addon, byId, approval, phone, busy, error, feedback, Switch,
  close, cancelApproval, openDependency, activate, turnOff, refresh, remove, saveKey }: PanelProps) {
  const [removing, setRemoving] = useState(false);
  const heading = useRef<HTMLHeadingElement>(null);
  const approvalHeading = useRef<HTMLHeadingElement>(null);
  useLayoutEffect(() => { if (!phone) heading.current?.focus({ preventScroll: true }); }, [phone]);
  useLayoutEffect(() => { if (approval) approvalHeading.current?.focus(); }, [approval]);
  const id = selected.id;
  const plan = approval?.plan;
  const name = addon ? nameOf(addon) : plan?.activations.find((item) => item.id === id)?.name || tx('addons.page.source_addon');
  const author = addon && authorOf(addon);
  const kind = addon && kindName(addon.manifest?.kind);
  const context = author ? tx('addons.page.byline', { kind, author }) : kind;
  const installed = addon?.installed;
  const dependencies = addon ? activationDependencies(addon, byId) : [];
  const blocked = isBlocked(addon);
  const adds = contributionLines(addon?.manifest?.provides);
  const grants = grantLines(addon, installed ? [] : dependencies, byId, plan);
  const action: ApprovalAction | undefined = approval?.action ?? (blocked ? undefined : addon?.offer && installed ? 'update'
    : installed ? dependencies.length ? 'enable' : undefined : addon ? 'add' : undefined);
  const names = (plan?.activations ?? dependencies).filter((entry) => entry.id !== id).map((entry) => entry.name || entry.id);
  const actionLabel = action && approvalLabel(action, names, addon?.offer?.asksForMore ? undefined : addon?.offer?.version, approval?.plan);
  const workingLabel = tx('addons.page.working');
  const foot = <>
    {error && <p class="addons-error" role="alert">{error}</p>}
    {feedback && <p role="status">{feedback}</p>}
    {removing && <p>{tx('addons.page.remove_confirm', { name })}</p>}
    <div class="addons-panel-actions">
      {approval ? <button type="button" class="btn" disabled={busy} onClick={cancelApproval}>{tx('addons.page.cancel')}</button>
        : removing ? <button type="button" class="btn" disabled={busy} onClick={() => setRemoving(false)}>{tx('addons.page.cancel')}</button>
        : installed && (addon?.shipped ? <span class="muted">{tx('addons.page.shipped')}</span>
          : <button type="button" class="btn ghost" disabled={busy} onClick={() => setRemoving(true)}>{tx('addons.page.remove')}</button>)}
      {removing ? <button type="button" class="btn danger" disabled={busy} onClick={remove}>{busy ? workingLabel : tx('addons.page.remove')}</button>
        : action && <button type="button" class="btn primary" disabled={busy || !!plan?.errors.length}
          onClick={() => activate(action)}>{busy ? workingLabel : actionLabel}</button>}
      {!removing && !plan && !blocked && installed?.madeByMe && <button type="button" class="btn" disabled={busy} onClick={refresh}>
        {busy ? workingLabel : tx('addons.page.refresh')}
      </button>}
    </div>
  </>;
  const body = !addon && !plan ? <p class="addons-panel-section" role="status">
    {tx(selected.waitingForRecord ? 'addons.page.loading' : 'addons.page.missing')}
  </p> : <>
    {addon?.manifest?.line && <p class="addons-panel-summary">{addon.manifest.line}</p>}
    {addon && installed && <section class="addons-panel-section">
      <div class="addons-switch-row"><StateWord addon={addon} />
        <Switch on={installed.desired === 'on'} label={tx('addons.page.toggle', { name })} disabled={busy || blocked || !!plan}
          onChange={(on) => on ? activate('enable') : turnOff()} />
      </div>
      <KeyField addon={addon} busy={busy || !!plan} save={saveKey} cancel={turnOff} />
    </section>}
    {addon && <PanelSection title={tx('addons.page.what_adds')}>
      <PanelLines lines={adds} icon="plus" empty={tx('addons.page.no_adds')} />
    </PanelSection>}
    {!!addon?.manifest?.needs.length && <PanelSection title={tx('addons.page.requires')}>
      <ul>{addon.manifest.needs.map(({ id: dependency }) => {
        const needed = byId.get(dependency);
        const canTurnOn = needed && !isBlocked(needed) && needed.installed?.effective !== 'on';
        return <li class="addons-dependency" key={dependency}><Icon name={kindIcon(needed?.manifest?.kind)} size={14} />
          <span>{needed ? nameOf(needed) : dependency}{needed && <small>{kindName(needed.manifest?.kind)}</small>}</span>
          {canTurnOn && !plan ? <button type="button" class="btn" disabled={busy} onClick={() => openDependency(dependency)}>{tx('addons.page.turn_on')}</button>
            : needed ? <StateWord addon={needed} /> : <small>{tx('addons.page.missing')}</small>}
        </li>;
      })}</ul>
    </PanelSection>}
    {plan && <section class="addons-panel-section">
      <h3 ref={approvalHeading} tabIndex={-1}>{tx('addons.page.activation')}</h3>
      {plan.version && plan.version !== (installed?.version ?? addon?.manifest?.version) &&
        <p class="addons-revision">{tx('addons.page.revision', { version: plan.version })}</p>}
      <PanelLines lines={plan.activations.map((entry) => entry.name || entry.id)} icon="check" empty={tx('addons.page.no_adds')} />
    </section>}
    <PanelSection title={tx('addons.page.what_may')}>
      <PanelLines lines={grants} icon="key-round" empty={tx(plan ? 'addons.page.no_new_permissions' : 'addons.page.no_permissions')} />
    </PanelSection>
    {!!plan?.keysNeeded.length && <PanelSection title={tx('addons.page.keys_needed')}>
      <PanelLines icon="key-round" empty="" lines={plan.keysNeeded.map((id) => {
        const needed = byId.get(id);
        const label = needed?.manifest?.key?.label;
        const name = needed ? nameOf(needed) : plan.activations.find((entry) => entry.id === id)?.name || id;
        return label ? tx('addons.page.key_for', { key: label, name }) : name;
      })} />
    </PanelSection>}
    {!!plan?.errors.length && <ul class="addons-panel-section addons-error" role="alert">
      {plan.errors.map((issue, index) => <li key={index}>{tx('addons.page.check_error', { file: issue.file, problem: issue.text })}</li>)}
    </ul>}
    {addon && <AddonDetails addon={addon} />}
  </>;
  if (phone) return <Dialog title={name} context={context} size="addons-sheet" onClose={close} initialFocus=".dialog-head button" foot={foot}>{body}</Dialog>;
  return <aside class="addons-panel" aria-labelledby="addons-panel-title" onKeyDown={(event) => {
    if (event.key === 'Escape') { event.stopPropagation(); close(); }
  }}>
    <div class="addons-panel-head">
      <div>{context && <span class="muted">{context}</span>}<h2 id="addons-panel-title" tabIndex={-1} ref={heading}>{name}</h2></div>
      <button type="button" class="icon-btn" aria-label={tx('addons.page.close')} data-tip={tx('addons.page.close')}
        disabled={busy} onClick={close}><Icon name="x" size={16} /></button>
    </div>
    <div class="addons-panel-body">{body}</div>
    <div class="addons-panel-foot">{foot}</div>
  </aside>;
}

function IndexStatus({ index, checked }: { index: AddonCatalog['index']; checked: boolean }) {
  const date = index?.readAt && timestampDate(index.readAt);
  return <span class="addons-index-status" role="status">
    {index?.state === 'stale' ? tx('addons.page.index_stale') : index?.state === 'missing' ? tx('addons.page.index_missing')
      : checked && <>{date ? <time dateTime={date.toISOString()}>{tx('addons.page.checked', { when: date.toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' }) })}</time>
        : tx('addons.page.checked_now')}</>}
  </span>;
}

export function AddonsPage({ s, Switch }: { s: State; Switch: Toggle }) {
  const offered = addonsOffered();
  const catalog = watchAddons();
  const phone = useMedia('(max-width: 860px)');
  const [late, setLate] = useState(false);
  const [retry, setRetry] = useState(0);
  const [query, setQuery] = useState('');
  const [filter, setFilter] = useState<Filter>('all');
  const [kind, setKind] = useState<KindFilter>('all');
  const [addedPage, setAddedPage] = useState(0);
  const [availablePage, setAvailablePage] = useState(0);
  const [selected, setSelected] = useState<Selected>();
  const [approval, setApproval] = useState<Approval>();
  const [dialog, setDialog] = useState<CreateChoice>();
  const [checking, setChecking] = useState(false);
  const [checked, setChecked] = useState(false);
  const [updateError, setUpdateError] = useState('');
  const [busy, setBusy] = useState(false);
  const [panelError, setPanelError] = useState('');
  const [feedback, setFeedback] = useState('');
  const search = useRef<HTMLInputElement>(null);
  const actions = useRef<HTMLDivElement>(null);
  const opener = useRef<HTMLElement | null>(null);
  const panelInFlight = useRef(false);
  const addons = catalog?.addons ?? emptyAddons;
  const byId = useMemo(() => new Map(addons.map((addon) => [addon.id, addon])), [addons]);
  const visible = useMemo(() => addonFilters(addons, query, filter, kind), [addons, query, filter, kind]);
  const counts = useMemo(() => catalogCounts(addons), [addons]);
  const narrowed = !!selected || phone;
  const filtered = !!query || filter !== 'all' || kind !== 'all';
  useEffect(() => {
    if (catalog || !offered) return;
    const timeout = setTimeout(() => setLate(true), 12000);
    return () => clearTimeout(timeout);
  }, [catalog, offered, retry]);

  const resetPages = () => { setAddedPage(0); setAvailablePage(0); };
  function clear() {
    setQuery(''); setKind('all'); setFilter('all'); resetPages();
    search.current?.focus();
  }
  function resetPanel() {
    setApproval(undefined);
    setPanelError('');
    setFeedback('');
  }
  function close() {
    setSelected(undefined);
    resetPanel();
    requestAnimationFrame(() => {
      const button = opener.current;
      if (button?.isConnected && !button.matches(':disabled')) button.focus();
      else search.current?.focus();
    });
  }
  function select(id: string, waitingForRecord = false) {
    resetPanel();
    setSelected({ id, waitingForRecord });
  }
  async function panelWork(run: () => Promise<unknown>, showError = true) {
    if (panelInFlight.current) return false;
    panelInFlight.current = true;
    setBusy(true);
    setPanelError('');
    setFeedback('');
    try {
      await run();
      return true;
    } catch (error) {
      if (showError) setPanelError(tx('addons.page.operation_failed', { reason: addonFailure(error) }));
      return false;
    } finally {
      panelInFlight.current = false;
      setBusy(false);
    }
  }
  function activate(id: string, action: ApprovalAction) {
    const approve = approval?.id === id && approval.action === action ? approval.plan.digest : undefined;
    return panelWork(async () => {
      const input = { id, approve };
      const result = await (action === 'add' ? addAddon(input) : action === 'enable' ? setAddonOn({ ...input, on: true }) : updateAddon(input));
      setApproval(result.staged ? { id, action, plan: result.staged } : undefined);
    });
  }
  function open(addon: Addon, trigger: HTMLElement, add: boolean) {
    opener.current = trigger;
    select(addon.id);
    if (add) void activate(addon.id, 'add');
  }
  function openDependency(id: string) {
    select(id);
    void activate(id, byId.get(id)?.installed ? 'enable' : 'add');
  }
  async function checkUpdates() {
    setChecking(true);
    setUpdateError('');
    try {
      await checkForAddonUpdates();
      setChecked(true);
    } catch (error) {
      setUpdateError(tx('addons.page.operation_failed', { reason: addonFailure(error) }));
    } finally {
      setChecking(false);
    }
  }
  const clearControl = () => <button type="button" class="btn ghost" onClick={clear}>{tx('addons.page.clear')}</button>;
  const selectedAddon = selected && byId.get(selected.id);
  const catalogError = !catalog && (late || s.conn.status === 'offline');
  const summary = {
    on: tx('addons.page.count_on', { count: counts.on }),
    keys: tx('addons.page.count_keys', { count: counts.keys }),
    available: tx('addons.page.count_available', { count: counts.available }),
  };
  const templateHints = {
    control: tx('addons.page.template_control'), voice: tx('addons.page.coming_soon'),
    widget: tx('addons.page.template_widget'), dashboard: tx('addons.page.template_dashboard'),
  };

  return <div class={cx('addons-page', !!selected && !phone && 'with-panel')} data-main>
    <section class="addons-list" aria-labelledby="addons-title">
      <header class="addons-head">
        <div>
          <h1 id="addons-title" class="page-title">{tx('addons.page.title')}</h1>
          {catalog && <p>{tx(counts.keys ? 'addons.page.summary_with_keys' : 'addons.page.summary', summary)}</p>}
        </div>
        <div class="addons-head-actions" ref={actions}>
          <Menu class="btn" trigger={<><Icon name="file-code" size={14} />{tx('addons.page.template')}</>}
            align="end" width={254} disabled={!offered || busy}
            items={kinds.map((entry) => ({
              id: entry, label: kindName(entry), icon: kindIcon(entry), hint: templateHints[entry], disabled: entry === 'voice',
              onSelect: () => { opener.current = actions.current?.querySelector('button') ?? null; setDialog({ kind: entry }); },
            }))} />
          <button type="button" class="btn" disabled={!offered || busy} onClick={(event) => { opener.current = event.currentTarget; setDialog('source'); }}>
            <Icon name="folder" size={14} />{tx('addons.page.source')}
          </button>
          <button type="button" class="btn" disabled={!offered || checking} onClick={checkUpdates}>
            {tx(checking ? 'addons.page.checking' : 'addons.page.check_updates')}
          </button>
        </div>
        {(updateError || checked || catalog?.index?.state === 'stale' || catalog?.index?.state === 'missing') && <div class="addons-index">
          {updateError ? <p class="addons-error" role="alert">{updateError}</p> : <IndexStatus index={catalog?.index} checked={checked} />}
        </div>}
      </header>
      <div class="addons-toolbar">
        <label class="addons-search">
          <Icon name="search" size={14} /><input type="search" class="input" ref={search} aria-label={tx('addons.page.search')}
            placeholder={tx('addons.page.search')} value={query} disabled={!catalog}
            onInput={(event) => { setQuery(event.currentTarget.value); resetPages(); }} />
        </label>
        <div class="seg" role="group" aria-label={tx('addons.page.show')}>
          {filters.map((entry) => <button type="button" key={entry} aria-pressed={filter === entry} disabled={!catalog}
            aria-label={tx('addons.page.filter_count', { label: tx(`addons.page.${entry}`), count: visible.stateCounts[entry] })}
            onClick={() => { setFilter(entry); resetPages(); }}>
            {tx(`addons.page.${entry}`)} <span>{visible.stateCounts[entry]}</span>
          </button>)}
        </div>
        {filtered && clearControl()}
      </div>
      <table class={cx('addons-table', narrowed && 'is-narrow')} aria-labelledby="addons-title">
        <colgroup><col /><col class="addons-kind-column" />
          {!narrowed && <><col class="addons-adds-column" /><col class="addons-by-column" /></>}
          <col class="addons-state-column" />
        </colgroup>
        <thead><tr>
          <th scope="col">{tx('addons.page.addon')}</th>
          <th scope="col"><div class="addons-kind-heading">
            <span>{kind === 'all' ? tx('addons.page.kind') : tx('addons.page.kind_selected', { kind: kindName(kind) })}</span>
            <Menu class={cx('icon-btn', kind !== 'all' && 'addons-filter-active')} label={tx('addons.page.kind_filter')}
              tip={tx('addons.page.kind_filter')} trigger={<Icon name="filter" size={14} />} width={184} disabled={!catalog}
              items={(['all', ...kinds] as const).map((entry) => ({
                id: entry, label: entry === 'all' ? tx('addons.page.all_kinds') : kindName(entry), sub: String(visible.kindCounts[entry]),
                checked: entry === kind, onSelect: () => { setKind(entry); resetPages(); },
              }))} />
          </div></th>
          {!narrowed && <><th scope="col">{tx('addons.page.adds')}</th><th scope="col">{tx('addons.page.by')}</th></>}
          <th scope="col" class="addons-last-heading">{tx('addons.page.state')}</th>
        </tr></thead>
        {catalog && (visible.added.length > 0 || visible.available.length > 0) ? <>
          <GroupRows label={tx('addons.page.added')} rows={visible.added} page={addedPage} setPage={setAddedPage} selected={selected?.id} narrow={narrowed} busy={busy} open={open} />
          <GroupRows label={tx('addons.page.available')} rows={visible.available} page={availablePage} setPage={setAvailablePage}
            selected={selected?.id} narrow={narrowed} busy={busy} open={open} />
        </> : <tbody><tr><td colSpan={narrowed ? 3 : 5} class="addons-empty">
          {!offered ? <p>{tx('addons.page.unavailable')}</p> : catalog ? <>
            <p role="status">{tx(filtered ? 'addons.page.no_match' : 'addons.page.empty')}</p>{filtered && clearControl()}
          </> : catalogError ? <>
            <p role="alert">{tx('addons.page.load_error')}</p>
            <button type="button" class="btn" onClick={() => { setLate(false); setRetry(retry + 1); void reconnectNow(); }}>{tx('addons.page.retry')}</button>
          </> : <div class="addons-loading" role="status">
            <span>{tx('addons.page.loading')}</span>
            <i aria-hidden="true" /><i aria-hidden="true" /><i aria-hidden="true" />
          </div>}
        </td></tr></tbody>}
      </table>
    </section>
    {selected && <AddonPanel key={selected.id} selected={selected} addon={selectedAddon} byId={byId} approval={approval}
      phone={phone} busy={busy} error={panelError} feedback={feedback} Switch={Switch}
      close={() => { if (!busy) close(); }} openDependency={openDependency}
      cancelApproval={() => {
        if (!selectedAddon) close();
        else { resetPanel(); setFeedback(tx('addons.page.cancelled')); }
      }}
      activate={(action) => void activate(selected.id, action)}
      turnOff={() => void panelWork(() => setAddonOn({ id: selected.id, on: false }))}
      saveKey={(value) => panelWork(() => saveAddonKey({ id: selected.id, value }), false)}
      refresh={() => void panelWork(async () => {
        const result = await refreshFolderAddon({ id: selected.id });
        if (result.staged) setApproval({ id: selected.id, action: 'update', plan: result.staged });
        else if (result.errors.length) {
          setPanelError(result.errors.map((issue) => tx('addons.page.check_error', { file: issue.file, problem: issue.text })).join(' '));
        } else setFeedback(tx('addons.page.refreshed'));
      })}
      remove={() => void panelWork(async () => { await removeAddon({ id: selected.id }); close(); })} />}
    {dialog && <SourceDialog choice={dialog} machines={s.machines.filter((machine) => machine.status === 'online')}
      onClose={() => setDialog(undefined)} onDone={(id, fromSource, plan) => {
        setDialog(undefined);
        select(id, true);
        if (fromSource && plan) setApproval({ id, action: 'add', plan });
      }} />}
  </div>;
}
