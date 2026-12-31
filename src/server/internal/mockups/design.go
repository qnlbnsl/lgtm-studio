package mockups

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/transport"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
)

const createMessage = "Create the repository's design file with OpenPencil, commit it, and record it with record_design."
const importMessage = "Import the repository's existing design file with record_design. Register the committed .fig or .pen file, the committed pages for its flows and states, and any generated design tokens beside the website values. Preserve the original design file and report if there is no existing design to import."

func designPaths(req *linkv1.RecordDesignRequest) ([]string, error) {
	if req == nil || !validCommit(req.GetCommit()) || !validPath(req.GetFile()) ||
		len(req.SourcePaths) > 128 || len(req.Flows) > 64 || len(req.Components) > 128 || len(req.Values) > 512 {
		return nil, errInvalid
	}
	paths := []string{req.File}
	for _, path := range req.SourcePaths {
		if !validPath(path) {
			return nil, errInvalid
		}
		paths = append(paths, path)
	}
	for _, flow := range req.Flows {
		if !validPath(flow.GetPath()) {
			return nil, errInvalid
		}
		paths = append(paths, flow.Path)
	}
	for _, component := range req.Components {
		if component == nil {
			return nil, errInvalid
		}
		if name := component.GetDemoPath(); name != "" {
			if !validPath(name) {
				return nil, errInvalid
			}
			paths = append(paths, name)
		}
	}
	for _, value := range req.Values {
		if value.GetGroup() < linkv1.DesignGroup_DESIGN_GROUP_PALETTE || value.GetGroup() > linkv1.DesignGroup_DESIGN_GROUP_ICONS {
			return nil, errInvalid
		}
	}
	return paths, nil
}

func (s *Service) validateDesign(ctx context.Context, location place, req *linkv1.RecordDesignRequest) error {
	paths, err := designPaths(req)
	if err != nil {
		return err
	}
	_, err = s.resolveObjects(ctx, location, req.Commit, paths)
	return err
}

var errDrawingMissing = errors.New("The shared drawing is missing.")
var errDrawingCopy = errors.New("Make an unchanged copy of the shared drawing at the new path, commit it, then call record_design again.")

// Match the committed copy against the live file, including captures made
// since the last registration. An old undeliverable path may already be gone.
func (s *Service) checkDrawing(ctx context.Context, c caller, owner place, req *linkv1.RecordDesignRequest, paths []string) ([]byte, error) {
	info, kind := s.statDesignFile(ctx, c.place, req.File, &req.Commit)
	if info == nil && kind == linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER {
		return nil, errDesignUnread
	}
	if info.GetSize() == 0 || len(info.GetSha256()) != sha256.Size {
		return nil, errNoDesign
	}
	for _, path := range paths {
		if path == req.File {
			continue
		}
		current, kind := s.statDesignFile(ctx, owner, path, nil)
		if kind == linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND {
			if !importpaths.Deliverable(path) {
				continue
			}
			return nil, fmt.Errorf("%w Restore %q in the Import lead's checkout, then call record_design again.", errDrawingMissing, path)
		}
		if len(current.GetSha256()) != sha256.Size {
			return nil, errDesignUnread
		}
		if !bytes.Equal(current.Sha256, info.Sha256) {
			return nil, errDrawingCopy
		}
	}
	return info.Sha256, nil
}

func (s *Service) recordDesign(ctx context.Context, tx *store.Tx, work designWork, c caller, req *linkv1.RecordDesignRequest, drawing *place) (*linkv1.RecordDesignResult, error) {
	checked, err := designPaths(req)
	if err != nil {
		return nil, err
	}
	if _, err := resolveTarget(ctx, tx, c.target, true); err != nil {
		return nil, err
	}
	var revision uint64
	if err := tx.QueryRow(ctx, "SELECT coalesce(max(revision),0) FROM design_file_revisions WHERE repository_id=$1", c.repositoryID).Scan(&revision); err != nil {
		return nil, err
	}
	var paths []string
	if drawing != nil && strings.HasSuffix(req.File, ".fig") && importpaths.Deliverable(req.File) {
		rows, err := tx.Query(ctx, "SELECT DISTINCT design_path FROM ui_items WHERE repository_id=$1 AND design_path<>'' ORDER BY design_path", c.repositoryID)
		if err != nil {
			return nil, err
		}
		paths, err = pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return nil, err
		}
	}
	key := struct {
		checkout place
		revision uint64
		paths    string
	}{c.place, revision, strings.Join(paths, "\x00")}
	digest, err := outsideDesign(ctx, s, work, "register", key, func(ctx context.Context) ([]byte, error) {
		if _, err := s.resolveObjects(ctx, c.place, req.Commit, checked); err != nil {
			return nil, err
		}
		if len(paths) == 0 {
			return nil, nil
		}
		return s.checkDrawing(ctx, c, *drawing, req, paths)
	}, "")
	if err != nil || digest == nil {
		return nil, err
	}
	if len(paths) > 0 {
		if err := remapUIChecks(ctx, tx, c.repositoryID, req.File, *digest); err != nil {
			return nil, err
		}
	}
	return saveDesign(ctx, tx, c, req, *digest, false)
}

// Materialize proofs against the old path before changing it. A moved
// item must not inherit a different drawing's head at the new path.
func remapUIChecks(ctx context.Context, tx *store.Tx, repo, file string, digest []byte) error {
	_, err := tx.Exec(ctx, `UPDATE ui_items AS i SET design_path=$2,
 checked=p.checked AND (p.valid_digest IS NULL OR p.current_digest IS NOT DISTINCT FROM $3),
 valid_digest=CASE WHEN p.current_digest=$3 THEN p.current_digest END,
 prior_digest=CASE WHEN p.baseline_digest=$3 THEN p.baseline_digest END
 FROM ui_item_proofs p
 WHERE i.repository_id=$1 AND p.repository_id=i.repository_id AND i.item_key=p.item_key
 AND p.design_path<>'' AND p.design_path<>$2`, repo, file, digest)
	return err
}

// The caller has locked the repository and validated the committed paths.
func saveDesign(ctx context.Context, tx *store.Tx, c caller, req *linkv1.RecordDesignRequest, digest []byte, outdated bool) (*linkv1.RecordDesignResult, error) {
	t := c.target
	data, err := proto.Marshal(req)
	if err != nil {
		return nil, err
	}
	result := new(linkv1.RecordDesignResult)
	err = tx.QueryRow(ctx, `
INSERT INTO design_file_revisions (repository_id, revision, agent_id, machine_id, checkout_path, record,content_digest,design_path,outdated)
SELECT $1, coalesce(max(revision), 0) + 1, $2, $3, $4, $5,$6,$7,$8 FROM design_file_revisions WHERE repository_id = $1
RETURNING revision`, t.repositoryID, c.agent, c.machine, c.checkout, data, digest, req.File, outdated).Scan(&result.Revision)
	if err != nil {
		return nil, err
	}
	return result, tx.RecordOnce(store.ChangeRef{Topic: designTopic, Scope: t.key(), Key: t.key(), Change: store.Saved})
}

type designRevision struct {
	outdated bool
	kept     bool
	number   uint64
	place
	record *linkv1.RecordDesignRequest
}

func selectStoredDesign(ctx context.Context, q querier, repository string) (designRevision, error) {
	var revision designRevision
	var kept string
	var data []byte
	err := q.QueryRow(ctx, `
SELECT revision, machine_id, checkout_path, agent_id, record,outdated,
 coalesce((SELECT v.commit_id FROM verified_import_results v JOIN repository_imports i ON i.repository_id=v.repository_id
 WHERE v.repository_id=$1 AND v.applied AND i.commit_id='' AND i.setup_design=design_file_revisions.revision),'')
 FROM design_file_revisions WHERE repository_id = $1
ORDER BY revision DESC LIMIT 1`, repository).Scan(&revision.number, &revision.machine, &revision.checkout, &revision.agent, &data, &revision.outdated, &kept)
	if err == nil {
		revision.record = new(linkv1.RecordDesignRequest)
		err = proto.Unmarshal(data, revision.record)
		revision.kept = kept != "" && revision.record.Commit == kept
	}
	return revision, err
}

type designSnapshot struct {
	file     *webv1.DesignFile
	main     place
	recorded place
}

// designFile projects the saved record identically for the Design view and reviewers.
// Live working-tree status and machine paths are outside this projection.
func designFile(r *linkv1.RecordDesignRequest) *webv1.DesignFile {
	file := new(webv1.DesignFile)
	file.Exists, file.Path, file.Commit = true, r.File, r.Commit
	file.SourcePaths = r.SourcePaths
	for _, flow := range r.Flows {
		file.Flows = append(file.Flows, &webv1.DesignFlow{Screen: flow.Screen, State: flow.State, Path: flow.Path})
	}
	for _, c := range r.Components {
		file.Components = append(file.Components, &webv1.DesignComponent{
			Name: c.Name, Group: c.Group, Rows: c.Rows, Columns: c.Columns, Property: c.Property, DemoPath: c.DemoPath,
		})
	}
	for _, v := range r.Values {
		file.Values = append(file.Values, &webv1.DesignValue{
			Group: webv1.DesignGroup(v.Group), Name: v.Name, DesignValue: v.DesignValue, WebsiteValue: v.WebsiteValue,
		})
	}
	return file
}

func readDesign(ctx context.Context, q querier, t target) (designSnapshot, error) {
	var view designSnapshot
	if _, err := resolveTarget(ctx, q, t, false); err != nil {
		return view, err
	}
	view.file = &webv1.DesignFile{}
	revision, err := selectDesign(ctx, q, t.repositoryID)
	if errors.Is(err, pgx.ErrNoRows) {
		return view, nil
	}
	if err != nil {
		return view, err
	}
	view.file = designFile(revision.record)
	view.file.Outdated = revision.outdated
	view.recorded = revision.place
	if revision.kept {
		return view, nil
	}
	view.main, err = repositoryAgent(ctx, q, t.repositoryID)
	if err == nil && view.main.checkout != "" {
		return view, nil
	}
	if err != nil && !errors.Is(err, errNoAgent) {
		return view, err
	}
	err = q.QueryRow(ctx, `
SELECT f.machine_id, f.resolved_path FROM repository_folders f
WHERE f.repository_id = $1
ORDER BY (f.machine_id = $2 AND f.resolved_path = $3) DESC, f.id LIMIT 1`,
		t.repositoryID, revision.machine, revision.checkout).Scan(&view.main.machine, &view.main.checkout)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return view, err
}

func (s *Service) WatchDesignFile(ctx context.Context, req *connect.Request[webv1.WatchDesignFileRequest], stream *connect.ServerStream[webv1.WatchDesignFileResponse]) error {
	t, err := newTarget("", req.Msg.GetRepositoryId())
	if err != nil {
		return publicError(err)
	}
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	// Only one sender may touch a stream. Retire the previous inspection
	// before sending a newer file, so a late report cannot replace it.
	var retire func()
	defer func() {
		if retire != nil {
			retire()
		}
	}()
	return serveWatch(ctx, s, designTopic, t.key(), func(ctx context.Context, tx *store.ReadTx) (designSnapshot, error) {
		return readDesign(ctx, tx, t)
	}, func(ctx context.Context, message watch.Message[designSnapshot]) error {
		if retire != nil {
			retire()
			retire = nil
		}
		reply := &webv1.WatchDesignFileResponse{Position: &webv1.FeedPosition{Value: uint64(message.Position)}}
		var view designSnapshot
		switch {
		case message.Snapshot != nil:
			view = message.Snapshot.Records[0]
		case message.Saved != nil:
			view = *message.Saved
		default:
			reply.Change = &webv1.WatchDesignFileResponse_RemovedId{RemovedId: message.RemovedKey}
			return transport.Send(ctx, func() error { return stream.Send(reply) })
		}
		file := s.shownDesign(ctx, view)
		if message.Snapshot != nil {
			reply.Change = &webv1.WatchDesignFileResponse_All{All: &webv1.DesignFileList{Files: []*webv1.DesignFile{file}}}
		} else {
			reply.Change = &webv1.WatchDesignFileResponse_Saved{Saved: file}
		}
		if err := transport.Send(ctx, func() error { return stream.Send(reply) }); err != nil {
			return err
		}
		if !req.Msg.GetInspectFonts() || !file.GetExists() {
			return nil
		}
		fontCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		done := make(chan struct{})
		retire = func() { cancel(); <-done }
		go func() {
			defer close(done)
			defer cancel()
			report := proto.CloneOf(file)
			report.MissingFontFamilies = s.inspectFonts(fontCtx, editorFile{
				name: file.Path, commit: file.Commit, read: view.recorded, writer: view.main,
			})
			if fontCtx.Err() != nil {
				return
			}
			update := &webv1.WatchDesignFileResponse{Position: reply.Position, Change: &webv1.WatchDesignFileResponse_Saved{Saved: report}}
			if err := transport.Send(ctx, func() error { return stream.Send(update) }); err != nil {
				stop(err)
			}
		}()
		return nil
	})
}

// shownDesign adds what the page reads from the machine. A stylesheet that the machine cannot read
// leaves out the values, so the recorded pages stay visible and the watch stays open.
func (s *Service) shownDesign(ctx context.Context, view designSnapshot) *webv1.DesignFile {
	file := s.withFileStat(ctx, view)
	if needsDesignValues(file) {
		file.Values, _ = s.designValues(ctx, view.recorded, file)
	}
	return file
}

func (s *Service) withFileStat(ctx context.Context, view designSnapshot) *webv1.DesignFile {
	if !view.file.GetExists() || view.main.checkout == "" {
		return view.file
	}
	current, failure := s.statDesignFile(ctx, view.main, view.file.Path, nil)
	file := proto.CloneOf(view.file)
	file.ModifiedAt = current.GetModifiedAt()
	if len(current.GetSha256()) != sha256.Size && failure != linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND {
		return file
	}
	recorded, _ := s.statDesignFile(ctx, view.recorded, file.Path, &file.Commit)
	if len(recorded.GetSha256()) == sha256.Size {
		file.Uncommitted = !bytes.Equal(current.GetSha256(), recorded.GetSha256())
	}
	return file
}

func (s *Service) statDesignFile(ctx context.Context, p place, name string, commit *string) (*linkv1.FileInfo, linkv1.CallErrorKind) {
	result, err := s.call(ctx, p, machinecalls.Request{Call: &linkv1.MachineCall{
		Kind: &linkv1.MachineCall_StatFile{StatFile: &linkv1.StatFile{Path: name, Commit: commit}},
	}})
	if err != nil {
		return nil, linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER
	}
	return result.Reply.GetStatFile(), result.Reply.GetError().GetKind()
}

func (s *Service) CreateDesignFile(ctx context.Context, req *connect.Request[webv1.CreateDesignFileRequest]) (*connect.Response[webv1.CreateDesignFileResponse], error) {
	t, err := newTarget("", req.Msg.GetRepositoryId())
	if err != nil {
		return nil, publicError(err)
	}
	err = s.write(ctx, req.Header(), lgtmv1connect.MockupServiceCreateDesignFileProcedure, req.Msg, func(ctx context.Context, tx *store.Tx) error {
		if _, err := resolveTarget(ctx, tx, t, false); err != nil {
			return err
		}
		p, err := repositoryAgent(ctx, tx, t.repositoryID)
		if err != nil {
			return err
		}
		held, err := s.options.Held(ctx, tx, p.machine)
		if err != nil {
			return err
		}
		if !held {
			return errAgentOffline
		}
		if current, err := repositoryAgent(ctx, tx, t.repositoryID); err != nil || current != p {
			if err != nil {
				return err
			}
			return errChanged
		}
		message := createMessage
		if req.Msg.GetImportExisting() {
			message = importMessage
		}
		_, err = s.options.Agents.DeliverMessage(ctx, tx, p.machine, p.agent,
			agents.MessageOrigin{Kind: webv1.MessageOrigin_MESSAGE_ORIGIN_LGTM_STUDIO}, message)
		if agents.CannotReceive(err) {
			return errNoAgent
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&webv1.CreateDesignFileResponse{}), nil
}
