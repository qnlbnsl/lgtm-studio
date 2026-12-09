import { compactEdits } from '../model-policy';
import { create, toJsonString } from '@bufbuild/protobuf';
import { Code, ConnectError } from '@connectrpc/connect';
import { useEffect, useReducer } from 'preact/hooks';
import { ModelDefaultsScopeSchema, SetModelDefaultsRequestSchema, type ModelDefaultsScope,
  type ModelDefaultsEdit, type ResolvedModelDefaults, type SetModelDefaultsRequest } from '@lgtm/api/model_defaults';
import { actionOptions, requestKey } from './agent-actions';
import { agentActionUnresolved } from './agent-copy';
import { captureSession, expireSession, followWatch, reason, type SessionScope } from './sync';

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
        if (!draft.edits.length && !draft.saving) draft.base = view;
        render(0);
      }
    });
    return () => feed.controller.abort();
  }, [session, id, machineId, projectId, reload]);
  const stage = (edits: ModelDefaultsEdit[]) => { draft.edits = compactEdits([...draft.edits, ...edits]); render(0); };
  const discard = () => { draft.edits = []; draft.base = draft.latest; draft.pending = undefined; draft.error = ''; render(0); };
  const rebase = () => { draft.base = draft.latest; draft.pending = undefined; draft.error = ''; render(0); };
  const save = async (initialFill = false, acknowledge = false) => {
    if (!session?.isCurrent() || !draft.base || draft.saving) return false;
    const base = draft.base;
    const body: SetModelDefaultsRequest = create(SetModelDefaultsRequestSchema, { scope: base.scope, baseRevision: base.local?.revision,
      previewSources: base.sources, edits: draft.edits, initialFill,
      acknowledgedListVersion: acknowledge ? base.sources?.listVersion : undefined });
    const json = toJsonString(SetModelDefaultsRequestSchema, body);
    draft.pending = draft.pending?.json === json ? draft.pending : { json, key: requestKey() };
    draft.saving = true; draft.error = ''; render(0);
    try {
      const reply = await session.clients.settings.setModelDefaults(body, { ...actionOptions(session, draft.pending.key, session.signal), timeoutMs: 30_000 });
      if (!session.isCurrent()) return false;
      draft.base = reply.view; draft.latest = reply.view; draft.edits = []; draft.pending = undefined;
      return true;
    } catch (error) {
      expireSession(session, error);
      if (!agentActionUnresolved(error)) draft.pending = undefined;
      const code = ConnectError.from(error).code;
      if (code === Code.PermissionDenied) draft.readOnly = true;
      draft.error = code === Code.Aborted || code === Code.FailedPrecondition
        ? 'Model settings changed elsewhere. Review the latest choices.' : 'Your model choices were not saved. Try again. ' + reason(error);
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
  if (draft) { draft.edits = []; draft.base = draft.latest; draft.pending = undefined; draft.error = ''; }
}
