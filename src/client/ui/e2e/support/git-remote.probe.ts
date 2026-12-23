import { unmount } from '../../src/app';
import { checkoutView, loadStatus, refreshGit } from '../../src/server/checkouts';
import { captureSession } from '../../src/server/sync';

const root = document.createElement('div');
root.id = 'app';
document.body.append(root);
await import('../../src/main');

const probe = {
  ready: () => !!captureSession(),
  loadStatus,
  refreshGit,
  head: (key: string) => checkoutView(key).status?.head,
  stop: () => unmount(root),
};

declare global { interface Window { gitRemoteProbe: typeof probe } }
window.gitRemoteProbe = probe;
