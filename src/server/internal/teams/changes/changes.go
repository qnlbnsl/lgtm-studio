// Package changes keeps the changes that the owner applied to the instructions of agents: the text
// of an approved suggestion, its scope and its revisions, and the starts that received them. The
// settings part saves a change, and the role library adds the changes in force to a start.
package changes

import (
	"context"
	"embed"
	"errors"
	"io/fs"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	// maxTextBytes bounds the text of one change.
	maxTextBytes = 2000
	// maxStartBytes bounds the changes that one start can receive together.
	maxStartBytes = 3500
	maxRevisions  = 50
	maxChanges    = 200
	title         = "## Changes that the owner approved"
)

var (
	// ErrStale refuses a revision that was made against an older one.
	ErrStale = store.NewDomainError("This change has a newer revision. Refresh and review it again.")
	// ErrFull refuses a change that the instructions of its agents have no room for.
	ErrFull = store.NewDomainError("The approved changes of these agents are longer than 3,500 bytes together. Shorten the text or withdraw another change.")
	// ErrInvalid refuses a text or a scope that cannot be saved.
	ErrInvalid = store.NewDomainError("Give a text of 1 to 2,000 bytes and a repository that Studio has.")

	profileID = regexp.MustCompile(`^[a-z0-9-]{0,64}$`)
)

//go:embed migrations/*.sql
var embedded embed.FS

// Migrations provides the embedded schema of the applied changes to the store.
func Migrations() store.Migrations {
	files, err := fs.Sub(embedded, "migrations")
	if err != nil {
		panic(err)
	}
	return store.Migrations{Part: "instruction_changes", Files: files}
}

// Querier reads rows in a write or a read.
type Querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// Save stores the next revision of a change, and is the only place that stores one. An empty id
// makes a new change of the suggestion. base is the revision that the owner saw, and a nil content
// withdraws the change.
func Save(ctx context.Context, tx *store.Tx, id string, base uint32, suggestion string, content *webv1.InstructionText) error {
	if id == "" {
		if content == nil {
			return ErrInvalid
		}
		var err error
		if id, err = store.NewID(); err != nil {
			return err
		}
	} else {
		var newest uint32
		err := tx.QueryRow(ctx, "SELECT revision, suggestion FROM instruction_changes WHERE change_id=$1 ORDER BY revision DESC LIMIT 1", id).Scan(&newest, &suggestion)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && newest != base {
			return ErrStale
		}
		if err != nil {
			return err
		}
	}
	if content == nil {
		content = &webv1.InstructionText{}
	} else if err := check(ctx, tx, id, content); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO instruction_changes (change_id,revision,suggestion,text,repository_id,profile,saved_at)
VALUES ($1,$2,$3,$4,$5,$6,CURRENT_TIMESTAMP) ON CONFLICT (change_id,revision) DO NOTHING`,
		id, base+1, suggestion, strings.TrimSpace(content.GetText()), content.GetRepositoryId(), content.GetProfile())
	if err == nil && tag.RowsAffected() == 0 {
		return ErrStale
	}
	return err
}

// check refuses a content that no start could receive.
func check(ctx context.Context, tx *store.Tx, id string, content *webv1.InstructionText) error {
	text := strings.TrimSpace(content.GetText())
	if text == "" || len(text) > maxTextBytes || !utf8.ValidString(text) || strings.ContainsRune(text, 0) || !profileID.MatchString(content.GetProfile()) {
		return ErrInvalid
	}
	if content.GetRepositoryId() != "" {
		var exists bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM repositories WHERE id=$1 AND NOT removed)", content.GetRepositoryId()).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return ErrInvalid
		}
	}
	others, err := inForce(ctx, tx, time.Time{})
	if err != nil {
		return err
	}
	// Every repository and profile that the change can meet another change in is one start to check.
	all := []Applied{{id: id, Text: text, repository: content.GetRepositoryId(), profile: content.GetProfile()}}
	for _, other := range others {
		if other.id != id {
			all = append(all, other)
		}
	}
	for _, repository := range all {
		for _, profile := range all {
			start := matching(all, repository.repository, profile.profile)
			if len(start) > 0 && start[0].id == id && len(Section(start)) > maxStartBytes {
				return ErrFull
			}
		}
	}
	return nil
}

// Applied is the revision of a change that a start receives.
type Applied struct {
	id                  string
	revision            uint32
	Text                string
	repository, profile string
}

// inForce returns the changes in force at the time, the oldest first. A zero time means now.
func inForce(ctx context.Context, q Querier, at time.Time) ([]Applied, error) {
	if at.IsZero() {
		at = time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	rows, err := q.Query(ctx, `SELECT c.change_id, c.revision, c.text, c.repository_id, c.profile FROM instruction_changes c
WHERE c.revision=(SELECT max(n.revision) FROM instruction_changes n WHERE n.change_id=c.change_id AND n.saved_at<=$1)
AND c.text<>''
ORDER BY (SELECT min(f.saved_at) FROM instruction_changes f WHERE f.change_id=c.change_id), c.change_id`, at)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []Applied
	for rows.Next() {
		var a Applied
		if err := rows.Scan(&a.id, &a.revision, &a.Text, &a.repository, &a.profile); err != nil {
			return nil, err
		}
		list = append(list, a)
	}
	return list, rows.Err()
}

func matching(all []Applied, repository, profile string) []Applied {
	var list []Applied
	for _, a := range all {
		if (a.repository == "" || a.repository == repository) && (a.profile == "" || a.profile == profile) {
			list = append(list, a)
		}
	}
	return list
}

// ForStart returns the changes that a start of the profile in the project receives. at is the
// moment whose revisions the start keeps, such as the beginning of its sprint, and zero for now.
func ForStart(ctx context.Context, q Querier, projectID, profile string, at time.Time) ([]Applied, error) {
	all, err := inForce(ctx, q, at)
	if err != nil || len(all) == 0 {
		return nil, err
	}
	var repository string
	err = q.QueryRow(ctx, "SELECT coalesce(repository_id,'') FROM projects WHERE id=$1", projectID).Scan(&repository)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	return matching(all, repository, profile), nil
}

// Section returns the part of the instructions that holds the changes.
func Section(list []Applied) string {
	if len(list) == 0 {
		return ""
	}
	var text strings.Builder
	text.WriteString(title + "\n")
	for _, a := range list {
		text.WriteString("\n- " + strings.ReplaceAll(a.Text, "\n", "\n  "))
	}
	return text.String()
}

// SaveStart keeps which changes the instructions of a start hold, in the write that stores the
// start. leftOut says that the instructions had no room for them.
func SaveStart(ctx context.Context, tx *store.Tx, agentID, startID string, list []Applied, leftOut bool) error {
	for _, a := range list {
		if _, err := tx.Exec(ctx, `INSERT INTO instruction_change_starts (change_id,revision,agent_id,start_id,left_out)
VALUES ($1,$2,$3,$4,$5) ON CONFLICT (start_id,change_id) DO NOTHING`, a.id, a.revision, agentID, startID, leftOut); err != nil {
			return err
		}
	}
	return nil
}

// Received records that the machine fetched the instructions of the start.
func Received(ctx context.Context, tx *store.Tx, startID string) error {
	_, err := tx.Exec(ctx, "UPDATE instruction_change_starts SET received_at=CURRENT_TIMESTAMP WHERE start_id=$1 AND received_at IS NULL AND NOT left_out", startID)
	return err
}

// List returns the changes that the agents of the repository get, or every change, the newest first.
func List(ctx context.Context, q Querier, repository string) ([]*webv1.InstructionChange, error) {
	rows, err := q.Query(ctx, `SELECT c.change_id, c.revision, c.suggestion, c.text, c.repository_id, c.profile, c.saved_at,
 (SELECT count(*) FROM instruction_change_starts s WHERE s.change_id=c.change_id AND s.revision=c.revision AND s.received_at IS NOT NULL),
 (SELECT count(*) FROM instruction_change_starts s WHERE s.change_id=c.change_id AND s.revision=c.revision AND s.left_out),
 coalesce((SELECT s.agent_id FROM instruction_change_starts s WHERE s.change_id=c.change_id AND s.revision=c.revision AND s.received_at IS NOT NULL
  ORDER BY s.received_at DESC, s.start_id LIMIT 1),''),
 (SELECT max(s.received_at) FROM instruction_change_starts s WHERE s.change_id=c.change_id AND s.revision=c.revision)
FROM instruction_changes c JOIN (SELECT change_id, max(revision) AS revision FROM instruction_changes GROUP BY change_id) newest ON newest.change_id=c.change_id
JOIN instruction_changes n ON n.change_id=c.change_id AND n.revision=newest.revision
WHERE ($1='' OR n.repository_id IN ('',$1)) AND c.revision>newest.revision-$2
ORDER BY n.saved_at DESC, c.change_id, c.revision DESC`, repository, maxRevisions)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []*webv1.InstructionChange
	for rows.Next() {
		var id, suggestion string
		var saved time.Time
		var last *time.Time
		content := &webv1.InstructionText{}
		r := &webv1.InstructionRevision{}
		if err := rows.Scan(&id, &r.Number, &suggestion, &content.Text, &content.RepositoryId, &content.Profile, &saved,
			&r.Received, &r.LeftOut, &r.LastAgentId, &last); err != nil {
			return nil, err
		}
		r.SavedAt = timestamppb.New(saved)
		if last != nil {
			r.LastReceivedAt = timestamppb.New(*last)
		}
		if content.Text != "" {
			r.Content = content
		}
		if len(list) == 0 || list[len(list)-1].Id != id {
			if len(list) == maxChanges {
				break
			}
			list = append(list, &webv1.InstructionChange{Id: id, Suggestion: suggestion})
		}
		list[len(list)-1].Revisions = append(list[len(list)-1].Revisions, r)
	}
	return list, rows.Err()
}
