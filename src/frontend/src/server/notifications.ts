// The notifications of the service on the server (sprint E of the rest of the website).
//
// The server keeps one record of the settings of notifications, with a revision, and the newest 200 notifications.
// The page reads each through one watch for the whole session. Changing settings sends the revision
// that the page read. Carrier credentials travel only on writes.
//
// The invitation to phone alerts on Home reads the settings of the service too, because its dismissal is kept there.
import { clone } from '@bufbuild/protobuf';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError, type CallOptions } from '@connectrpc/connect';
import {
  DeliveryState, NotificationService, NotificationSettingsSchema, NotifyCarrier, NotifyEvent,
  type Notification, type NotificationSettings, type WatchNotificationSettingsResponse, type WatchNotificationsResponse,
} from '@lgtm/api/notifications';
import { update } from '../lib';
import { t } from '../texts';
import { offers } from './api';
import { actionOptions, requestKey } from './agent-actions';
import { saveServiceSettings, serviceSettings, settingsOffered } from './settings';
import { captureSession, expireSession, followWatch, reason, type SessionScope, type WatchFeed } from './sync';

export { DeliveryState, NotifyCarrier, NotifyEvent };
export type { Notification, NotificationSettings };

/** True when the server answers the notifications. */
export const notificationsOffered = (): boolean => offers(NotificationService.typeName);

// ---- the session ---------------------------------------------------------------------
interface Held {
  scope: SessionScope;
  settingsFeed?: WatchFeed;
  historyFeed?: WatchFeed;
  settings?: NotificationSettings;
  history: Map<string, Notification>;
  historyReady: boolean;
  saving: boolean;
}
let held: Held | undefined;
// A changing call keeps its request key while its outcome is unknown, so a second click sends the same request.
const keys = new Map<string, string>();

function current(): Held | undefined {
  const scope = captureSession();
  if (!scope) return undefined;
  if (held?.scope === scope) return held;
  held?.settingsFeed?.controller.abort();
  held?.historyFeed?.controller.abort();
  keys.clear();
  held = { scope, history: new Map(), historyReady: false, saving: false };
  return held;
}

function watchSettings(mine: Held): void {
  if (mine.settingsFeed) return;
  const feed: WatchFeed = { controller: new AbortController() };
  mine.settingsFeed = feed;
  void followWatch(mine.scope, feed, (signal) => mine.scope.clients.notifications.watchNotificationSettings({}, { signal }),
    (_s, frame: WatchNotificationSettingsResponse) => {
      const { change } = frame;
      const next = change.case === 'all' ? change.value.settings[0] : change.case === 'saved' ? change.value : undefined;
      if (next && (!mine.settings || next.revision >= mine.settings.revision)) mine.settings = next;
    });
}

function watchHistory(mine: Held): void {
  if (mine.historyFeed) return;
  const feed: WatchFeed = { controller: new AbortController() };
  mine.historyFeed = feed;
  void followWatch(mine.scope, feed, (signal) => mine.scope.clients.notifications.watchNotifications({}, { signal }),
    (_s, frame: WatchNotificationsResponse) => {
      const { change } = frame;
      if (change.case === 'all') {
        mine.history = new Map(change.value.notifications.map((n) => [n.id, n]));
        mine.historyReady = true;
      } else if (change.case === 'saved') mine.history.set(change.value.id, change.value);
      else if (change.case === 'removedId') mine.history.delete(change.value);
    });
}

const unanswered = (error: unknown) => !(error instanceof ConnectError) || error.code === Code.DeadlineExceeded || error.code === Code.Unavailable
  || (error.code === Code.Unknown && error.cause instanceof TypeError);

async function change<T>(intent: string, call: (scope: SessionScope, options: CallOptions) => Promise<T>): Promise<T> {
  const scope = captureSession();
  if (!scope) throw new ConnectError(t('server.sync.reason.the_server_did_not_answer'), Code.Unauthenticated);
  const key = keys.get(intent) ?? requestKey();
  keys.set(intent, key);
  try {
    const reply = await call(scope, actionOptions(scope, key, scope.signal));
    keys.delete(intent);
    return reply;
  } catch (error) {
    expireSession(scope, error);
    if (!unanswered(error)) keys.delete(intent);
    throw error;
  }
}

/** The sentence of a failed call. */
export const failure = (error: unknown): string => reason(error);

// ---- the settings --------------------------------------------------------------------------
/** The settings of notifications, once the watch sent them. Reading starts the watch. */
export function notificationSettings(): NotificationSettings | undefined {
  const mine = current();
  if (!mine) return undefined;
  watchSettings(mine);
  return mine.settings;
}

/** True while a change of the settings waits for its answer. */
export const notificationSettingsSaving = (): boolean => !!held?.saving && held.scope === captureSession();

/** What a change does to the stored ntfy token: keeps it, replaces it, or removes it. */
export type TokenChange = { set: string } | { clear: true } | undefined;

/** The credentials of a relay are replaced together. */
export type SmtpChange = { username: string; password: string } | { clear: true };

/**
 * Changes the settings. The whole record goes to the server with the revision the page read, so a field that this
 * page does not show keeps its value. Resolves without throwing; a refusal's sentence is returned as `refused`.
 */
export async function saveNotificationSettings(edit: (next: NotificationSettings) => void, token?: TokenChange, smtp?: SmtpChange): Promise<{ stored: boolean; refused?: string }> {
  const mine = current();
  const record = mine?.settings;
  if (!mine || !record || mine.saving) return { stored: false };
  const next = clone(NotificationSettingsSchema, record);
  edit(next);
  mine.saving = true;
  update(() => {});
  const tokenPart = token && 'set' in token ? { ntfyToken: token.set } : token && 'clear' in token ? { clearNtfyToken: true } : {};
  const smtpPart = !smtp ? {} : 'clear' in smtp ? { clearSmtpCredentials: true } : { smtpUsername: smtp.username, smtpPassword: smtp.password };
  try {
    // The token is not part of the intent, so a repeated click with the same form replays the same request.
    const tokenWord = !token ? 'keep' : 'set' in token ? 'token' : 'clear';
    const smtpWord = !smtp ? 'keep' : 'clear' in smtp ? 'clear' : 'replace';
    const reply = await change(`notification-settings:${record.revision}:${tokenWord}:${smtpWord}`,
      (scope, options) => scope.clients.notifications.setNotificationSettings({ baseRevision: record.revision, settings: next, ...tokenPart, ...smtpPart }, options));
    if (held === mine && reply.settings && (!mine.settings || mine.settings.revision < reply.settings.revision)) mine.settings = reply.settings;
    return { stored: true };
  } catch (error) {
    return { stored: false, refused: failure(error) };
  } finally {
    mine.saving = false;
    update(() => {});
  }
}

/** Sends a fixed test message. A test changes nothing, so it carries no request key. */
export async function sendTestNotification(carrier = NotifyCarrier.NTFY): Promise<{ accepted: boolean; reason: string; uncertain: boolean }> {
  const scope = captureSession();
  if (!scope) throw new ConnectError(t('server.sync.reason.the_server_did_not_answer'), Code.Unauthenticated);
  try {
    const reply = await scope.clients.notifications.sendTestNotification({ carrier }, { signal: scope.signal });
    return { accepted: reply.accepted, reason: reply.reason, uncertain: reply.uncertain };
  } catch (error) {
    expireSession(scope, error);
    throw error;
  }
}

/** Checks an ntfy server address as the server does: https, at most 512 bytes. */
export function ntfyServerProblem(value: string): string | null {
  if (!value) return null;
  if (!/^https:\/\/\S+$/i.test(value)) return t('service.ntfy_form.start_the_address_with_https');
  if (new TextEncoder().encode(value).length > 512) return t('notifications.server_too_long');
  return null;
}

/** Checks a topic as the server does: 1 to 64 letters, digits, `_` or `-`. */
export function ntfyTopicProblem(value: string): string | null {
  if (!value) return null;
  if (!/^[A-Za-z0-9_-]+$/.test(value)) return t('service.ntfy_form.a_topic_has_letters_digits_hyphens');
  if (value.length > 64) return t('notifications.topic_too_long');
  return null;
}

/** Checks a token as the server does: at most 512 bytes. */
export const ntfyTokenProblem = (value: string): string | null =>
  new TextEncoder().encode(value).length > 512 ? t('notifications.token_too_long') : null;

// ---- the history ---------------------------------------------------------------------------
/** The newest notifications, newest first, once the watch sent them. Reading starts the watch. */
export function notificationHistory(): Notification[] | undefined {
  const mine = current();
  if (!mine) return undefined;
  watchHistory(mine);
  if (!mine.historyReady) return undefined;
  return [...mine.history.values()].sort((a, b) => createdMs(b) - createdMs(a));
}

/** When a notification was made, in milliseconds. */
export const createdMs = (n: Notification): number => n.createdAt ? timestampMs(n.createdAt) : 0;

/** Sends a failed notification again. */
export async function retryNotification(id: string, carrier = NotifyCarrier.UNSPECIFIED): Promise<void> {
  await change(`retry:${id}:${carrier}`, (scope, options) => scope.clients.notifications.retryNotification({ id, carrier }, options));
}

/** Marks notifications read, or every notification with `all`. */
export async function markNotificationsRead(ids: string[], all = false): Promise<void> {
  await change(`read:${all ? '*' : ids.join(',')}`, (scope, options) => scope.clients.notifications.markNotificationsRead({ ids, all }, options));
}

// ---- the invitation on Home ------------------------------------------------------------------
/** True while Home offers notification setup before a carrier is enabled. */
export function phoneInvitationOpen(): boolean {
  if (!notificationsOffered() || !settingsOffered()) return false;
  const service = serviceSettings();
  const notify = notificationSettings();
  return !!service && !!notify && !service.settings.phoneOfferDismissed && !notify.ntfy?.enabled && !notify.email?.enabled;
}

/** Dismisses the invitation for good. */
export const dismissPhoneInvitation = (): Promise<{ stored: boolean; refused?: string }> =>
  saveServiceSettings((next) => { next.phoneOfferDismissed = true; });
