import { SettingsService } from '@lgtm/api/settings';
import type { ConnectRouter } from '@connectrpc/connect';

type EditorChoice = { selection?: { modelId?: string; effortId?: string } };
type ViewMessage = { change?: { value?: { views?: { previews?: { editorChoices?: EditorChoice[] }[] }[] } } };

type RpcCall = (...args: unknown[]) => unknown;

/** Make one editor choice expose only Medium effort for a focused nearest-effort walk. */
export function withGpt61MediumOnly(router: ConnectRouter): ConnectRouter {
  return new Proxy(router, {
    get(target, property, receiver) {
      if (property !== 'rpc') return Reflect.get(target, property, receiver) as unknown;
      const original = (Reflect.get(target, property, target) as RpcCall).bind(target) as RpcCall;
      return (...args: unknown[]) => {
        if (args[0] !== SettingsService.method.watchModelDefaults) return original(...args);
        const handler = args[1] as (...handlerArgs: unknown[]) => AsyncIterable<ViewMessage>;
        args[1] = async function* (...handlerArgs: unknown[]) {
          for await (const message of handler(...handlerArgs)) {
            for (const view of message.change?.value?.views ?? []) {
              for (const preview of view.previews ?? []) {
                preview.editorChoices = (preview.editorChoices ?? []).filter((choice) =>
                  choice.selection?.modelId !== 'gpt-6.1-sol' || choice.selection.effortId !== 'high');
              }
            }
            yield message;
          }
        };
        return original(...args);
      };
    },
  });
}
