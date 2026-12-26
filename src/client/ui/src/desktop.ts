import { t } from './texts';
// What the desktop offers its own window. A page outside the desktop has none of it.
export type DesktopAction = 'list' | 'personal' | 'server' | 'stop' | 'computer' | 'enroll' | 'update' | 'later';
export interface DesktopReply { error?: string; [field: string]: unknown }
/** The computer that the desktop runs on, and the machine it is on the server of this window. */
export interface DesktopComputer { hostName?: string; hostKey?: string; runnerId?: string; running?: boolean; error?: string }
/** A newer LGTM Studio: one to download, or one that is installed and starts after a restart. */
export interface DesktopUpdate { version: string; installed: boolean }

declare global {
  interface Window {
    studioDesktop?: {
      /** What this window shows: the choice of an installation, Personal, or a server. */
      site: 'choice' | 'personal' | 'server';
      command(action: DesktopAction, value?: unknown): Promise<DesktopReply | undefined> | undefined;
      listen(callback: (state: { update?: DesktopUpdate }) => void): () => void;
    };
  }
}

export const desktopSite = () => typeof window === 'undefined' ? undefined : window.studioDesktop?.site;

/** Gives the desktop a command. The reply always arrives, and a refusal is its `error`. */
export async function desktop(action: DesktopAction, value?: unknown): Promise<DesktopReply> {
  try { return await window.studioDesktop?.command(action, value) ?? {}; }
  catch { return { error: t('desktop.desktop.the_desktop_did_not_answer') }; }
}
