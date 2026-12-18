import type { Terminal } from '@xterm/xterm';
import { toast } from '../actions';
import { isMac } from '../lib';
import { copyText } from '../secure-context';
import { t } from '../texts';

export function copySelection(term: Terminal) {
  const text = term.getSelection();
  if (!text) return;
  void copyText(text).then(
    () => toast(t('super.copied')),
    () => toast(t('terminal.terminal_tab.copying_is_blocked_in_this_browser'), 'error'),
  );
}

// Full-screen programs can ask xterm to send them the mouse. Let xterm handle
// selection (including wrapped lines and scrollback) even in that mode.
export function superChatSelection(term: Terminal, selected: (term?: Terminal) => void) {
  const root = term.element!;
  const changed = () => selected(term.hasSelection() ? term : undefined);
  const subscription = term.onSelectionChange(changed);
  changed();
  function key(e: KeyboardEvent) {
    if (!(e.ctrlKey || e.metaKey) || e.altKey || e.key.toLowerCase() !== 'c' || !term.hasSelection()) return;
    e.preventDefault();
    e.stopPropagation();
    copySelection(term);
  }

  let pending: AbortController | undefined;
  function press(e: MouseEvent) {
    if (!e.isTrusted || e.button !== 0 || e.altKey || e.ctrlKey || e.metaKey || e.shiftKey ||
        term.modes.mouseTrackingMode === 'none' || !(e.target instanceof Element) ||
        !e.target.closest('.xterm-screen')) return;
    e.preventDefault();
    e.stopPropagation();
    term.focus();
    pending?.abort();
    const gesture = pending = new AbortController();
    const options = { capture: true, signal: gesture.signal };
    // Wait until we can distinguish a click from a drag. Replay a click
    // unchanged, or use xterm's platform-specific selection modifier.
    function start(drag: boolean) {
      gesture.abort();
      if (!root.isConnected) return;
      root.dispatchEvent(new MouseEvent('mousedown', {
        bubbles: true, cancelable: true, clientX: e.clientX, clientY: e.clientY,
        button: 0, buttons: 1, detail: e.detail, shiftKey: drag && !isMac, altKey: drag && isMac,
      }));
    }
    document.addEventListener('mousemove', move => {
      if (!(move.buttons & 1)) gesture.abort();
      else if (Math.abs(move.clientX - e.clientX) + Math.abs(move.clientY - e.clientY) >= 3) start(true);
    }, options);
    document.addEventListener('mouseup', up => {
      if (up.button === 0) start(false);
    }, options);
    window.addEventListener('blur', () => gesture.abort(), { signal: gesture.signal });
  }

  root.addEventListener('mousedown', press, true);
  root.addEventListener('keydown', key, true);
  return () => {
    pending?.abort();
    subscription.dispose();
    root.removeEventListener('mousedown', press, true);
    root.removeEventListener('keydown', key, true);
    selected(undefined);
  };
}
