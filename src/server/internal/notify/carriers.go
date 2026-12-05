package notify

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	ntfyDelivery  = lgtmv1.NotifyCarrier_NOTIFY_CARRIER_NTFY
	emailDelivery = lgtmv1.NotifyCarrier_NOTIFY_CARRIER_EMAIL

	deliveryPending   = lgtmv1.DeliveryState_DELIVERY_STATE_PENDING
	deliverySent      = lgtmv1.DeliveryState_DELIVERY_STATE_SENT
	deliveryHeld      = lgtmv1.DeliveryState_DELIVERY_STATE_HELD
	deliveryFailed    = lgtmv1.DeliveryState_DELIVERY_STATE_FAILED
	deliveryOff       = lgtmv1.DeliveryState_DELIVERY_STATE_NO_CARRIER
	deliveryUncertain = lgtmv1.DeliveryState_DELIVERY_STATE_UNCERTAIN

	carrierOffReason = "This carrier is off."
)

func aggregateDelivery(deliveries []*lgtmv1.Delivery) lgtmv1.DeliveryState {
	for _, state := range []lgtmv1.DeliveryState{deliveryPending, deliveryHeld, deliveryUncertain, deliveryFailed, deliverySent} {
		for _, delivery := range deliveries {
			if delivery.GetState() == state {
				return state
			}
		}
	}
	return deliveryOff
}

func carrierEnabled(settings *lgtmv1.NotificationSettings, carrier lgtmv1.NotifyCarrier) bool {
	switch carrier {
	case ntfyDelivery:
		return ntfyOn(settings)
	case emailDelivery:
		email := settings.GetEmail()
		return email.GetEnabled() && email.GetCredentialsSet() && smtpConfigured(email)
	default:
		return false
	}
}

func enabledCarriers(settings *lgtmv1.NotificationSettings) []lgtmv1.NotifyCarrier {
	var enabled []lgtmv1.NotifyCarrier
	for _, carrier := range []lgtmv1.NotifyCarrier{ntfyDelivery, emailDelivery} {
		if carrierEnabled(settings, carrier) {
			enabled = append(enabled, carrier)
		}
	}
	return enabled
}

// readDispatchSettings orders bookings against carrier enable and disable changes.
func readDispatchSettings(ctx context.Context, tx *store.Tx) (*lgtmv1.NotificationSettings, error) {
	if _, err := tx.Exec(ctx, `SELECT id FROM notification_settings WHERE id = 1 FOR SHARE`); err != nil {
		return nil, err
	}
	return Read(ctx, tx)
}

func queueCarrier(ctx context.Context, tx *store.Tx, id string, carrier lgtmv1.NotifyCarrier, wait bool, retries int16, now time.Time) error {
	state := deliveryPending
	var next *time.Time
	if wait {
		state = deliveryHeld
	} else {
		next = &now
	}
	_, err := tx.Exec(ctx, `
INSERT INTO notification_carriers (notification_id, carrier, state, active, at, next_attempt_at, retries_left)
VALUES ($1, $2, $3, true, $4, $5, $6)
ON CONFLICT (notification_id, carrier) DO UPDATE SET
    state = EXCLUDED.state, active = true, reason = '', at = EXCLUDED.at,
    next_attempt_at = EXCLUDED.next_attempt_at, retries_left = EXCLUDED.retries_left`,
		id, int16(carrier), int16(state), now, next, retries)
	if err == nil && wait {
		err = addDelivery(ctx, tx, id, carrier, state, "", now)
	}
	return err
}

// turnOffCarrier retires future work in the same write as the setting. A claim that
// already started settles normally. The watch is limited to the newest history entries.
func turnOffCarrier(ctx context.Context, tx *store.Tx, carrier lgtmv1.NotifyCarrier, now time.Time) error {
	rows, err := tx.Query(ctx, `
WITH retired AS (
    UPDATE notification_carriers SET state = 5, active = false, reason = $2, at = $3, next_attempt_at = NULL
    WHERE carrier = $1 AND active AND claimed_until IS NULL
    RETURNING notification_id
)
SELECT notification_id FROM retired
WHERE notification_id IN (SELECT id FROM notifications ORDER BY created_at DESC, id DESC LIMIT $4)`, int16(carrier), carrierOffReason, now, historyLimit)
	if err != nil {
		return err
	}
	ids, err := collectIDs(rows)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := recordNotification(tx, id, store.Saved); err != nil {
			return err
		}
	}
	return nil
}

type due struct {
	id, title, route string
	event            lgtmv1.NotifyEvent
	carrier          lgtmv1.NotifyCarrier
	retriesLeft      int16
	settings         *lgtmv1.NotificationSettings
	claimUntil       time.Time
}

func (s *Service) dispatchOnce(ctx context.Context) error {
	if err := s.expireClaims(ctx); err != nil {
		return err
	}
	if err := s.release(ctx); err != nil {
		return err
	}
	for range dispatchBatch {
		d, progressed, err := s.claim(ctx)
		if err != nil || !progressed {
			return err
		}
		if d == nil {
			continue
		}
		result := s.deliver(ctx, d)
		// Keep a confirmed result even if the service stopped during the attempt.
		settleCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		err = s.settle(settleCtx, d, result)
		cancel()
		if err != nil {
			return err
		}
	}
	// More work may already be due.
	s.Wake()
	return nil
}

// claim persists the in-flight fence before sending. A lost result never replays an accepted message.
func (s *Service) claim(ctx context.Context) (*due, bool, error) {
	var d due
	progressed := false
	err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		settings, err := readDispatchSettings(ctx, tx)
		if err != nil {
			return err
		}
		now := s.now()
		var sourceKey, sourceID string
		err = tx.QueryRow(ctx, `
SELECT n.id, n.title, n.route, n.event, d.carrier, d.retries_left, n.source_key, n.source_id
FROM notification_carriers d JOIN notifications n ON n.id = d.notification_id
WHERE d.active AND d.state = 1 AND d.next_attempt_at <= $1 AND d.claimed_until IS NULL
ORDER BY d.next_attempt_at, n.created_at, n.id, d.carrier LIMIT 1 FOR UPDATE OF d SKIP LOCKED`, now).
			Scan(&d.id, &d.title, &d.route, &d.event, &d.carrier, &d.retriesLeft, &sourceKey, &sourceID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		progressed = true
		if !carrierEnabled(settings, d.carrier) {
			return finishCarrier(ctx, tx, d.id, d.carrier, deliveryOff, carrierOffReason, now)
		}
		if holds(settings.GetQuiet(), d.event, now) {
			if err := queueCarrier(ctx, tx, d.id, d.carrier, true, d.retriesLeft, now); err != nil {
				return err
			}
			return recordNotification(tx, d.id, store.Saved)
		}
		// A reminder, a retry included, leaves only while it is the newest and a request waits, and
		// it counts the requests as they are now. Review finding 4 of issue 1904.
		if sourceKey == reminderKey {
			current, err := refreshReminder(ctx, tx, &d, sourceID, now, s.limits.ReminderRepeat)
			if err != nil {
				return err
			}
			if !current {
				return finishCarrier(ctx, tx, d.id, d.carrier, deliveryHeld, reminderStaleReason, now)
			}
		}

		d.settings = settings
		return tx.QueryRow(ctx, `
UPDATE notification_carriers SET claimed_until = clock_timestamp() + ($3::bigint * interval '1 microsecond')
WHERE notification_id = $1 AND carrier = $2 RETURNING claimed_until`,
			d.id, int16(d.carrier), (s.limits.Attempt + 5*time.Second).Microseconds()).Scan(&d.claimUntil)
	})
	if err != nil || d.settings == nil {
		return nil, progressed, err
	}
	return &d, true, nil
}

func (s *Service) deliver(ctx context.Context, d *due) deliveryResult {
	ctx, cancel := context.WithTimeout(ctx, s.limits.Attempt)
	defer cancel()
	address := ""
	if s.address != nil {
		var err error
		if address, err = s.address(ctx); err != nil {
			return deliveryResult{state: deliveryFailed, reason: "The website address could not be read."}
		}
	}
	priority := 3
	if urgent(d.event) {
		priority = 4
	}
	m := message{Title: d.title, Text: eventText[d.event], Link: link(address, d.route), Priority: priority}
	if d.carrier == emailDelivery {
		return s.sendEmail(ctx, d.settings.GetEmail(), m)
	}
	c, ok, err := s.carrier(ctx, d.settings)
	if err != nil {
		return deliveryResult{state: deliveryFailed, reason: "The ntfy credentials could not be read."}
	}
	if !ok {
		return deliveryResult{state: deliveryOff, reason: carrierOffReason}
	}
	sent, reason := c.send(ctx, s.http, s.limits.Attempt, m)
	if sent {
		return deliveryResult{state: deliverySent}
	}
	return deliveryResult{state: deliveryFailed, reason: reason}
}

func (s *Service) settle(ctx context.Context, d *due, result deliveryResult) error {
	return s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		settings, err := readDispatchSettings(ctx, tx)
		if err != nil {
			return err
		}
		var claimed time.Time
		err = tx.QueryRow(ctx, `
SELECT claimed_until FROM notification_carriers
WHERE notification_id = $1 AND carrier = $2 AND claimed_until = $3 FOR UPDATE`,
			d.id, int16(d.carrier), d.claimUntil).Scan(&claimed)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		now := s.now()
		if result.state == deliveryFailed && d.retriesLeft > 0 && carrierEnabled(settings, d.carrier) {
			_, err := tx.Exec(ctx, `
UPDATE notification_carriers SET retries_left = retries_left - 1, next_attempt_at = $3,
    claimed_until = NULL, reason = $4, at = $5 WHERE notification_id = $1 AND carrier = $2`,
				d.id, int16(d.carrier), now.Add(s.limits.RetryAfter), result.reason, now)
			if err != nil {
				return err
			}
			if err := addDelivery(ctx, tx, d.id, d.carrier, deliveryFailed, result.reason, now); err != nil {
				return err
			}
			return recordNotification(tx, d.id, store.Saved)
		}
		return finishCarrier(ctx, tx, d.id, d.carrier, result.state, result.reason, now)
	})
}

func finishCarrier(ctx context.Context, tx *store.Tx, id string, carrier lgtmv1.NotifyCarrier, state lgtmv1.DeliveryState, reason string, now time.Time) error {
	_, err := tx.Exec(ctx, `
UPDATE notification_carriers SET state = $3, active = false, reason = $4, at = $5,
    next_attempt_at = NULL, claimed_until = NULL
WHERE notification_id = $1 AND carrier = $2`, id, int16(carrier), int16(state), reason, now)
	if err != nil {
		return err
	}
	if state != deliveryOff {
		if err := addDelivery(ctx, tx, id, carrier, state, reason, now); err != nil {
			return err
		}
	}
	return recordNotification(tx, id, store.Saved)
}

type carrierKey struct {
	id      string
	carrier lgtmv1.NotifyCarrier
}

func (s *Service) expireClaims(ctx context.Context) error {
	return s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		rows, err := tx.Query(ctx, `
SELECT notification_id, carrier FROM notification_carriers WHERE claimed_until <= clock_timestamp()
ORDER BY claimed_until LIMIT $1 FOR UPDATE SKIP LOCKED`, dispatchBatch)
		if err != nil {
			return err
		}
		list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (carrierKey, error) {
			var key carrierKey
			err := row.Scan(&key.id, &key.carrier)
			return key, err
		})
		if err != nil {
			return err
		}
		for _, key := range list {
			if err := finishCarrier(ctx, tx, key.id, key.carrier, deliveryUncertain,
				"The confirmation was lost before delivery could be recorded.", s.now()); err != nil {
				return err
			}
		}
		return nil
	})
}

// release checks that work still needs a notification when quiet hours end.
func (s *Service) release(ctx context.Context) error {
	type held struct {
		carrierKey
		event       lgtmv1.NotifyEvent
		key, source string
		retries     int16
	}
	return s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		settings, err := readDispatchSettings(ctx, tx)
		if err != nil {
			return err
		}
		now := s.now()
		quiet := InQuiet(settings.GetQuiet(), now)
		bypass := settings.GetQuiet().GetUrgentBypass()
		if quiet && !bypass {
			return nil
		}
		rows, err := tx.Query(ctx, `
SELECT n.id, d.carrier, n.event, n.source_key, n.source_id, d.retries_left
FROM notification_carriers d JOIN notifications n ON n.id = d.notification_id
WHERE d.active AND d.state = 3 AND (NOT $1 OR n.event IN ($2, $3))
ORDER BY d.at, n.id, d.carrier LIMIT $4 FOR UPDATE OF d SKIP LOCKED`, quiet,
			int16(lgtmv1.NotifyEvent_NOTIFY_EVENT_AGENT_FAILED), int16(lgtmv1.NotifyEvent_NOTIFY_EVENT_ACCOUNT_LIMIT), dispatchBatch)
		if err != nil {
			return err
		}
		list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (held, error) {
			var h held
			err := row.Scan(&h.id, &h.carrier, &h.event, &h.key, &h.source, &h.retries)
			return h, err
		})
		if err != nil {
			return err
		}
		for i, h := range list {
			if !carrierEnabled(settings, h.carrier) {
				if err := finishCarrier(ctx, tx, h.id, h.carrier, deliveryOff, carrierOffReason, now); err != nil {
					return err
				}
				continue
			}
			open, err := stillOpen(ctx, tx, h.event, h.key, h.source, now)
			if err != nil {
				return err
			}
			if !open {
				reason := "The work closed during quiet hours."
				if h.key == reminderKey {
					reason = reminderStaleReason
				}
				if err := finishCarrier(ctx, tx, h.id, h.carrier, deliveryHeld, reason, now); err != nil {
					return err
				}
				continue
			}
			next := now.Add(time.Duration(i) * time.Microsecond)
			if err := queueCarrier(ctx, tx, h.id, h.carrier, false, h.retries, next); err != nil {
				return err
			}
			if err := recordNotification(tx, h.id, store.Saved); err != nil {
				return err
			}
		}
		return nil
	})
}
