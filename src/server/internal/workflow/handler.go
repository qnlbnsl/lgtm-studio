package workflow

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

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
			_, version, err := shippedInForce(ctx, tx, p)
			if err != nil {
				return err
			}
			response.Entries = append(response.Entries, &webv1.DefinitionEntry{Ref: refOf("agent", "shipped", "", p.GetId()), Name: p.GetName(),
				Purpose: p.GetPurpose(), Current: version, Runs: runs[definitionKey{"agent", "shipped", "", p.GetId()}]})
		}
		for _, e := range shippedWorkflows() {
			if e.Workflow.GetId() == repositoryAgent {
				continue
			}
			version := shippedVersion(e.SHA256[:])
			response.Entries = append(response.Entries, &webv1.DefinitionEntry{Ref: proto.CloneOf(e.Ref), Name: e.Workflow.GetName(),
				Current: version, Runs: runs[definitionKey{"workflow", "shipped", "", e.Workflow.GetId()}], CanBeStarted: startable(e.Workflow.GetId(), e.Workflow, nil) == ""})
		}
		read, err := readCommits(ctx, tx, req.Msg.GetRepositoryId())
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
		waiting := map[*webv1.DefinitionEntry]stored{}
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
				waiting[last] = d
			case d.state == stateApproved && last.Current == nil:
				last.Current = d.wire()
				if d.kind == "workflow" {
					w, err := Parse(d.body)
					last.CanBeStarted = err == nil && startable(d.id, w, nil) == ""
				}
			}
		}
		if err := kept.Err(); err != nil {
			return err
		}
		for entry, d := range waiting {
			if entry.Proposed, err = read.proposedWire(ctx, tx, d); err != nil {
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

// shippedInForce returns a shipped profile as runs get it, with the owner's text of its role.
func shippedInForce(ctx context.Context, q RowsQuerier, p *webv1.AgentProfile) (*webv1.AgentProfile, *webv1.DefinitionVersion, error) {
	p, err := withOwnerText(ctx, q, p)
	if err != nil {
		return nil, nil, err
	}
	body, err := marshalProfile(p)
	sum := sha256.Sum256(body)
	return p, shippedVersion(sum[:]), err
}

func shippedVersion(sum []byte) *webv1.DefinitionVersion {
	return &webv1.DefinitionVersion{Sha256: sum, State: webv1.DefinitionState_DEFINITION_STATE_APPROVED}
}

// GetDefinition reads one definition at its current version, at its proposed one when it has no
// current one, or at another kept version.
func (w *Workflows) GetDefinition(ctx context.Context, req *connect.Request[webv1.GetDefinitionRequest]) (*connect.Response[webv1.GetDefinitionResponse], error) {
	k, err := keyOf(req.Msg.GetRef())
	if err != nil {
		return nil, err
	}
	response := &webv1.GetDefinitionResponse{Version: shippedVersion(nil)}
	if req.Msg.GetDraft() {
		if err := w.service.read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			versions, err := readVersions(ctx, tx, k)
			if err != nil {
				return err
			}
			base, body, sum, err := draftBase(ctx, tx, k, versions)
			if err != nil {
				return err
			}
			profile, err := parseProfile(body)
			response.Base, response.BaseSha256, response.Version.Version, response.Version.Sha256 = base, sum, base.GetVersion(), sum
			response.Definition = &webv1.GetDefinitionResponse_Profile{Profile: profile}
			return err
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
			if err := w.service.read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
				var err error
				p, response.Version, err = shippedInForce(ctx, tx, p)
				return err
			}); err != nil {
				return nil, err
			}
			response.Base, response.BaseSha256 = &webv1.DefinitionVersionRef{Ref: req.Msg.GetRef()}, response.Version.GetSha256()
			response.Definition = &webv1.GetDefinitionResponse_Profile{Profile: proto.CloneOf(p)}
			return connect.NewResponse(response), nil
		}
		e, ok := ShippedWorkflow(k.id)
		if !ok {
			return nil, refuse(connect.CodeNotFound, sentenceNotFound)
		}
		response.Version.Sha256 = e.SHA256[:]
		response.Base, response.BaseSha256 = &webv1.DefinitionVersionRef{Ref: req.Msg.GetRef()}, e.SHA256[:]
		response.Definition = &webv1.GetDefinitionResponse_Workflow{Workflow: proto.CloneOf(e.Workflow)}
		return connect.NewResponse(response), nil
	}
	var versions []stored
	var working map[string]int
	var waiting *webv1.DefinitionVersion
	var active []byte
	var chosen *stored
	var starts []*webv1.DefinitionVersionRef
	if err := w.service.read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		if working, err = workingUnder(ctx, tx, k); err != nil {
			return err
		}
		if versions, err = readVersions(ctx, tx, k); err != nil {
			return err
		}
		if response.Base, _, response.BaseSha256, err = saveBase(ctx, tx, k, versions); err != nil {
			return err
		}
		for i, d := range versions {
			if req.Msg.Version != nil && d.version == req.Msg.GetVersion() || req.Msg.Version == nil && chosen == nil && d.state == stateApproved {
				chosen = &versions[i]
			}
		}
		if chosen == nil && req.Msg.Version == nil && len(versions) > 0 {
			chosen = &versions[0]
		}
		if chosen != nil && k.kind == "workflow" {
			t, err := change{versions: []stored{*chosen}}.tree()
			if err != nil {
				return err
			}
			if starts, err = t.starts(ctx, tx, k.id); err != nil {
				return err
			}
		}
		d := edited(versions)
		if d == nil || d.state != stateProposed {
			return nil
		}
		read, err := readCommits(ctx, tx, k.repositoryID)
		if err != nil {
			return err
		}
		if waiting, err = read.proposedWire(ctx, tx, *d); err != nil {
			return err
		}
		_, active, _, err = inForce(ctx, tx, k)
		return err
	}); err != nil {
		return nil, err
	}
	wireOf := func(d stored) *webv1.DefinitionVersion {
		if waiting != nil && d.version == waiting.GetVersion() {
			return proto.CloneOf(waiting)
		}
		return d.wire()
	}
	for _, d := range versions {
		wire := wireOf(d)
		wire.RunningAgents = uint32(working[strconv.FormatUint(uint64(d.version), 10)])
		response.Versions = append(response.Versions, wire)
	}
	if chosen == nil {
		return nil, refuse(connect.CodeNotFound, sentenceNotFound)
	}
	response.Version = wireOf(*chosen)
	if len(response.Version.GetStarts()) == 0 {
		response.Version.Starts = starts
	}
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
		if chosen.state == stateProposed && active != nil {
			p, err := parseProfile(active)
			if err != nil {
				return nil, refuse(connect.CodeInternal, err.Error())
			}
			response.Active = &webv1.GetDefinitionResponse_ActiveProfile{ActiveProfile: p}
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
	if chosen.state == stateProposed {
		files, err := chosen.exactFiles()
		if err != nil {
			return nil, refuse(connect.CodeInternal, err.Error())
		}
		if chosen.waits() {
			response.Files, response.FilesSha256, response.FilesProblem, err = w.preview(ctx, k, versions, files)
		} else {
			response.Files, err = fileEdits(files, current(versions))
		}
		if err != nil {
			return nil, err
		}
	}
	return connect.NewResponse(response), nil
}

// ownsNoRepository reports a repository's version of a chat that belongs to no repository. It would
// reach nobody.
func (k definitionKey) ownsNoRepository() bool {
	return k.kind == "agent" && k.scope == "repository" && (k.id == ProfileGlobalChat || k.id == ProfileStarterChat)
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
	if k.ownsNoRepository() {
		list = append(list, sentenceOwnsNoRepository)
	}
	if k.kind == "workflow" && id == repositoryAgent {
		list = append(list, "The identifier "+repositoryAgent+" belongs to Studio.")
	}
	return list
}

// CheckDefinition returns the problems of an unsaved definition, and for a workflow the steps that
// the profiles cannot do. For a repository it also returns what a save writes. A proposed profile of the repository counts before the current one, because
// the workflow takes effect no earlier than that profile when both change.
func (w *Workflows) CheckDefinition(ctx context.Context, req *connect.Request[webv1.CheckDefinitionRequest]) (*connect.Response[webv1.CheckDefinitionResponse], error) {
	k, err := keyOf(req.Msg.GetRef())
	if err != nil {
		return nil, err
	}
	response := &webv1.CheckDefinitionResponse{Problems: problems(k, req.Msg.GetProfile(), req.Msg.GetWorkflow())}
	if k.scope == "repository" && len(response.Problems) == 0 {
		body, _, _, err := content(req.Msg.GetProfile(), req.Msg.GetWorkflow())
		if err != nil {
			return nil, refuse(connect.CodeInvalidArgument, sentenceInvalidRequest)
		}
		var versions []stored
		if err := w.service.read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			versions, err = readVersions(ctx, tx, k)
			return err
		}); err != nil {
			return nil, err
		}
		files, err := filesOver(k, body, versions)
		if err != nil {
			return nil, err
		}
		if response.Files, response.FilesSha256, response.FilesProblem, err = w.preview(ctx, k, versions, files); err != nil {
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
			t := treeOver(k, wf)
			problem, err := t.problem(ctx, tx)
			if err != nil {
				return err
			}
			if problem != "" {
				response.Problems = append(response.Problems, problem)
				return nil
			}
			below, err := t.diagnose(ctx, tx, wf, profiles, nil, nil, nil)
			response.Diagnostics = append(Diagnose(wf, profiles, nil), below...)
			return err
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
	var from *webv1.DefinitionVersionRef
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
		if caused {
			return 0, next, nil
		}
		var sum []byte
		if from, _, sum, err = saveBase(ctx, tx, k, versions); err != nil {
			return 0, 0, err
		}
		return 0, next, checkBase(req.Msg, from, sum)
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
			if err := w.writeFiles(ctx, k, versions, files, req.Msg.GetFilesSha256()); err != nil {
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
		if problem, err := treeOver(k, wf).problem(ctx, tx); err != nil {
			return err
		} else if problem != "" {
			return refuse(connect.CodeInvalidArgument, problem)
		}
		d := stored{definitionKey: k, version: next, name: name, body: body, sum: sum[:], state: stateApproved, saveID: saveID, files: files, savedAt: w.service.now()}
		if caused {
			return w.service.saveChange(ctx, tx, k, req.Msg, d, versions)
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

// fileEdit is one file that a write replaces, with the content that it has in the checkout. Without a
// file there, the content before is nil.
type fileEdit struct {
	repositoryFile
	before []byte
}

// planWrite compares the files of a version with the repository's main checkout and returns the edits
// that a write makes. The preview and the write both use it. An edit replaces only the exact files of a
// known version, and it brings back a file that is missing. A file that the version does not change
// against the current one stays when somebody edited it there, and a changed file with such an edit
// refuses the write. An empty file is an edit like any other. The checksum covers the exact
// content of every file in the checkout and of every edit.
func planWrite(ctx context.Context, files machineFiles, versions []stored, next []repositoryFile) ([]fileEdit, []byte, error) {
	var exact [][]repositoryFile
	for _, d := range known(versions) {
		list, err := d.exactFiles()
		if err != nil {
			return nil, nil, err
		}
		exact = append(exact, list)
	}
	var edits []fileEdit
	hash := sha256.New()
	for i, file := range next {
		found, err := files.readAt(ctx, "", file.Name)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, nil, err
		}
		if err == nil {
			addToSum(hash, []byte("found"))
			addToSum(hash, found)
		}
		addToSum(hash, []byte(file.Name))
		switch {
		case err == nil && bytes.Equal(found, file.Body):
			continue
		case err != nil || slices.ContainsFunc(exact, func(list []repositoryFile) bool { return bytes.Equal(list[i].Body, found) }):
			edits = append(edits, fileEdit{file, found})
			addToSum(hash, file.Body)
		case current(versions) != nil && bytes.Equal(exact[len(exact)-1][i].Body, file.Body):
		default:
			return nil, nil, refuse(connect.CodeAborted, sentenceFileChanged)
		}
	}
	return edits, hash.Sum(nil), nil
}

// preview returns the edits that a write makes now, for a person to read, and their checksum. When the
// checkout refuses the write or cannot be read, it returns the reason and the edits over the current
// version.
func (w *Workflows) preview(ctx context.Context, k definitionKey, versions []stored, next []repositoryFile) (list []*webv1.DefinitionFile, sum []byte, problem string, err error) {
	var edits []fileEdit
	files, err := w.filesOf(ctx, k.repositoryID)
	if err == nil {
		edits, sum, err = planWrite(ctx, files, versions, next)
	}
	var public *connect.Error
	if errors.As(err, &public) {
		list, err = fileEdits(next, current(versions))
		return list, nil, public.Message(), err
	}
	if err != nil {
		return nil, nil, "", err
	}
	for _, e := range edits {
		file := &webv1.DefinitionFile{Path: RepositoryFolder + "/" + e.Name, Content: string(e.Body)}
		if e.before != nil {
			file.Before = proto.String(string(e.before))
		}
		list = append(list, file)
	}
	return list, sum, "", err
}

// writeFiles writes the files of a version into the repository's main checkout, when they are what the
// preview with the given checksum showed. Otherwise it writes nothing. The files are written one after
// the other, each over its content in the preview. When somebody changes one of them meanwhile, that
// file keeps the change, and the refusal names the files that are written already.
func (w *Workflows) writeFiles(ctx context.Context, k definitionKey, versions []stored, next []repositoryFile, shown []byte) error {
	files, err := w.filesOf(ctx, k.repositoryID)
	if err != nil {
		return err
	}
	edits, sum, err := planWrite(ctx, files, versions, next)
	if err != nil {
		return err
	}
	if !bytes.Equal(sum, shown) {
		return refuse(connect.CodeAborted, sentenceCheckoutChanged)
	}
	var written []string
	for _, e := range edits {
		if err := files.write(ctx, e.Name, e.Body, e.before); err != nil {
			if len(written) == 0 {
				return publicError(err)
			}
			kept := ""
			if failure := (*callFailure)(nil); errors.As(err, &failure) {
				kept = machinecalls.KeptFile(failure.failure)
			}
			return refuse(connect.CodeAborted, "Studio wrote "+strings.Join(written, ", ")+" and not "+files.at(e.Name)+", which changed or could not be written. No version was saved or changed."+kept)
		}
		written = append(written, files.at(e.Name))
	}
	return nil
}

// repositoryFile is one file under the repository's folder of definitions. A version keeps it as JSON.
type repositoryFile struct {
	Name string `json:"name"`
	Body []byte `json:"body"`
}

// filesSum is the checksum of the exact files of a version.
func (d stored) filesSum() ([]byte, error) {
	files, err := d.exactFiles()
	if err != nil {
		return nil, err
	}
	hash := sha256.New()
	for _, f := range files {
		addToSum(hash, []byte(f.Name))
		addToSum(hash, f.Body)
	}
	return hash.Sum(nil), nil
}

// addToSum adds a part with its length, so that two lists of parts never give the same bytes.
func addToSum(hash io.Writer, part []byte) {
	fmt.Fprintf(hash, "%d:", len(part))
	hash.Write(part)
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
		switch decision := req.Msg.GetDecision(); decision {
		case webv1.DefinitionDecision_DEFINITION_DECISION_APPROVE, webv1.DefinitionDecision_DEFINITION_DECISION_REJECT:
			return nil, decideProposed(ctx, tx, k, req.Msg.GetVersion(), decision, req.Msg.GetReplaces())
		default:
			return nil, w.service.decideDefinition(ctx, tx, k, req.Msg.GetVersion(), decision)
		}
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&webv1.DecideDefinitionResponse{}), nil
}

// decideProposed approves or rejects a proposed version. An approval makes it the current one, as a
// commit of its repository has it. The versions that changed with it in that commit become current in
// the same write, so no run starts with half of a change. The owner's request names every one of them
// with its commit and its exact files, and the version in force that it replaces, so nothing is decided
// that the owner did not see.
func decideProposed(ctx context.Context, tx *store.Tx, k definitionKey, version uint32, decision webv1.DefinitionDecision, shown []*webv1.DefinitionReplacement) error {
	approves := decision == webv1.DefinitionDecision_DEFINITION_DECISION_APPROVE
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
	case approves && versions[i].waits():
		return refuse(connect.CodeFailedPrecondition, sentenceNotCommitted)
	}
	read, err := readCommits(ctx, tx, k.repositoryID)
	if err != nil {
		return err
	}
	all, err := read.changeOf(ctx, tx, versions[i])
	if err != nil {
		return err
	}
	if approves && len(all.blockers) > 0 {
		return refuse(connect.CodeFailedPrecondition, blockedSentence(all.blockers))
	}
	if approves {
		t, err := all.tree()
		if err != nil {
			return err
		}
		if problem, err := t.problem(ctx, tx); err != nil {
			return err
		} else if problem != "" {
			return refuse(connect.CodeFailedPrecondition, problem)
		}
	}
	now := &webv1.DefinitionVersion{}
	if err := all.show(ctx, tx, now); err != nil {
		return err
	}
	if !slices.EqualFunc(now.GetReplaces(), shown, func(a, b *webv1.DefinitionReplacement) bool { return proto.Equal(a, b) }) {
		return refuse(connect.CodeAborted, sentenceChanged)
	}
	decided, state := all.versions, stateApproved
	if !approves {
		decided, state = decided[:1], stateRejected
	}
	for _, d := range decided {
		if _, err := tx.Exec(ctx, `UPDATE definitions SET state = $6 WHERE kind = $1 AND scope = $2 AND repository_id = $3 AND id = $4 AND version = $5`,
			d.kind, d.scope, d.repositoryID, d.id, int32(d.version), state); err != nil {
			return err
		}
	}
	return nil
}

// decideDefinition revokes or retires a version.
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
	default:
		return refuse(connect.CodeInvalidArgument, sentenceInvalidRequest)
	}
	var revokedAt *time.Time
	if next == stateRevoked {
		revokedAt = new(s.now())
	}
	if _, err := tx.Exec(ctx, `UPDATE definitions SET state = $6, revoked_at = $7 WHERE kind = $1 AND scope = $2 AND repository_id = $3 AND id = $4 AND version = $5`,
		k.kind, k.scope, k.repositoryID, k.id, int32(version), next, revokedAt); err != nil {
		return err
	}
	if revokedAt == nil {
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
	list, problems, err := files.definitions(ctx, commit)
	if err != nil {
		return nil, err
	}
	response.Problems = problems
	if err := w.markPending(ctx, files, repositoryID, list); err != nil {
		return nil, err
	}
	err = w.service.write(ctx, func(ctx context.Context, tx *store.Tx) error {
		response.Proposed = nil
		proposed, err := propose(ctx, tx, repositoryID, commit, list, w.service.now())
		if err != nil {
			return err
		}
		read, err := readCommits(ctx, tx, repositoryID)
		if err != nil {
			return err
		}
		for _, d := range proposed {
			entry := entryOf(d)
			if entry.Proposed, err = read.proposedWire(ctx, tx, d); err != nil {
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
	if !found || onlyStudio(id) {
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
		if err := s.endRun(ctx, tx, r, "stopped", "The owner chose another workflow."); err != nil {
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
		const reason = "The owner cancelled the start."
		if err := s.EndWaiting(ctx, tx, q, "cancelled", reason, ""); err != nil {
			return nil, err
		}
		return nil, s.cancelNotice(ctx, tx, q, q.MachineID, reason)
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
