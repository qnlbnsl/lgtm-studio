package testruns

import (
	"context"
	"errors"
	"slices"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/foldertarget"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

var errMainCheckoutOffline = store.NewDomainError("The repository's main checkout must be online to run all tests.")

// StartTestRun packs the base branch or retries a pending project's full run.
func (p *Part) StartTestRun(ctx context.Context, req *connect.Request[lgtmv1.StartTestRunRequest]) (*connect.Response[lgtmv1.StartTestRunResponse], error) {
	key, err := requestKey(req.Header())
	if err != nil {
		return nil, err
	}
	repositoryID := req.Msg.GetRepositoryId()
	if !lowerUUID.MatchString(repositoryID) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidID)
	}
	suites := req.Msg.GetSuites()
	if len(suites) > suiteLimit {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidSuite)
	}
	for _, suite := range suites {
		if !link.TestSuiteKey.MatchString(suite) {
			return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidSuite)
		}
	}
	suites = dedupe(suites)
	fields := append([]string{repositoryID}, suites...)
	projectID := req.Msg.GetProjectId()
	if req.Msg.ProjectId != nil {
		if !lowerUUID.MatchString(projectID) || len(suites) != 0 {
			return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidID)
		}
		fields = append(fields, "merge", projectID)
	}
	result, err := p.store.WriteOnce(ctx, receipt(key, lgtmv1connect.TestServiceStartTestRunProcedure, fields...),
		func(ctx context.Context, tx *store.Tx) ([]byte, error) {
			run, err := p.queueOwnerRun(ctx, tx, repositoryID, suites, projectID, false)
			if err != nil {
				return nil, err
			}
			return proto.Marshal(&lgtmv1.StartTestRunResponse{Run: run})
		})
	if errors.Is(err, errMainCheckoutOffline) || errors.Is(err, errNoFullRunDue) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	if err != nil {
		return nil, publicError(err)
	}
	response := &lgtmv1.StartTestRunResponse{}
	if err := proto.Unmarshal(result, response); err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(response), nil
}

func (p *Part) queueOwnerRun(ctx context.Context, tx *store.Tx, repositoryID string, suites []string, projectID string, automatic bool) (*lgtmv1.TestRun, error) {
	if err := checkRepository(ctx, tx, repositoryID); err != nil {
		return nil, err
	}
	var machineID, folderID string
	var roots []string
	pack := &linkv1.PackTestSource{}
	err := tx.QueryRow(ctx, `
SELECT f.id, f.machine_id, f.resolved_path, f.first_commit, f.root_commits, r.main_branch
FROM projects p JOIN repository_folders f ON f.id = p.folder_id AND f.machine_id = p.machine_id
JOIN repositories r ON r.id = p.repository_id
WHERE p.repository_id = $1 AND p.kind = 'repository' AND NOT p.archived`, repositoryID).
		Scan(&folderID, &machineID, &pack.ResolvedPath, &pack.FirstCommit, &roots, &pack.Branch)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errMainCheckoutOffline
	}
	if err != nil {
		return nil, err
	}
	// The source comes only from the attached folder (issues 1718 and 2033).
	pack.FolderTarget = foldertarget.Attached(folderID, roots)
	machine, err := p.registry.Lock(ctx, tx, machineID)
	if errors.Is(err, machines.ErrNoMachine) || (err == nil && machine.Approval != machines.ApprovalApproved) {
		return nil, errMainCheckoutOffline
	}
	if err != nil {
		return nil, err
	}
	presence, err := p.commands.Presence(ctx, tx, []string{machineID})
	if err != nil {
		return nil, err
	}
	if seen := presence[machineID]; !seen.Held || !seen.FactsReceived {
		return nil, errMainCheckoutOffline
	}
	approved, found, err := readApproved(ctx, tx, repositoryID)
	if err != nil {
		return nil, err
	}
	if !found {
		approved.SHA256 = make([]byte, 32)
	}
	// Check again under the checkout machine lock. Several servers can see
	// the same due run, or the owner may have just queued it manually.
	if automatic || projectID != "" {
		branch, err := dueBranch(ctx, tx, repositoryID, projectID, pack.Branch, approved, automatic)
		if err != nil {
			return nil, err
		}
		if projectID != "" {
			pack.MergeTarget = pack.Branch
		}
		pack.Branch = branch
	}
	pack.RunId, err = store.NewID()
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO test_runs (id, repository_id, class, scope, tree_id, with_changes, source_bytes,
    source_sha256, definition, definition_sha256, definition_differs, state, packing_machine_id, requested_suites,
    full_branch, project_id)
VALUES ($1, $2, 'full', 2, '', false, 0, $9, $3, $4, false, 'queued', $5, $6, $7, nullif($8, ''))`,
		pack.RunId, repositoryID, approved.Text, approved.SHA256, machineID, nonNil(suites), pack.Branch, projectID, []byte{}); err != nil {
		return nil, err
	}
	if _, err := p.commands.EnqueueCommand(ctx, tx, machineID, &linkv1.Command{
		Action: &linkv1.Command_PackTestSource{PackTestSource: pack},
	}, commandLifetime); err != nil {
		return nil, err
	}
	if err := recordRun(tx, repositoryID, pack.RunId); err != nil {
		return nil, err
	}
	runs, err := readRuns(ctx, tx, runFilter{runID: pack.RunId, limit: 1})
	if err != nil {
		return nil, err
	}
	return runs[0], nil
}

// ownsPackingRun is the source-upload authorization for a run that is still packing.
func ownsPackingRun(ctx context.Context, q machines.Querier, machineID, runID string) (bool, error) {
	var allowed bool
	err := q.QueryRow(ctx, `SELECT EXISTS (
SELECT FROM test_runs WHERE id = $1 AND packing_machine_id = $2 AND finished_at IS NULL)`,
		runID, machineID).Scan(&allowed)
	return allowed, err
}

// testSourcePacked attaches a verified packed tree to a pending owner run and queues its legs.
func (p *Part) testSourcePacked(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
	packed := event.GetTestSourcePacked()
	runID := packed.GetRunId()
	var repositoryID, heldTree, expectedCommit string
	var heldBytes int64
	var heldDigest []byte
	var requested []string
	var approved approvedDefinition
	err := tx.QueryRow(ctx, `
SELECT repository_id, requested_suites, tree_id, source_bytes, source_sha256, definition, definition_sha256,
 CASE WHEN comparison_suite <> '' THEN commit ELSE '' END FROM test_runs
WHERE id = $1 AND packing_machine_id = $2 AND finished_at IS NULL FOR UPDATE`, runID, machineID).
		Scan(&repositoryID, &requested, &heldTree, &heldBytes, &heldDigest, &approved.Text, &approved.SHA256, &expectedCommit)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	source := packed.GetSource()
	if failure, ok := packFailures[packed.GetFault()]; ok {
		// The run keeps why its source was not packed: its folder is gone, is not a Git repository or
		// holds another repository (issue 2033).
		if _, err := tx.Exec(ctx, "UPDATE test_runs SET failure = $2 WHERE id = $1", runID, failure); err != nil {
			return err
		}
	}
	if !link.ValidTestSource(source) || source.GetCommit() == "" || source.GetWithChanges() || (expectedCommit != "" && source.GetCommit() != expectedCommit) {
		return p.failPackingRun(ctx, tx, repositoryID, runID)
	}
	// The held source is the one that the server stores for the tree, by rule 19. When the server
	// already held the tree, its bytes differ from this packing's, because git archive stamps the
	// time of the packing, and the run keeps the stored byte count and digest for the runners.
	if source.GetTreeId() != heldTree || heldBytes == 0 || len(heldDigest) == 0 {
		return nil
	}
	effective := approved
	approvedDigest := approved.SHA256
	found := approved.Text != ""
	if !found && source.Definition == nil {
		approvedDigest = nil
		effective, found, err = rememberSourcePreset(ctx, tx, repositoryID, source.GetMarkers())
		if err != nil {
			return err
		}
	}
	var differs bool
	if source.Definition != nil && expectedCommit == "" {
		differs, err = proposeDefinition(ctx, tx, repositoryID, runID, source.GetDefinition(), approvedDigest)
		if err != nil {
			return err
		}
	}
	if !found || differs {
		return p.failPackingRun(ctx, tx, repositoryID, runID)
	}
	definition, err := ParseDefinition(effective.Text)
	if err != nil {
		return p.failPackingRun(ctx, tx, repositoryID, runID)
	}
	suites := definition.Suites
	if len(requested) > 0 {
		suites = slices.DeleteFunc(suites, func(suite Suite) bool { return !slices.Contains(requested, suite.Key) })
		if len(suites) != len(requested) {
			return p.failPackingRun(ctx, tx, repositoryID, runID)
		}
	}
	if _, err := tx.Exec(ctx, `
UPDATE test_runs SET packing_machine_id = NULL, commit = $2, definition_differs = $3, definition = $4, definition_sha256 = $5, used_preset = $6, base_commit = CASE WHEN project_id IS NOT NULL THEN $7 ELSE '' END
WHERE id = $1`, runID, source.GetCommit(), differs, effective.Text, effective.SHA256, approved.Text == "", source.GetBaseCommit()); err != nil {
		return err
	}
	if _, err := p.makeLegs(ctx, tx, runID, repositoryID, suites, nil); err != nil {
		return err
	}
	p.kick()
	return p.finishRunIfDone(ctx, tx, runID)
}

func (p *Part) failPackingRun(ctx context.Context, tx *store.Tx, repositoryID, runID string) error {
	var bell bool
	err := tx.QueryRow(ctx, `
UPDATE test_runs SET state = 'errored', bell = comparison_suite='', packing_machine_id = NULL,
    started_at = coalesce(started_at, created_at), finished_at = clock_timestamp()
WHERE id = $1 AND packing_machine_id IS NOT NULL AND finished_at IS NULL RETURNING bell`, runID).Scan(&bell)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if bell {
		if err := tx.RecordOnce(store.ChangeRef{Topic: bellTopic, Key: runID, Change: store.Saved}); err != nil {
			return err
		}
	} else if err := p.compareCompletedRun(ctx, tx, runID, repositoryID, legErrored); err != nil {
		return err
	}
	return recordRun(tx, repositoryID, runID)
}

// holdPackingSource pins the stored source of the header's tree to the open run until its packing
// report arrives. The tree names the source (rule 19): a source that the server held before this
// packing has other bytes, and the run takes the stored byte count and digest. The source calls
// check that the caller owns the packing run before reaching this write.
func holdPackingSource(ctx context.Context, tx *store.Tx, header *linkv1.TestSourceHeader) error {
	tag, err := tx.Exec(ctx, `
UPDATE test_runs r SET tree_id = s.tree_id, source_bytes = s.size_bytes, source_sha256 = s.sha256
FROM test_sources s
WHERE r.id = $1 AND r.packing_machine_id IS NOT NULL AND r.finished_at IS NULL
  AND (r.tree_id = '' OR r.tree_id = s.tree_id)
  AND s.tree_id = $2`,
		header.GetRunId(), header.GetTreeId())
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errSourceMismatch
	}
	return nil
}
