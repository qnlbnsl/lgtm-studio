package workflow

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The states of a version as the table definitions stores them.
const (
	stateProposed = "proposed"
	stateApproved = "approved"
	stateRejected = "rejected"
	stateRetired  = "retired"
	stateRevoked  = "revoked"
)

var stateNames = map[string]webv1.DefinitionState{
	stateProposed: webv1.DefinitionState_DEFINITION_STATE_PROPOSED, stateApproved: webv1.DefinitionState_DEFINITION_STATE_APPROVED,
	stateRejected: webv1.DefinitionState_DEFINITION_STATE_REJECTED, stateRetired: webv1.DefinitionState_DEFINITION_STATE_RETIRED,
	stateRevoked: webv1.DefinitionState_DEFINITION_STATE_REVOKED,
}

// topicRuns is the feed topic of the runs. Its key is the project.
const topicRuns = "workflow_runs"

// These keys ask the watch of the runs and the watch of the projects for a new snapshot.
const (
	runsRefreshKey     = "!refresh"
	projectsRefreshKey = "refresh"
)

// RowsQuerier reads rows. Both a write and a read transaction of the store are one.
type RowsQuerier interface {
	Querier
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// repositoryFileID is the form of a repository identifier.
var repositoryFileID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)

// definitionKey names a stored definition.
type definitionKey struct{ kind, scope, repositoryID, id string }

func keyOf(ref *webv1.DefinitionRef) (definitionKey, error) {
	k := definitionKey{repositoryID: ref.GetRepositoryId(), id: ref.GetId()}
	switch ref.GetKind() {
	case webv1.DefinitionKind_DEFINITION_KIND_AGENT:
		k.kind = "agent"
	case webv1.DefinitionKind_DEFINITION_KIND_WORKFLOW:
		k.kind = "workflow"
	}
	k.scope = scopeColumn(ref.GetScope())
	if k.kind == "" || k.scope == "" || !definitionID.MatchString(k.id) || (k.scope == "repository") != (k.repositoryID != "") ||
		k.repositoryID != "" && !repositoryFileID.MatchString(k.repositoryID) {
		return definitionKey{}, refuse(connect.CodeInvalidArgument, sentenceInvalidRequest)
	}
	return k, nil
}

func scopeColumn(scope webv1.DefinitionScope) string {
	switch scope {
	case webv1.DefinitionScope_DEFINITION_SCOPE_SHIPPED:
		return "shipped"
	case webv1.DefinitionScope_DEFINITION_SCOPE_GLOBAL:
		return "global"
	case webv1.DefinitionScope_DEFINITION_SCOPE_REPOSITORY:
		return "repository"
	}
	return ""
}

func scopeOf(column string) webv1.DefinitionScope {
	switch column {
	case "shipped":
		return webv1.DefinitionScope_DEFINITION_SCOPE_SHIPPED
	case "global":
		return webv1.DefinitionScope_DEFINITION_SCOPE_GLOBAL
	}
	return webv1.DefinitionScope_DEFINITION_SCOPE_REPOSITORY
}

func refOf(kind, scope, repositoryID, id string) *webv1.DefinitionRef {
	ref := &webv1.DefinitionRef{Kind: webv1.DefinitionKind_DEFINITION_KIND_AGENT, Scope: scopeOf(scope), RepositoryId: repositoryID, Id: id}
	if kind == "workflow" {
		ref.Kind = webv1.DefinitionKind_DEFINITION_KIND_WORKFLOW
	}
	return ref
}

// stored is one version of a definition.
type stored struct {
	definitionKey
	version       uint32
	name          string
	body, sum     []byte
	state, commit string
	saveID        string
	origin        *webv1.DefinitionOrigin
	// before is the content that a version with a cause changed.
	before []byte
	// files are the exact files of a repository's version. A commit's own form of a file stays there
	// until the content of that file changes.
	files   []repositoryFile
	savedAt time.Time
}

func (d stored) wire() *webv1.DefinitionVersion {
	return &webv1.DefinitionVersion{Version: d.version, State: stateNames[d.state], SavedAt: timestamppb.New(d.savedAt), SourceCommit: d.commit, Sha256: d.sum,
		Cause: d.origin.GetCause()}
}

const definitionColumns = `kind, scope, repository_id, id, version, name, body, sha256, state, source_commit, save_id, origin, before_body, files, saved_at`

func scanDefinition(row interface{ Scan(...any) error }) (stored, error) {
	var d stored
	var version int32
	var origin, files []byte
	if err := row.Scan(&d.kind, &d.scope, &d.repositoryID, &d.id, &version, &d.name, &d.body, &d.sum, &d.state, &d.commit, &d.saveID, &origin, &d.before, &files, &d.savedAt); err != nil {
		return d, err
	}
	d.version = uint32(version)
	if d.scope == "repository" {
		if err := json.Unmarshal([]byte(cmp.Or(string(files), "null")), &d.files); err != nil {
			return d, err
		}
	}
	var err error
	d.origin, err = parseOrigin(origin)
	return d, err
}

// readVersions returns every version of a definition, newest first.
func readVersions(ctx context.Context, q RowsQuerier, k definitionKey) ([]stored, error) {
	rows, err := q.Query(ctx, `SELECT `+definitionColumns+` FROM definitions
WHERE kind = $1 AND scope = $2 AND repository_id = $3 AND id = $4 ORDER BY version DESC`, k.kind, k.scope, k.repositoryID, k.id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []stored
	for rows.Next() {
		d, err := scanDefinition(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, d)
	}
	return list, rows.Err()
}

// readCurrent returns the current version of a definition: the newest approved one.
func readCurrent(ctx context.Context, q Querier, k definitionKey) (stored, bool, error) {
	d, err := scanDefinition(q.QueryRow(ctx, `SELECT `+definitionColumns+` FROM definitions
WHERE kind = $1 AND scope = $2 AND repository_id = $3 AND id = $4 AND state = 'approved' ORDER BY version DESC LIMIT 1`,
		k.kind, k.scope, k.repositoryID, k.id))
	if errors.Is(err, pgx.ErrNoRows) {
		return stored{}, false, nil
	}
	return d, err == nil, err
}

// find returns the current version of an identifier in the order repository, global. The caller
// looks at the shipped definitions when it finds none.
func find(ctx context.Context, q Querier, kind, repositoryID, id string) (stored, bool, error) {
	if repositoryID != "" {
		if d, ok, err := readCurrent(ctx, q, definitionKey{kind, "repository", repositoryID, id}); err != nil || ok {
			return d, ok, err
		}
	}
	return readCurrent(ctx, q, definitionKey{kind, "global", "", id})
}

// insertVersion stores the next version of a definition.
func insertVersion(ctx context.Context, tx *store.Tx, d stored) error {
	var origin []byte
	if d.origin != nil {
		var err error
		if origin, err = proto.Marshal(d.origin); err != nil {
			return err
		}
	}
	files, err := json.Marshal(d.files)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO definitions (`+definitionColumns+`) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)`,
		d.kind, d.scope, d.repositoryID, d.id, int32(d.version), d.name, d.body, d.sum, d.state, d.commit, d.saveID, origin, d.before, files, d.savedAt)
	return err
}

// content is the bytes, the name and the hash of a definition that a request carries.
func content(profile *webv1.AgentProfile, w *webv1.Workflow) (body []byte, name string, sum [sha256.Size]byte, err error) {
	if profile != nil {
		body, err = marshalProfile(profile)
		name = profile.GetName()
	} else {
		body, err = Marshal(w)
		name = w.GetName()
	}
	return body, name, sha256.Sum256(body), err
}

// Marshal writes a workflow as the JSON of a workflow file.
func Marshal(w *webv1.Workflow) ([]byte, error) {
	return marshalJSON(w)
}

// marshalJSON writes a message as indented JSON whose bytes depend on the message alone. The output
// of protojson changes its spaces from one build to the next, and the versions compare by checksum.
func marshalJSON(m proto.Message) ([]byte, error) {
	body, err := protojson.MarshalOptions{UseProtoNames: true}.Marshal(m)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := json.Indent(&out, body, "", "  "); err != nil {
		return nil, err
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}

// pinnedProfile is a profile with the version that a run or an agent keeps.
type pinnedProfile struct {
	profile *webv1.AgentProfile
	scope   string
	repo    string
	version uint32
	body    []byte
}

func (p pinnedProfile) ref() *webv1.DefinitionRef {
	return refOf("agent", p.scope, p.repo, p.profile.GetId())
}

// findProfile returns the current version of a profile in the order repository, global, shipped. The
// prompt of a shipped profile is the owner's text of its role when the owner replaced it.
func findProfile(ctx context.Context, q RowsQuerier, repositoryID, id string) (pinnedProfile, bool, error) {
	d, ok, err := find(ctx, q, "agent", repositoryID, id)
	if err != nil {
		return pinnedProfile{}, false, err
	}
	if ok {
		p, err := parseProfile(d.body)
		return pinnedProfile{profile: p, scope: d.scope, repo: d.repositoryID, version: d.version, body: d.body}, err == nil, err
	}
	p := shippedProfile(id)
	if p == nil {
		return pinnedProfile{}, false, nil
	}
	p, err = withOwnerText(ctx, q, p)
	if err != nil {
		return pinnedProfile{}, false, err
	}
	body, err := marshalProfile(p)
	return pinnedProfile{profile: p, scope: "shipped", body: body}, err == nil, err
}

// findWorkflow returns the current version of a workflow in the order repository, global, shipped.
func findWorkflow(ctx context.Context, q Querier, repositoryID, id string) (Effective, bool, error) {
	d, ok, err := find(ctx, q, "workflow", repositoryID, id)
	if err != nil {
		return Effective{}, false, err
	}
	if !ok {
		e, ok := ShippedWorkflow(id)
		return e, ok, nil
	}
	w, err := Parse(d.body)
	if err != nil {
		return Effective{}, false, err
	}
	source := webv1.WorkflowSource_WORKFLOW_SOURCE_SERVER
	if d.scope == "repository" {
		source = webv1.WorkflowSource_WORKFLOW_SOURCE_REPOSITORY
	}
	return Effective{Workflow: w, Source: source, Body: d.body, SHA256: sha256.Sum256(d.body), Version: d.version,
		Ref: refOf("workflow", d.scope, d.repositoryID, d.id)}, true, nil
}

// repositoryDefinition is one definition that was read from a repository's files.
type repositoryDefinition struct {
	kind, id string
	profile  *webv1.AgentProfile
	workflow *webv1.Workflow
	// files are the exact files that the definition was read from.
	files []repositoryFile
	// pending is true while the checkout still has the version that the owner saved in Studio, and no
	// commit that Studio read has it.
	pending bool
	// problem says why the files are not valid. The definition then has no content.
	problem string
}

// unseenSaves returns the versions of a repository that were saved in Studio, are the newest ones of
// their definitions, and were not seen in a commit yet.
func unseenSaves(ctx context.Context, q RowsQuerier, repositoryID string) (map[definitionKey]stored, error) {
	rows, err := q.Query(ctx, `SELECT `+definitionColumns+` FROM definitions d WHERE scope = 'repository' AND repository_id = $1 AND save_id <> '' AND source_commit = ''
    AND NOT EXISTS (SELECT 1 FROM definitions n WHERE n.kind = d.kind AND n.scope = d.scope AND n.repository_id = d.repository_id AND n.id = d.id AND n.version > d.version)`, repositoryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := map[definitionKey]stored{}
	for rows.Next() {
		d, err := scanDefinition(rows)
		if err != nil {
			return nil, err
		}
		list[d.definitionKey] = d
	}
	return list, rows.Err()
}

// propose stores each definition of a repository that differs from its newest version as a proposed
// version. A file that is the same as an approved, rejected or revoked newest version proposes
// nothing. A version that waits for its commit keeps waiting while the commit has the current version,
// and another content replaces it. A proposed version of an earlier commit ends when this commit does
// not have it. A definition whose file is gone keeps its other versions: the owner retires it. It also
// keeps what the commit has, so that an approval can look at the whole commit.
func propose(ctx context.Context, tx *store.Tx, repositoryID, commit string, files []repositoryDefinition, at time.Time) ([]stored, error) {
	var proposed []stored
	if _, err := tx.Exec(ctx, "DELETE FROM definition_commits WHERE repository_id = $1", repositoryID); err != nil {
		return nil, err
	}
	has := func(f repositoryDefinition, sum []byte) error {
		_, err := tx.Exec(ctx, "INSERT INTO definition_commits (repository_id, kind, id, sha256, problem) VALUES ($1, $2, $3, $4, $5)", repositoryID, f.kind, f.id, sum, f.problem)
		return err
	}
	for _, f := range files {
		if f.problem != "" {
			if err := has(f, nil); err != nil {
				return nil, err
			}
			continue
		}
		k := definitionKey{f.kind, "repository", repositoryID, f.id}
		body, name, sum, err := content(f.profile, f.workflow)
		if err != nil {
			return nil, err
		}
		if err := has(f, sum[:]); err != nil {
			return nil, err
		}
		versions, err := readVersions(ctx, tx, k)
		if err != nil {
			return nil, err
		}
		// The version keeps the commit's own form of its files, so a later save knows them.
		keep := func(d stored, commit string) error {
			files, err := json.Marshal(f.files)
			if err != nil {
				return err
			}
			_, err = tx.Exec(ctx, "UPDATE definitions SET source_commit = $6, files = $7 WHERE kind = $1 AND scope = $2 AND repository_id = $3 AND id = $4 AND version = $5",
				k.kind, k.scope, k.repositoryID, k.id, int32(d.version), commit, files)
			return err
		}
		next := uint32(1)
		if len(versions) > 0 {
			newest := versions[0]
			if bytes.Equal(newest.sum, sum[:]) && newest.state != stateRetired {
				if newest.state == stateProposed {
					// The versions that one commit has are approved together, so each names the newest commit.
					newest.commit = commit
					proposed = append(proposed, newest)
				}
				if err := keep(newest, newest.commit); err != nil {
					return nil, err
				}
				continue
			}
			if active := current(versions); active != nil && bytes.Equal(active.sum, sum[:]) {
				if err := keep(*active, active.commit); err != nil {
					return nil, err
				}
				continue
			}
			if f.pending && slices.ContainsFunc(versions[1:], func(v stored) bool { return bytes.Equal(v.sum, sum[:]) }) {
				continue
			}
			next = newest.version + 1
			if err := refuseProposed(ctx, tx, k); err != nil {
				return nil, err
			}
		}
		base, _, _, err := inForce(ctx, tx, k)
		if err != nil {
			return nil, err
		}
		d := stored{definitionKey: k, version: next, name: name, body: body, sum: sum[:], state: stateProposed, commit: commit,
			origin: &webv1.DefinitionOrigin{Base: base}, files: f.files, savedAt: at}
		if err := insertVersion(ctx, tx, d); err != nil {
			return nil, err
		}
		proposed = append(proposed, d)
	}
	// They are retired and not rejected, so the same text is proposed when a commit has it again.
	_, err := tx.Exec(ctx, `UPDATE definitions SET state = 'retired'
WHERE scope = 'repository' AND repository_id = $1 AND state = 'proposed' AND source_commit NOT IN ('', $2)`, repositoryID, commit)
	return proposed, err
}

// commitFile is a definition as the commit that Studio read last from its repository has it: the
// checksum of its content, or why its files are not valid.
type commitFile struct {
	definitionKey
	sum     []byte
	problem string
}

// commits holds what the last read commits have, and the versions of them that wait for the owner.
type commits struct {
	files    []commitFile
	proposed map[definitionKey]stored
}

// readCommits reads the last commit of a repository, or of every repository without one.
func readCommits(ctx context.Context, q RowsQuerier, repositoryID string) (commits, error) {
	c := commits{proposed: map[definitionKey]stored{}}
	rows, err := q.Query(ctx, `SELECT `+definitionColumns+` FROM definitions
WHERE scope = 'repository' AND ($1 = '' OR repository_id = $1) AND source_commit <> '' AND state = 'proposed'`, repositoryID)
	if err != nil {
		return c, err
	}
	defer rows.Close()
	for rows.Next() {
		d, err := scanDefinition(rows)
		if err != nil {
			return c, err
		}
		c.proposed[d.definitionKey] = d
	}
	if err := rows.Err(); err != nil {
		return c, err
	}
	files, err := q.Query(ctx, `SELECT repository_id, kind, id, sha256, problem FROM definition_commits
WHERE $1 = '' OR repository_id = $1 ORDER BY repository_id, kind, id`, repositoryID)
	if err != nil {
		return c, err
	}
	defer files.Close()
	for files.Next() {
		f := commitFile{definitionKey: definitionKey{scope: "repository"}}
		if err := files.Scan(&f.repositoryID, &f.kind, &f.id, &f.sum, &f.problem); err != nil {
			return c, err
		}
		c.files = append(c.files, f)
	}
	return c, files.Err()
}

// change is a proposed version with everything that its commit changes together with it.
type change struct {
	// versions are the versions that one approval puts in force: the version itself, and then the
	// workflows and the profiles that name them or that they name, which wait in the same commit.
	versions []stored
	// uses holds, for each of the versions, the definitions in force that it names and that the commit has no file of.
	uses [][]*webv1.DefinitionVersionRef
	// blockers are the other halves of the change that are not in force and do not wait.
	blockers []*webv1.DefinitionBlocker
}

// changeOf finds what a proposed version changes together with others. A workflow goes with every
// profile and every workflow that it names, and each of them with every workflow that names it. When the commit has one of
// them in a version that is neither in force nor waiting, a run would mix the commit with older
// content, so that definition blocks the approval, whichever commit brought it.
func (c commits) changeOf(ctx context.Context, q RowsQuerier, d stored) (change, error) {
	all := change{versions: []stored{d}}
	seen := map[definitionKey]bool{d.definitionKey: true}
	block := func(f commitFile) error {
		b := &webv1.DefinitionBlocker{Version: &webv1.DefinitionVersionRef{Ref: refOf(f.kind, f.scope, f.repositoryID, f.id)}, Problem: f.problem}
		if f.problem == "" {
			v, err := versionWith(ctx, q, f.definitionKey, f.sum)
			if err != nil {
				return err
			}
			b.Version.Version, b.State = v.version, stateNames[v.state]
		}
		all.blockers = append(all.blockers, b)
		return nil
	}
	for i := 0; i < len(all.versions); i++ {
		v := all.versions[i]
		all.uses = append(all.uses, nil)
		if v.waits() || v.state != stateProposed {
			continue
		}
		names, err := v.names()
		if err != nil {
			return all, err
		}
		for _, k := range names {
			if seen[k] {
				continue
			}
			seen[k] = true
			if p, ok := c.proposed[k]; ok {
				all.versions = append(all.versions, p)
				continue
			}
			ref, _, sum, err := inForce(ctx, q, k)
			if err != nil {
				return all, err
			}
			f := slices.IndexFunc(c.files, func(f commitFile) bool { return f.definitionKey == k })
			if f < 0 && ref != nil {
				all.uses[i] = append(all.uses[i], ref)
			}
			if f >= 0 && (c.files[f].problem != "" || !bytes.Equal(c.files[f].sum, sum)) {
				if err := block(c.files[f]); err != nil {
					return all, err
				}
			}
		}
		for _, f := range c.files {
			if f.kind != "workflow" || f.repositoryID != v.repositoryID || seen[f.definitionKey] {
				continue
			}
			if w, ok := c.proposed[f.definitionKey]; ok {
				names, err := w.names()
				if err != nil {
					return all, err
				}
				if slices.Contains(names, v.definitionKey) {
					seen[f.definitionKey] = true
					all.versions = append(all.versions, w)
				}
				continue
			}
			// A workflow that no run can start mixes nothing, and neither does one that never names the definition.
			ref, body, sum, err := inForce(ctx, q, f.definitionKey)
			if err != nil {
				return all, err
			}
			if ref == nil || f.problem != "" || bytes.Equal(f.sum, sum) {
				continue
			}
			w, err := versionWith(ctx, q, f.definitionKey, f.sum)
			if err != nil {
				return all, err
			}
			before, err := stored{definitionKey: f.definitionKey, body: body}.names()
			if err != nil {
				return all, err
			}
			after, err := w.names()
			if err != nil {
				return all, err
			}
			if slices.Contains(before, v.definitionKey) && slices.Contains(after, v.definitionKey) {
				seen[f.definitionKey] = true
				if err := block(f); err != nil {
					return all, err
				}
			}
		}
	}
	return all, nil
}

// versionWith returns the newest version of a definition that has the content.
func versionWith(ctx context.Context, q RowsQuerier, k definitionKey, sum []byte) (stored, error) {
	return scanDefinition(q.QueryRow(ctx, `SELECT `+definitionColumns+` FROM definitions
WHERE kind = $1 AND scope = $2 AND repository_id = $3 AND id = $4 AND sha256 = $5 ORDER BY version DESC LIMIT 1`, k.kind, k.scope, k.repositoryID, k.id, sum))
}

// names returns the profiles and the workflows that a workflow names, as its own repository would have
// them. A profile names nothing.
func (d stored) names() ([]definitionKey, error) {
	if d.kind != "workflow" {
		return nil, nil
	}
	w, err := Parse(d.body)
	var list []definitionKey
	for _, agent := range w.GetAgents() {
		list = append(list, definitionKey{"agent", d.scope, d.repositoryID, agent.GetProfile()})
	}
	for _, step := range w.GetSteps() {
		if step.GetWorkflow() != "" {
			list = append(list, definitionKey{"workflow", d.scope, d.repositoryID, step.GetWorkflow()})
		}
	}
	return list, err
}

// inForce returns the version of a definition that the runs of its repository use now, its content and
// the content's checksum. Without one, the reference is nil.
func inForce(ctx context.Context, q RowsQuerier, k definitionKey) (ref *webv1.DefinitionVersionRef, body, sum []byte, err error) {
	if k.kind == "workflow" {
		e, found, err := findWorkflow(ctx, q, k.repositoryID, k.id)
		if err != nil || !found {
			return nil, nil, nil, err
		}
		return &webv1.DefinitionVersionRef{Ref: proto.CloneOf(e.Ref), Version: e.Version}, e.Body, e.SHA256[:], nil
	}
	p, found, err := findProfile(ctx, q, k.repositoryID, k.id)
	if err != nil || !found {
		return nil, nil, nil, err
	}
	hash := sha256.Sum256(p.body)
	return &webv1.DefinitionVersionRef{Ref: p.ref(), Version: p.version}, p.body, hash[:], nil
}

// saveBase returns the version that the next save of a definition replaces or extends, its content and
// the content's checksum: the edited version, or without one the version in force of a wider scope.
// Without any, the reference is nil.
func saveBase(ctx context.Context, q RowsQuerier, k definitionKey, versions []stored) (ref *webv1.DefinitionVersionRef, body, sum []byte, err error) {
	if d := edited(versions); d != nil {
		return d.versionRef(), d.body, d.sum, nil
	}
	return inForce(ctx, q, k)
}

// checkBase refuses a save that started from another version than the one that saveBase returns.
func checkBase(req *webv1.SaveDefinitionRequest, ref *webv1.DefinitionVersionRef, sum []byte) error {
	if !proto.Equal(req.GetBase(), ref) || !bytes.Equal(req.GetBaseSha256(), sum) {
		return refuse(connect.CodeAborted, sentenceChanged)
	}
	return nil
}

// show writes into a proposed version what its approval puts in force and what keeps it from it.
func (c change) show(ctx context.Context, q RowsQuerier, wire *webv1.DefinitionVersion) error {
	wire.Blockers = c.blockers
	t, err := c.tree()
	if err != nil {
		return err
	}
	if d := c.versions[0]; d.kind == "workflow" {
		if wire.Starts, err = t.starts(ctx, q, d.id); err != nil {
			return err
		}
	}
	for i, v := range c.versions {
		active, _, sum, err := inForce(ctx, q, v.definitionKey)
		if err != nil {
			return err
		}
		files, err := v.filesSum()
		if err != nil {
			return err
		}
		wire.Replaces = append(wire.Replaces, &webv1.DefinitionReplacement{Version: v.versionRef(), Active: active, ActiveSha256: sum, SourceCommit: v.commit, FilesSha256: files, Uses: c.uses[i]})
	}
	return nil
}

// tree returns the workflows of the change over those in force.
func (c change) tree() (*tree, error) {
	t := &tree{repositoryID: c.versions[0].repositoryID, changed: map[string]treeWorkflow{}}
	for _, d := range c.versions {
		if d.kind != "workflow" {
			continue
		}
		w, err := Parse(d.body)
		if err != nil {
			return nil, err
		}
		t.changed[d.id] = treeWorkflow{w, d.versionRef()}
	}
	return t, nil
}

// proposedWire returns a proposed version with its whole change.
func (c commits) proposedWire(ctx context.Context, q RowsQuerier, d stored) (*webv1.DefinitionVersion, error) {
	wire := d.wire()
	all, err := c.changeOf(ctx, q, d)
	if err != nil {
		return nil, err
	}
	return wire, all.show(ctx, q, wire)
}

// blockedSentence names what keeps a version from its approval.
func blockedSentence(blockers []*webv1.DefinitionBlocker) string {
	kinds := map[webv1.DefinitionKind]string{webv1.DefinitionKind_DEFINITION_KIND_AGENT: "agent", webv1.DefinitionKind_DEFINITION_KIND_WORKFLOW: "workflow"}
	list := []string{"The version cannot take effect without the rest of its commit."}
	for _, b := range blockers {
		if b.GetProblem() != "" {
			list = append(list, b.GetProblem())
			continue
		}
		state := ""
		for name, s := range stateNames {
			if s == b.GetState() {
				state = name
			}
		}
		ref := b.GetVersion().GetRef()
		list = append(list, fmt.Sprintf("The commit has version %d of the %s %q, which is %s.", b.GetVersion().GetVersion(), kinds[ref.GetKind()], ref.GetId(), state))
	}
	return strings.Join(list, " ")
}

func (d stored) versionRef() *webv1.DefinitionVersionRef {
	return &webv1.DefinitionVersionRef{Ref: refOf(d.kind, d.scope, d.repositoryID, d.id), Version: d.version}
}

func entryOf(d stored) *webv1.DefinitionEntry {
	entry := &webv1.DefinitionEntry{Ref: refOf(d.kind, d.scope, d.repositoryID, d.id), Name: d.name}
	if d.kind == "agent" {
		if p, err := parseProfile(d.body); err == nil {
			entry.Purpose = p.GetPurpose()
		}
	}
	return entry
}

// The sentences of the refusals of this part.
const (
	sentenceInvalidRequest  = "The definition's kind, scope, repository or identifier is not valid."
	sentenceNotFound        = "The definition or this version of it was not found."
	sentenceFileChanged     = "The file in the repository's checkout has changes that Studio does not know. Commit them and read the repository's definitions, or undo them."
	sentenceChanged         = "The definition changed since you opened it. Open it again."
	sentenceCheckoutChanged = "The repository's files changed since the page read them. Studio wrote nothing."
	sentenceShippedReadOnly = "A shipped definition cannot be changed. Save a global one with the same identifier."
	sentenceNotProposed     = "The version does not wait for a decision."
	sentenceNotApproved     = "Only an approved version can be revoked."
	sentenceNotRetirable    = "Only an approved version can be retired."
	sentenceNoRepository    = "The repository has no folder on a connected machine."
	sentenceMachineFailed   = "The machine could not read or write the repository's files."
	sentenceMachineBusy     = "The machine is busy. Try again."
	sentenceMainReadOnly    = "The repository's main checkout cannot be changed."
	sentenceTooLarge        = "A definition's file is too large."
	sentenceNoProject       = "The project was not found."
	sentenceNoWorkflow      = "No workflow has that identifier."
	sentenceAgentsWork      = "An agent of the project works. Stop the project's agents before you choose another workflow."
)

func refuse(code connect.Code, sentence string) *connect.Error {
	return connect.NewError(code, errors.New(sentence))
}

func notValid(problems []string) *connect.Error {
	return refuse(connect.CodeInvalidArgument, strings.Join(problems[:min(len(problems), 3)], " "))
}
