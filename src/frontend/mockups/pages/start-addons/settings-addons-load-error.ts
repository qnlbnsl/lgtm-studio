// Title: settings-addons-load-error
import { prepare } from '../../host/runtime';
prepare('light', '/settings?section=addons');
// Waiting stand-in: addons-page.tsx:484 (timer at line 482) waits 12 seconds.
// The managed preview has a shorter wait; shorten only that timer on this page.
const originalTimeout = window.setTimeout.bind(window);
window.setTimeout = ((callback: TimerHandler, delay?: number, ...args: unknown[]) =>
  originalTimeout(callback, delay === 12000 ? 50 : delay, ...args)) as typeof window.setTimeout;
const { mount } = await import('../../records/start-addons');
await mount('settings-addons', 'load-error');
