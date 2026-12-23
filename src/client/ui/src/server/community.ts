// Community add-ons on this device. The desktop holds the switch and downloads the packages, so
// neither follows the account to another computer. Without a desktop, community add-ons stay off.
import { notify } from '../lib';
import { t } from '../texts';

export interface AddonFile { gitLink: string; commit: string; sha256: string; manifest: string }
type Pin = Pick<AddonFile, 'gitLink' | 'commit' | 'sha256'>;
type Reply = Partial<AddonFile> & { on?: boolean; reason?: string; error?: string; state?: string; list?: string };

declare global {
  interface Window { studioAddons?: { command(action: string, value?: unknown): Promise<Reply | undefined> } }
}

export interface Community { offered: boolean; on: boolean; reason?: string }
const absent: Community = { offered: false, on: false };
let current: Community | undefined;
/** How long a page with community add-ons must keep working before its start counts as good. */
const SETTLED = 10_000;

const bridge = () => typeof window === 'undefined' ? undefined : window.studioAddons;
export const isCommunity = (addonId: string) => !/^studio(?:-|$)/.test(addonId);

async function command(action: string, value?: unknown): Promise<Reply> {
  const reply = await bridge()?.command(action, value).catch(() => undefined);
  if (!reply) throw new Error(t('addons.community.desktop_only'));
  if (reply.error) throw new Error(reply.error);
  return reply;
}

function take({ on, reason }: Reply) {
  current = { offered: true, on: on === true, reason };
  notify();
}

/** The switch of this device. It counts as off until the desktop has answered. */
export function community(): Community {
  if (current) return current;
  if (!bridge()) return absent;
  current = { offered: true, on: false };
  void command('status').then((reply) => {
    take(reply);
    if (!reply.on) return;
    const ready = () => void command('ready').catch(() => {});
    setTimeout(ready, SETTLED);
    addEventListener('pagehide', ready, { once: true });
  }, () => {});
  return current;
}

export const setCommunity = async (on: boolean) => take(await command('set', on));

export const downloadList = () => command('list');
export const downloadPackage = async (from: Pin | { gitLink: string }) => {
  const { gitLink, commit, sha256, manifest } = await command('package', from) as AddonFile;
  return { gitLink, commit, sha256, manifest: new TextEncoder().encode(manifest) };
};
