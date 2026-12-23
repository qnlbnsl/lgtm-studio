import { useEffect, useState } from 'preact/hooks';
import type { RegistryAgent } from '@lgtm/api/signins';
import { Code, ConnectError } from '@connectrpc/connect';
import { signInsOffered } from './signins';
import { reason, type SessionScope } from './sync';

// Existing account and installation records keep their original identifiers.
const existingIds: Record<string, string> = { 'claude-acp': 'claude', 'codex-acp': 'codex', 'antigravity-acp': 'antigravity' };
export const harnessId = (entry: RegistryAgent): string => existingIds[entry.id] ?? entry.id;

export function useRegistry(scope: SessionScope | null) {
  const [agents, setAgents] = useState<RegistryAgent[]>([]);
  const [loaded, setLoaded] = useState(false);
  const [error, setError] = useState('');
  const available = signInsOffered();
  const [revision, retry] = useState(0);
  useEffect(() => {
    setAgents([]);
    setError('');
    setLoaded(false);
    if (!scope || !available) return;
    const controller = new AbortController();
    const signal = AbortSignal.any([scope.signal, controller.signal]);
    void scope.clients.signIns.listRegistryAgents({}, { signal }).then((reply) => {
      if (!signal.aborted) { setAgents(reply.agents); setLoaded(true); }
    }).catch((failure: unknown) => {
      if (signal.aborted) return;
      if (ConnectError.from(failure).code !== Code.Unimplemented) setError(reason(failure));
      setLoaded(true);
    });
    return () => controller.abort();
  }, [scope, revision, available]);
  return { agents, loaded, loading: !!scope && available && !loaded, error, retry: () => retry((n) => n + 1) };
}
