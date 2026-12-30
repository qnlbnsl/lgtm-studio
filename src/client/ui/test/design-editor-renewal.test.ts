import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError } from '@connectrpc/connect';
import { afterEach, expect, it, vi } from 'vitest';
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
  vi.useRealTimers();
});

it('renews one mounted editor beyond ten minutes without reopening or probing it', async () => {
  const { open, release, probe } = session();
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
