import { compactEdits, configuredGroup, configuredLadder, keyId, sameLadder, slotId } from '../model-policy';
import { create, fromJsonString, toJsonString } from '@bufbuild/protobuf';
import { Code, ConnectError } from '@connectrpc/connect';
import { useEffect, useReducer } from 'preact/hooks';
import { ModelDefaultsScopeSchema, SetModelDefaultsRequestSchema, type ModelDefaultsScope,
  type ModelDefaultsEdit, type ResolvedModelDefaults, type SetModelDefaultsRequest, type TeamModelProfile } from '@lgtm/api/model_defaults';
import { actionOptions, requestKey } from './agent-actions';
import { captureSession, expireSession, followWatch, reason, type SessionScope } from './sync';
import { t } from '../texts';

export const modelScope = (projectId?: string, repositoryId?: string) => create(ModelDefaultsScopeSchema, {
  target: projectId ? { case: 'projectId', value: projectId } : repositoryId ? { case: 'repositoryId', value: repositoryId } : { case: 'serviceId', value: 'service' },
});
interface Draft {
  base?: ResolvedModelDefaults;
  latest?: ResolvedModelDefaults;
  edits: ModelDefaultsEdit[];
  error: string;
  saving: boolean;
  pending?: { json: string; key: string };
  readOnly?: boolean;
}
const sessions = new WeakMap<SessionScope, Map<string, Draft>>();
const blank = (): Draft => ({ edits: [], error: '', saving: false });

/** Drafts survive Back to Agents, but never cross a user session or editing scope. */
export function useModelDefaults(target: ModelDefaultsScope, machineId = '', projectId = '') {
  const session = captureSession();
  const [, render] = useReducer((n: number) => n + 1, 0);
  const [reload, restart] = useReducer((n: number) => n + 1, 0);
  const id = `${target.target.case}/${target.target.value}`;
  let map = session && sessions.get(session);
  if (session && !map) { map = new Map(); sessions.set(session, map); }
  let held = map?.get(id);
  if (!held) { held = blank(); map?.set(id, held); }
  const draft = held;
  useEffect(() => {
    if (!session) return;
    const feed = { controller: new AbortController() };
    void followWatch(session, feed, async function* (signal) {
      try {
        for await (const frame of session.clients.settings.watchModelDefaults({ scope: target,
          targetMachineId: machineId || undefined, previewProjectId: projectId || undefined }, { signal })) {
          draft.error = '';
          yield frame;
        }
      } catch (error) {
        if (!signal.aborted) { draft.error = reason(error); render(0); }
        throw error;
      }
    }, (_, { change }) => {
      const view = change.case === 'all' ? change.value.views[0] : change.case === 'saved' ? change.value : undefined;
      if (view) {
        draft.latest = view;
        if (!draft.edits.length && !draft.saving && !draft.pending) draft.base = view;
        render(0);
      }
    });
    return () => feed.controller.abort();
  }, [session, id, machineId, projectId, reload]);
  const stage = (edits: ModelDefaultsEdit[]) => {
    if (draft.pending || draft.readOnly || draft.saving) return;
    const compact = compactEdits([...draft.edits, ...edits]);
    // Returning a choice to its saved value clears its draft entry. A reset-all
    // batch deliberately rebuilds the service slots, so retain that whole batch.
    draft.edits = !draft.base || compact.some((e) => e.change.case === 'resetAll') ? compact : compact.filter(({ change: c }) => {
      if (c.case === 'groupSlot') return !sameLadder(c.value.ladder, configuredGroup(draft.base!, c.value).ladder);
      if (c.case === 'workOverride' && c.value.key) return !sameLadder(c.value.ladder, configuredLadder(draft.base!, c.value.key).ladder);
      if (c.case === 'resetGroup') return draft.base!.local?.groupSlots.some((s) => slotId(s) === slotId(c.value));
      if (c.case === 'resetWork') return draft.base!.local?.workOverrides.some((w) => keyId(w.key) === keyId(c.value));
      return true;
    });
    render(0);
  };
  const discard = () => { if (draft.pending) return; draft.edits = []; draft.base = draft.latest; draft.error = ''; render(0); };
  const rebase = () => { if (draft.pending) return; draft.base = draft.latest; draft.error = ''; render(0); };
  const save = async (initialFill = false, acknowledge = false, teamModel?: TeamModelProfile) => {
    if (!session?.isCurrent() || !draft.base || draft.saving) return false;
    if (teamModel && (draft.edits.length || draft.pending)) return false;
    const base = draft.base;
    // An unresolved operation owns its immutable body and key until a definitive reply.
    // Watch updates and conflict review must never turn a retry into a second write.
    const body: SetModelDefaultsRequest = draft.pending ? fromJsonString(SetModelDefaultsRequestSchema, draft.pending.json) : create(SetModelDefaultsRequestSchema, { scope: base.scope, baseRevision: base.local?.revision,
      previewSources: base.sources, edits: draft.edits, initialFill, teamModel,
      acknowledgedListVersion: acknowledge ? base.sources?.listVersion : undefined });
    const json = toJsonString(SetModelDefaultsRequestSchema, body);
    draft.pending ??= { json, key: requestKey() };
    draft.saving = true; draft.error = ''; render(0);
    try {
      const reply = await session.clients.settings.setModelDefaults(body, { ...actionOptions(session, draft.pending.key, session.signal), timeoutMs: 30_000 });
      if (!session.isCurrent()) return false;
      // Large saves return a bounded receipt; the watch supplies the full
      // projection. Keep available display data until that replacement arrives.
      const prior = draft.latest ?? base;
      const saved = reply.view;
      draft.base = saved?.local ? { ...saved,
        teamModels: prior.teamModels, modelNames: prior.modelNames,
        guide: saved.guide.length ? saved.guide : prior.guide,
        previews: saved.previews.length ? saved.previews : prior.previews,
        inherited: saved.inherited.length ? saved.inherited : prior.inherited,
        suggestedUpdates: saved.suggestedUpdates.length ? saved.suggestedUpdates : prior.suggestedUpdates,
      } : undefined;
      draft.latest = draft.base; draft.edits = []; draft.pending = undefined;
      restart(0);
      return true;
    } catch (error) {
      expireSession(session, error);
      const code = ConnectError.from(error).code;
      // A transport or internal failure does not prove that the transaction rolled back.
      if (![Code.Canceled, Code.Unknown, Code.DeadlineExceeded, Code.Internal, Code.Unavailable, Code.DataLoss].includes(code)) draft.pending = undefined;
      if (code === Code.PermissionDenied) draft.readOnly = true;
      draft.error = code === Code.Aborted || code === Code.FailedPrecondition
        ? t('server.model_defaults.use_model_defaults.model_settings_changed_elsewhere_review_the') : t('server.model_defaults.use_model_defaults.your_model_choices_were_not_saved', { reason: reason(error) });
      return false;
    } finally { draft.saving = false; render(0); }
  };
  return { ...draft, session, stage, discard, rebase, save, refresh: () => restart(0),
    changedElsewhere: !!draft.edits.length && !!draft.latest && !!draft.base &&
      toJsonString(SetModelDefaultsRequestSchema, create(SetModelDefaultsRequestSchema, { previewSources: draft.base.sources })) !==
      toJsonString(SetModelDefaultsRequestSchema, create(SetModelDefaultsRequestSchema, { previewSources: draft.latest.sources })),
  };
}

export function hasModelDraft(session: SessionScope | null, target = modelScope()): boolean {
  return !!session && !!sessions.get(session)?.get(`${target.target.case}/${target.target.value}`)?.edits.length;
}
export function discardModelDraft(session: SessionScope | null, target = modelScope()): void {
  const draft = session && sessions.get(session)?.get(`${target.target.case}/${target.target.value}`);
  if (draft && !draft.pending) { draft.edits = []; draft.base = draft.latest; draft.error = ''; }
}
