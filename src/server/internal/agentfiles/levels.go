// Package agentfiles keeps the files that each agent starts with: the guardrail text, the
// document of each harness and the skills of the global level, of each repository and of each
// project, with their history; the secrets of tool servers by name; the replacing texts of the
// roles; the owner's approvals of the instruction files of repositories; and what each start
// received. The server composes a start's text and files when it stores the start, and the runner
// fetches them with GetStartInstructions, GetStartFiles and GetStartSecrets. Stage 2, part 10.
package agentfiles

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// MaxRevisions is the number of revisions that the server keeps of each level (rule 38a).
const MaxRevisions = 200

// LevelRef names a level: neither identifier is the global level.
type LevelRef struct {
	ProjectID    string
	RepositoryID string
}

// key is the level's key in the tables.
func (r LevelRef) key() string {
	switch {
	case r.ProjectID != "":
		return "project:" + r.ProjectID
	case r.RepositoryID != "":
		return "repository:" + r.RepositoryID
	}
	return "global"
}

func (r LevelRef) global() bool { return r.ProjectID == "" && r.RepositoryID == "" }

// topic is the feed topic of the levels. A change's key is the level's key.
const topic = "agent_file_levels"

var (
	errUnknownProject    = store.NewDomainError("The project does not exist.")
	errUnknownRepository = store.NewDomainError("The repository does not exist.")
	errStale             = store.NewDomainError("The level changed since it was read.")
	ErrTooLarge          = store.NewDomainError("The agent files of a project would be larger than 1 MiB.")
	errNoRevision        = store.NewDomainError("The revision is not in the level's history.")
)

// content keeps only the stored parts of a level.
func content(level *lgtmv1.Level) *lgtmv1.Level {
	return &lgtmv1.Level{Text: level.GetText(), TextMode: level.GetTextMode(), Documents: level.GetDocuments(), Skills: level.GetSkills()}
}

func encode(level *lgtmv1.Level) ([]byte, error) {
	return proto.MarshalOptions{Deterministic: true}.Marshal(content(level))
}

func decode(data []byte) (*lgtmv1.Level, error) {
	level := &lgtmv1.Level{}
	return level, proto.Unmarshal(data, level)
}

// checkLevelOwner refuses a level of a project or a repository that does not exist.
func checkLevelOwner(ctx context.Context, q machines.Querier, ref LevelRef) error {
	var exists bool
	switch {
	case ref.ProjectID != "":
		if err := q.QueryRow(ctx, "SELECT EXISTS (SELECT FROM projects WHERE id = $1)", ref.ProjectID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return errUnknownProject
		}
	case ref.RepositoryID != "":
		if err := q.QueryRow(ctx, "SELECT EXISTS (SELECT FROM repositories WHERE id = $1)", ref.RepositoryID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return errUnknownRepository
		}
	}
	return nil
}

// readLevel returns a level as it is now, with its revision and time. A level that was never
// saved is revision 0: the shipped documents for the global level, and nothing for the others.
func readLevel(ctx context.Context, q machines.Querier, ref LevelRef) (*lgtmv1.Level, error) {
	var data []byte
	var revision int64
	var changedAt time.Time
	err := q.QueryRow(ctx, "SELECT content, revision, changed_at FROM agent_file_levels WHERE level_key = $1", ref.key()).
		Scan(&data, &revision, &changedAt)
	var level *lgtmv1.Level
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		level = &lgtmv1.Level{}
		if ref.global() {
			level = shippedLevel()
		}
	case err != nil:
		return nil, err
	default:
		if level, err = decode(data); err != nil {
			return nil, err
		}
		level.Revision = uint64(revision)
		level.ChangedAt = timestamppb.New(changedAt)
	}
	stamp(level, ref)
	return level, nil
}

// stamp puts the level's names and LGTM Studio's own keys into a level for a reply.
func stamp(level *lgtmv1.Level, ref LevelRef) {
	if ref.ProjectID != "" {
		level.ProjectId = proto.String(ref.ProjectID)
	}
	if ref.RepositoryID != "" {
		level.RepositoryId = proto.String(ref.RepositoryID)
	}
	level.Fixed = fixedLevelDocuments()
	level.SupportsSkillRoles = true
}

// changedParts names the parts in which two contents differ, as LevelRevision.changed names them.
func changedParts(before, after *lgtmv1.Level) []string {
	var changed []string
	if before.GetText() != after.GetText() || before.GetTextMode() != after.GetTextMode() {
		changed = append(changed, "text")
	}
	for _, harness := range Harnesses {
		a, b := documentOf(before, harness), documentOf(after, harness)
		if a.GetText() != b.GetText() || a.GetMode() != b.GetMode() {
			changed = append(changed, "document:"+harness)
		}
	}
	names := map[string]bool{}
	for _, skill := range before.GetSkills() {
		names[skill.GetName()] = true
	}
	for _, skill := range after.GetSkills() {
		names[skill.GetName()] = true
	}
	sorted := make([]string, 0, len(names))
	for name := range names {
		sorted = append(sorted, name)
	}
	sort.Strings(sorted)
	for _, name := range sorted {
		if !proto.Equal(skillOf(before, name), skillOf(after, name)) {
			changed = append(changed, "skill:"+name)
		}
	}
	return changed
}

func skillOf(level *lgtmv1.Level, name string) *lgtmv1.Skill {
	for _, skill := range level.GetSkills() {
		if skill.GetName() == name {
			return skill
		}
	}
	return nil
}

// lockLevels serializes every save of every level, so that the size check of rule 22 sees the
// levels that the save combines with.
func lockLevels(ctx context.Context, tx *store.Tx) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('lgtm-agent-file-levels', 0))")
	return err
}

// saveLevel stores the next content of a level when the caller read its current revision, keeps
// the revision in the history, and returns the new revision. The change function gets a copy of
// the current content and returns the next one, or an error that refuses the save.
func (s *Service) saveLevel(ctx context.Context, tx *store.Tx, ref LevelRef, base uint64, change func(*lgtmv1.Level) (*lgtmv1.Level, error)) (uint64, error) {
	if err := lockLevels(ctx, tx); err != nil {
		return 0, err
	}
	if err := checkLevelOwner(ctx, tx, ref); err != nil {
		return 0, err
	}
	current, err := readLevel(ctx, tx, ref)
	if err != nil {
		return 0, err
	}
	if current.GetRevision() != base {
		return 0, errStale
	}
	next, err := change(proto.Clone(content(current)).(*lgtmv1.Level))
	if err != nil {
		return 0, err
	}
	next = normalize(next, ref)
	if err := s.checkLevel(ctx, tx, next); err != nil {
		return 0, err
	}
	if err := checkCompositionSizes(ctx, tx, ref, next); err != nil {
		return 0, err
	}
	return writeLevel(ctx, tx, ref, current, next)
}

// BeginProjectText stores the first text of a new project's level, in the write that creates the
// project and before its first start. The text adds to the levels above.
func (s *Service) BeginProjectText(ctx context.Context, tx *store.Tx, projectID, text string) error {
	if err := validateText(text); err != nil {
		return err
	}
	_, err := s.saveLevel(ctx, tx, LevelRef{ProjectID: projectID}, 0, func(level *lgtmv1.Level) (*lgtmv1.Level, error) {
		level.Text = text
		return level, nil
	})
	return err
}

// writeLevel stores a content as the level's next revision with its history, and records the
// change for the watches.
func writeLevel(ctx context.Context, tx *store.Tx, ref LevelRef, current, next *lgtmv1.Level) (uint64, error) {
	data, err := encode(next)
	if err != nil {
		return 0, err
	}
	revision := int64(current.GetRevision()) + 1
	var repositoryID, projectID *string
	if ref.ProjectID != "" {
		projectID = &ref.ProjectID
	} else if ref.RepositoryID != "" {
		repositoryID = &ref.RepositoryID
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO agent_file_levels (level_key, repository_id, project_id, revision, content, changed_at)
VALUES ($1, $2, $3, $4, $5, clock_timestamp())
ON CONFLICT (level_key) DO UPDATE SET revision = EXCLUDED.revision, content = EXCLUDED.content, changed_at = EXCLUDED.changed_at`,
		ref.key(), repositoryID, projectID, revision, data); err != nil {
		return 0, err
	}
	changed := changedParts(current, next)
	if changed == nil {
		changed = []string{}
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO agent_file_level_revisions (level_key, revision, content, changed, changed_at)
SELECT level_key, revision, content, $2, changed_at FROM agent_file_levels WHERE level_key = $1`, ref.key(), changed); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `
DELETE FROM agent_file_level_revisions WHERE level_key = $1 AND revision <= $2`, ref.key(), revision-MaxRevisions); err != nil {
		return 0, err
	}
	if err := tx.Record(store.ChangeRef{Topic: topic, Key: ref.key(), Change: store.Saved}); err != nil {
		return 0, err
	}
	// Every agent's mark of "Changed since this start" may change with any level.
	return uint64(revision), recordAgentsChanged(tx)
}

// normalize sorts a content's documents and skills, drops empty documents, and gives the modes
// of rule 7: the global level has none, and "Add" is the default of the others.
func normalize(level *lgtmv1.Level, ref LevelRef) *lgtmv1.Level {
	mode := func(m lgtmv1.LevelMode) lgtmv1.LevelMode {
		if ref.global() {
			return lgtmv1.LevelMode_LEVEL_MODE_UNSPECIFIED
		}
		if m != lgtmv1.LevelMode_LEVEL_MODE_REPLACE {
			return lgtmv1.LevelMode_LEVEL_MODE_ADD
		}
		return m
	}
	out := &lgtmv1.Level{Text: level.GetText(), TextMode: mode(level.GetTextMode())}
	for _, harness := range Harnesses {
		document := documentOf(level, harness)
		if document == nil || (document.GetText() == "" && mode(document.GetMode()) != lgtmv1.LevelMode_LEVEL_MODE_REPLACE) {
			continue
		}
		out.Documents = append(out.Documents, &lgtmv1.HarnessDocument{Harness: harness, Text: document.GetText(), Mode: mode(document.GetMode())})
	}
	out.Skills = append(out.Skills, level.GetSkills()...)
	sort.Slice(out.Skills, func(i, j int) bool { return out.Skills[i].GetName() < out.Skills[j].GetName() })
	return out
}

// checkLevel checks every part of a content: the text, each document against the stored secrets,
// and each skill.
func (s *Service) checkLevel(ctx context.Context, tx *store.Tx, level *lgtmv1.Level) error {
	if err := validateText(level.GetText()); err != nil {
		return err
	}
	known, err := secretNames(ctx, tx)
	if err != nil {
		return err
	}
	for _, document := range level.GetDocuments() {
		if _, err := validateDocument(document.GetHarness(), document.GetText(), known); err != nil {
			return err
		}
	}
	if len(level.GetSkills()) > MaxSkills {
		return invalid("A level holds at most 16 skills.")
	}
	for _, skill := range level.GetSkills() {
		if err := validateSkill(skill); err != nil {
			return err
		}
	}
	return nil
}

// levelsAbove returns the levels that combine for a project, the global level first: the global
// level, the repository's level and the project's level. A level replaced by next is taken from
// next, so that a save can be checked before it is stored.
func levelsFor(ctx context.Context, q machines.Querier, repositoryID, projectID string, saving LevelRef, next *lgtmv1.Level) ([]*lgtmv1.Level, error) {
	refs := []LevelRef{{}}
	if repositoryID != "" {
		refs = append(refs, LevelRef{RepositoryID: repositoryID})
	}
	if projectID != "" {
		refs = append(refs, LevelRef{ProjectID: projectID})
	}
	levels := make([]*lgtmv1.Level, 0, 3)
	for _, ref := range refs {
		if next != nil && ref == saving {
			levels = append(levels, next)
			continue
		}
		level, err := readLevel(ctx, q, ref)
		if err != nil {
			return nil, err
		}
		levels = append(levels, level)
	}
	if repositoryID == "" && projectID != "" {
		// A project always has a repository; the repository's place stays empty otherwise.
		levels = append(levels[:1], append([]*lgtmv1.Level{nil}, levels[1:]...)...)
	}
	return levels, nil
}

// checkCompositionSizes refuses a save after which the agent files of any harness of any project
// that the level reaches would be larger than 1 MiB (rule 22). The global level reaches every
// project and an agent without a project.
func checkCompositionSizes(ctx context.Context, tx *store.Tx, saving LevelRef, next *lgtmv1.Level) error {
	type pair struct{ repositoryID, projectID string }
	var targets []pair
	query := "SELECT repository_id, id FROM projects"
	var args []any
	switch {
	case saving.ProjectID != "":
		query += " WHERE id = $1"
		args = append(args, saving.ProjectID)
	case saving.RepositoryID != "":
		query += " WHERE repository_id = $1"
		args = append(args, saving.RepositoryID)
		targets = append(targets, pair{repositoryID: saving.RepositoryID})
	default:
		targets = append(targets, pair{})
	}
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var p pair
		if err := rows.Scan(&p.repositoryID, &p.projectID); err != nil {
			rows.Close()
			return err
		}
		targets = append(targets, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, target := range targets {
		levels, err := levelsFor(ctx, tx, target.repositoryID, target.projectID, saving, next)
		if err != nil {
			return err
		}
		composition, err := combine(levels...)
		if err != nil {
			return err
		}
		for _, harness := range Harnesses {
			files, _ := composition.files(harness)
			if filesSize(files) > MaxCompositionBytes {
				return ErrTooLarge
			}
		}
	}
	return nil
}
