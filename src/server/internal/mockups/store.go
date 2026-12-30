package mockups

import (
	"bytes"
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

type querier interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

type target struct {
	projectID, repositoryID string
}

func (t target) key() string {
	if t.projectID != "" {
		return "project:" + t.projectID
	}
	return "repository:" + t.repositoryID
}

type place struct {
	machine, checkout, agent string
}

type caller struct {
	target
	place
	kind         string
	actorName    string
	mainCheckout bool
	reviewing    bool
}

func toolCaller(ctx context.Context, q querier, machine, agent string) (caller, error) {
	c := caller{place: place{machine: machine, agent: agent}}
	err := q.QueryRow(ctx, `
SELECT p.id, p.repository_id, coalesce(p.kind, ''), a.name,
       coalesce(a.worktree_path,
           CASE WHEN a.branch IS NULL AND lead.machine_id = a.machine_id THEN lead.worktree_path END,
           CASE WHEN a.branch IS NULL AND f.machine_id = a.machine_id THEN f.resolved_path END, ''),
       a.branch IS NULL AND a.worktree_path IS NULL AND coalesce(f.machine_id = a.machine_id, false)
FROM agents a JOIN projects p ON p.id = a.project_id
LEFT JOIN agents lead ON lead.id = p.lead_agent_id
LEFT JOIN repository_folders f ON f.id = p.folder_id
WHERE a.id = $1 AND a.machine_id = $2 AND NOT p.archived`, agent, machine).
		Scan(&c.projectID, &c.repositoryID, &c.kind, &c.actorName, &c.checkout, &c.mainCheckout)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && c.checkout == "") {
		return caller{}, errNoCheckout
	}
	if c.kind == "repository" {
		c.projectID = ""
	}
	return c, err
}

func resolveTarget(ctx context.Context, q querier, t target, lock bool) (target, error) {
	query := "SELECT id FROM repositories WHERE id = $1"
	arg, result := t.repositoryID, &t.repositoryID
	if t.projectID != "" {
		query = "SELECT repository_id FROM projects WHERE id = $1 AND NOT archived AND kind IS DISTINCT FROM 'repository'"
		arg = t.projectID
	}
	if lock {
		// Inserts that refer to the repository must not wait for this lock.
		query += " FOR NO KEY UPDATE"
	}
	err := q.QueryRow(ctx, query, arg).Scan(result)
	if errors.Is(err, pgx.ErrNoRows) {
		return target{}, errNotFound
	}
	return t, err
}

func agentPlace(ctx context.Context, q querier, agent string) (place, error) {
	var p place
	err := q.QueryRow(ctx, `
SELECT a.machine_id, coalesce(a.worktree_path, ''), a.id
FROM agents a WHERE a.id = $1`, agent).Scan(&p.machine, &p.checkout, &p.agent)
	if errors.Is(err, pgx.ErrNoRows) {
		return place{}, errNoAgent
	}
	return p, err
}

func projectLead(ctx context.Context, q querier, projectID string) (place, error) {
	var p place
	err := q.QueryRow(ctx, `
SELECT p.machine_id, p.lead_agent_id FROM projects p
WHERE p.id = $1 AND NOT p.archived AND p.kind IS DISTINCT FROM 'repository'`, projectID).
		Scan(&p.machine, &p.agent)
	if errors.Is(err, pgx.ErrNoRows) {
		return place{}, errNotFound
	}
	return p, err
}

func repositoryAgent(ctx context.Context, q querier, repositoryID string) (place, error) {
	var p place
	err := q.QueryRow(ctx, `
SELECT p.machine_id, coalesce(a.worktree_path, f.resolved_path, ''), p.lead_agent_id
FROM projects p
LEFT JOIN agents a ON a.id = p.lead_agent_id
LEFT JOIN repository_folders f ON f.id = p.folder_id AND f.machine_id = p.machine_id
WHERE p.repository_id = $1 AND p.kind = 'repository' AND NOT p.archived`, repositoryID).
		Scan(&p.machine, &p.checkout, &p.agent)
	if errors.Is(err, pgx.ErrNoRows) {
		return place{}, errNoAgent
	}
	return p, err
}

func publishMocks(tx *store.Tx, t target) error {
	key := t.key()
	if err := tx.RecordOnce(store.ChangeRef{Topic: mockTopic, Scope: key, Key: key, Change: store.Saved}); err != nil {
		return err
	}
	if t.projectID == "" {
		return nil
	}
	repo := target{repositoryID: t.repositoryID}.key()
	return tx.RecordOnce(store.ChangeRef{Topic: mockTopic, Scope: repo, Key: repo, Change: store.Saved})
}

type mockRevision struct {
	reviewing bool
	number    uint32
	place
	record   *linkv1.RecordMocksRequest
	approved *time.Time
}

func selectMock(ctx context.Context, q querier, scope, screen string, rev uint32) (mockRevision, error) {
	query := `
SELECT m.revision, m.machine_id, m.checkout_path, m.agent_id, m.record, m.approved_at
FROM mockup_revisions m WHERE m.scope = $1 ORDER BY m.revision DESC LIMIT 1`
	args := []any{scope}
	if rev != 0 {
		query = `
SELECT m.revision, m.machine_id, m.checkout_path, m.agent_id, m.record, m.approved_at
FROM mockup_revisions m JOIN mockup_screens s USING (scope, revision)
WHERE m.scope = $1 AND s.screen_id = $2 AND s.screen_revision = $3 ORDER BY m.revision LIMIT 1`
		args = append(args, screen, rev)
	}
	var m mockRevision
	var data []byte
	err := q.QueryRow(ctx, query, args...).
		Scan(&m.number, &m.machine, &m.checkout, &m.agent, &data, &m.approved)
	if err == nil {
		m.record = new(linkv1.RecordMocksRequest)
		err = proto.Unmarshal(data, m.record)
	}
	return m, err
}

type screenState struct {
	rev         uint32
	status      webv1.MockStatus
	fingerprint []byte
	agent       string
	updated     time.Time
}

func selectScreens(ctx context.Context, q querier, scope string, revision uint32) (map[string]*screenState, error) {
	rows, err := q.Query(ctx, `
SELECT screen_id, screen_revision, status, fingerprint, agent_id, updated_at
FROM mockup_screens WHERE scope = $1 AND revision = $2`, scope, revision)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	screens := make(map[string]*screenState)
	for rows.Next() {
		var id string
		s := new(screenState)
		if err := rows.Scan(&id, &s.rev, &s.status, &s.fingerprint, &s.agent, &s.updated); err != nil {
			return nil, err
		}
		screens[id] = s
	}
	return screens, rows.Err()
}

func saveMocks(ctx context.Context, tx *store.Tx, c caller, req *linkv1.RecordMocksRequest, objects map[string]string) (*linkv1.RecordMocksResult, error) {
	t, err := resolveTarget(ctx, tx, c.target, true)
	if err != nil {
		return nil, err
	}
	key := t.key()
	last, err := selectMock(ctx, tx, key, "", 0)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	lastScreens, err := selectScreens(ctx, tx, key, last.number)
	if err != nil {
		return nil, err
	}
	record, err := proto.Marshal(req)
	if err != nil {
		return nil, err
	}
	result := &linkv1.RecordMocksResult{Revision: last.number + 1}
	var at time.Time
	err = tx.QueryRow(ctx, `
INSERT INTO mockup_revisions (scope, revision, agent_id, machine_id, checkout_path, record)
VALUES ($1, $2, $3, $4, $5, $6) RETURNING recorded_at`,
		key, result.Revision, c.agent, c.machine, c.checkout, record).Scan(&at)
	if err != nil {
		return nil, err
	}
	for _, screen := range req.Screens {
		old := lastScreens[screen.Id]
		fingerprint := screenFingerprint(screen, objects)
		if old == nil && last.number > 0 {
			historical := new(screenState)
			err := tx.QueryRow(ctx, `
SELECT screen_revision FROM mockup_screens
WHERE scope = $1 AND screen_id = $2 ORDER BY revision DESC LIMIT 1`, key, screen.Id).Scan(&historical.rev)
			if err == nil {
				old = historical
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return nil, err
			}
		}
		changed := old != nil && !bytes.Equal(old.fingerprint, fingerprint)
		rev, status := nextScreen(old, changed)
		agent, updated := c.agent, at
		if changed {
			result.ChangedScreens = append(result.ChangedScreens, screen.Id)
			id, err := store.NewID()
			if err != nil {
				return nil, err
			}
			if _, err := tx.Exec(ctx, `
INSERT INTO mockup_changes (scope, id, screen_id, from_rev, to_rev, agent_id)
VALUES ($1, $2, $3, $4, $5, $6)`, key, id, screen.Id, old.rev, rev, c.agent); err != nil {
				return nil, err
			}
		} else if old != nil {
			agent, updated = old.agent, old.updated
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO mockup_screens (scope, revision, screen_id, screen_revision, status, fingerprint, agent_id, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, key, result.Revision, screen.Id, rev, status, fingerprint, agent, updated); err != nil {
			return nil, err
		}
	}
	if last.approved != nil && proto.Equal(last.record, req) {
		if err := keepMockupApproval(ctx, tx, t, last, result.Revision); err != nil {
			return nil, err
		}
	}
	return result, publishMocks(tx, t)
}

// keepMockupApproval carries whole-design approval across identical records of the same change.
func keepMockupApproval(ctx context.Context, tx *store.Tx, t target, last mockRevision, revision uint32) error {
	if t.projectID != "" {
		var olderChange bool
		if err := tx.QueryRow(ctx, `
SELECT EXISTS (
    SELECT FROM project_stages WHERE project_id = $1 AND screen_change_after_mockup_revision >= $2
)`, t.projectID, last.number).Scan(&olderChange); err != nil || olderChange {
			return err
		}
	}
	_, err := tx.Exec(ctx, "UPDATE mockup_revisions SET approved_at = $3 WHERE scope = $1 AND revision = $2",
		t.key(), revision, last.approved)
	return err
}

// approveMocks approves a whole revision of the mockups with each of its screens.
func approveMocks(ctx context.Context, tx *store.Tx, t target, revision uint32) error {
	if _, err := tx.Exec(ctx, `
UPDATE mockup_revisions SET approved_at = transaction_timestamp() WHERE scope = $1 AND revision = $2`, t.key(), revision); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `
UPDATE mockup_screens SET status = $3 WHERE scope = $1 AND revision = $2`, t.key(), revision, webv1.MockStatus_MOCK_STATUS_APPROVED)
	return err
}

// approveScreen approves the newest revision of a screen when it is the revision that the owner saw.
func approveScreen(ctx context.Context, tx *store.Tx, t target, id string, rev uint32) error {
	t, err := resolveTarget(ctx, tx, t, true)
	if err != nil {
		return err
	}
	key := t.key()
	var current uint32
	err = tx.QueryRow(ctx, `
SELECT screen_revision FROM mockup_screens
WHERE scope = $1 AND screen_id = $2 AND revision = (SELECT max(revision) FROM mockup_revisions WHERE scope = $1)`,
		key, id).Scan(&current)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	if current != rev {
		return errStale
	}
	if _, err := tx.Exec(ctx, `
UPDATE mockup_screens SET status = $3
WHERE scope = $1 AND screen_id = $2
AND revision = (SELECT max(revision) FROM mockup_revisions WHERE scope = $1)`, key, id, webv1.MockStatus_MOCK_STATUS_APPROVED); err != nil {
		return err
	}
	return publishMocks(tx, t)
}

// saveReply keeps an agent's reply under a comment of the caller's project. A reply under a reply
// answers the first comment of its thread. A revision names one of the comment's screen.
func saveReply(ctx context.Context, tx *store.Tx, c caller, id int64, req *linkv1.ReplyOnMockupRequest) (*linkv1.ReplyOnMockupResult, error) {
	if c.projectID == "" {
		return nil, errUnknownComment
	}
	t, err := resolveTarget(ctx, tx, c.target, true)
	if errors.Is(err, errNotFound) {
		return nil, errUnknownComment
	}
	if err != nil {
		return nil, err
	}
	key := t.key()
	var screen string
	var root int64
	err = tx.QueryRow(ctx, "SELECT screen_id, coalesce(reply_to, id) FROM mockup_comments WHERE scope = $1 AND id = $2", key, id).
		Scan(&screen, &root)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errUnknownComment
	}
	if err != nil {
		return nil, err
	}
	var rev *uint32
	if req.Rev != nil {
		if screen == "" {
			return nil, errInvalid
		}
		var exists bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM mockup_screens WHERE scope = $1 AND screen_id = $2 AND screen_revision = $3)",
			key, screen, req.GetRev()).Scan(&exists); err != nil {
			return nil, err
		}
		if !exists {
			return nil, errInvalid
		}
		rev = req.Rev
	}
	var reply int64
	if err := tx.QueryRow(ctx, `
INSERT INTO mockup_comments (scope, screen_id, text, agent_id, reply_to, rev) VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
		key, screen, req.GetText(), c.agent, root, rev).Scan(&reply); err != nil {
		return nil, err
	}
	return &linkv1.ReplyOnMockupResult{CommentId: strconv.FormatInt(reply, 10)}, publishMocks(tx, t)
}

func readMocks(ctx context.Context, q querier, t target) (*webv1.MockupState, error) {
	t, err := resolveTarget(ctx, q, t, false)
	if err != nil {
		return nil, err
	}
	scope := t.key()
	m, err := selectMock(ctx, q, scope, "", 0)
	if errors.Is(err, pgx.ErrNoRows) {
		return &webv1.MockupState{}, nil
	}
	if err != nil {
		return nil, err
	}
	comments, err := readComments(ctx, q, scope)
	if err != nil {
		return nil, err
	}
	view := &webv1.MockupState{Revision: m.number, Commit: m.record.Commit, Note: m.record.Note, Comments: comments[""]}
	if m.approved != nil {
		view.ApprovedAt = timestamppb.New(*m.approved)
	}
	screens, err := selectScreens(ctx, q, scope, m.number)
	if err != nil {
		return nil, err
	}
	for _, screen := range m.record.Screens {
		state := screens[screen.Id]
		out := &webv1.MockScreen{
			Id: screen.Id, Name: screen.Name, Kind: webv1.ScreenKind(screen.Kind), Note: screen.Note,
			Status: state.status, Rev: state.rev, UpdatedAt: timestamppb.New(state.updated), Comments: comments[screen.Id],
		}
		for _, state := range screen.States {
			out.States = append(out.States, state.Name)
		}
		view.Screens = append(view.Screens, out)
	}
	for _, c := range m.record.Components {
		view.Components = append(view.Components, &webv1.MockComponent{Id: c.Id, Name: c.Name, Real: c.Real, Note: c.Note,
			HasDemo: c.DemoPath != "", SourcePath: c.SourcePath, ScreenIds: c.ScreenIds})
	}
	for _, f := range m.record.Fields {
		view.Fields = append(view.Fields, &webv1.MockField{Entity: f.Entity, Name: f.Name, Sample: f.Sample,
			Match: webv1.FieldMatch(f.Match), Note: f.Note, ScreenIds: f.ScreenIds})
	}
	view.Changes, err = readChanges(ctx, q, scope)
	if err == nil && t.projectID == "" {
		view.Uses, err = readUses(ctx, q, t.repositoryID, view.Screens)
	}
	return view, err
}

func readChanges(ctx context.Context, q querier, scope string) ([]*webv1.MockChange, error) {
	rows, err := q.Query(ctx, `
SELECT id, screen_id, from_rev, to_rev, changed_at, agent_id, seen
FROM mockup_changes WHERE scope = $1 ORDER BY changed_at DESC, id`, scope)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var changes []*webv1.MockChange
	for rows.Next() {
		change := new(webv1.MockChange)
		var at time.Time
		if err := rows.Scan(&change.Id, &change.ScreenId, &change.FromRev, &change.ToRev, &at, &change.AgentId, &change.Seen); err != nil {
			return nil, err
		}
		change.At = timestamppb.New(at)
		changes = append(changes, change)
	}
	return changes, rows.Err()
}

// readComments returns the comments and replies of each screen, and of the whole design under "".
func readComments(ctx context.Context, q querier, scope string) (map[string][]*webv1.MockComment, error) {
	rows, err := q.Query(ctx, `
SELECT id, screen_id, text, written_at, agent_id, coalesce(reply_to, 0), rev
FROM mockup_comments WHERE scope = $1 ORDER BY id`, scope)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	comments := make(map[string][]*webv1.MockComment)
	for rows.Next() {
		var id, replyTo int64
		var screen string
		var rev *uint32
		comment := new(webv1.MockComment)
		var at time.Time
		if err := rows.Scan(&id, &screen, &comment.Text, &at, &comment.AgentId, &replyTo, &rev); err != nil {
			return nil, err
		}
		comment.Id, comment.At, comment.Rev = strconv.FormatInt(id, 10), timestamppb.New(at), rev
		if replyTo != 0 {
			comment.ReplyTo = strconv.FormatInt(replyTo, 10)
		}
		comments[screen] = append(comments[screen], comment)
	}
	return comments, rows.Err()
}

// readUses names the projects that change the screens. A complete import changes them no more.
func readUses(ctx context.Context, q querier, repository string, screens []*webv1.MockScreen) ([]*webv1.ScreenUse, error) {
	ids := make([]string, 0, len(screens))
	for _, screen := range screens {
		ids = append(ids, screen.Id)
	}
	rows, err := q.Query(ctx, `
SELECT s.screen_id, p.id
FROM projects p JOIN LATERAL (
    SELECT m.scope, m.revision FROM mockup_revisions m WHERE m.scope = 'project:' || p.id ORDER BY m.revision DESC LIMIT 1
) m ON true JOIN mockup_screens s USING (scope, revision)
WHERE p.repository_id = $1 AND NOT p.archived AND s.screen_id = ANY($2) AND s.status <> $3
    AND NOT (p.import_request_id IS NOT NULL AND p.import_status = $4)
ORDER BY s.screen_id, p.id`, repository, ids, webv1.MockStatus_MOCK_STATUS_APPROVED, int32(webv1.ImportStatus_IMPORT_STATUS_COMPLETE))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var uses []*webv1.ScreenUse
	for rows.Next() {
		var screen, project string
		if err := rows.Scan(&screen, &project); err != nil {
			return nil, err
		}
		if len(uses) == 0 || uses[len(uses)-1].ScreenId != screen {
			uses = append(uses, &webv1.ScreenUse{ScreenId: screen})
		}
		uses[len(uses)-1].ProjectIds = append(uses[len(uses)-1].ProjectIds, project)
	}
	return uses, rows.Err()
}
