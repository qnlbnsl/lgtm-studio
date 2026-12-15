package workflow

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// maxProjectIDBytes bounds a project identifier that GetWorkflow looks up.
const maxProjectIDBytes = 128

// Service answers the calls of the Workflow part. The Board part mounts WorkService and passes
// GetWorkflow to it.
type Service struct {
	db      *store.Store
	library *Library
}

// NewService returns the service of the Workflow part.
func NewService(db *store.Store, library *Library) *Service {
	if library == nil {
		library = New("", nil)
	}
	return &Service{db: db, library: library}
}

// Library returns the library that finds a project's effective workflow.
func (s *Service) Library() *Library { return s.library }

// ForProject returns the effective workflow of a project, read inside the caller's transaction.
// It returns a not_found error when the project does not exist.
//
// The order is repository, service, shipped. A repository's override is the server's copy of the
// file in the .lgtm folder of its main checkout, so a sprint is planned while its machine is
// offline. Then come the files of the server's folder, as the library reads them.
func (s *Service) ForProject(ctx context.Context, q Querier, projectID string) (Effective, error) {
	if projectID == "" || len(projectID) > maxProjectIDBytes || strings.ContainsRune(projectID, 0) {
		return Effective{}, connect.NewError(connect.CodeInvalidArgument, errors.New("The project identifier is not valid."))
	}
	var repositoryID string
	var importing bool
	err := q.QueryRow(ctx, "SELECT repository_id, import_request_id IS NOT NULL FROM projects WHERE id = $1", projectID).Scan(&repositoryID, &importing)
	if err == nil && importing {
		return importWorkflow()
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return Effective{}, connect.NewError(connect.CodeNotFound, errors.New("The project was not found."))
	}
	if err != nil {
		return Effective{}, err
	}
	return s.forRepository(ctx, q, repositoryID)
}

// forRepository returns the effective workflow of the projects of a repository.
func (s *Service) forRepository(ctx context.Context, q Querier, repositoryID string) (Effective, error) {
	p := place{scope: webv1.WorkflowScope_WORKFLOW_SCOPE_REPOSITORY, repositoryID: repositoryID}
	own, exists, err := readOverride(ctx, q, p, false)
	if err != nil {
		return Effective{}, err
	}
	var problems []Problem
	if exists {
		workflow, err := Parse(own.body)
		if err == nil {
			return Effective{
				Workflow: workflow,
				Source:   webv1.WorkflowSource_WORKFLOW_SOURCE_REPOSITORY,
				File:     repositoryOverrideFile,
				Body:     own.body,
				SHA256:   sha256.Sum256(own.body),
			}, nil
		}
		problems = append(problems, Problem{Source: webv1.WorkflowSource_WORKFLOW_SOURCE_REPOSITORY, File: repositoryOverrideFile, Reason: err.Error()})
	}
	library, _, err := s.libraryAt(ctx, q)
	if err != nil {
		return Effective{}, err
	}
	effective := library.Effective(repositoryID)
	effective.Problems = append(problems, effective.Problems...)
	return effective, nil
}

// GetWorkflow returns a project's effective workflow, the file it came from, its SHA-256, and
// the reason of each override that was not valid.
func (s *Service) GetWorkflow(ctx context.Context, req *connect.Request[webv1.GetWorkflowRequest]) (*connect.Response[webv1.GetWorkflowResponse], error) {
	var effective Effective
	var refusal error
	err := s.db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		effective, refusal = s.ForProject(ctx, tx, req.Msg.GetProjectId())
		return refusal
	})
	// The store removes a foreign error's details, so the service's own refusal is kept.
	var own *connect.Error
	if errors.As(refusal, &own) {
		return nil, own
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("The server could not read the project."))
	}
	return connect.NewResponse(effective.Response()), nil
}

// Workflows answers WorkflowService: the shipped workflow and the overrides of the service and of
// each repository, as files with their versions beside them. The service's override is the file
// build-loop.json of the owner's folder, the library's folder on the machine that hosts the server.
// A repository's is .lgtm/build-loop.json of its main checkout, which its machine reads and writes
// through the service stream.
type Workflows struct {
	service  *Service
	machines Machines
	callIDs  CallIDs
	now      func() time.Time

	// saves serializes changes to overrides and the active folder.
	saves sync.Mutex
}

var _ lgtmv1connect.WorkflowServiceHandler = (*Workflows)(nil)

// NewWorkflows returns the handler of WorkflowService.
func NewWorkflows(service *Service, machines Machines, callIDs CallIDs) *Workflows {
	return &Workflows{service: service, machines: machines, callIDs: callIDs, now: time.Now}
}

// storeError keeps the part's own refusal and hides the store's details.
func storeError(err error) error {
	var own *connect.Error
	if errors.As(err, &own) {
		return own
	}
	return publicerr.OrUnreachable(err)
}

// filesOf returns the folder of an override. The service's needs the owner's folder. A repository's
// is its main checkout on a machine with a service stream.
func (w *Workflows) filesOf(ctx context.Context, p place, current override, saving bool) (files, error) {
	if p.scope != webv1.WorkflowScope_WORKFLOW_SCOPE_REPOSITORY {
		return w.filesAt(ctx, nil, p, current, saving)
	}
	var f files
	var refusal *connect.Error
	err := w.service.db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		f, err = w.filesAt(ctx, tx, p, current, saving)
		errors.As(err, &refusal)
		return err
	})
	if refusal != nil {
		return nil, refusal
	}
	if err != nil {
		return nil, storeError(err)
	}
	return f, nil
}

// filesAt follows the active repository project even when its machine is offline.
// Without that project, prefer the checkout that owns the stored versions.
func (w *Workflows) filesAt(ctx context.Context, q rowsQuerier, p place, current override, saving bool) (files, error) {
	if p.scope != webv1.WorkflowScope_WORKFLOW_SCOPE_REPOSITORY {
		if p.folder == "" {
			return nil, refuse(connect.CodeFailedPrecondition, sentenceNoFolder)
		}
		return folderFiles{dir: p.folder}, nil
	}
	var folders []machineFiles
	rows, err := q.Query(ctx, `
SELECT f.machine_id, f.resolved_path, p.id IS NOT NULL
FROM repository_folders f
LEFT JOIN projects p ON p.repository_id = f.repository_id AND p.kind = 'repository' AND NOT p.archived AND NOT p.deleted
WHERE f.repository_id = $1 AND (p.id IS NULL OR (f.id = p.folder_id AND f.machine_id = p.machine_id))
ORDER BY f.id`, p.repositoryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		f := machineFiles{machines: w.machines}
		if err := rows.Scan(&f.machineID, &f.checkout, &f.pinned); err != nil {
			return nil, err
		}
		folders = append(folders, f)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(folders) == 0 {
		return nil, refuse(connect.CodeNotFound, sentenceNoRepository)
	}
	if w.machines == nil {
		return nil, machinecalls.NotConnected()
	}
	// An older record with several possible owners cannot safely be
	// reconciled until a repository project identifies its checkout.
	if !folders[0].pinned && current.version != 0 && current.checkout == "" && len(folders) > 1 {
		return nil, refuse(connect.CodeFailedPrecondition, sentenceNeedCheckout)
	}
	var fallback files
	for _, f := range folders {
		if !w.machines.Online(f.machineID) {
			continue
		}
		if f.pinned || current.checkout == "" || current.checkout == f.checkoutKey() {
			return f, nil
		}
		// An explicit save can move off a formerly pinned checkout after
		// its project is archived or deleted and that checkout is offline.
		if saving && current.fromProject && fallback == nil {
			fallback = f
		}
	}
	if fallback != nil {
		return fallback, nil
	}
	return nil, machinecalls.NotConnected()
}

// read reads the record of an override.
func (w *Workflows) read(ctx context.Context, p place) (override, bool, error) {
	var o override
	var exists bool
	err := w.service.db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		o, exists, err = readOverride(ctx, tx, p, false)
		return err
	})
	if err != nil {
		return override{}, false, storeError(err)
	}
	return o, exists, nil
}

// ListWorkflows checks the overrides' files again, then lists the shipped workflow and every
// override with the projects that use each now.
func (w *Workflows) ListWorkflows(ctx context.Context, _ *connect.Request[webv1.ListWorkflowsRequest]) (*connect.Response[webv1.ListWorkflowsResponse], error) {
	if err := w.checkAgain(ctx); err != nil {
		return nil, err
	}
	type row struct {
		p       place
		version uint32
		body    []byte
		savedAt time.Time
	}
	var rows []row
	var projectRepositories []string
	var library *Library
	err := w.service.db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var key string
		var err error
		library, key, err = w.service.libraryAt(ctx, tx)
		if err != nil {
			return err
		}
		list, err := tx.Query(ctx, `
SELECT scope, repository_id, version, body, saved_at FROM workflow_overrides
WHERE scope = 'repository' OR repository_id = $1
ORDER BY scope = 'repository', repository_id`, key)
		if err != nil {
			return err
		}
		for list.Next() {
			var r row
			var scope string
			var version int64
			if err := list.Scan(&scope, &r.p.repositoryID, &version, &r.body, &r.savedAt); err != nil {
				list.Close()
				return err
			}
			r.p.scope = webv1.WorkflowScope_WORKFLOW_SCOPE_SERVICE
			if scope == "repository" {
				r.p.scope = webv1.WorkflowScope_WORKFLOW_SCOPE_REPOSITORY
			}
			r.version = uint32(version)
			rows = append(rows, r)
		}
		list.Close()
		if err := list.Err(); err != nil {
			return err
		}
		projects, err := tx.Query(ctx, `SELECT repository_id FROM projects WHERE NOT archived`)
		if err != nil {
			return err
		}
		defer projects.Close()
		for projects.Next() {
			var repositoryID string
			if err := projects.Scan(&repositoryID); err != nil {
				return err
			}
			projectRepositories = append(projectRepositories, repositoryID)
		}
		return projects.Err()
	})
	if err != nil {
		return nil, storeError(err)
	}

	// Each project counts for the override that it uses now.
	shipped := Shipped()
	entries := []*webv1.WorkflowEntry{{Scope: webv1.WorkflowScope_WORKFLOW_SCOPE_SHIPPED, Name: shipped.Workflow.GetName()}}
	var service *webv1.WorkflowEntry
	repositories := map[string]*webv1.WorkflowEntry{}
	for _, r := range rows {
		entry := &webv1.WorkflowEntry{Scope: r.p.scope, Version: r.version, SavedAt: timestamppb.New(r.savedAt)}
		if parsed, err := Parse(r.body); err == nil {
			entry.Name = parsed.GetName()
		}
		if r.p.scope == webv1.WorkflowScope_WORKFLOW_SCOPE_REPOSITORY {
			entry.RepositoryId = proto.String(r.p.repositoryID)
			repositories[r.p.repositoryID] = entry
		} else {
			service = entry
		}
		entries = append(entries, entry)
	}
	sources := map[string]webv1.WorkflowSource{}
	for _, repositoryID := range projectRepositories {
		if entry := repositories[repositoryID]; entry != nil {
			entry.Projects++
			continue
		}
		source, known := sources[repositoryID]
		if !known {
			source = library.Effective(repositoryID).Source
			sources[repositoryID] = source
		}
		switch {
		case source == webv1.WorkflowSource_WORKFLOW_SOURCE_SHIPPED:
			entries[0].Projects++
		case source == webv1.WorkflowSource_WORKFLOW_SOURCE_SERVER && service != nil:
			service.Projects++
		}
	}
	return connect.NewResponse(&webv1.ListWorkflowsResponse{Entries: entries, Folder: library.folder}), nil
}

// checkAgain reads the file of each override again. A changed file that is valid becomes the next
// version, and a missing file ends its override. A file that is not valid, and a machine that is
// offline, keep the last version. It is the "Check again" of Settings → Workflow.
func (w *Workflows) checkAgain(ctx context.Context) error {
	places := []place{{scope: webv1.WorkflowScope_WORKFLOW_SCOPE_SERVICE}}
	err := w.service.db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `
SELECT DISTINCT repository_id FROM repository_folders
UNION SELECT repository_id FROM workflow_overrides WHERE scope = 'repository'
ORDER BY 1`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var repositoryID string
			if err := rows.Scan(&repositoryID); err != nil {
				return err
			}
			if repositoryFileID.MatchString(repositoryID) {
				places = append(places, place{scope: webv1.WorkflowScope_WORKFLOW_SCOPE_REPOSITORY, repositoryID: repositoryID})
			}
		}
		return rows.Err()
	})
	if err != nil {
		return storeError(err)
	}
	for _, p := range places {
		if err := ctx.Err(); err != nil {
			return err
		}
		w.checkOne(ctx, p)
	}
	return nil
}

// checkOne reads the file of one override again. It changes nothing when the file cannot be read.
func (w *Workflows) checkOne(ctx context.Context, p place) {
	w.saves.Lock()
	defer w.saves.Unlock()
	p, err := w.folderPlace(ctx, p, nil)
	if err != nil {
		return
	}
	current, exists, err := w.read(ctx, p)
	if err != nil {
		return
	}
	f, err := w.filesOf(ctx, p, current, false)
	if err != nil {
		return
	}
	body, readErr := f.read(ctx, OverrideFile)
	switch {
	case errors.Is(readErr, fs.ErrNotExist):
		if exists {
			_ = w.service.db.Write(ctx, func(ctx context.Context, tx *store.Tx) error { return forgetOverride(ctx, tx, p) })
		}
	case readErr != nil:
	case exists && bytes.Equal(body, current.body):
	default:
		if _, err := Parse(body); err != nil {
			return
		}
		next := current.version + 1
		// The copy of the new version is written when the folder allows it.
		_ = f.write(ctx, VersionFile(next), body)
		at := w.now()
		_ = w.service.db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			return recordVersion(ctx, tx, p, current.version, next, body, scopedSaveID(f, ""), at)
		})
	}
}

// GetWorkflowDefinition reads a workflow at its latest version or at a kept one, with every kept
// version of its scope.
func (w *Workflows) GetWorkflowDefinition(ctx context.Context, req *connect.Request[webv1.GetWorkflowDefinitionRequest]) (*connect.Response[webv1.GetWorkflowDefinitionResponse], error) {
	if req.Msg.GetScope() == webv1.WorkflowScope_WORKFLOW_SCOPE_SHIPPED {
		if req.Msg.RepositoryId != nil || req.Msg.GetVersion() != 0 || req.Msg.Folder != nil {
			return nil, refuse(connect.CodeInvalidArgument, sentenceInvalidRequest)
		}
		return connect.NewResponse(&webv1.GetWorkflowDefinitionResponse{Workflow: proto.CloneOf(Shipped().Workflow)}), nil
	}
	p, err := placeOf(req.Msg.GetScope(), req.Msg.RepositoryId)
	if err != nil {
		return nil, err
	}
	w.saves.Lock()
	defer w.saves.Unlock()
	p, err = w.folderPlace(ctx, p, req.Msg.Folder)
	if err != nil {
		return nil, err
	}
	var current override
	var exists bool
	var versions []*webv1.WorkflowVersion
	err = w.service.db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		current, exists, err = readOverride(ctx, tx, p, false)
		if err != nil || !exists {
			return err
		}
		versions, err = readVersions(ctx, tx, p)
		return err
	})
	if err != nil {
		return nil, storeError(err)
	}
	if !exists {
		return nil, refuse(connect.CodeNotFound, sentenceNoOverride)
	}
	version, body := current.version, current.body
	if req.Msg.Version != nil && req.Msg.GetVersion() != current.version {
		version = req.Msg.GetVersion()
		if !slices.ContainsFunc(versions, func(v *webv1.WorkflowVersion) bool { return v.GetVersion() == version }) {
			return nil, refuse(connect.CodeNotFound, sentenceVersionGone)
		}
		f, err := w.filesOf(ctx, p, current, false)
		if err != nil {
			return nil, err
		}
		body, err = f.read(ctx, VersionFile(version))
		if errors.Is(err, fs.ErrNotExist) {
			return nil, refuse(connect.CodeNotFound, sentenceVersionGone)
		}
		if err != nil {
			return nil, err
		}
		// A version that was saved before a setting left the workflow opens without it.
		body, _ = withoutRemovedSettings(body)
	}
	workflow, err := Parse(body)
	if err != nil {
		return nil, refuse(connect.CodeFailedPrecondition, sentenceNotValid)
	}
	return connect.NewResponse(&webv1.GetWorkflowDefinitionResponse{Workflow: workflow, Version: version, Versions: versions, Folder: p.folder}), nil
}

// validate returns every problem of a workflow, with the size of its file.
func validate(w *webv1.Workflow) []string {
	problems := Problems(w)
	if w != nil {
		if body, err := Marshal(w); err != nil || len(body) > MaxFileBytes {
			problems = append(problems, fmt.Sprintf("The workflow file is larger than %d bytes.", MaxFileBytes))
		}
	}
	return problems
}

// ValidateWorkflow checks a workflow with the checks of a file, and returns every problem.
func (w *Workflows) ValidateWorkflow(_ context.Context, req *connect.Request[webv1.ValidateWorkflowRequest]) (*connect.Response[webv1.ValidateWorkflowResponse], error) {
	problems := []*webv1.WorkflowProblem{}
	for _, reason := range validate(req.Msg.GetWorkflow()) {
		problems = append(problems, &webv1.WorkflowProblem{Reason: reason})
	}
	return connect.NewResponse(&webv1.ValidateWorkflowResponse{Problems: problems}), nil
}

// SaveWorkflow saves a workflow as the next version of its scope's override: a copy in the
// versions folder, then the override's file, then the record. The version that the page edited
// must be the latest, and the file must still hold it.
func (w *Workflows) SaveWorkflow(ctx context.Context, req *connect.Request[webv1.SaveWorkflowRequest]) (*connect.Response[webv1.SaveWorkflowResponse], error) {
	p, err := placeOf(req.Msg.GetScope(), req.Msg.RepositoryId)
	if err != nil {
		return nil, err
	}
	if len(validate(req.Msg.GetWorkflow())) > 0 {
		return nil, refuse(connect.CodeInvalidArgument, sentenceNotValid)
	}
	body, err := Marshal(req.Msg.GetWorkflow())
	if err != nil {
		return nil, refuse(connect.CodeInvalidArgument, sentenceNotValid)
	}
	saveID, err := w.callIDs.CallID(ctx, req.Header(), lgtmv1connect.WorkflowServiceSaveWorkflowProcedure, req.Msg)
	if err != nil {
		return nil, err
	}
	w.saves.Lock()
	defer w.saves.Unlock()
	p, err = w.folderPlace(ctx, p, req.Msg.Folder)
	if err != nil {
		return nil, err
	}
	current, exists, err := w.read(ctx, p)
	if err != nil {
		return nil, err
	}
	if exists && current.saveID == saveID {
		// The same request under the same key made this version.
		return connect.NewResponse(&webv1.SaveWorkflowResponse{Version: current.version}), nil
	}
	if req.Msg.GetBaseVersion() != current.version {
		return nil, refuse(connect.CodeAborted, sentenceChanged)
	}
	f, err := w.filesOf(ctx, p, current, true)
	if err != nil {
		return nil, err
	}
	// A file that the owner changed by hand since the latest version is not overwritten. A file that
	// holds this save already is an earlier try of the same request. A file that differs from the
	// latest version only by a setting that left the workflow is that version.
	onDisk, err := f.read(ctx, OverrideFile)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, err
	case !bytes.Equal(onDisk, body) && (!exists || !bytes.Equal(onDisk, current.body) && !sameApartFromRemoved(onDisk, current.body)):
		return nil, refuse(connect.CodeAborted, sentenceChanged)
	}
	next := current.version + 1
	if err := writeVersion(ctx, f, next, body); err != nil {
		return nil, err
	}
	at := w.now()
	err = w.service.db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		return recordVersion(ctx, tx, p, current.version, next, body, scopedSaveID(f, saveID), at)
	})
	if errors.Is(err, errVersionMoved) {
		return nil, refuse(connect.CodeAborted, sentenceChanged)
	}
	if err != nil {
		return nil, storeError(err)
	}
	return connect.NewResponse(&webv1.SaveWorkflowResponse{Version: next}), nil
}

// deleteGeneration identifies the record that a delete can forget. A replacement can
// reuse both the version number and the body. Imports from disk have no save ID.
func deleteGeneration(p place, o override) []byte {
	h := sha256.New()
	fmt.Fprintf(h, "%q %d %s %q ", p.folder, o.version, o.savedAt.UTC().Format(time.RFC3339Nano), o.saveID)
	if o.checkout != "" {
		fmt.Fprintf(h, "%q %t ", o.checkout, o.fromProject)
	}
	h.Write(o.body)
	return h.Sum(nil)
}

// A project can switch checkouts without changing the override record. Bind
// cleanup to the actual checkout selected on the first attempt as well.
func deleteTarget(f files) string {
	if m, ok := f.(machineFiles); ok {
		return m.checkoutKey()
	}
	return "" // The service folder is already part of deleteGeneration.
}

// Remove the main file before any history. A retry can finish cleanup only
// while the file is absent. Even an identical file could be a replacement.
func deleteOverrideFiles(ctx context.Context, f files, replay bool) error {
	if replay {
		_, err := f.read(ctx, OverrideFile)
		if err == nil {
			return refuse(connect.CodeAborted, sentenceChanged)
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	} else if err := f.remove(ctx, OverrideFile); err != nil {
		return err
	}
	return removeVersions(ctx, f)
}

// DeleteWorkflow records which override the request targets before touching its files.
// Only the first attempt may remove the override itself.
func (w *Workflows) DeleteWorkflow(ctx context.Context, req *connect.Request[webv1.DeleteWorkflowRequest]) (*connect.Response[webv1.DeleteWorkflowResponse], error) {
	p, err := placeOf(req.Msg.GetScope(), req.Msg.RepositoryId)
	if err != nil {
		return nil, err
	}
	keys := req.Header().Values(store.RequestKeyHeader)
	if len(keys) != 1 || keys[0] == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, store.ErrInvalidRequestKey)
	}
	fingerprint, err := proto.MarshalOptions{Deterministic: true}.Marshal(req.Msg)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, store.ErrInvalidRequest)
	}
	// Match the original CallID fingerprint so a pre-upgrade receipt also prevents a deletion.
	const version = 1
	fingerprint = append([]byte{1}, fingerprint...)
	w.saves.Lock()
	defer w.saves.Unlock()
	var f files
	var refusal *connect.Error
	receipt, err := w.service.db.WriteOnce(ctx, store.Request{
		Key: keys[0], Caller: "owner", Procedure: lgtmv1connect.WorkflowServiceDeleteWorkflowProcedure,
		ReceiptSafe: true, FingerprintVersion: version, Fingerprints: map[int16][]byte{version: fingerprint},
	}, func(ctx context.Context, tx *store.Tx) (_ []byte, err error) {
		// The store strips foreign errors, so keep refusals from folder and machine operations.
		defer func() { errors.As(err, &refusal) }()
		p, err = w.service.activePlace(ctx, tx, p)
		if err != nil {
			return nil, err
		}
		if err := p.checkFolder(req.Msg.Folder); err != nil {
			return nil, err
		}
		current, _, err := readOverride(ctx, tx, p, false)
		if err != nil {
			return nil, err
		}
		f, err = w.filesAt(ctx, tx, p, current, false)
		if err != nil {
			return nil, err
		}
		return append(deleteGeneration(p, current), deleteTarget(f)...), nil
	})
	if refusal != nil {
		return nil, refusal
	}
	if err != nil {
		return nil, workflowReceiptError(err)
	}
	done := connect.NewResponse(&webv1.DeleteWorkflowResponse{})
	// Older receipts may be empty, a call ID, or lack a repository checkout.
	size := sha256.Size
	if p.scope == webv1.WorkflowScope_WORKFLOW_SCOPE_REPOSITORY {
		size += checkoutKeySize
	}
	if len(receipt) != size {
		return done, nil
	}
	generation := receipt[:sha256.Size]
	replay := f == nil
	if replay {
		p, err = w.folderPlace(ctx, p, nil)
		if err != nil {
			return nil, err
		}
		current, exists, err := w.read(ctx, p)
		if err != nil {
			return nil, err
		}
		if !exists || !bytes.Equal(generation, deleteGeneration(p, current)) {
			return done, nil
		}
		f, err = w.filesOf(ctx, p, current, false)
		if err != nil {
			return nil, err
		}
		if deleteTarget(f) != string(receipt[sha256.Size:]) {
			return nil, refuse(connect.CodeAborted, sentenceChanged)
		}
	}
	if err := deleteOverrideFiles(ctx, f, replay); err != nil {
		return nil, err
	}
	err = w.service.db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		current, exists, err := readOverride(ctx, tx, p, true)
		if err != nil || !exists || !bytes.Equal(generation, deleteGeneration(p, current)) {
			return err
		}
		return forgetOverride(ctx, tx, p)
	})
	if err != nil {
		return nil, storeError(err)
	}
	return done, nil
}
