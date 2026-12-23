// Saving one command center's layout and scope. Edits are sent one at a time, and only the latest edit is sent next:
// an edit made while a save is under way waits, and replaces any edit that waited before it. The edit is shown as a
// draft until the server's copy arrives. Once a save is answered, the next copy the watch brings wins, so a draft
// never hides or overwrites a layout saved later by someone else.

export interface Placement { widget: string; size: string; columns?: number; height?: number }
export interface Scope { repositoryIds: string[]; kinds: string[] }
export interface Intent { placements: Placement[]; scope: Scope }

export function sameIntent(a: Intent | undefined, b: Intent | undefined): boolean {
  if (!a || !b) return a === b;
  const list = (x: readonly string[], y: readonly string[]) => x.length === y.length && x.every((v, i) => v === y[i]);
  return a.placements.length === b.placements.length
    && a.placements.every((p, i) => p.widget === b.placements[i]!.widget && p.size === b.placements[i]!.size
      && (p.columns || 0) === (b.placements[i]!.columns || 0) && (p.height || 0) === (b.placements[i]!.height || 0))
    && list(a.scope.repositoryIds, b.scope.repositoryIds) && list(a.scope.kinds, b.scope.kinds);
}

export interface QueueHooks {
  /** Sends an edit and resolves when the server has answered. */
  send: (intent: Intent) => Promise<unknown>;
  /** The server's copy as the watch last brought it. */
  saved: () => Intent | undefined;
  /** Called whenever the draft or the busy state changes. */
  changed: () => void;
  /** Called when the latest edit failed. The draft is gone by then. */
  failed: (error: unknown) => void;
}

export class SaveQueue {
  private want: Intent | undefined;
  private sending = false;
  /** The latest edit was answered, so the next copy from the watch is the truth. */
  private answered = false;

  constructor(private readonly hooks: QueueHooks) {}

  /** The layout and scope to draw in place of the server's copy, if any. */
  get draft(): Intent | undefined { return this.want; }
  get busy(): boolean { return this.sending; }

  edit(intent: Intent): void {
    this.want = intent;
    this.answered = false;
    this.hooks.changed();
    if (!this.sending) void this.pump();
  }

  /** The watch brought a new copy of this command center. */
  arrived(server: Intent): void {
    if (!this.want || this.sending) return;
    if (this.answered || sameIntent(server, this.want)) this.settle();
  }

  private settle(): void {
    this.want = undefined;
    this.answered = false;
    this.hooks.changed();
  }

  private async pump(): Promise<void> {
    this.sending = true;
    this.hooks.changed();
    for (;;) {
      const intent = this.want;
      if (!intent) break;
      try {
        await this.hooks.send(intent);
        if (this.want !== intent) continue;
        this.answered = true;
        break;
      } catch (error) {
        if (this.want !== intent) continue;
        this.want = undefined;
        this.answered = false;
        this.sending = false;
        this.hooks.changed();
        this.hooks.failed(error);
        return;
      }
    }
    this.sending = false;
    // The watch may have brought the saved copy while the save was under way.
    if (this.want && sameIntent(this.hooks.saved(), this.want)) this.settle();
    else this.hooks.changed();
  }
}
