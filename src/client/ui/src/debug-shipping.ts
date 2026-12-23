// Temporary desktop-only diagnostic hooks. This module opens no connection.
// Removing it and its installation call restores ordinary website behavior.
export function installDebugShipping(target: Window = window): () => void {
  if (new URL(target.location.href).searchParams.get('lgtmDesktopDebug') !== 'on') return () => {};
  const describe = (value: unknown, seen = new Set<unknown>()): string => {
    if (value instanceof Error) {
      if (seen.has(value)) return '[circular error cause]';
      seen.add(value);
      return (value.stack || `${value.name}: ${value.message}`) + (value.cause === undefined ? '' : `\nCaused by: ${describe(value.cause, seen)}`);
    }
    if (typeof value === 'string') return value;
    try { return JSON.stringify(value) ?? String(value); } catch { return String(value); }
  };
  const error = (event: ErrorEvent) => {
    if (event.error) console.error(describe(event.error));
    else console.error(`${event.message}\n    at ${event.filename}:${event.lineno}:${event.colno}`);
  };
  const rejection = (event: PromiseRejectionEvent) => console.error(`Unhandled rejection: ${describe(event.reason)}`);
  target.addEventListener('error', error);
  target.addEventListener('unhandledrejection', rejection);
  return () => { target.removeEventListener('error', error); target.removeEventListener('unhandledrejection', rejection); };
}
