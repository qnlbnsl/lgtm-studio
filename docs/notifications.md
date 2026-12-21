# Configure notifications

The [notification settings](../src/contracts/proto/lgtm/v1/notifications.proto) cover email, ntfy, event choices and quiet hours.
The [server](../src/server/internal/notify/) handles delivery.
The website uses a signed-in session to read and change settings.

## Save settings

The website reads the current revision through `WatchNotificationSettings`.
It supplies that revision to `SetNotificationSettings` when saving edits.
If another change has already advanced the revision, reload and review the current settings.
Use the explicit clearing option to remove a credential.
Clearing the email credentials also disables email.

## Check delivery

Use `SendTestNotification` to test a carrier.
`WatchNotifications` returns the newest 200 notifications and subsequent changes.
`RetryNotification` requests another attempt for a failed delivery.
`MarkNotificationsRead` updates the read state.
