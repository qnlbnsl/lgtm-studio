package notify

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/usage"
)

const (
	// sweepLimit bounds the records of one source that one sweep reads.
	sweepLimit = 200
	// recentSprints is how long a sprint that is done counts as new for a sweep. A sprint that is
	// done stays done, so an older one is history.
	recentSprints = time.Hour
	// dispatchBatch is the number of due notifications that one pass sends.
	dispatchBatch = 20
	// pruneEvery is how often the dispatcher removes notifications older than the history.
	pruneEvery = 10 * time.Minute
	// pruneBatch keeps one removal inside the feed's bound of changes in one write.
	pruneBatch = 200
)

// eventText is the text of each event's message, under its title.
var eventText = map[lgtmv1.NotifyEvent]string{
	lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION:      "An agent asks a question.",
	lgtmv1.NotifyEvent_NOTIFY_EVENT_APPROVAL:      "An agent asks for approval.",
	lgtmv1.NotifyEvent_NOTIFY_EVENT_MERGE:         "A merge waits for you.",
	lgtmv1.NotifyEvent_NOTIFY_EVENT_AGENT_FAILED:  "An agent errored.",
	lgtmv1.NotifyEvent_NOTIFY_EVENT_SPRINT_DONE:   "A sprint is done.",
	lgtmv1.NotifyEvent_NOTIFY_EVENT_ACCOUNT_LIMIT: "An account is near its limit.",
	lgtmv1.NotifyEvent_NOTIFY_EVENT_POST_WAITING:  "A post waits for your reply.",
}

// source turns the records of one topic of the change feed into candidates.
type source struct {
	topic string
	// one returns the candidates of one record, by its key in the feed.
	one func(ctx context.Context, q Querier, key string, now time.Time) ([]candidate, error)
	// all returns the candidates of the records that are in their event now, for a refresh of the
	// topic and after a new subscription.
	all func(ctx context.Context, q Querier, now time.Time) ([]candidate, error)
}

// sources are the records that make notifications: requests make questions and approvals, a
// waiting merge of a project, a failed agent, a sprint in the lane Done, an account near its
// limit, and a post that waits for the owner's reply.
var sources = []source{
	{topic: "requests", one: requestOne, all: requestAll},
	{topic: "projects", one: mergeOne, all: mergeAll},
	{topic: "agents", one: agentOne, all: agentAll},
	{topic: "sprints", one: sprintOne, all: sprintAll},
	{topic: "usage_accounts", one: accountOne, all: accountAll},
	{topic: "posts", one: postOne, all: postAll},
}

// sourceOf returns the source of a topic.
func sourceOf(topic string) (source, bool) {
	for _, s := range sources {
		if s.topic == topic {
			return s, true
		}
	}
	return source{}, false
}

// eventSource is the topic whose records make an event.
func eventSource(event lgtmv1.NotifyEvent) string {
	switch event {
	case lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION, lgtmv1.NotifyEvent_NOTIFY_EVENT_APPROVAL:
		return "requests"
	case lgtmv1.NotifyEvent_NOTIFY_EVENT_MERGE:
		return "projects"
	case lgtmv1.NotifyEvent_NOTIFY_EVENT_AGENT_FAILED:
		return "agents"
	case lgtmv1.NotifyEvent_NOTIFY_EVENT_SPRINT_DONE:
		return "sprints"
	case lgtmv1.NotifyEvent_NOTIFY_EVENT_ACCOUNT_LIMIT:
		return "usage_accounts"
	case lgtmv1.NotifyEvent_NOTIFY_EVENT_POST_WAITING:
		return "posts"
	}
	return ""
}

// refreshKey reports a key that stands for every record of its topic: the parts write "!refresh"
// or "refresh" while the Link part repairs a machine's history.
func refreshKey(key string) bool {
	return strings.HasPrefix(key, "!") || key == "refresh"
}

// place is where the website shows a project's work: a project's own routes, or the page of the
// repository for the repository's own project.
type place struct {
	projectID, kind, repositoryID string
}

func (p place) route(projectPath string) string {
	if p.kind == "repository" && p.repositoryID != "" {
		return "/r/" + p.repositoryID
	}
	return "/p/" + p.projectID + projectPath
}

// collect reads rows into candidates.
func collect(rows pgx.Rows, err error, scan func(pgx.CollectableRow) (candidate, error)) ([]candidate, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scan)
}

const requestSelect = `SELECT q.id, q.kind, q.body, q.agent_id, q.project_id, coalesce(p.kind, ''), coalesce(p.repository_id, '')
FROM requests q LEFT JOIN projects p ON p.id = q.project_id WHERE q.open `

func scanRequest(row pgx.CollectableRow) (candidate, error) {
	var id, kind, agentID string
	var body []byte
	var at place
	if err := row.Scan(&id, &kind, &body, &agentID, &at.projectID, &at.kind, &at.repositoryID); err != nil {
		return candidate{}, err
	}
	c := candidate{sourceID: id, sourceKey: id}
	if kind == "question" {
		c.event = lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION
		var question linkv1.QuestionAsked
		if proto.Unmarshal(body, &question) == nil {
			c.title = question.GetMessage()
			for _, q := range question.GetQuestions() {
				if c.title == "" {
					c.title = firstNonEmpty(q.GetText(), q.GetHeader())
				}
			}
		}
	} else {
		c.event = lgtmv1.NotifyEvent_NOTIFY_EVENT_APPROVAL
		var permission linkv1.PermissionAsked
		if proto.Unmarshal(body, &permission) == nil {
			c.title = permission.GetTitle()
		}
	}
	c.title = firstLine(c.title)
	if at.kind == "repository" && at.repositoryID != "" {
		c.route = "/r/" + at.repositoryID + "?req=" + url.QueryEscape(id)
	} else {
		c.route = "/p/" + at.projectID + "/conversation/" + agentID + "?req=" + url.QueryEscape(id)
	}
	return c, nil
}

func requestOne(ctx context.Context, q Querier, key string, _ time.Time) ([]candidate, error) {
	rows, err := q.Query(ctx, requestSelect+`AND q.id = $1`, key)
	return collect(rows, err, scanRequest)
}

func requestAll(ctx context.Context, q Querier, _ time.Time) ([]candidate, error) {
	rows, err := q.Query(ctx, requestSelect+`ORDER BY q.asked_at, q.id LIMIT $1`, sweepLimit)
	return collect(rows, err, scanRequest)
}

const mergeSelect = `SELECT m.project_id, m.requested_at, p.name FROM project_merges m JOIN projects p ON p.id = m.project_id
WHERE m.state = 'waiting' `

func scanMerge(row pgx.CollectableRow) (candidate, error) {
	var projectID, name string
	var requested time.Time
	if err := row.Scan(&projectID, &requested, &name); err != nil {
		return candidate{}, err
	}
	// A project has one merge, which a new request replaces, so the time of the request tells the
	// merges apart.
	return candidate{
		event: lgtmv1.NotifyEvent_NOTIFY_EVENT_MERGE, sourceID: projectID + "/" + requested.UTC().Format(time.RFC3339Nano),
		sourceKey: projectID, title: "The merge of " + name + " waits for you.", route: "/p/" + projectID + "/git",
	}, nil
}

func mergeOne(ctx context.Context, q Querier, key string, _ time.Time) ([]candidate, error) {
	rows, err := q.Query(ctx, mergeSelect+`AND m.project_id = $1`, key)
	return collect(rows, err, scanMerge)
}

func mergeAll(ctx context.Context, q Querier, _ time.Time) ([]candidate, error) {
	rows, err := q.Query(ctx, mergeSelect+`ORDER BY m.requested_at LIMIT $1`, sweepLimit)
	return collect(rows, err, scanMerge)
}

const agentSelect = `SELECT a.id, a.name, coalesce(a.failure_reason, ''), coalesce(a.start_id, ''), a.created_at, a.project_id,
    coalesce(p.kind, ''), coalesce(p.repository_id, '')
FROM agents a LEFT JOIN projects p ON p.id = a.project_id WHERE a.state = 'failed' `

func scanAgent(row pgx.CollectableRow) (candidate, error) {
	var id, name, reason, startID string
	var created time.Time
	var at place
	if err := row.Scan(&id, &name, &reason, &startID, &created, &at.projectID, &at.kind, &at.repositoryID); err != nil {
		return candidate{}, err
	}
	// An agent fails at most once in each start, and a resume makes a new start.
	attempt := startID
	if attempt == "" {
		attempt = created.UTC().Format(time.RFC3339Nano)
	}
	title := name + " errored"
	if reason = firstLine(reason); reason != "" {
		title += ": " + reason
	}
	return candidate{
		event: lgtmv1.NotifyEvent_NOTIFY_EVENT_AGENT_FAILED, sourceID: id + "/" + attempt, sourceKey: id,
		title: title, route: at.route("/conversation/" + id),
	}, nil
}

func agentOne(ctx context.Context, q Querier, key string, _ time.Time) ([]candidate, error) {
	rows, err := q.Query(ctx, agentSelect+`AND a.id = $1`, key)
	return collect(rows, err, scanAgent)
}

func agentAll(ctx context.Context, q Querier, _ time.Time) ([]candidate, error) {
	rows, err := q.Query(ctx, agentSelect+`ORDER BY a.id LIMIT $1`, sweepLimit)
	return collect(rows, err, scanAgent)
}

const sprintSelect = `SELECT s.id, s.number, s.name, s.project_id, coalesce(p.kind, ''), coalesce(p.repository_id, '')
FROM sprints s LEFT JOIN projects p ON p.id = s.project_id WHERE s.lane = 4 `

func scanSprint(row pgx.CollectableRow) (candidate, error) {
	var id, name string
	var number int32
	var at place
	if err := row.Scan(&id, &number, &name, &at.projectID, &at.kind, &at.repositoryID); err != nil {
		return candidate{}, err
	}
	return candidate{
		event: lgtmv1.NotifyEvent_NOTIFY_EVENT_SPRINT_DONE, sourceID: id, sourceKey: id,
		title: "Sprint " + strconv.Itoa(int(number)) + ", " + name + ", is done.", route: at.route("/sprint/" + id),
	}, nil
}

func sprintOne(ctx context.Context, q Querier, key string, _ time.Time) ([]candidate, error) {
	rows, err := q.Query(ctx, sprintSelect+`AND s.id = $1`, key)
	return collect(rows, err, scanSprint)
}

func sprintAll(ctx context.Context, q Querier, now time.Time) ([]candidate, error) {
	rows, err := q.Query(ctx, sprintSelect+`AND s.phase_entered_at >= $1 ORDER BY s.phase_entered_at LIMIT $2`,
		now.Add(-recentSprints), sweepLimit)
	return collect(rows, err, scanSprint)
}

const postSelect = `SELECT po.id, po.text, po.project_id, coalesce(p.kind, ''), coalesce(p.repository_id, '')
FROM posts po LEFT JOIN projects p ON p.id = po.project_id WHERE po.to_owner AND po.needs_reply AND po.status = 2 `

func scanPost(row pgx.CollectableRow) (candidate, error) {
	var id, text string
	var at place
	if err := row.Scan(&id, &text, &at.projectID, &at.kind, &at.repositoryID); err != nil {
		return candidate{}, err
	}
	return candidate{
		event: lgtmv1.NotifyEvent_NOTIFY_EVENT_POST_WAITING, sourceID: id, sourceKey: id,
		title: firstLine(text), route: at.route("/message-board/post/" + id),
	}, nil
}

func postOne(ctx context.Context, q Querier, key string, _ time.Time) ([]candidate, error) {
	rows, err := q.Query(ctx, postSelect+`AND po.id = $1`, key)
	return collect(rows, err, scanPost)
}

func postAll(ctx context.Context, q Querier, _ time.Time) ([]candidate, error) {
	rows, err := q.Query(ctx, postSelect+`ORDER BY po.sent_at LIMIT $1`, sweepLimit)
	return collect(rows, err, scanPost)
}

// harnessNames are the names of the harnesses whose accounts the Usage part keeps.
var harnessNames = map[string]string{"claude": "Claude Code", "codex": "Codex"}

// accountOne makes a candidate of an account that a new start of a worker would skip: a used-up
// share of 90 percent or more, a refusal, or an account that the provider denied. Each window of
// the limit makes its own notification.
func accountOne(ctx context.Context, q Querier, key string, now time.Time) ([]candidate, error) {
	var account usage.Account
	var found bool
	var err error
	if signIn, ok := strings.CutPrefix(key, "sign-in/"); ok {
		account, _, found, err = usage.ReadSignInAccount(ctx, q, "", signIn)
	} else {
		var machineID, harness string
		err = q.QueryRow(ctx, `SELECT machine_id, harness FROM usage_accounts WHERE id = $1`, key).Scan(&machineID, &harness)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		if err == nil {
			account, found, err = usage.ReadAccount(ctx, q, machineID, harness)
		}
	}
	if err != nil || !found || !account.Blocks(now, "") {
		return nil, err
	}
	window := now.UTC().Format(time.DateOnly)
	for _, limit := range account.Limits {
		if limit.ResetsAt != nil && now.Before(*limit.ResetsAt) {
			window = limit.ResetsAt.UTC().Format(time.RFC3339)
			break
		}
	}
	name := harnessNames[account.Harness]
	if name == "" {
		name = account.Harness
	}
	return []candidate{{
		event: lgtmv1.NotifyEvent_NOTIFY_EVENT_ACCOUNT_LIMIT, sourceID: key + "@" + window, sourceKey: key,
		title: "The " + name + " account is near its limit.", route: "/usage?account=" + url.QueryEscape(key),
	}}, nil
}

func accountAll(ctx context.Context, q Querier, now time.Time) ([]candidate, error) {
	rows, err := q.Query(ctx, `SELECT id FROM usage_accounts ORDER BY id COLLATE "C" LIMIT $1`, sweepLimit)
	if err != nil {
		return nil, err
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	var all []candidate
	for _, key := range keys {
		found, err := accountOne(ctx, q, key, now)
		if err != nil {
			return nil, err
		}
		all = append(all, found...)
	}
	return all, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// firstLine keeps the first line that holds text, trimmed.
func firstLine(text string) string {
	for line := range strings.SplitSeq(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}

// follow makes notifications from the change feed until ctx ends. A lost subscription is opened
// again after a pause, and each new subscription sweeps every source, so that nothing of the gap
// is missed.
func (s *Service) follow(ctx context.Context) {
	for ctx.Err() == nil {
		if err := s.followOnce(ctx); err != nil && ctx.Err() == nil {
			s.report(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(s.limits.Poll):
		}
	}
}

func (s *Service) followOnce(ctx context.Context) error {
	if s.follower == nil {
		<-ctx.Done()
		return nil
	}
	sub, err := s.follower.Subscribe(ctx)
	if err != nil {
		return err
	}
	defer sub.Close()
	head, err := s.store.Snapshot(sub.Context(), func(context.Context, *store.ReadTx) error { return nil })
	if err != nil {
		return err
	}
	if err := sub.Start(head); err != nil {
		return err
	}
	for _, src := range sources {
		if err := s.capture(sub.Context(), func(ctx context.Context, q Querier, now time.Time) ([]candidate, error) {
			return src.all(ctx, q, now)
		}); err != nil {
			if sub.Context().Err() != nil {
				return err
			}
			s.report(err)
		}
	}
	for {
		row, err := sub.Next()
		if err != nil {
			return err
		}
		if src, ok := sourceOf(row.Topic); ok && row.Change == store.Saved {
			read := func(ctx context.Context, q Querier, now time.Time) ([]candidate, error) {
				if refreshKey(row.Key) {
					return src.all(ctx, q, now)
				}
				return src.one(ctx, q, row.Key, now)
			}
			// A record that cannot make its notification is reported and passed, so that it never
			// holds up the records after it.
			if err := s.capture(sub.Context(), read); err != nil {
				if sub.Context().Err() != nil {
					return err
				}
				s.report(err)
			}
		}
		if err := sub.Ack(row.Position); err != nil {
			return err
		}
	}
}

// capture makes the notifications of the candidates that read returns, in one write, and wakes the
// dispatcher when one of them waits for an attempt.
func (s *Service) capture(ctx context.Context, read func(context.Context, Querier, time.Time) ([]candidate, error)) error {
	// Most changes of the feed make no candidate, so a read comes before any write.
	found := false
	if err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		candidates, err := read(ctx, tx, s.now())
		found = len(candidates) > 0
		return err
	}); err != nil || !found {
		return err
	}
	pending := false
	err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		pending = false
		now := s.now()
		candidates, err := read(ctx, tx, now)
		if err != nil || len(candidates) == 0 {
			return err
		}
		settings, err := Read(ctx, tx)
		if err != nil {
			return err
		}
		for _, c := range candidates {
			made, err := insert(ctx, tx, settings, c, now)
			if err != nil {
				return err
			}
			pending = pending || made
		}
		return nil
	})
	if err == nil && pending {
		s.Wake()
	}
	return err
}

// Wake asks the dispatcher to look for due notifications now.
func (s *Service) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// dispatch sends due notifications until ctx ends: at once when woken, and otherwise after each
// pause of the poll.
func (s *Service) dispatch(ctx context.Context) {
	var lastPrune time.Time
	for ctx.Err() == nil {
		if err := s.dispatchOnce(ctx); err != nil && ctx.Err() == nil {
			s.report(err)
		}
		if now := s.now(); now.Sub(lastPrune) >= pruneEvery {
			if err := s.prune(ctx, now); err != nil && ctx.Err() == nil {
				s.report(err)
			} else {
				lastPrune = now
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-time.After(s.limits.Poll):
		}
	}
}

// due is a notification whose attempt is due.
type due struct {
	id, title, route string
	event            lgtmv1.NotifyEvent
	retriesLeft      int16
}

func (s *Service) dispatchOnce(ctx context.Context) error {
	var settings *lgtmv1.NotificationSettings
	if err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		settings, err = Read(ctx, tx)
		return err
	}); err != nil {
		return err
	}
	now := s.now()
	if !InQuiet(settings.GetQuiet(), now) {
		if err := s.release(ctx, now); err != nil {
			return err
		}
	}
	var batch []due
	if err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `
SELECT id, title, route, event, retries_left FROM notifications
WHERE active AND state = 1 AND next_attempt_at <= $1 ORDER BY next_attempt_at, created_at, id LIMIT $2`, now, dispatchBatch)
		if err != nil {
			return err
		}
		batch, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (due, error) {
			var d due
			var event int16
			err := row.Scan(&d.id, &d.title, &d.route, &event, &d.retriesLeft)
			d.event = lgtmv1.NotifyEvent(event)
			return d, err
		})
		return err
	}); err != nil || len(batch) == 0 {
		return err
	}
	c, ok, err := s.carrier(ctx, settings)
	if err != nil {
		return err
	}
	address := ""
	if s.address != nil {
		if address, err = s.address(ctx); err != nil {
			return err
		}
	}
	for _, d := range batch {
		if ctx.Err() != nil {
			return nil
		}
		if !ok {
			if err := s.settle(ctx, d.id, lgtmv1.DeliveryState_DELIVERY_STATE_NO_CARRIER, false, "", now); err != nil {
				return err
			}
			continue
		}
		priority := 3
		if urgent(d.event) {
			priority = 4
		}
		sent, reason := c.send(ctx, s.http, s.limits.Attempt, message{
			Title: d.title, Text: eventText[d.event], Link: link(address, d.route), Priority: priority,
		})
		at := s.now()
		switch {
		case sent:
			err = s.settle(ctx, d.id, lgtmv1.DeliveryState_DELIVERY_STATE_SENT, false, "", at)
		case d.retriesLeft > 0:
			err = s.settle(ctx, d.id, lgtmv1.DeliveryState_DELIVERY_STATE_FAILED, true, reason, at)
		default:
			err = s.settle(ctx, d.id, lgtmv1.DeliveryState_DELIVERY_STATE_FAILED, false, reason, at)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// link is the full address of a route of the website, which routes after a hash.
func link(address, route string) string {
	if address == "" {
		return ""
	}
	return strings.TrimRight(address, "/") + "/#" + route
}

// carrier returns ntfy as the settings name it, with its token, and false when ntfy is off.
func (s *Service) carrier(ctx context.Context, settings *lgtmv1.NotificationSettings) (carrier, bool, error) {
	if !ntfyOn(settings) {
		return carrier{}, false, nil
	}
	c := carrier{server: settings.GetNtfy().GetServer(), topic: settings.GetNtfy().GetTopic()}
	if settings.GetNtfy().GetTokenSet() {
		if s.secrets == nil {
			return carrier{}, false, errNoVault
		}
		token, found, err := s.secrets.ReadSecret(ctx, ntfyTokenSecret)
		if err != nil {
			return carrier{}, false, err
		}
		if found {
			c.token = string(token)
		}
	}
	return c, true, nil
}

// settle records the outcome of an attempt of a pending notification. A failure with retry left
// keeps it pending for the retry delay, with one fewer retry.
func (s *Service) settle(ctx context.Context, id string, state lgtmv1.DeliveryState, retry bool, reason string, at time.Time) error {
	return s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		var tag interface{ RowsAffected() int64 }
		var err error
		if retry {
			tag, err = tx.Exec(ctx, `
UPDATE notifications SET retries_left = retries_left - 1, next_attempt_at = $2
WHERE id = $1 AND active AND state = 1`, id, at.Add(s.limits.RetryAfter))
		} else {
			tag, err = tx.Exec(ctx, `
UPDATE notifications SET state = $2, active = false, next_attempt_at = NULL WHERE id = $1 AND active AND state = 1`, id, int16(state))
		}
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		if state != lgtmv1.DeliveryState_DELIVERY_STATE_NO_CARRIER {
			if err := addDelivery(ctx, tx, id, state, reason, at); err != nil {
				return err
			}
		}
		return recordNotification(tx, id, store.Saved)
	})
}

// release ends the hold of each held notification, oldest first: one whose work is still open
// waits for an attempt, and one whose work closed stays held with the reason.
func (s *Service) release(ctx context.Context, now time.Time) error {
	type held struct {
		id, key string
		event   lgtmv1.NotifyEvent
		source  string
	}
	var list []held
	if err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `
SELECT id, source_key, event, source_id FROM notifications WHERE active AND state = 3 ORDER BY created_at, id LIMIT $1`, dispatchBatch)
		if err != nil {
			return err
		}
		list, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (held, error) {
			var h held
			var event int16
			err := row.Scan(&h.id, &h.key, &event, &h.source)
			h.event = lgtmv1.NotifyEvent(event)
			return h, err
		})
		return err
	}); err != nil || len(list) == 0 {
		return err
	}
	woke := false
	err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		woke = false
		for i, h := range list {
			open, err := stillOpen(ctx, tx, h.event, h.key, h.source, now)
			if err != nil {
				return err
			}
			// Each one waits a moment after the one before it, so that the oldest goes first.
			next := now.Add(time.Duration(i) * time.Microsecond)
			if open {
				_, err = tx.Exec(ctx, `UPDATE notifications SET state = 1, next_attempt_at = $2 WHERE id = $1 AND active AND state = 3`, h.id, next)
				woke = true
			} else {
				_, err = tx.Exec(ctx, `UPDATE notifications SET active = false WHERE id = $1 AND active AND state = 3`, h.id)
				if err == nil {
					err = addDelivery(ctx, tx, h.id, lgtmv1.DeliveryState_DELIVERY_STATE_HELD, "The work closed during quiet hours.", now)
				}
			}
			if err != nil {
				return err
			}
			if err := recordNotification(tx, h.id, store.Saved); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil && woke {
		s.Wake()
	}
	return err
}

// stillOpen reports whether the source record of a notification is still in its event.
func stillOpen(ctx context.Context, q Querier, event lgtmv1.NotifyEvent, key, sourceID string, now time.Time) (bool, error) {
	src, ok := sourceOf(eventSource(event))
	if !ok {
		return false, nil
	}
	candidates, err := src.one(ctx, q, key, now)
	if err != nil {
		return false, err
	}
	for _, c := range candidates {
		if c.event == event && c.sourceID == sourceID {
			return true, nil
		}
	}
	return false, nil
}

// prune removes the notifications that the history no longer shows, a batch at a time.
func (s *Service) prune(ctx context.Context, now time.Time) error {
	for ctx.Err() == nil {
		removed := 0
		err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			rows, err := tx.Query(ctx, `
DELETE FROM notifications WHERE id IN (
    SELECT id FROM notifications WHERE created_at < $1 AND NOT active ORDER BY created_at LIMIT $2)
RETURNING id`, now.Add(-historyAge), pruneBatch)
			if err != nil {
				return err
			}
			ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				return err
			}
			removed = len(ids)
			for _, id := range ids {
				if err := recordNotification(tx, id, store.Removed); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil || removed < pruneBatch {
			return err
		}
	}
	return nil
}
