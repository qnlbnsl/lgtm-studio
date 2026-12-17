// Sample projections from the shipped 2026-12-08.1 evaluation. The fixture is independent of the Go server.
// This in-memory resolver only animates invented sample availability. Production resolution stays on the server.
import { clone, create, fromJsonString, toJsonString } from '@bufbuild/protobuf';
import { Code, ConnectError, type ConnectRouter, type HandlerContext } from '@connectrpc/connect';
import { SettingsService } from '@lgtm/api/settings';
import { ModelDefaultsScopeSchema, ModelLadderSourceSchema, ModelRungRejectionSchema, ModelPlacementSchema, WatchModelDefaultsRequestSchema, ModelOrigin, ModelRejectionCode as R, ResolvedModelDefaultsSchema,
  ScopedModelOverridesSchema, SetModelDefaultsRequestSchema, ModelSourceRevisionsSchema, type ModelDefaultsScope, type ModelGroupSlot,
  type ModelWorkKey, type ModelLadderSource, type ModelScopeFallback, type ScopedModelOverrides,
  type WatchModelDefaultsRequest, type ModelLadder, type ModelLaunchPreview, type ModelRungRejection,
} from '@lgtm/api/model_defaults';
import fixture from './model-sample.json' with { type: 'json' };
// Frozen sample permissions from the same shipped release. Production supplies these in its projection.
import editorFixture from './model-editor-sample.json' with { type: 'json' };
import { sampleProjects } from './identifiers.ts';

const base = () => fromJsonString(ResolvedModelDefaultsSchema, JSON.stringify(fixture));
const editorSample = fromJsonString(ResolvedModelDefaultsSchema, JSON.stringify(editorFixture));
const keyId = (k?: ModelWorkKey) => k && `${k.workKind}/${k.workArea}/${k.complexity}`;
const slotId = (s: ModelGroupSlot) => `${s.group}/${s.workArea}/${s.complexity}`;
const groupFor = (k: ModelWorkKey) => k.workKind <= 3 ? 1 : k.workKind - 2;
const slotMatches = (s: ModelGroupSlot, k: ModelWorkKey) => s.group === groupFor(k) && s.complexity === k.complexity &&
  (s.workArea === 2 || s.workArea === k.workArea);
const scope = (kind: 'serviceId' | 'projectId' | 'repositoryId', value: string) => create(ModelDefaultsScopeSchema, { target: { case: kind, value } });
const scopeId = (s?: ModelDefaultsScope) => `${s?.target.case}/${s?.target.value}`;

export function sampleModels(initialHarnesses = ['claude', 'codex']) {
  let harnesses = initialHarnesses;
  let revision = 1n;
  let filled = false;
  const records = new Map<string, ScopedModelOverrides>();
  const watchers = new Set<() => void>();
  const replays = new Map<string, { json: string; view: ReturnType<typeof base> }>();
  const local = (target: ModelDefaultsScope) => {
    const id = scopeId(target);
    if (!records.has(id)) records.set(id, create(ScopedModelOverridesSchema, { scope: target, revision: 1n }));
    return records.get(id)!;
  };
  const notify = () => { revision++; for (const w of watchers) w(); };
  const view = (req: WatchModelDefaultsRequest) => {
    const target = req.scope ?? scope('serviceId', 'service');
    const out = base();
    out.scope = target;
    out.local = clone(ScopedModelOverridesSchema, local(target));
    const project = Object.values(sampleProjects).find((p) => p.id === (req.previewProjectId || (target.target.case === 'projectId' ? target.target.value : '')));
    const repositoryId = target.target.case === 'repositoryId' ? target.target.value : project?.repositoryId;
    const lower = [
      ...(target.target.case === 'projectId' && repositoryId ? [scope('repositoryId', repositoryId)] : []),
      ...(target.target.case !== 'serviceId' ? [scope('serviceId', 'service')] : []),
    ];
    out.inherited = lower.map((s) => clone(ScopedModelOverridesSchema, local(s)));
    out.previewProjectId = req.previewProjectId ?? '';
    if (req.previewProjectId) out.inherited.unshift(clone(ScopedModelOverridesSchema, local(scope('projectId', req.previewProjectId))));
    out.sources!.inventoryRevision = `sample-${revision}`;
    out.sources!.serviceRevision = local(scope('serviceId', 'service')).revision;
    out.sources!.repositoryRevision = repositoryId ? local(scope('repositoryId', repositoryId)).revision : 0n;
    out.sources!.projectRevision = target.target.case === 'projectId' ? local(target).revision : 0n;
    out.signedInHarnesses = [...harnesses];
    out.guide = out.guide.filter((cell) => harnesses.includes(cell.harness));
    out.suggestedUpdates.forEach((s) => { s.ladder!.rungs = s.ladder!.rungs.filter((r) => harnesses.includes(r.selection!.harness)); });
    const keys = [...new Map(base().guide.map((c) => [keyId(c.key), c.key!])).values()];
    out.previews = keys.map((key): ModelLaunchPreview => {
      const editorChoices = editorSample.previews.find((p) => p.key?.workKind === key.workKind)?.editorChoices.filter((c) => harnesses.includes(c.selection!.harness)) ?? [];
      const fallbacks: ModelScopeFallback[] = [];
      const scopes = req.previewProjectId ? [out.inherited[0]!, out.local!, ...out.inherited.slice(1)] : [out.local!, ...out.inherited];
      const attempts: { ladder?: ModelLadder; source: ModelLadderSource }[] = scopes.flatMap((s) => {
        const w = s.workOverrides.find((w) => keyId(w.key) === keyId(key));
        const g = s.groupSlots.find((g) => slotMatches(g, key));
        return w || g ? [{ ladder: w?.ladder ?? g?.ladder, source: create(ModelLadderSourceSchema, { scope: s.scope, scopeRevision: s.revision, workOverrideKey: w?.key, groupSlot: g }) }] : [];
      });
      attempts.push({ ladder: out.suggestedUpdates.find((s) => slotMatches(s, key))?.ladder, source: create(ModelLadderSourceSchema) });
      for (const a of attempts) {
        const rejections: ModelRungRejection[] = [];
        for (const [i, r] of (a.ladder?.rungs ?? []).entries()) {
          if (!harnesses.includes(r.selection!.harness)) { rejections.push(create(ModelRungRejectionSchema, { rungId: r.rungId, rank: i + 1, code: R.NO_SIGN_IN, detail: 'This harness is not signed in.' })); continue; }
          const resolution = create(ResolvedModelDefaultsSchema, { previews: [{ key, resolution: { key, selection: r.selection, winningSource: a.source, rungRank: i + 1,
            sources: { ...out.sources!, projectRevision: req.previewProjectId ? local(scope('projectId', req.previewProjectId)).revision : out.sources!.projectRevision },
            placement: create(ModelPlacementSchema, { machineId: req.targetMachineId || 'workstation', signInId: 'sample-account' }), rejections, scopeFallbacks: fallbacks } }] }).previews[0]!;
          resolution.editorChoices = editorChoices;
          return resolution;
        }
        if (a.source.scope) fallbacks.push(create(ResolvedModelDefaultsSchema, { previews: [{ resolution: { scopeFallbacks: [{ source: a.source,
          rejections: rejections.length ? rejections : [create(ModelRungRejectionSchema, { code: R.NO_CONFIGURED_RUNGS, detail: 'This override has no configured model.' })] }] } }] }).previews[0]!.resolution!.scopeFallbacks[0]!);
      }
      return create(ResolvedModelDefaultsSchema, { previews: [{ key, editorChoices, resolution: { key, failure: R.NO_ELIGIBLE_RUNG, scopeFallbacks: fallbacks } }] }).previews[0]!;
    });
    return out;
  };
  return {
    view,
    setHarnesses(next: string[]) { if (JSON.stringify(next) !== JSON.stringify(harnesses)) { harnesses = [...next]; notify(); } },
    register(router: ConnectRouter, needSession: (ctx: HandlerContext) => void) {
      router.rpc(SettingsService.method.watchModelDefaults, async function* (req, ctx) {
        needSession(ctx);
        let dirty = true;
        let wake = () => {};
        const changed = () => { dirty = true; wake(); };
        watchers.add(changed);
        ctx.signal.addEventListener('abort', changed);
        try {
          while (!ctx.signal.aborted) {
            if (dirty) { dirty = false; yield { change: { case: 'all' as const, value: { views: [view(req)] } } }; }
            await new Promise<void>((resolve) => { wake = resolve; if (dirty || ctx.signal.aborted) resolve(); });
          }
        } finally { watchers.delete(changed); ctx.signal.removeEventListener('abort', changed); }
      });
      router.rpc(SettingsService.method.setModelDefaults, (req, ctx) => {
        needSession(ctx);
        const key = ctx.requestHeader.get('Lgtm-Request-Key');
        if (!key || !req.scope) throw new ConnectError('The model edit needs a request key and scope.', Code.InvalidArgument);
        const json = toJsonString(SetModelDefaultsRequestSchema, req);
        const replay = replays.get(key);
        if (replay) {
          if (replay.json !== json) throw new ConnectError('This request key belongs to another edit.', Code.InvalidArgument);
          return { view: replay.view };
        }
        const stored = local(req.scope);
        if (stored.revision !== req.baseRevision) throw new ConnectError('Model settings changed elsewhere.', Code.Aborted);
        const current = view(create(WatchModelDefaultsRequestSchema, { scope: req.scope }));
        if (!req.previewSources || toJsonString(ModelSourceRevisionsSchema, current.sources!) !== toJsonString(ModelSourceRevisionsSchema, req.previewSources)) throw new ConnectError('Model availability changed.', Code.FailedPrecondition);
        if (req.initialFill && !filled) { stored.groupSlots = current.suggestedUpdates; filled = true; }
        for (const { change: c } of req.edits) {
          if (c.case === 'contextPolicy') stored.contextPolicy = c.value;
          if (c.case === 'resetAll') { stored.groupSlots = []; stored.workOverrides = []; }
          if (c.case === 'groupSlot' || c.case === 'resetGroup') {
            stored.groupSlots = stored.groupSlots.filter((s) => slotId(s) !== slotId(c.value));
            if (c.case === 'groupSlot') stored.groupSlots.push(c.value);
          }
          if (c.case === 'workOverride' || c.case === 'resetWork') {
            stored.workOverrides = stored.workOverrides.filter((w) => keyId(w.key) !== keyId(c.case === 'workOverride' ? c.value.key : c.value));
            if (c.case === 'workOverride') stored.workOverrides.push(c.value);
          }
        }
        stored.revision++;
        for (const g of stored.groupSlots) if (g.ladder) { g.ladder.origin = req.initialFill ? ModelOrigin.INITIAL_FILL : ModelOrigin.USER_EDIT; }
        notify();
        const saved = view(create(WatchModelDefaultsRequestSchema, { scope: req.scope }));
        for (const preview of saved.previews) preview.editorChoices = [];
        replays.set(key, { json, view: saved });
        return { view: saved };
      });
    },
  };
}
