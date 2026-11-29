import type { CallOptions } from '@connectrpc/connect';
import type { SessionScope } from './sync';

// This is a stub of the test writer.
export function requestKey(): string {
  return '';
}

// This is a stub of the test writer.
export function actionOptions(_scope: SessionScope, _key: string, _signal: AbortSignal): CallOptions {
  return {};
}
