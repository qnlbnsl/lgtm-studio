package workflow

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io/fs"
	"slices"
	"strconv"
	"sync"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentactions"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/transport"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
)

// Workflows answers WorkflowService.
type Workflows struct {
	service  *Service
	machines Machines
	callIDs  CallIDs
	sessions *auth.Sessions
	follower *store.Follower
	shutdown context.Context

	// saves serializes the owner's saves, so that a file and its version are written together. A
	// decision and a reading of the repository take it too, so neither comes between the two.
	saves sync.Mutex
}

var _ lgtmv1connect.WorkflowServiceHandler = (*Workflows)(nil)

// NewWorkflows returns the handler of WorkflowService. The watches end when shutdown ends.
func NewWorkflows(service *Service, machines Machines, callIDs CallIDs, sessions *auth.Sessions, follower *store.Follower, shutdown context.Context) *Workflows {
	return &Workflows{service: service, machines: machines, callIDs: callIDs, sessions: sessions, follower: follower, shutdown: shutdown}
}

// ListDefinitions lists the shipped definitions, the global ones and the ones of a repository, or of
// every repository.
func (w *Workflows) ListDefinitions(ctx context.Context, req *connect.Request[webv1.ListDefinitionsRequest]) (*connect.Response[webv1.ListDefinitionsResponse], error) {
	response := &webv1.ListDefinitionsResponse{}
	err := w.service.read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		response = &webv1.ListDefinitionsResponse{}
		runs := map[definitionKey]uint32{}
		rows, err := tx.Query(ctx, `
SELECT 'workflow', workflow_scope, workflow_repository_id, workflow_id, count(*) FROM workflow_runs WHERE state = 'open' GROUP BY 1, 2, 3, 4
UNION ALL
SELECT 'agent', a.profile_scope, a.profile_repository_id, a.profile_id, count(DISTINCT a.run_id)
FROM workflow_run_agents a JOIN workflow_runs r ON r.id = a.run_id WHERE r.state = 'open' GROUP BY 1, 2, 3, 4`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var k definitionKey
			var n int64
			if err := rows.Scan(&k.kind, &k.scope, &k.repositoryID, &k.id, &n); err != nil {
				rows.Close()
				return err
			}
			runs[k] = uint32(n)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, p := range shippedProfiles() {
			response.Entries = append(response.Entries, &webv1.DefinitionEntry{Ref: refOf("agent", "shipped", "", p.GetId()), Name: p.GetName(),
				Purpose: p.GetPurpose(), Current: shippedVersion(), Runs: runs[definitionKey{"agent", "shipped", "", p.GetId()}]})
		}
		for _, e := range shippedWorkflows() {
			if e.Workflow.GetId() == repositoryAgent {
				continue
			}
			response.Entries = append(response.Entries, &webv1.DefinitionEntry{Ref: proto.CloneOf(e.Ref), Name: e.Workflow.GetName(),
				Current: shippedVersion(), Runs: runs[definitionKey{"workflow", "shipped", "", e.Workflow.GetId()}]})
		}
		together, err := readTogether(ctx, tx, req.Msg.GetRepositoryId())
		if err != nil {
			return err
		}
		kept, err := tx.Query(ctx, `
SELECT `+definitionColumns+` FROM definitions WHERE scope = 'global' OR $1 = '' OR repository_id = $1
ORDER BY kind, scope, repository_id, id, version DESC`, req.Msg.GetRepositoryId())
		if err != nil {
			return err
		}
		defer kept.Close()
		var last *webv1.DefinitionEntry
		var key definitionKey
		waiting := map[*webv1.DefinitionVersion]stored{}
		for kept.Next() {
			d, err := scanDefinition(kept)
			if err != nil {
				return err
			}
			if last == nil || d.definitionKey != key {
				key, last = d.definitionKey, entryOf(d)
				last.Runs = runs[key]
				response.Entries = append(response.Entries, last)
			}
			switch {
			case d.state == stateProposed && last.Proposed == nil && last.Current == nil:
				last.Proposed = d.wire()
				waiting[last.Proposed] = d
			case d.state == stateApproved && last.Current == nil:
				last.Current = d.wire()
			}
		}
		if err := kept.Err(); err != nil {
			return err
		}
		for wire, d := range waiting {
			if wire.Replaces, err = replacements(ctx, tx, d, together); err != nil {
				return err
			}
		}
		// A definition without a version that is active or waits is in no list.
		response.Entries = slices.DeleteFunc(response.Entries, func(e *webv1.DefinitionEntry) bool { return e.GetCurrent() == nil && e.GetProposed() == nil })
		choices, err := tx.Query(ctx, "SELECT repository_id, workflow_id FROM workflow_choices WHERE $1 = '' OR repository_id = $1 ORDER BY repository_id", req.Msg.GetRepositoryId())
		if err != nil {
			return err
		}
		defer choices.Close()
		for choices.Next() {
			c := &webv1.WorkflowChoice{}
			if err := choices.Scan(&c.RepositoryId, &c.WorkflowId); err != nil {
				return err
			}
			response.Choices = append(response.Choices, c)
		}
		return choices.Err()
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(response), nil
}

func shippedVersion() *webv1.DefinitionVersion {
	return &webv1.DefinitionVersion{State: webv1.DefinitionState_DEFINITION_STATE_APPROVED}
}

// GetDefinition reads one definition at its current version, at its proposed one when it has no
// current one, or at another kept version.
func (w *Workflows) GetDefinition(ctx context.Context, req *connect.Request[webv1.GetDefinitionRequest]) (*connect.Response[webv1.GetDefinitionResponse], error) {
	k, err := keyOf(req.Msg.GetRef())
	if err != nil {
		return nil, err
	}
	response := &webv1.GetDefinitionResponse{Version: shippedVersion()}
	if req.Msg.GetDraft() {
		if err := w.service.read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			versions, err := readVersions(ctx, tx, k)
			if err != nil {
				return err
			}
			base, err := draftBase(ctx, tx, k, versions)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(base.body)
			response.Base, response.Version.Version, response.Version.Sha256 = base.ref(), base.version, sum[:]
			response.Definition = &webv1.GetDefinitionResponse_Profile{Profile: base.profile}
			return nil
		}); err != nil {
			return nil, err
		}
		return connect.NewResponse(response), nil
	}
	if k.scope == "shipped" {
		if k.kind == "agent" {
			p := shippedProfile(k.id)
			if p == nil {
				return nil, refuse(connect.CodeNotFound, sentenceNotFound)
			}
			response.Definition = &webv1.GetDefinitionResponse_Profile{Profile: proto.CloneOf(p)}
			return connect.NewResponse(response), nil
		}
		e, ok := ShippedWorkflow(k.id)
		if !ok {
			return nil, refuse(connect.CodeNotFound, sentenceNotFound)
		}
		response.Definition = &webv1.GetDefinitionResponse_Workflow{Workflow: proto.CloneOf(e.Workflow)}
		return connect.NewResponse(response), nil
	}
	var versions []stored
	var working map[string]int
	var replaces []*webv1.DefinitionReplacement
	var active []byte
	if err := w.service.read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		if working, err = workingUnder(ctx, tx, k); err != nil {
			return err
		}
		if versions, err = readVersions(ctx, tx, k); err != nil {
			return err
		}
		d := edited(versions)
		if d == nil || d.state != stateProposed {
			return nil
		}
		together, err := readTogether(ctx, tx, k.repositoryID)
		if err != nil {
			return err
		}
		if replaces, err = replacements(ctx, tx, *d, together); err != nil {
			return err
		}
		_, active, _, err = inForce(ctx, tx, k)
		return err
	}); err != nil {
		return nil, err
	}
	wireOf := func(d stored) *webv1.DefinitionVersion {
		wire := d.wire()
		if d.state == stateProposed {
			wire.Replaces = replaces
		}
		return wire
	}
	var chosen *stored
	for i, d := range versions {
		wire := wireOf(d)
		wire.RunningAgents = uint32(working[strconv.FormatUint(uint64(d.version), 10)])
		response.Versions = append(response.Versions, wire)
		if req.Msg.Version != nil && d.version == req.Msg.GetVersion() || req.Msg.Version == nil && chosen == nil && d.state == stateApproved {
			chosen = &versions[i]
		}
	}
	if chosen == nil && req.Msg.Version == nil && len(versions) > 0 {
		chosen = &versions[0]
	}
	if chosen == nil {
		return nil, refuse(connect.CodeNotFound, sentenceNotFound)
	}
	response.Version = wireOf(*chosen)
	if k.kind == "agent" {
		p, err := parseProfile(chosen.body)
		if err != nil {
			return nil, refuse(connect.CodeInternal, err.Error())
		}
		response.Definition = &webv1.GetDefinitionResponse_Profile{Profile: p}
		if chosen.origin.GetCause() != nil {
			response.Origin = chosen.origin
			if response.Origin.Before, err = parseProfile(chosen.before); err != nil {
				return nil, refuse(connect.CodeInternal, err.Error())
			}
		}
		if chosen.state == stateProposed {
			files, err := chosen.exactFiles()
			if err != nil {
				return nil, refuse(connect.CodeInternal, err.Error())
			}
			if response.Files, err = fileEdits(files, current(versions)); err != nil {
				return nil, refuse(connect.CodeInternal, err.Error())
			}
			if active != nil {
				p, err := parseProfile(active)
				if err != nil {
					return nil, refuse(connect.CodeInternal, err.Error())
				}
				response.Active = &webv1.GetDefinitionResponse_ActiveProfile{ActiveProfile: p}
			}
		}
	} else {
		parsed, err := Parse(chosen.body)
		if err != nil {
			return nil, refuse(connect.CodeInternal, err.Error())
		}
		response.Definition = &webv1.GetDefinitionResponse_Workflow{Workflow: parsed}
		if chosen.state == stateProposed && active != nil {
			if parsed, err = Parse(active); err != nil {
				return nil, refuse(connect.CodeInternal, err.Error())
			}
			response.Active = &webv1.GetDefinitionResponse_ActiveWorkflow{ActiveWorkflow: parsed}
		}
	}
	return connect.NewResponse(response), nil
}

// problems checks an unsaved definition. A workflow must be able to become a workflow file.
func problems(k definitionKey, profile *webv1.AgentProfile, wf *webv1.Workflow) []string {
	var list []string
	id := ""
	switch {
	case k.kind == "agent" && profile != nil:
		list, id = ProfileProblems(profile), profile.GetId()
	case k.kind == "workflow" && wf != nil:
		list, id = Problems(wf), wf.GetId()
		if len(list) == 0 {
			if body, err := Marshal(wf); err != nil || len(body) > MaxFileBytes {
				list = append(list, sentenceTooLarge)
			}
		}
	default:
		return []string{sentenceInvalidRequest}
	}
	if id != k.id {
		list = append(list, "The content's identifier is not the definition's identifier.")
	}
	if id == repositoryAgent {
		list = append(list, "The identifier "+repositoryAgent+" belongs to Studio.")
	}
	return list
}

// CheckDefinition returns the problems of an unsaved definition, and for a workflow the steps that
// the profiles cannot do. A proposed profile of the repository counts before the current one, because
// the workflow takes effect no earlier than that profile when both change.
func (w *Workflows) CheckDefinition(ctx context.Context, req *connect.Request[webv1.CheckDefinitionRequest]) (*connect.Response[webv1.CheckDefinitionResponse], error) {
	k, err := keyOf(req.Msg.GetRef())
	if err != nil {
		return nil, err
	}
	response := &webv1.CheckDefinitionResponse{Problems: problems(k, req.Msg.GetProfile(), req.Msg.GetWorkflow())}
	if p := req.Msg.GetProfile(); p != nil && k.scope == "repository" && len(response.Problems) == 0 {
		if err := w.service.read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			body, err := marshalProfile(p)
			if err != nil {
				return err
			}
			versions, err := readVersions(ctx, tx, k)
			if err != nil {
				return err
			}
			files, err := filesOver(k, body, versions)
			if err != nil {
				return err
			}
			response.Files, err = fileEdits(files, current(versions))
			return err
		}); err != nil {
			return nil, err
		}
	}
	if wf := req.Msg.GetWorkflow(); wf != nil && len(response.Problems) == 0 {
		if err := w.service.read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			profiles := map[string]*webv1.AgentProfile{}
			for _, place := range wf.GetAgents() {
				if k.scope == "repository" {
					versions, err := readVersions(ctx, tx, definitionKey{"agent", k.scope, k.repositoryID, place.GetProfile()})
					if err != nil {
						return err
					}
					if d := edited(versions); d != nil {
						if profiles[place.GetId()], err = parseProfile(d.body); err != nil {
							return err
						}
						continue
					}
				}
				p, found, err := findProfile(ctx, tx, k.repositoryID, place.GetProfile())
				if err != nil {
					return err
				}
				if found {
					profiles[place.GetId()] = p.profile
				}
			}
			response.Diagnostics = Diagnose(wf, profiles, nil)
			return nil
		}); err != nil {
			return nil, err
		}
	}
	return connect.NewResponse(response), nil
}

// SaveDefinition saves the next version. A global version is approved by the owner who saves it. A
// repository's version is proposed, and an ordinary save writes its files into the main checkout.
func (w *Workflows) SaveDefinition(ctx context.Context, req *connect.Request[webv1.SaveDefinitionRequest]) (*connect.Response[webv1.SaveDefinitionResponse], error) {
	k, err := keyOf(req.Msg.GetRef())
	if err != nil {
		return nil, err
	}
	if k.scope == "shipped" {
		return nil, refuse(connect.CodeFailedPrecondition, sentenceShippedReadOnly)
	}
	profile, wf := req.Msg.GetProfile(), req.Msg.GetWorkflow()
	if list := problems(k, profile, wf); len(list) > 0 {
		return nil, notValid(list)
	}
	body, name, sum, err := content(profile, wf)
	if err != nil {
		return nil, refuse(connect.CodeInvalidArgument, sentenceInvalidRequest)
	}
	// The identifier of the save makes a repeated request find its own version.
	saveID, err := w.callIDs.CallID(ctx, req.Header(), req.Spec().Procedure, req.Msg)
	if err != nil {
		return nil, err
	}
	w.saves.Lock()
	defer w.saves.Unlock()
	var versions []stored
	caused := req.Msg.GetCause() != nil
	check := func(ctx context.Context, tx RowsQuerier) (done uint32, next uint32, err error) {
		if versions, err = readVersions(ctx, tx, k); err != nil {
			return 0, 0, err
		}
		next = 1
		for i, d := range versions {
			if i == 0 {
				next = d.version + 1
			}
			if d.saveID == saveID {
				return d.version, 0, nil
			}
		}
		if !caused && baseNumber(edited(versions)) != req.Msg.GetBaseVersion() {
			return 0, 0, refuse(connect.CodeAborted, sentenceChanged)
		}
		return 0, next, nil
	}
	var done uint32
	if err := w.service.read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		done, _, err = check(ctx, tx)
		return err
	}); err != nil {
		return nil, err
	}
	if done != 0 {
		return connect.NewResponse(&webv1.SaveDefinitionResponse{Version: done}), nil
	}
	var files []repositoryFile
	if k.scope == "repository" {
		if files, err = filesOver(k, body, versions); err != nil {
			return nil, err
		}
		if !caused {
			if err := w.writeFiles(ctx, k, versions, files); err != nil {
				return nil, err
			}
		}
	}
	var saved uint32
	if err := w.service.write(ctx, func(ctx context.Context, tx *store.Tx) error {
		done, next, err := check(ctx, tx)
		if err != nil || done != 0 {
			saved = done
			return err
		}
		saved = next
		d := stored{definitionKey: k, version: next, name: name, body: body, sum: sum[:], state: stateApproved, saveID: saveID, files: files, savedAt: w.service.now()}
		if caused {
			return w.service.saveChange(ctx, tx, k, req.Msg, d, versions)
		}
		from, err := baseOf(ctx, tx, k, edited(versions))
		if err != nil {
			return err
		}
		d.origin = &webv1.DefinitionOrigin{Base: from}
		if k.scope == "repository" {
			d.state = stateProposed
			if err := refuseProposed(ctx, tx, k); err != nil {
				return err
			}
		}
		return insertVersion(ctx, tx, d)
	}); err != nil {
		return nil, err
	}
	return connect.NewResponse(&webv1.SaveDefinitionResponse{Version: saved}), nil
}

// writeFiles writes the files of a version into the repository's main checkout. It replaces only the
// exact files of a known version. A file that the version does not change against the current one
// stays as it is, and a changed file that a person or an agent edited there refuses the write.
func (w *Workflows) writeFiles(ctx context.Context, k definitionKey, versions []stored, next []repositoryFile) error {
	files, err := w.filesOf(ctx, k.repositoryID)
	if err != nil {
		return err
	}
	var exact [][]repositoryFile
	for _, d := range known(versions) {
		list, err := d.exactFiles()
		if err != nil {
			return err
		}
		exact = append(exact, list)
	}
	type edit struct {
		repositoryFile
		before []byte
	}
	var edits []edit
	for i, file := range next {
		found, err := files.readAt(ctx, "", file.Name)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		switch {
		case err == nil && bytes.Equal(found, file.Body):
		// A save that stopped in between leaves an empty file.
		case len(found) == 0 || slices.ContainsFunc(exact, func(list []repositoryFile) bool { return bytes.Equal(list[i].Body, found) }):
			edits = append(edits, edit{file, found})
		case current(versions) != nil && bytes.Equal(exact[len(exact)-1][i].Body, file.Body):
		default:
			return refuse(connect.CodeAborted, sentenceFileChanged)
		}
	}
	for _, e := range edits {
		if err := files.write(ctx, e.Name, e.Body, e.before); err != nil {
			return err
		}
	}
	return nil
}

func baseNumber(base *stored) uint32 {
	if base == nil {
		return 0
	}
	return base.version
}

// repositoryFile is one file under the repository's folder of definitions. A version keeps it as JSON.
type repositoryFile struct {
	Name string `json:"name"`
	Body []byte `json:"body"`
}

// exactFiles returns the files of a version as a commit or a save has them.
func (d stored) exactFiles() ([]repositoryFile, error) {
	if len(d.files) > 0 {
		return d.files, nil
	}
	return repositoryFiles(d.definitionKey, d.body)
}

// known returns the versions whose files the checkout can have without a change that nobody saved or
// read: the current version and the later ones, newest first.
func known(versions []stored) []stored {
	if i := slices.IndexFunc(versions, func(d stored) bool { return d.state == stateApproved }); i >= 0 {
		return versions[:i+1]
	}
	return versions
}

// filesOver returns the files of a new content. A file whose content is the one of a known version
// keeps the exact form that this version has, such as the comments of a person.
func filesOver(k definitionKey, body []byte, versions []stored) ([]repositoryFile, error) {
	files, err := repositoryFiles(k, body)
	if err != nil {
		return nil, err
	}
	kept := make([]bool, len(files))
	versions = known(versions)
	for _, d := range slices.Backward(versions) {
		same, err := repositoryFiles(k, d.body)
		if err != nil {
			return nil, err
		}
		exact, err := d.exactFiles()
		if err != nil {
			return nil, err
		}
		for i := range files {
			if !kept[i] && bytes.Equal(files[i].Body, same[i].Body) {
				files[i].Body, kept[i] = exact[i].Body, true
			}
		}
	}
	return files, nil
}

// repositoryFiles returns the files of a definition under the repository's folder of definitions.
func repositoryFiles(k definitionKey, body []byte) ([]repositoryFile, error) {
	if k.kind == "workflow" {
		return []repositoryFile{{"workflows/" + k.id + ".json", body}}, nil
	}
	profile, err := parseProfile(body)
	if err != nil {
		return nil, err
	}
	manifest, prompt, err := ProfileFiles(profile)
	if err != nil {
		return nil, err
	}
	return []repositoryFile{{"agents/" + k.id + "/agent.yaml", manifest}, {"agents/" + k.id + "/prompt.md", prompt}}, nil
}

// sameAs says whether files that a person wrote say the same as the version.
func (d stored) sameAs(k definitionKey, found [][]byte) bool {
	var profile *webv1.AgentProfile
	var w *webv1.Workflow
	var err error
	if k.kind == "workflow" {
		w, err = Parse(found[0])
	} else {
		profile, err = ParseProfileFiles(k.id, found[0], found[1])
	}
	if err != nil {
		return false
	}
	_, _, sum, err := content(profile, w)
	return err == nil && bytes.Equal(sum[:], d.sum)
}

// filesOf returns the main checkout of a repository on a connected machine. The folder of the
// repository's own agent comes first.
func (w *Workflows) filesOf(ctx context.Context, repositoryID string) (machineFiles, error) {
	if !repositoryFileID.MatchString(repositoryID) {
		return machineFiles{}, refuse(connect.CodeInvalidArgument, sentenceInvalidRequest)
	}
	var folders []machineFiles
	if err := w.service.read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		folders = nil
		rows, err := tx.Query(ctx, `
SELECT f.machine_id, f.resolved_path FROM repository_folders f
LEFT JOIN projects p ON p.folder_id = f.id AND p.kind = 'repository' AND NOT p.archived AND NOT p.deleted
WHERE f.repository_id = $1 ORDER BY p.id IS NULL, f.id`, repositoryID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			f := machineFiles{machines: w.machines}
			if err := rows.Scan(&f.machineID, &f.checkout); err != nil {
				return err
			}
			folders = append(folders, f)
		}
		return rows.Err()
	}); err != nil {
		return machineFiles{}, err
	}
	if len(folders) == 0 {
		return machineFiles{}, refuse(connect.CodeNotFound, sentenceNoRepository)
	}
	for _, f := range folders {
		if w.machines != nil && w.machines.Online(f.machineID) {
			return f, nil
		}
	}
	return machineFiles{}, machinecalls.NotConnected()
}

// DecideDefinition is the owner's decision of a version.
func (w *Workflows) DecideDefinition(ctx context.Context, req *connect.Request[webv1.DecideDefinitionRequest]) (*connect.Response[webv1.DecideDefinitionResponse], error) {
	k, err := keyOf(req.Msg.GetRef())
	if err != nil {
		return nil, err
	}
	if k.scope == "shipped" {
		return nil, refuse(connect.CodeFailedPrecondition, sentenceShippedReadOnly)
	}
	w.saves.Lock()
	defer w.saves.Unlock()
	_, err = w.service.once(ctx, req, req.Msg, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		if req.Msg.GetDecision() == webv1.DefinitionDecision_DEFINITION_DECISION_APPROVE {
			return nil, approve(ctx, tx, k, req.Msg.GetVersion(), req.Msg.GetReplaces())
		}
		return nil, w.service.decideDefinition(ctx, tx, k, req.Msg.GetVersion(), req.Msg.GetDecision())
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&webv1.DecideDefinitionResponse{}), nil
}

// approve makes a proposed version the current one, as a commit of its repository has it. The versions
// that changed with it in that commit become current in the same write. The owner's request names all
// of them and the versions in force that they replace, so nothing takes effect that was not compared
// with what is in force now, and no run starts with half of a change.
func approve(ctx context.Context, tx *store.Tx, k definitionKey, version uint32, shown []*webv1.DefinitionReplacement) error {
	versions, err := readVersions(ctx, tx, k)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(versions, func(d stored) bool { return d.version == version })
	switch {
	case i < 0:
		return refuse(connect.CodeNotFound, sentenceNotFound)
	case versions[i].state != stateProposed:
		return refuse(connect.CodeFailedPrecondition, sentenceNotProposed)
	case versions[i].waits():
		return refuse(connect.CodeFailedPrecondition, sentenceNotCommitted)
	}
	together, err := readTogether(ctx, tx, k.repositoryID)
	if err != nil {
		return err
	}
	others := together(versions[i])
	if slices.ContainsFunc(others, func(d stored) bool { return d.state != stateProposed }) {
		return refuse(connect.CodeFailedPrecondition, sentenceHalfOfChange)
	}
	now, err := replacements(ctx, tx, versions[i], together)
	if err != nil {
		return err
	}
	if !slices.EqualFunc(now, shown, func(a, b *webv1.DefinitionReplacement) bool { return proto.Equal(a, b) }) {
		return refuse(connect.CodeAborted, sentenceChanged)
	}
	for _, d := range append(others, versions[i]) {
		if _, err := tx.Exec(ctx, `UPDATE definitions SET state = 'approved' WHERE kind = $1 AND scope = $2 AND repository_id = $3 AND id = $4 AND version = $5`,
			d.kind, d.scope, d.repositoryID, d.id, int32(d.version)); err != nil {
			return err
		}
	}
	return nil
}

// decideDefinition rejects, revokes or retires a version.
func (s *Service) decideDefinition(ctx context.Context, tx *store.Tx, k definitionKey, version uint32, decision webv1.DefinitionDecision) error {
	versions, err := readVersions(ctx, tx, k)
	if err != nil {
		return err
	}
	if decision == webv1.DefinitionDecision_DEFINITION_DECISION_RETIRE && version == 0 {
		if len(versions) == 0 {
			return refuse(connect.CodeNotFound, sentenceNotFound)
		}
		// A revoked version stays revoked, because runs can still keep it.
		_, err := tx.Exec(ctx, `UPDATE definitions SET state = 'retired'
WHERE kind = $1 AND scope = $2 AND repository_id = $3 AND id = $4 AND state <> 'revoked'`, k.kind, k.scope, k.repositoryID, k.id)
		return err
	}
	var state, name string
	for _, d := range versions {
		if d.version == version {
			state, name = d.state, d.name
		}
	}
	next := ""
	switch {
	case state == "":
		return refuse(connect.CodeNotFound, sentenceNotFound)
	case decision == webv1.DefinitionDecision_DEFINITION_DECISION_REVOKE:
		if state != stateApproved && state != stateRetired {
			return refuse(connect.CodeFailedPrecondition, sentenceNotApproved)
		}
		next = stateRevoked
	case decision == webv1.DefinitionDecision_DEFINITION_DECISION_RETIRE:
		if state != stateApproved {
			return refuse(connect.CodeFailedPrecondition, sentenceNotRetirable)
		}
		next = stateRetired
	case decision != webv1.DefinitionDecision_DEFINITION_DECISION_REJECT:
		return refuse(connect.CodeInvalidArgument, sentenceInvalidRequest)
	case state != stateProposed:
		return refuse(connect.CodeFailedPrecondition, sentenceNotProposed)
	default:
		next = stateRejected
	}
	if _, err := tx.Exec(ctx, `UPDATE definitions SET state = $6 WHERE kind = $1 AND scope = $2 AND repository_id = $3 AND id = $4 AND version = $5`,
		k.kind, k.scope, k.repositoryID, k.id, int32(version), next); err != nil {
		return err
	}
	if next != stateRevoked {
		return nil
	}
	// The agents are told to stop in this write, so no stop that would remove a checkout is delivered
	// after the owner's decision. It locks their machines, which comes before the locks of the runs.
	if s.Revoked != nil {
		if err := s.Revoked(ctx, tx); err != nil {
			return err
		}
	}
	return s.revokeRuns(ctx, tx, k, version, name)
}

// ReadRepositoryDefinitions reads a repository's definitions at the commit of its main checkout.
func (w *Workflows) ReadRepositoryDefinitions(ctx context.Context, req *connect.Request[webv1.ReadRepositoryDefinitionsRequest]) (*connect.Response[webv1.ReadRepositoryDefinitionsResponse], error) {
	files, err := w.filesOf(ctx, req.Msg.GetRepositoryId())
	if err != nil {
		return nil, err
	}
	response, err := w.readRepository(ctx, files, req.Msg.GetRepositoryId(), "")
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(response), nil
}

// ReadImport reads a repository's definitions in the checkout that an import takes, at its commit.
func (w *Workflows) ReadImport(ctx context.Context, repositoryID, machineID, checkout, commit string) (uint32, []string, error) {
	response, err := w.readRepository(ctx, machineFiles{machines: w.machines, machineID: machineID, checkout: checkout}, repositoryID, commit)
	if err != nil {
		return 0, nil, err
	}
	return uint32(len(response.GetProposed())), response.GetProblems(), nil
}

func (w *Workflows) readRepository(ctx context.Context, files machineFiles, repositoryID, commit string) (*webv1.ReadRepositoryDefinitionsResponse, error) {
	w.saves.Lock()
	defer w.saves.Unlock()
	var err error
	if commit == "" {
		if commit, err = files.head(ctx); err != nil {
			return nil, err
		}
	}
	response := &webv1.ReadRepositoryDefinitionsResponse{Commit: commit}
	if commit == "" {
		// A repository without a commit has no definitions.
		return response, nil
	}
	list, invalid, err := files.definitions(ctx, commit)
	if err != nil {
		return nil, err
	}
	response.Problems = invalid
	if err := w.markPending(ctx, files, repositoryID, list); err != nil {
		return nil, err
	}
	err = w.service.write(ctx, func(ctx context.Context, tx *store.Tx) error {
		response.Proposed = nil
		proposed, err := propose(ctx, tx, repositoryID, commit, list, w.service.now())
		if err != nil {
			return err
		}
		together, err := readTogether(ctx, tx, repositoryID)
		if err != nil {
			return err
		}
		for _, d := range proposed {
			entry := entryOf(d)
			entry.Proposed = d.wire()
			if entry.Proposed.Replaces, err = replacements(ctx, tx, d, together); err != nil {
				return err
			}
			response.Proposed = append(response.Proposed, entry)
		}
		return nil
	})
	return response, err
}

// markPending marks the definitions whose newest version was saved in Studio and is still only in the
// checkout. It compares the checkout's own files with that version.
func (w *Workflows) markPending(ctx context.Context, files machineFiles, repositoryID string, list []repositoryDefinition) error {
	var saves map[definitionKey]stored
	if err := w.service.read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		saves, err = unseenSaves(ctx, tx, repositoryID)
		return err
	}); err != nil {
		return err
	}
	for i, f := range list {
		k := definitionKey{f.kind, "repository", repositoryID, f.id}
		save, ok := saves[k]
		if !ok {
			continue
		}
		named, err := repositoryFiles(k, save.body)
		if err != nil {
			return err
		}
		found := make([][]byte, len(named))
		for n, file := range named {
			if found[n], err = files.readAt(ctx, "", file.Name); err != nil {
				break
			}
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, errTooLarge) {
			return err
		}
		list[i].pending = err == nil && save.sameAs(k, found)
	}
	return nil
}

// ListAgentActions lists the tools and permissions that a profile can name.
func (w *Workflows) ListAgentActions(context.Context, *connect.Request[webv1.ListAgentActionsRequest]) (*connect.Response[webv1.ListAgentActionsResponse], error) {
	response := &webv1.ListAgentActionsResponse{}
	for _, p := range agentactions.All() {
		if len(p.Tools) == 0 {
			response.Actions = append(response.Actions, &webv1.AgentAction{Permission: p.Name, Description: p.Description})
		}
		for _, tool := range p.Tools {
			response.Actions = append(response.Actions, &webv1.AgentAction{Tool: tool, Permission: p.Name, Description: p.Description})
		}
	}
	return connect.NewResponse(response), nil
}

// ChooseWorkflow chooses the workflow of a repository's later projects or of one project.
func (w *Workflows) ChooseWorkflow(ctx context.Context, req *connect.Request[webv1.ChooseWorkflowRequest]) (*connect.Response[webv1.ChooseWorkflowResponse], error) {
	s, id := w.service, req.Msg.GetWorkflowId()
	_, err := s.once(ctx, req, req.Msg, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		if repositoryID := req.Msg.GetRepositoryId(); repositoryID != "" {
			if id == "" {
				_, err := tx.Exec(ctx, "DELETE FROM workflow_choices WHERE repository_id = $1", repositoryID)
				return nil, err
			}
			if err := choosable(ctx, tx, repositoryID, id); err != nil {
				return nil, err
			}
			_, err := tx.Exec(ctx, `INSERT INTO workflow_choices (repository_id, workflow_id) VALUES ($1, $2)
ON CONFLICT (repository_id) DO UPDATE SET workflow_id = EXCLUDED.workflow_id`, repositoryID, id)
			return nil, err
		}
		return nil, s.replaceRun(ctx, tx, req.Msg.GetProjectId(), id)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&webv1.ChooseWorkflowResponse{}), nil
}

// choosable refuses a workflow that does not exist, or that only Studio gives to a project.
func choosable(ctx context.Context, q Querier, repositoryID, id string) error {
	_, found, err := findWorkflow(ctx, q, repositoryID, id)
	if err != nil {
		return err
	}
	if !found || id == RepositoryImport || id == repositoryAgent {
		return errNoWorkflow
	}
	return nil
}

func (s *Service) replaceRun(ctx context.Context, tx *store.Tx, projectID, workflowID string) error {
	var repositoryID, leadID string
	var special bool
	if err := tx.QueryRow(ctx, `SELECT repository_id, lead_agent_id, import_request_id IS NOT NULL OR coalesce(kind = 'repository', false)
FROM projects WHERE id = $1 FOR UPDATE`, projectID).Scan(&repositoryID, &leadID, &special); err != nil {
		return errNoProject
	}
	if special {
		return refuse(connect.CodeFailedPrecondition, "Studio chooses the workflow of this project.")
	}
	if err := choosable(ctx, tx, repositoryID, workflowID); err != nil {
		return err
	}
	var living bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM agents WHERE project_id = $1 AND state NOT IN ('failed', 'stopped'))", projectID).Scan(&living); err != nil {
		return err
	}
	if living {
		return refuse(connect.CodeFailedPrecondition, sentenceAgentsWork)
	}
	r, found, err := newestRun(ctx, tx, projectID)
	if err != nil {
		return err
	}
	if found && r.state == "open" {
		if err := s.endRun(ctx, tx, r, "stopped"); err != nil {
			return err
		}
	}
	if err := s.OpenRun(ctx, tx, projectID, workflowID); err != nil {
		return err
	}
	if s.Replaced != nil {
		if err := s.Replaced(ctx, tx, projectID); err != nil {
			return err
		}
	}
	a, _, err := s.AssignFirst(ctx, tx, projectID, leadID)
	if err != nil {
		return err
	}
	// The lead goes on in the project's folder at the level that the owner gave it.
	var private bool
	var level webv1.PermissionLevel
	if err := tx.QueryRow(ctx, "SELECT r.scratch, "+PassedLevel("a")+" FROM agents a JOIN repositories r ON r.id = $2 WHERE a.id = $1",
		leadID, repositoryID).Scan(&private, &level); err != nil {
		return err
	}
	if !private {
		if err := a.startedPlace().checkReads(); err != nil {
			return err
		}
	}
	return CheckLevel(ctx, tx, projectID, level)
}

// DecideStep is the owner's decision of a step.
func (w *Workflows) DecideStep(ctx context.Context, req *connect.Request[webv1.DecideStepRequest]) (*connect.Response[webv1.DecideStepResponse], error) {
	_, err := w.service.once(ctx, req, req.Msg, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		return nil, w.service.decideAsOwner(ctx, tx, req.Msg)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&webv1.DecideStepResponse{}), nil
}

// RetryStep begins a step again that stands still.
func (w *Workflows) RetryStep(ctx context.Context, req *connect.Request[webv1.RetryStepRequest]) (*connect.Response[webv1.RetryStepResponse], error) {
	_, err := w.service.once(ctx, req, req.Msg, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		return nil, w.service.retryStep(ctx, tx, req.Msg)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&webv1.RetryStepResponse{}), nil
}

// CancelQueuedStart takes one waiting start out of the queue.
func (w *Workflows) CancelQueuedStart(ctx context.Context, req *connect.Request[webv1.CancelQueuedStartRequest]) (*connect.Response[webv1.CancelQueuedStartResponse], error) {
	s := w.service
	_, err := s.once(ctx, req, req.Msg, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		q := QueuedStart{ID: req.Msg.GetId()}
		err := tx.QueryRow(ctx, "SELECT run_id, machine_id, lead_agent_id, place, work FROM workflow_queued_starts WHERE id = $1", q.ID).
			Scan(&q.RunID, &q.MachineID, &q.LeadID, &q.Place, &q.Work)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		waits := err == nil
		if waits {
			// The start that the queue tries at this moment holds the machine first, too.
			if err := s.lockMachine(ctx, tx, q.MachineID); err != nil {
				return nil, err
			}
			if waits, err = StillWaiting(ctx, tx, &q); err != nil {
				return nil, err
			}
		}
		if !waits {
			return nil, refuse(connect.CodeNotFound, "The start does not wait.")
		}
		return nil, s.EndWaiting(ctx, tx, q, "cancelled", "The owner cancelled the start.", "")
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&webv1.CancelQueuedStartResponse{}), nil
}

// GetRunProfile reads the profile that a run keeps for one of its agents.
func (w *Workflows) GetRunProfile(ctx context.Context, req *connect.Request[webv1.GetRunProfileRequest]) (*connect.Response[webv1.GetRunProfileResponse], error) {
	response := &webv1.GetRunProfileResponse{}
	if err := w.service.read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var id, scope, repositoryID string
		var version int32
		var body []byte
		err := tx.QueryRow(ctx, `
SELECT profile_id, profile_scope, profile_repository_id, profile_version, body FROM workflow_run_agents WHERE run_id = $1 AND place = $2`,
			req.Msg.GetRunId(), req.Msg.GetAgent()).Scan(&id, &scope, &repositoryID, &version, &body)
		if errors.Is(err, pgx.ErrNoRows) {
			return refuse(connect.CodeNotFound, "The run has no agent with that identifier.")
		}
		if err != nil {
			return err
		}
		response.Ref, response.Version = refOf("agent", scope, repositoryID, id), uint32(version)
		response.Profile, err = parseProfile(body)
		return err
	}); err != nil {
		return nil, err
	}
	return connect.NewResponse(response), nil
}

var errSignIn = refuse(connect.CodeUnauthenticated, "Sign in again.")

// WatchWorkflowRun sends a project's newest run, then the run again after each change of it.
func (w *Workflows) WatchWorkflowRun(ctx context.Context, req *connect.Request[webv1.WatchWorkflowRunRequest], stream *connect.ServerStream[webv1.WatchWorkflowRunResponse]) error {
	defer transport.BoundLinkEnd(ctx, transport.SendTimeout)
	projectID := req.Msg.GetProjectId()
	if projectID == "" || len(projectID) > maxProjectIDBytes {
		return errProjectID
	}
	verifier, ok := api.SessionVerifier(ctx)
	if !ok {
		return errSignIn
	}
	if w.follower == nil {
		return connect.NewError(connect.CodeUnavailable, store.ErrFeedUnavailable)
	}
	if w.shutdown != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		defer cancel()
		defer context.AfterFunc(w.shutdown, cancel)()
	}
	load := func(ctx context.Context, tx *store.ReadTx, _ string) (*webv1.WorkflowRun, bool, error) {
		return w.service.runView(ctx, tx, projectID)
	}
	source := watch.Source[*webv1.WorkflowRun]{
		Topic: topicRuns, Scope: projectID, RefreshKey: runsRefreshKey, Load: load,
		Snapshot: func(ctx context.Context, tx *store.ReadTx) ([]*webv1.WorkflowRun, error) {
			run, found, err := load(ctx, tx, "")
			if err != nil || !found {
				return nil, err
			}
			return []*webv1.WorkflowRun{run}, nil
		},
		Authorize: func(ctx context.Context, tx *store.ReadTx) error {
			err := w.sessions.CheckInRead(ctx, tx, verifier)
			if errors.Is(err, auth.ErrNoSession) {
				return watch.ErrWatchUnauthorized
			}
			return err
		},
	}
	err := watch.Serve(ctx, w.service.db, w.follower, source, func(ctx context.Context, m watch.Message[*webv1.WorkflowRun]) error {
		response := &webv1.WatchWorkflowRunResponse{Position: &webv1.FeedPosition{Value: uint64(m.Position)}}
		switch {
		case m.Snapshot != nil:
			response.Change = &webv1.WatchWorkflowRunResponse_All{All: &webv1.WorkflowRunList{Runs: m.Snapshot.Records}}
		case m.Saved != nil:
			response.Change = &webv1.WatchWorkflowRunResponse_Saved{Saved: *m.Saved}
		default:
			response.Change = &webv1.WatchWorkflowRunResponse_RemovedId{RemovedId: m.RemovedKey}
		}
		return transport.Send(ctx, func() error { return stream.Send(response) })
	})
	switch {
	case errors.Is(err, watch.ErrWatchUnauthorized):
		return errSignIn
	case errors.Is(err, watch.ErrAuthorizationUnavailable), errors.Is(err, store.ErrFeedUnavailable):
		return connect.NewError(connect.CodeUnavailable, err)
	case errors.Is(err, store.ErrWatchLagged):
		return connect.NewError(connect.CodeAborted, store.ErrWatchLagged)
	}
	return outcome(nil, err)
}
