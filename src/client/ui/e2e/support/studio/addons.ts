// The add-on and Home services use the same state so that changing an add-on also
// updates its widgets and tabs. This engine simulates activation without running a process.
import { clone, create, equals } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError, type ConnectRouter, type HandlerContext } from '@connectrpc/connect';
import {
  AddonSchema, AddonService, CommandCenterSchema, CommandCenterScopeSchema, HomeService, InstallationSchema, McpCallerSchema,
  StagedSchema, WidgetEntrySchema,
  type Addon, type AddonCatalog, type AddonReference, type AddonsUpdate, type CentersUpdate, type CommandCenter,
  type CommandCenters, type McpCaller, type Staged, type WidgetEntry, type WidgetPlacement,
} from '@lgtm/api/addons';
import { recommendedAddons, sampleAddons, sampleRequests, sampleWidgetRows, sampleWidgets } from './addon-sample.ts';
import { sampleProjects, sampleRepositories } from './identifiers.ts';

type Change<T extends { change: { case: unknown } }> = Exclude<T['change'], { case: undefined }>;
const invalid = (text: string) => new ConnectError(text, Code.InvalidArgument);
const missing = (text: string) => new ConnectError(text, Code.NotFound);
const refused = (text: string) => new ConnectError(text, Code.FailedPrecondition);

function watchChanges<T>() {
  const watchers = new Set<(change: T) => void>();
  return {
    send(change: T) { for (const watcher of watchers) watcher(change); },
    async *follow(initial: T, signal: AbortSignal) {
      const queue = [initial];
      let wake = () => {};
      const push = (change: T) => { queue.push(change); wake(); };
      const stop = () => wake();
      watchers.add(push);
      signal.addEventListener('abort', stop);
      try {
        while (!signal.aborted) {
          while (queue.length && !signal.aborted) yield { change: queue.shift()! };
          await new Promise<void>((resolve) => { wake = resolve; if (queue.length || signal.aborted) resolve(); });
        }
      } finally {
        watchers.delete(push);
        signal.removeEventListener('abort', stop);
      }
    },
  };
}

const allSizes = ['S', 'M', 'L'];
const attention = 'studio/needs-attention';
const studioMcpId = 'studio-mcp';
const releaseId = 'release-watch';
const machineName = (id: string) => ({ buildbox: 'Buildbox', studio: 'Workstation' } as Record<string, string>)[id];
function machineLocation(id = 'buildbox') {
  return { where: 'machine', machineId: id, machineName: machineName(id) ?? id };
}
const origins = new Map<string, string>([[releaseId, 'github.com/tomas-lind/release-watch'], ['my-queue', 'Local folder']]);
const duration = [85, 72, 41, 34, 18, 6, 2];
const sampleId = () => Array.from(crypto.getRandomValues(new Uint32Array(4)), (value) => value.toString(16).padStart(8, '0')).join('');

export function sampleAddonServices(fresh: boolean) {
  const now = Date.now();
  let index: NonNullable<AddonCatalog['index']> = {
    $typeName: 'lgtm.v1.AddonIndex', state: 'current', generated: timestampFromMs(now - 3_600_000), readAt: timestampFromMs(now),
  };
  const addons = new Map(sampleAddons.map((init) => [init.id!, create(AddonSchema, init)]));
  const centers = new Map<string, CommandCenter>();
  const approval = new Map<string, { signature: string; staged: Staged }>();
  const approvedVersions = new Map<string, string>();
  const sources = new Map<string, Addon>();
  const callers = new Map<string, McpCaller>();
  const addonWatch = watchChanges<Change<AddonsUpdate>>();
  const homeWatch = watchChanges<Change<CentersUpdate>>();
  const defaultCenter = create(CommandCenterSchema, {
    key: 'default', name: 'Default', origin: 'studio', shown: true, seeded: true, scope: {},
    placements: [{ widget: attention, size: 'L' }, { widget: 'studio/waiting-on-you', size: 'M' },
      { widget: 'studio/coming-up', size: 'M' }],
  });
  centers.set(defaultCenter.key, defaultCenter);

  function installation(addon: Addon, desired: string, machineId?: string) {
    const fromFolder = addon.id === 'my-queue';
    const origin = addon.installed?.origin ?? (addon.shipped ? 'shipped' : fromFolder ? 'folder' : 'index');
    const where = addon.manifest?.run?.where ?? 'browser';
    return create(InstallationSchema, {
      origin, desired, version: addon.manifest?.version ?? '',
      sourceLabel: addon.installed?.sourceLabel ?? (addon.shipped ? 'Ships with Studio' : origins.get(addon.id) ?? 'Add-on list'),
      madeByMe: origin === 'folder' || origin === 'template',
      key: addon.installed?.key ?? { has: false },
      runsOn: where === 'machine' ? machineLocation(machineId ?? addon.installed?.runsOn?.machineId) : { where },
    });
  }

  function nameOf(id: string) { return addons.get(id)?.manifest?.name || sources.get(id)?.manifest?.name || id; }

  function effective(addon: Addon, path = new Set<string>()): string {
    if (addon.removal?.level === 'critical' || addon.needsStudio) return 'blocked';
    if (addon.installed?.desired !== 'on') return 'off';
    if (addon.manifest?.key && !addon.installed.key?.has) return 'needs_key';
    if (path.has(addon.id)) return 'needs';
    path.add(addon.id);
    const needs = addon.manifest?.needs.some(({ id }) => {
      const needed = addons.get(id);
      return !needed || effective(needed, path) !== 'on';
    });
    path.delete(addon.id);
    if (needs) return 'needs';
    return addon.installed.problem ? 'errored' : 'on';
  }

  function updateStates() {
    for (const addon of addons.values()) {
      if (!addon.installed) continue;
      const location = addon.installed.runsOn;
      addon.installed.problem = location?.where === 'machine' && location.machineId && !machineName(location.machineId)
        ? 'This sample machine is unavailable.' : undefined;
    }
    for (const addon of addons.values()) {
      if (!addon.installed) continue;
      addon.installed.effective = effective(addon);
      addon.installed.status = addon.installed.effective === 'on' && addon.manifest?.run?.where === 'machine'
        ? 'Running on the sample machine.' : undefined;
      addon.installed.missingNeeds = (addon.manifest?.needs ?? []).filter(({ id }) => {
        const needed = addons.get(id);
        return !needed || effective(needed) !== 'on';
      }).map(({ id }): AddonReference => ({ $typeName: 'lgtm.v1.AddonReference', id, name: nameOf(id) }));

      for (const seed of addon.manifest?.provides?.centers ?? []) {
        const key = addon.id + '/' + seed.id;
        let center = centers.get(key);
        const shown = addon.installed.effective === 'on';
        if (!center && shown) {
          center = create(CommandCenterSchema, {
            key, name: seed.name, by: addon.manifest?.by, origin: 'addon', seeded: true,
            scope: { kinds: seed.scope?.kinds },
            placements: seed.widgets.map(({ widget, size }) => ({ widget: widget.includes('/') ? widget : addon.id + '/' + widget, size })),
          });
          centers.set(key, center);
        }
        if (center) center.shown = shown;
      }
    }
  }

  for (const addon of addons.values()) {
    const sampleInstalled = !fresh && [releaseId, 'spend-by-repository', 'my-queue'].includes(addon.id);
    if (addon.id !== studioMcpId && !sampleInstalled) continue;
    const desired = sampleInstalled ? 'on' : 'off';
    addon.installed = installation(addon, desired);
    if (desired === 'on') approvedVersions.set(addon.id, addon.installed.version);
  }
  updateStates();
  const release = centers.get(releaseId + '/release');
  if (release) {
    release.scope!.repositoryIds = ['lgtm', 'billing-api'];
    release.placements.push({ $typeName: 'lgtm.v1.WidgetPlacement', widget: 'spend-by-repository/spend', size: 'M', columns: 0, height: 0 });
  }

  // All sample request ages share one clock so the order is stable for the session.
  const requests = sampleRequests.map(([title, kind, repository, project, agent, age, longWait], n) => ({
    id: 'sample-request-' + (n + 1), title, kind: kind === 'Errored start' ? 'failed' : kind.toLowerCase(), repository,
    repositoryId: Object.values(sampleRepositories).find((item) => item.name === repository)?.id ?? '',
    project, projectId: Object.values(sampleProjects).find((item) => item.name === project)?.id ?? '', agent,
    age, longWait: Boolean(longWait), answered: false, asked: timestampFromMs(now - duration[n]! * 60_000),
  }));
  const bars = {
    'studio/usage': [{ label: '5 hours', percent: 34, value: '34%' }, { label: 'This week', percent: 41, value: '41%' }],
    'spend-by-repository/spend': [
      { label: 'lgtm-studio', percent: 78, value: '31.2M' }, { label: 'billing-api', percent: 41, value: '16.4M' },
      { label: 'atlas-docs', percent: 12, value: '4.8M' },
    ],
  } as const;

  function registry(): WidgetEntry[] {
    const built = sampleWidgets.flatMap(({ key, name, addonId, sampleOnly }) => {
      const addon = addonId ? addons.get(addonId) : undefined;
      // Removing a local listing removes its widget record as well.
      if (addonId && !addon) return [];
      const widget = addon?.manifest?.provides?.widgets.find((item) => key === addon.id + '/' + item.id);
      const rows = (sampleWidgetRows[key] ?? []).map(([tone, text, end]) => ({
        tone: ({ run: 'working', bad: 'failed', ok: 'idle' } as Record<string, string>)[tone] ?? '', text, end,
      }));
      const sampleBars = bars[key as keyof typeof bars];
      return [create(WidgetEntrySchema, {
        key, name, addonId, sampleOnly, from: !addon ? name : addon.shipped ? nameOf(addon.id)
          : 'From ' + nameOf(addon.id) + ' · by ' + addon.manifest?.by,
        sizes: widget?.sizes ?? (key === attention ? ['M', 'L'] : allSizes),
        size: widget?.size ?? (key === attention ? 'L' : 'M'), view: widget?.view,
        available: !addon || addon.installed?.effective === 'on',
        sample: { rows, ...(key === attention && { requests }), ...(sampleBars && { bars: [...sampleBars] }) },
      })];
    });
    for (const addon of addons.values()) {
      if (sampleAddons.some((initial) => initial.id === addon.id)) continue;
      for (const widget of addon.manifest?.provides?.widgets ?? []) {
        built.push(create(WidgetEntrySchema, {
          key: addon.id + '/' + widget.id, name: widget.name, addonId: addon.id,
          from: 'From ' + nameOf(addon.id) + ' · by ' + addon.manifest?.by, sizes: widget.sizes, size: widget.size,
          view: widget.view, available: addon.installed?.effective === 'on',
        }));
      }
    }
    return built;
  }

  function catalog(): Omit<AddonCatalog, '$typeName'> {
    return { index, recommended: recommendedAddons.filter((id) => addons.has(id)), addons: [...addons.values()].map((a) => clone(AddonSchema, a)) };
  }

  function orderedCenters() {
    return [...centers.values()].sort((a, b) => Number(a.origin === 'person') - Number(b.origin === 'person'));
  }
  function home(): Omit<CommandCenters, '$typeName'> {
    return { centers: orderedCenters().map((center) => clone(CommandCenterSchema, center)), widgets: registry() };
  }

  // Capture before and after each synchronous mutation so watchers only see settled state.
  function mutate<T>(write: () => T): T {
    const before = new Map(catalog().addons.map((a) => [a.id, a]));
    const prior = new Map(orderedCenters().map((c) => [c.key, clone(CommandCenterSchema, c)]));
    const previousWidgets = registry();
    const result = write();
    updateStates();
    for (const addon of addons.values()) {
      const old = before.get(addon.id);
      if (!old || !equals(AddonSchema, old, addon)) addonWatch.send({ case: 'saved', value: clone(AddonSchema, addon) });
      before.delete(addon.id);
    }
    for (const id of before.keys()) addonWatch.send({ case: 'removedId', value: id });
    for (const center of orderedCenters()) {
      const old = prior.get(center.key);
      if (!old || !equals(CommandCenterSchema, old, center)) homeWatch.send({ case: 'saved', value: clone(CommandCenterSchema, center) });
      prior.delete(center.key);
    }
    for (const key of prior.keys()) homeWatch.send({ case: 'removedId', value: key });
    const widgets = registry();
    if (widgets.length !== previousWidgets.length || widgets.some((widget, i) => !equals(WidgetEntrySchema, widget, previousWidgets[i]!))) {
      homeWatch.send({ case: 'all', value: { $typeName: 'lgtm.v1.CommandCenters', ...home() } });
    }
    return result;
  }

  function installed(id: string): Addon & { installed: NonNullable<Addon['installed']> } {
    const addon = addons.get(id);
    if (!addon?.installed) throw missing('This add-on has not been added.');
    return addon as Addon & { installed: NonNullable<Addon['installed']> };
  }

  function activate(root: Addon, digest?: string, machineId?: string, revision?: string): Staged | undefined {
    const set = new Map<string, Addon>();
    function collect(addon: Addon) {
      if (set.has(addon.id)) return;
      if (addon.removal?.level === 'critical' || addon.needsStudio) throw refused('This add-on is blocked.');
      set.set(addon.id, addon);
      for (const { id } of addon.manifest?.needs ?? []) {
        const needed = addons.get(id);
        if (!needed) throw refused('The required add-on ' + id + ' was not found.');
        if (needed.installed?.effective !== 'on') collect(needed);
      }
    }
    collect(root);
    const version = revision ?? root.manifest?.version ?? '';
    const newGrants = [...set.values()].filter((addon) => approvedVersions.get(addon.id) !== (addon === root ? version : addon.manifest?.version));
    const activations = [...set.values()].map((addon) => ({ id: addon.id, name: nameOf(addon.id) }));
    const newPermissions = [...new Set(newGrants.flatMap((addon) => addon.manifest?.may ?? []))];
    const newNetwork = newGrants.flatMap((addon) => addon.manifest?.network ?? []);
    const movedProcess = machineId !== undefined && root.installed?.runsOn?.machineId !== machineId;
    const newProcesses = [...set.values()]
      .filter((a) => a.manifest?.run?.where === 'machine' && (newGrants.includes(a) || (a === root && movedProcess)))
      .map((a) => ({
        id: a.id, machineName: machineLocation((a === root ? machineId : undefined) ?? a.installed?.runsOn?.machineId).machineName,
      }));
    const keysNeeded = [...set.values()].filter((a) => a.manifest?.key && !a.installed?.key?.has).map((a) => a.id);
    const plan = { version, activations, newPermissions, newNetwork, newProcesses, keysNeeded };
    const needsApproval = set.size > 1 || newNetwork.length > 0 || newProcesses.length > 0 ||
      newPermissions.some((permission) => !permission.endsWith('.read')) || !addons.has(root.id) || root.offer?.asksForMore;
    if (needsApproval || digest) {
      const signature = JSON.stringify([plan, machineId, [...set.values()].map((item) => item.manifest?.version)]);
      let saved = approval.get(root.id);
      if (!digest && needsApproval) {
        if (saved?.signature !== signature) {
          saved = { signature, staged: create(StagedSchema, { ...plan, digest: sampleId() }) };
          approval.set(root.id, saved);
        }
        if (revision && root.installed) {
          const staged = saved.staged;
          mutate(() => { root.installed!.staged = staged; });
        }
        return saved.staged;
      }
      if (!saved || saved.signature !== signature || saved.staged.digest !== digest) {
        throw refused('The add-on approval has changed. Review it again.');
      }
    }
    mutate(() => {
      if (revision) {
        root.manifest!.version = revision;
        root.offer = undefined;
      }
      for (const addon of set.values()) {
        const desired = revision && addon === root ? root.installed?.desired ?? 'off' : 'on';
        addon.installed = installation(addon, desired, addon === root ? machineId : undefined);
        approvedVersions.set(addon.id, addon.installed.version);
        addons.set(addon.id, addon);
        sources.delete(addon.id);
        approval.delete(addon.id);
      }
    });
  }

  function localAddon(name: string, kind: string, origin: 'git' | 'folder' | 'template', sourceLabel: string, machineId?: string) {
    const id = 'sample-' + sampleId();
    const view = { from: 'requests', medium: { drawing: { case: 'list' as const, value: { text: '{title}', end: '{asked}' } } } };
    const addon = create(AddonSchema, {
      id, manifest: {
        schema: 1, id, name, kind, by: 'You', line: 'A sample add-on.', version: '0.1.0', studio: '>=0.1.0',
        may: kind === 'control' ? [] : ['requests.read'],
        ...(kind === 'control' && { run: { where: 'machine', node: '>=22', entry: 'process/main.js' } }),
        provides: kind === 'control' ? { bots: [{ id: 'bot', name, line: 'A sample bot.' }] } :
          kind === 'dashboard' ? { centers: [{ id: 'home', name, widgets: [{ widget: attention, size: 'L' }] }] } :
            { widgets: [{ id: 'requests', name, sizes: ['M'], size: 'M', view }] },
      },
    });
    addon.installed = installation(addon, 'off', machineId);
    Object.assign(addon.installed, { origin, sourceLabel, madeByMe: origin !== 'git' });
    return addon;
  }

  function saveLayout(center: CommandCenter) {
    const old = centers.get(center.key);
    if (!old) throw missing('This command center was not found.');
    const widgets = new Map(registry().map((widget) => [widget.key, widget]));
    const seen = new Set<string>();
    for (const placement of center.placements) {
      const widget = widgets.get(placement.widget);
      if (!widget?.sizes.includes(placement.size) || seen.has(placement.widget)) throw invalid('The widget or size is unavailable.');
      const { columns, height } = placement;
      const preset = ['L', 'M', 'S'].find((s, i) => columns >= [12, 6, 3][i]! && widget.sizes.includes(s));
      if (columns > 12 || (columns && preset !== placement.size) || (height && (height < 152 || height > 1200))) {
        throw invalid('The widget dimensions are unavailable.');
      }
      if (!widget.available && !old.placements.some((item) => item.widget === placement.widget && item.size === placement.size
        && item.columns === columns && item.height === height)) {
        throw invalid('Turn on the widget’s add-on before placing it.');
      }
      seen.add(placement.widget);
    }
    if (center.scope?.kinds.some((kind) => !['question', 'approval', 'merge', 'failed'].includes(kind))) {
      throw invalid('The scope contains an unknown request kind.');
    }
    mutate(() => {
      old.placements = center.placements;
      old.scope = center.scope ?? create(CommandCenterScopeSchema);
    });
  }

  function removePlacements(id: string, placements: WidgetPlacement[]) {
    return placements.filter(({ widget }) => !widget.startsWith(id + '/'));
  }

  return {
    register(router: ConnectRouter, needSession: (ctx: HandlerContext) => void) {
      router.service(AddonService, {
        async *watchAddons(_req, ctx) {
          needSession(ctx);
          yield* addonWatch.follow({ case: 'all', value: { $typeName: 'lgtm.v1.AddonCatalog', ...catalog() } }, ctx.signal);
        },
        addAddon({ id, approve }, ctx) {
          needSession(ctx);
          const addon = addons.get(id) ?? sources.get(id);
          if (!addon) throw missing('This add-on was not found.');
          return { staged: activate(addon, approve) };
        },
        addAddonFromSource({ package: downloaded, machineId, folder }, ctx) {
          needSession(ctx);
          const gitLink = downloaded?.gitLink;
          if (Boolean(gitLink) === Boolean(folder) || (folder && !machineId)) {
            throw invalid('Choose an HTTPS Git link or a folder on a machine.');
          }
          if (gitLink && !/^https:\/\/[^\s/]+\/[^\s]+$/.test(gitLink)) throw invalid('The Git link must use HTTPS.');
          const label = gitLink ?? folder!;
          const name = label.replace(/\/$/, '').split('/').at(-1)!.replace(/\.git$/, '').slice(0, 32);
          if (!name) throw invalid('The add-on source needs a name.');
          const addon = localAddon(name, 'widget', gitLink ? 'git' : 'folder', label, machineId);
          sources.set(addon.id, addon);
          return { id: addon.id, staged: activate(addon) };
        },
        createFromTemplate({ kind, name, machineId, folder }, ctx) {
          needSession(ctx);
          if (!['control', 'widget', 'dashboard'].includes(kind)) throw invalid('This template is unavailable.');
          const limit = kind === 'dashboard' ? 24 : kind === 'widget' ? 32 : 40;
          if (!name.trim() || name.trim().length > limit || !machineId || !folder.trim()) {
            throw invalid('Choose a name, machine and folder for the template.');
          }
          const addon = localAddon(name.trim(), kind, 'template', folder, machineId);
          mutate(() => addons.set(addon.id, addon));
          return { id: addon.id };
        },
        setAddonOn({ id, on, approve, machineId }, ctx) {
          needSession(ctx);
          const addon = installed(id);
          if (on) return { staged: activate(addon, approve, machineId) };
          mutate(() => { addon.installed.desired = 'off'; approval.delete(id); });
          return {};
        },
        saveAddonKey({ id, value }, ctx) {
          needSession(ctx);
          const addon = installed(id);
          const key = addon.manifest?.key;
          if (!key || !value.trim() || (key.pattern && !new RegExp(key.pattern).test(value))) throw invalid('Enter a valid key for this add-on.');
          mutate(() => {
            addon.installed.key = { $typeName: 'lgtm.v1.AddonKeyState', has: true, hint: value.length >= 20 ? value.slice(-4) : undefined };
          });
          return {};
        },
        removeAddonKey({ id }, ctx) {
          needSession(ctx);
          const addon = installed(id);
          if (!addon.manifest?.key) throw invalid('This add-on uses no key.');
          mutate(() => { addon.installed.key = { $typeName: 'lgtm.v1.AddonKeyState', has: false }; });
          return {};
        },
        reportAddonCatalog(_req, ctx) {
          needSession(ctx);
          const readAt = timestampFromMs(Math.max(Date.now(), Number(index.readAt!.seconds) * 1000 + index.readAt!.nanos / 1e6 + 1));
          index = { ...index, readAt };
          mutate(() => {
            const ci = addons.get('ci-runs');
            if (ci?.installed?.version === '2.0.1') {
              ci.offer = { $typeName: 'lgtm.v1.AddonOffer', version: '2.1.0', notes: 'Includes the latest run summaries.', asksForMore: false };
            }
          });
          addonWatch.send({ case: 'all', value: { $typeName: 'lgtm.v1.AddonCatalog', ...catalog() } });
          return {};
        },
        updateAddon({ id, approve }, ctx) {
          needSession(ctx);
          const addon = installed(id);
          if (!addon.offer) throw refused('No update is available for this add-on.');
          if (addon.installed.desired === 'off' && !addon.offer.asksForMore) {
            mutate(() => {
              addon.manifest!.version = addon.offer!.version;
              addon.installed.version = addon.offer!.version;
              addon.offer = undefined;
            });
            return {};
          }
          return { staged: activate(addon, approve, undefined, addon.offer.version) };
        },
        refreshFolderAddon({ id }, ctx) {
          needSession(ctx);
          const addon = installed(id);
          if (!addon.installed.madeByMe) throw invalid('This add-on came from another source.');
          return { errors: [] };
        },
        removeAddon({ id }, ctx) {
          needSession(ctx);
          const addon: Addon = installed(id);
          if (addon.id === studioMcpId) throw refused('The Studio MCP server cannot be removed.');
          mutate(() => {
            addon.installed = undefined;
            if (!addon.listed) addons.delete(id);
            approvedVersions.delete(id);
            approval.delete(id);
            for (const center of centers.values()) {
              if (center.key.startsWith(id + '/')) centers.delete(center.key);
              else center.placements = removePlacements(id, center.placements);
            }
          });
          return {};
        },
        listMcpCallers(_req, ctx) {
          needSession(ctx);
          return { callers: [...callers.values()].map((caller) => clone(McpCallerSchema, caller)) };
        },
        createMcpCaller({ name, permissions, projectIds }, ctx) {
          needSession(ctx);
          if (addons.get(studioMcpId)?.installed?.effective !== 'on') throw refused('Turn on the Studio MCP server first.');
          if (!name.trim()) throw invalid('Enter a name for the caller.');
          const caller = create(McpCallerSchema, {
            id: sampleId(), name: name.trim(), permissions, projectIds, created: timestampFromMs(Date.now()),
          });
          callers.set(caller.id, caller);
          return { caller: clone(McpCallerSchema, caller), token: 'sample-' + sampleId() };
        },
        revokeMcpCaller({ id }, ctx) {
          needSession(ctx);
          callers.delete(id);
          return {};
        },
      });

      router.service(HomeService, {
        async *watchCommandCenters(_req, ctx) {
          needSession(ctx);
          yield* homeWatch.follow({ case: 'all', value: { $typeName: 'lgtm.v1.CommandCenters', ...home() } }, ctx.signal);
        },
        saveCommandCenter({ center }, ctx) {
          needSession(ctx);
          if (!center) throw invalid('Choose a command center.');
          saveLayout(center);
          return {};
        },
        createCommandCenter({ name }, ctx) {
          needSession(ctx);
          const label = name.trim();
          if (!label || label.length > 24) throw invalid('Enter a command center name of 1 to 24 characters.');
          const key = 'own/' + sampleId();
          mutate(() => centers.set(key, create(CommandCenterSchema, {
            key, name: label, by: 'you', origin: 'person', shown: true, seeded: true, scope: {},
          })));
          return { key };
        },
        deleteCommandCenter({ key }, ctx) {
          needSession(ctx);
          const center = centers.get(key);
          if (!center) throw missing('This command center was not found.');
          if (center.origin !== 'person') throw refused('Only a command center you made can be deleted.');
          mutate(() => centers.delete(key));
          return {};
        },
      });
    },
  };
}
