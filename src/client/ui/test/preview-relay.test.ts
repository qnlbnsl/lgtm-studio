import { afterEach, expect, it, vi } from 'vitest';
import { relayFrame } from '../src/server/display';

const path = '/frames/' + 'k'.repeat(52) + '/';
const local = 'http://test.localhost:40800/';

afterEach(() => vi.unstubAllGlobals());

it('releases a desktop port even when the viewer leaves before the bridge answers', async () => {
  const frames = { open: vi.fn().mockResolvedValue(local), close: vi.fn().mockResolvedValue(undefined) };
  vi.stubGlobal('window', { studioFrames: frames });
  vi.stubGlobal('location', new URL('http://localhost:40000'));
  const controller = new AbortController();
  const pending = relayFrame(path, controller.signal);
  controller.abort();
  expect(await pending).toBeUndefined();
  expect(frames.close).toHaveBeenCalledWith(local);
});

it('keeps the website origin out of a preview and closes only the active relay on abort', async () => {
  const controller = new AbortController();
  vi.stubGlobal('location', new URL('http://localhost:40000'));
  vi.stubGlobal('window', {});
  expect(await relayFrame(path, controller.signal)).toBeUndefined();
  const frames = { open: vi.fn().mockResolvedValueOnce(location.href).mockResolvedValue(local), close: vi.fn().mockResolvedValue(undefined) };
  vi.stubGlobal('window', { studioFrames: frames });
  expect(await relayFrame(path, controller.signal)).toBeUndefined();
  expect(await relayFrame(path, controller.signal)).toBe(local);
  controller.abort();
  expect(frames.close.mock.calls).toEqual([[location.href], [local]]);
});
