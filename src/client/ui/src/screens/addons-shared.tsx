import type { ComponentChildren, Ref } from 'preact';
import { ICONS } from '../icons';
import { Icon } from '../lib';
import type { Addon, Manifest, Staged } from '../server/addons';
import { t } from '../texts';

// These three shapes come from the Add-ons design mock.
ICONS.mic ??= '<path d="M12 4a3 3 0 0 0-3 3v5a3 3 0 0 0 6 0V7a3 3 0 0 0-3-3zM6 11a6 6 0 0 0 12 0M12 17v3" />';
ICONS['chart-column'] ??= '<path d="M5 20V10M12 20V4M19 20v-7" />';
ICONS['layout-grid'] ??= '<path d="M4 4h7v7H4zM13 4h7v4h-7zM13 10h7v10h-7zM4 13h7v7H4z" />';

export function kindIconName(kind: string | undefined): string {
  switch (kind) {
    case 'voice': return 'mic';
    case 'widget': return 'chart-column';
    case 'dashboard': return 'layout-grid';
    default: return 'plug';
  }
}

export function KindIcon({ kind, size = 16 }: { kind: string | undefined; size?: number }) {
  return <Icon name={kindIconName(kind)} size={size} />;
}

export function kindLabel(kind: string | undefined): string {
  switch (kind) {
    case 'control': return t('addons.shared.kind_control');
    case 'voice': return t('addons.shared.kind_voice');
    case 'widget': return t('addons.shared.kind_widget');
    case 'dashboard': return t('addons.shared.kind_dashboard');
    default: return kind || t('addons.shared.kind_other');
  }
}

export function addonByline(shipped: boolean, author?: string): string {
  if (shipped) return t('addons.shared.built_in');
  return author ? t('addons.shared.by', { author }) : '';
}

export function addonAuthor(addon: Addon) {
  if (addon.shipped) return addonByline(true);
  return addon.installed?.madeByMe ? t('addons.page.you') : addon.manifest?.by;
}

export function NeedsWarning({ children }: { children: ComponentChildren }) {
  return <><Icon name="triangle-alert" size={13} class="addons-needs-mark" />{children}</>;
}

export function addonEffectiveState(addon: Addon) {
  if (addon.removal?.level === 'critical' || addon.needsStudio) return 'blocked';
  if (!addon.installed) return 'available';
  switch (addon.installed.effective) {
    case 'blocked': case 'needs_key': case 'needs': case 'errored': case 'starting': case 'device_off': case 'on':
      return addon.installed.effective;
    default: return 'off';
  }
}

const list = (items: string[]) => new Intl.ListFormat(undefined, { type: 'conjunction' }).format(items);

export function addonStateWord(addon: Addon): string {
  const state = addonEffectiveState(addon);
  if (state === 'needs') {
    const names = (addon.installed?.missingNeeds ?? []).map(({ id, name }) => name || id);
    return names.length ? t('addons.shared.state_needs_named', { names: list(names) }) : t('addons.shared.state_needs');
  }
  return t(`addons.shared.state_${state}`);
}

export function AddonStateWord({ addon }: { addon: Addon }) {
  const word = addonStateWord(addon);
  const state = addonEffectiveState(addon);
  return <span class="addons-state" data-state={state} title={word}>
    {state === 'needs' ? <NeedsWarning>{word}</NeedsWarning> : <><i aria-hidden="true" />{word}</>}
  </span>;
}

const reads = [
  ['projects.read', 'addons.shared.read_projects'], ['sprints.read', 'addons.shared.read_sprints'],
  ['tasks.read', 'addons.shared.read_tasks'], ['requests.read', 'addons.shared.read_requests'],
  ['agents.read', 'addons.shared.read_agents'], ['runs.read', 'addons.shared.read_runs'], ['usage.read', 'addons.shared.read_usage'],
] as const;
const permissionEntries = [
  ['requests.answer', 'addons.shared.answer_requests'], ['agents.message', 'addons.shared.message_agents'],
  ['agents.control', 'addons.shared.control_agents'], ['tasks.write', 'addons.shared.write_tasks'], ['runs.start', 'addons.shared.start_runs'],
  ['microphone', 'addons.shared.microphone'], ['conversation.read', 'addons.shared.read_conversation'],
] as const;
const permissions = new Map<string, (typeof permissionEntries)[number][1]>(permissionEntries);

export function permissionLines(grants: readonly string[]) {
  const remaining = new Set(grants);
  const reading = reads.filter(([grant]) => remaining.delete(grant)).map(([, key]) => t(key));
  const lines = reading.length ? [t('addons.shared.read', { items: list(reading) })] : [];
  for (const grant of remaining) {
    const key = permissions.get(grant);
    lines.push(key ? t(key) : t('addons.shared.unknown_permission', { permission: grant }));
  }
  return lines;
}

type Network = Staged['newNetwork'][number];

function networkLine({ host, sends, to }: Network, usesKey: boolean | undefined) {
  const destination = to && to !== host ? t('addons.shared.destination', { to, host }) : host;
  return t(usesKey === undefined ? 'addons.shared.send_key_unknown' : usesKey ? 'addons.shared.send_with_key' : 'addons.shared.send_without_key',
    { sends, destination });
}

function processLine(machine: string | undefined, name?: string) {
  const target = machine || t('addons.shared.runner_machine');
  return name ? t('addons.shared.program_named', { machine: target, name }) : t('addons.shared.program', { machine: target });
}

export function manifestPermissionLines(addons: readonly Addon[]) {
  const lines = [
    ...permissionLines(addons.flatMap(({ manifest }) => manifest?.may ?? [])),
    ...addons.flatMap(({ manifest, installed }) => [
      ...(manifest?.network ?? []).map((network) => networkLine(network, manifest?.key?.inject?.host === network.host)),
      ...(manifest?.run?.where === 'machine' ? [processLine(installed?.runsOn?.machineName)] : []),
    ]),
  ];
  return [...new Set(lines)];
}

function stagedKeyUse(network: Network, manifests: ReadonlyMap<string, Manifest | undefined>) {
  // The plan has no network owner or key flag. Describe key use only when matching manifests agree.
  const candidates = new Set<boolean>();
  for (const manifest of manifests.values()) {
    if (!manifest) return undefined;
    if (manifest.network.some((row) => row.host === network.host && row.sends === network.sends && row.to === network.to)) {
      candidates.add(manifest.key?.inject?.host === network.host);
    }
  }
  return candidates.size === 1 ? candidates.values().next().value : undefined;
}

function PlanLines({ lines, icon, empty }: { lines: string[]; icon: string; empty: string }) {
  return lines.length
    ? <ul>{lines.map((line, index) => <li key={index}><Icon name={icon} size={14} /><span>{line}</span></li>)}</ul>
    : <p class="muted">{empty}</p>;
}

export function ApprovalPlan({ plan, rootId, addons, error, headingRef, errorRef }: {
  plan: Staged; rootId: string; addons: ReadonlyMap<string, Addon>; error?: string;
  headingRef?: Ref<HTMLHeadingElement>; errorRef?: Ref<HTMLParagraphElement>;
}) {
  const names = new Map(plan.activations.map(({ id, name }) => [id, name]));
  const nameOf = (id: string) => names.get(id) || addons.get(id)?.manifest?.name || id;
  const root = addons.get(rootId);
  const manifests = new Map(plan.activations.map(({ id }) => {
    const manifest = addons.get(id)?.manifest;
    return [id, id === rootId && plan.version && plan.version !== manifest?.version ? undefined : manifest];
  }));
  const grants = [
    ...permissionLines(plan.newPermissions),
    ...plan.newProcesses.map(({ id, machineName }) => processLine(machineName, nameOf(id))),
    ...plan.newNetwork.map((network) => networkLine(network, stagedKeyUse(network, manifests))),
  ];
  return <>
    {error && <p class="addons-panel-section addons-error" ref={errorRef} role="alert" tabIndex={-1}>{error}</p>}
    <section class="addons-panel-section">
      <h3 ref={headingRef} tabIndex={headingRef ? -1 : undefined}>{t('addons.shared.activation')}</h3>
      {plan.version && plan.version !== (root?.installed?.version ?? root?.manifest?.version) &&
        <p class="addons-revision">{t('addons.shared.revision', { version: plan.version })}</p>}
      <PlanLines lines={plan.activations.map(({ id }) => nameOf(id))} icon="check" empty={t('addons.shared.no_activations')} />
    </section>
    <section class="addons-panel-section">
      <h3>{t('addons.shared.what_may')}</h3>
      <PlanLines lines={grants} icon="key-round" empty={t('addons.shared.no_new_permissions')} />
    </section>
    {!!plan.keysNeeded.length && <section class="addons-panel-section">
      <h3>{t('addons.shared.keys_needed')}</h3>
      <PlanLines icon="key-round" empty="" lines={plan.keysNeeded.map((id) => {
        const key = manifests.get(id)?.key?.label;
        const name = nameOf(id);
        return key ? t('addons.shared.key_for', { key, name }) : name;
      })} />
    </section>}
    {!!plan.errors.length && <div class="addons-panel-section addons-error" role="alert">
      <ul>{plan.errors.map((issue, index) => <li key={index}>
        {t('addons.shared.check_error', { file: issue.file, problem: issue.text })}
      </li>)}</ul>
    </div>}
  </>;
}
