// A tab that shows the bare page of a preview. The page belongs to the site, so it cannot renew its
// own frame. The window of Studio that opened it does, until the tab is gone.
import { Code, ConnectError } from '@connectrpc/connect';
import { toast } from '../actions';
import { t } from '../texts';
import { openPreview, releasePreview, type PreviewFrame, type SessionScope } from './sync';

const RENEW = 120_000;
// The tabs that the owner's own browser holds for the desktop, by preview. Their end is not visible here.
const outside = new Map<string, () => void>();

/** Opens the site of a running preview in a tab of its own. The click must call this directly. */
export async function openPreviewTab(scope: SessionScope, id: string): Promise<void> {
  // The desktop hands an address to the owner's browser and gets no window back.
  const desktop = !!window.studioDesktop;
  const tab = desktop ? null : window.open('', '_blank');
  if (!desktop && !tab) throw new Error(t('browser.browser_page.new_tab_blocked'));
  let frame: PreviewFrame;
  try {
    if (tab) tab.opener = null;
    frame = await openPreview(scope, id, '', true);
  } catch (e) {
    tab?.close();
    throw e;
  }
  if (tab) {
    // The link belongs to the empty tab, so the site learns nothing about Studio's address.
    const link = tab.document.createElement('a');
    link.href = frame.url;
    link.rel = 'noreferrer';
    link.click();
  } else window.open(frame.url, '_blank', 'noopener,noreferrer');
  follow(scope, id, frame.id, tab);
}

function follow(scope: SessionScope, id: string, frame: string, tab: Window | null): void {
  let renewed = Date.now();
  let stopped = false;
  const stop = () => { stopped = true; window.clearInterval(timer); };
  const release = () => { stop(); void releasePreview(scope, frame); };
  // A hidden window of Studio runs this about once a minute, which is well inside the lease.
  const timer = window.setInterval(() => {
    if (!scope.isCurrent()) { stop(); return; }
    // A page that isolates itself, such as a sign-in page, also reads as closed. The server therefore
    // keeps a released tab until its lease ends or another viewer needs the port.
    if (tab?.closed) { release(); return; }
    if (Date.now() - renewed < RENEW) return;
    renewed = Date.now();
    openPreview(scope, id, frame).catch(async (error) => {
      if (stopped || !scope.isCurrent() || ConnectError.from(error).code !== Code.NotFound) return;
      // A server restart loses the frame. Keep this viewer counted without
      // navigating an external tab that may now hold unsaved work.
      try {
        const replacement = await openPreview(scope, id, '', true);
        if (stopped || tab?.closed) return releasePreview(scope, replacement.id);
        frame = replacement.id;
        toast(t('browser.browser_page.lost_tab'));
      } catch (e) {
        const code = ConnectError.from(e).code;
        if (code === Code.NotFound || code === Code.FailedPrecondition) stop();
      }
    });
  }, 1000);
  if (tab) return;
  outside.get(id)?.();
  outside.set(id, release);
}
