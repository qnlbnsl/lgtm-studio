// The element in the column beside a view that the view draws its own conversation into.
// The shell draws the element while `ui.sideView` is set, and the view draws into it with a portal.
import { notify } from './lib';

let slot: HTMLElement | null = null;
let hosts = 0;

/** Called by the shell as the element comes and goes. The view draws again once the element exists. */
export function setSideSlot(element: HTMLElement | null): void {
  if (slot === element) return;
  slot = element;
  notify();
}

/** The element, while the shell shows it. */
export function sideSlot(): HTMLElement | null {
  return slot && slot.isConnected ? slot : null;
}

/**
 * Called by a shell that can show the slot, as it comes and goes. A view under such a shell waits for the slot instead of
 * drawing its conversation elsewhere for a moment, which would also lose the focus of its field.
 */
export function holdSideSlot(): () => void {
  hosts++;
  notify();
  return () => { hosts--; notify(); };
}

/** True while a shell that can show the slot is on the page. */
export function sideSlotHeld(): boolean {
  return hosts > 0;
}
