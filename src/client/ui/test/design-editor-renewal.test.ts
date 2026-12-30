import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError } from '@connectrpc/connect';
import { afterEach, expect, it, vi } from 'vitest';
import * as api from '../src/server/api';
import * as display from '../src/server/display';
import { openDesignEditor, openMockFrame } from '../src/server/mockups';
import * as sync from '../src/server/sync';

const minute = 60_000;
const place = { repositoryId: 'repo' };
const frame = { id: 'editor', url: 'https://studio.test:8790/?lgtm_frame=key' };

function session() {
  vi.useFakeTimers();
  const controller = new AbortController();
  const probe = vi.spyOn(display, 'displayAnswers').mockResolvedValue(true);
  const open = vi.fn().mockResolvedValue({ frame });
  const release = vi.fn().mockResolvedValue({});
  const mockups = {
    openDesignEditor: open, releaseMockFrame: release,
    openMockFrame: vi.fn().mockResolvedValue({ frame: { id: 'screen', url: '/frames/key/index.html' } }),
  };
  vi.spyOn(sync, 'captureSession').mockReturnValue({
    clients: { mockups }, url: 'https://studio.test', signal: controller.signal, isCurrent: () => !controller.signal.aborted,
  } as unknown as sync.SessionScope);
  return { controller, probe, open, release };
}

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

it('renews one mounted editor beyond ten minutes without reopening or probing it', async () => {
  const { open, release, probe } = session();
  // The server offers a relay to browsers too. Only a desktop can use it.
  open.mockResolvedValue({ frame: { ...frame, relayPath: '/frames/key/' } });
  const editor = await openDesignEditor(place);
  await vi.advanceTimersByTimeAsync(12 * minute);
  expect(open.mock.calls.map(([request]) => request)).toEqual([
    place, { ...place, renewFrameId: frame.id }, { ...place, renewFrameId: frame.id },
  ]);
  expect(probe).toHaveBeenCalledTimes(1);
  expect(editor.url).toBe(frame.url);
  await editor.release();
  await vi.advanceTimersByTimeAsync(10 * minute);
  expect(open).toHaveBeenCalledTimes(3);
  expect(release).toHaveBeenCalledTimes(1);
  expect(release.mock.calls[0]![0]).toEqual({ id: frame.id });
});

it('opens the room on the desktop relay and sends replies to the website origin', async () => {
  const { open, probe } = session();
  vi.spyOn(api, 'offers').mockReturnValue(true);
  const origin = 'http://editor.localhost:4567';
  const frames = { open: vi.fn().mockResolvedValue(origin + '/'), close: vi.fn().mockResolvedValue(undefined) };
  vi.stubGlobal('studioFrames', frames);
  const path = '/files/app.fig?lgtm_frame=key';
  const file = new URL(path, frame.url);
  open.mockResolvedValue({ frame: { ...frame, relayPath: '/frames/key/', url: frame.url + '&file=' + encodeURIComponent(file.href) } });
  const editor = await openDesignEditor(place);
  const url = new URL(editor.url);
  expect(frames.open).toHaveBeenCalledWith('/frames/key/', 'editor');
  expect(probe).not.toHaveBeenCalled();
  expect(url.origin).toBe(origin);
  expect(url.searchParams.get('file')).toBe(origin + path);
  expect(url.searchParams.get('lgtm_room')).toBe(location.origin);
  await editor.release();
  expect(frames.close).toHaveBeenCalledWith(origin + '/');
});

it.each([undefined, '/frames/other/'])('releases a desktop editor with a missing or mismatched relay path (%s)', async relayPath => {
  const { open, release, probe } = session();
  const frames = { open: vi.fn(), close: vi.fn() };
  vi.stubGlobal('studioFrames', frames);
  const file = 'https://studio.test:8790/files/app.fig?lgtm_frame=key';
  open.mockResolvedValue({ frame: { ...frame, relayPath, url: frame.url + '&file=' + encodeURIComponent(file) } });
  await expect(openDesignEditor(place)).rejects.toMatchObject({ code: Code.Unavailable });
  expect(frames.open).not.toHaveBeenCalled();
  expect(probe).not.toHaveBeenCalled();
  expect(release.mock.calls[0]![0]).toEqual({ id: frame.id });
});

it('warns once on a refused renewal and stays silent during a transient failure', async () => {
  const { open } = session();
  const disconnected = vi.fn();
  const editor = await openDesignEditor({ projectId: 'project' }, disconnected);
  open.mockRejectedValueOnce(new ConnectError('offline', Code.Unavailable))
    .mockRejectedValueOnce(new ConnectError('ended', Code.NotFound));
  await vi.advanceTimersByTimeAsync(5 * minute);
  expect(disconnected).not.toHaveBeenCalled();
  await vi.advanceTimersByTimeAsync(minute);
  expect(disconnected).toHaveBeenCalledTimes(1);
  expect(open).toHaveBeenCalledTimes(3);
  expect(open.mock.calls[2]![0]).toEqual({ projectId: 'project', renewFrameId: frame.id });
  await vi.advanceTimersByTimeAsync(10 * minute);
  expect(open).toHaveBeenCalledTimes(3);
  expect(disconnected).toHaveBeenCalledTimes(1);
  await editor.release();
});

it('warns at the last confirmed deadline when repeated transient failures prevent renewal', async () => {
  const { open, release } = session();
  const disconnected = vi.fn();
  const now = Date.now();
  open.mockResolvedValueOnce({ frame: { ...frame, expiresAt: timestampFromMs(now + 10 * minute) } })
    .mockResolvedValueOnce({ frame: { ...frame, expiresAt: timestampFromMs(now + 15 * minute - 1000) } })
    .mockRejectedValue(new ConnectError('offline', Code.Unavailable));
  const editor = await openDesignEditor(place, disconnected);
  await vi.advanceTimersByTimeAsync(15 * minute - 1001);
  expect(disconnected).not.toHaveBeenCalled();
  expect(open.mock.calls.at(-1)![1].timeoutMs).toBe(29_000);
  await vi.advanceTimersByTimeAsync(1);
  expect(disconnected).toHaveBeenCalledTimes(1);
  expect(release).not.toHaveBeenCalled();
  const calls = open.mock.calls.length;
  await vi.advanceTimersByTimeAsync(10 * minute);
  expect(open).toHaveBeenCalledTimes(calls);
  expect(disconnected).toHaveBeenCalledTimes(1);
  await editor.release();
});

it('releases an unexpected new frame if an older server ignores renewal', async () => {
  const { open, release } = session();
  const disconnected = vi.fn();
  const editor = await openDesignEditor(place, disconnected);
  open.mockResolvedValueOnce({ frame: { id: 'unexpected' } });
  await vi.advanceTimersByTimeAsync(15 * minute);
  expect(open).toHaveBeenCalledTimes(2);
  expect(disconnected).toHaveBeenCalledTimes(1);
  expect(release.mock.calls.map(([request]) => request)).toEqual([{ id: 'unexpected' }]);
  expect(editor.url).toBe(frame.url);
  await editor.release();
  expect(release.mock.calls[1]![0]).toEqual({ id: frame.id });
});

it.each(['release', 'sign out'])('cancels an in-flight renewal on %s', async action => {
  const { open, controller } = session();
  const disconnected = vi.fn();
  const editor = await openDesignEditor(place, disconnected);
  open.mockImplementationOnce((_, { signal }) => new Promise((_, reject) => {
    signal.addEventListener('abort', () => reject(signal.reason), { once: true });
  }));
  await vi.advanceTimersByTimeAsync(7 * minute);
  expect(open).toHaveBeenCalledTimes(2);
  const signal = open.mock.calls[1]![1].signal;
  expect(signal.aborted).toBe(false);
  if (action === 'release') await editor.release();
  else controller.abort();
  expect(signal.aborted).toBe(true);
  await vi.advanceTimersByTimeAsync(10 * minute);
  expect(open).toHaveBeenCalledTimes(2);
  expect(disconnected).not.toHaveBeenCalled();
});

it('leaves recorded pages on their existing fixed lifetime', async () => {
  const { open, release } = session();
  const page = await openMockFrame(place, { screenId: 'one' });
  await vi.advanceTimersByTimeAsync(15 * minute);
  expect(open).not.toHaveBeenCalled();
  await page.release();
  expect(release.mock.calls[0]![0]).toEqual({ id: 'screen' });
});

it.each(['release', 'sign out'])('opens the drawing locally without probing the display port and closes on %s', async action => {
  const { open, probe, controller } = session();
  const key = 'e'.repeat(52), relayPath = '/frames/' + key + '/';
  const file = 'https://studio.test:8790/files/a%20%23.fig?lgtm_frame=' + key;
  open.mockResolvedValue({ frame: { ...frame, relayPath, url: 'https://studio.test:8790/?lgtm_frame=' + key + '&file=' + encodeURIComponent(file) } });
  const local = 'http://editor.localhost:42130/';
  const frames = { open: vi.fn().mockResolvedValue(local), close: vi.fn().mockResolvedValue(undefined) };
  vi.stubGlobal('studioFrames', frames);
  const mounted = await openDesignEditor(place);
  const url = new URL(mounted.url);
  expect(url.origin + '/').toBe(local);
  expect(url.searchParams.get('lgtm_frame')).toBe(key);
  expect(url.searchParams.get('file')).toBe(local + 'files/a%20%23.fig?lgtm_frame=' + key);
  await vi.advanceTimersByTimeAsync(6 * minute);
  expect(frames.open.mock.calls).toEqual([[relayPath, 'editor']]);
  expect(probe).not.toHaveBeenCalled();
  if (action === 'release') await mounted.release();
  else controller.abort();
  expect(frames.close).toHaveBeenCalledWith(local);
});
