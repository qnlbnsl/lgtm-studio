import { prepare, connect } from './runtime';
export async function demo(options: { theme?: string; route?: string; server?: any } = {}) {
  prepare(options.theme, options.route);
  const { store } = await import('../../../client/ui/src/lib');
  const { emptyState } = await import('../../../client/ui/src/data');
  const { connect: connectSession, captureSession, start, stop } = await import('../../../client/ui/src/server/sync');
  store.state = emptyState();
  if (options.server) {
    connect(options.server);
    start(() => {});
    await connectSession('/');
    if (!captureSession()) throw new Error('Sample session did not connect');
    return { store, session: captureSession(), stop };
  }
  return { store, session: null };
}
