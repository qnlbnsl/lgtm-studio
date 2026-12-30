package checkouts

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	// SetupRetry is the pause before Studio looks again at a folder that has to wait.
	SetupRetry = 10 * time.Second
	// setupTime ends the application of one setup, which can outlive the read of a page.
	setupTime = 2 * time.Minute
)

// setupWaits reports whether a repository can take a setup only later: an import owns it, a reviewed
// commit waits for the owner, or its agent works.
func setupWaits(out *web.RepositorySetupResponse) bool {
	return out.State != "" && out.State != "ready" || out.ActiveImportProjectId != "" || out.ResumableImportProjectId != "" || agentBusy(out)
}

// An owner-ended import can still show its verified assets when delivery
// is the only work left. Its session must remain available for a retry.
func onlyDelivery(status int32, data []byte) bool {
	var session link.ImportSession
	return web.ImportStatus(status) == web.ImportStatus_IMPORT_STATUS_PARTIAL &&
		proto.Unmarshal(data, &session) == nil && session.Archived &&
		proto.Equal(session.Remaining, &link.ImportRemainder{Delivery: true})
}

func agentBusy(out *web.RepositorySetupResponse) bool {
	return out.AgentState == "starting" || out.AgentState == "working" || out.AgentState == "waiting"
}

// newSetup reports whether a scan found a valid committed setup other than the applied one. A runner
// that does not name the object of the file leaves the choice to the owner.
func newSetup(inv *web.RepositoryInventory, applied string) bool {
	return inv.SetupObject != "" && inv.SetupObject != applied && inv.Summary != "" && importscope.SetupProblem(inv) == ""
}

func changedAssets(inv *web.RepositoryInventory, applied, stale string) bool {
	return applied != "" && inv.SetupObject == applied && inv.StaleAssets != stale && inv.Summary != "" && importscope.SetupProblem(inv) == ""
}

// foundSetup is a committed setup that Studio did not apply yet and can apply by itself.
type foundSetup struct {
	repo       string
	assetsOnly bool
	// waits is true while an import, a reviewed commit or the agent holds the repository.
	waits bool
	// adopt is true when an earlier version applied the setup and did not record its object.
	adopt bool
	// base is the commit of the applied setup. Only a checkout that contains it is newer, so neither an
	// older branch nor a second folder replaces the setup.
	base string
	// saw is what the scan decided on. The write applies the setup only while it still holds.
	saw setupRecords
}

func (f *foundSetup) newerThan() string {
	if f == nil {
		return ""
	}
	return f.base
}

// setup answers a request, and applies the setup that a scan found. The second result is true while
// a found setup waits for the repository agent.
func (s *fileService) setup(ctx context.Context, req *connect.Request[web.RepositorySetupRequest]) (*connect.Response[web.RepositorySetupResponse], bool, error) {
	first, found, err := s.repositorySetup(ctx, req, nil)
	// A resumable import still blocks ordinary setup changes. Check the
	// verified result separately, including when the folder setup must wait.
	if err == nil && (found == nil || found.waits) && req.Msg.Action == "" && req.Msg.Checkout.GetFolderId() != "" && s.importAssets != nil &&
		first.Msg.State == "ready" && !first.Msg.SavedSetupDiffers && importscope.SetupProblem(first.Msg.Inventory) == "" {
		if agentBusy(first.Msg) {
			return first, true, nil
		}
		work, cancel := context.WithTimeout(context.WithoutCancel(ctx), setupTime)
		defer cancel()
		waits, failure := s.applyImportResult(work, req.Msg.Checkout, first.Msg)
		if failure != nil && connect.CodeOf(failure) != connect.CodeAborted {
			first.Msg.SetupProblem = publicSentence(failure)
		}
		return first, waits, nil
	}
	if err != nil || found == nil || found.waits {
		return first, found != nil && agentBusy(first.Msg), err
	}
	// The owner can leave the page, and the setup is still applied.
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), setupTime)
	defer cancel()
	inv := first.Msg.Inventory
	var applied *connect.Response[web.RepositorySetupResponse]
	var failure error
	if found.adopt {
		failure = s.adoptSetup(work, found, first.Msg)
	} else {
		applied, _, failure = s.repositorySetup(work, connect.NewRequest(&web.RepositorySetupRequest{
			Checkout: req.Msg.Checkout, Action: "restore", Head: inv.Head, ExpectedBranch: &inv.Branch,
		}), found)
	}
	again, found, err := s.repositorySetup(ctx, req, nil)
	if err != nil {
		return nil, false, err
	}
	switch {
	case applied != nil:
		again.Msg.ProposedDefinitions, again.Msg.DefinitionProblems = applied.Msg.ProposedDefinitions, applied.Msg.DefinitionProblems
	case failure == nil || found == nil || found.waits:
		// Another read was first and its result is in the answer, or the setup has to wait.
	case connect.CodeOf(failure) == connect.CodeAborted:
		// The checkout is not newer than the applied setup, or the repository has something newer.
		again.Msg.SavedSetupDiffers = !found.assetsOnly
	default:
		again.Msg.SetupProblem = publicSentence(failure)
	}
	return again, found != nil && agentBusy(again.Msg), nil
}

// applyImportResult publishes only the reviewed assets. The current folder
// still owns its branch, setup, test settings and trigger approvals. In
// particular a later squash need not descend from this local commit.
func (s *fileService) applyImportResult(ctx context.Context, ref *web.CheckoutRef, out *web.RepositorySetupResponse) (bool, error) {
	var f foundSetup
	var project, commit, source, path string
	var status int32
	err := s.store.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
		err := q.QueryRow(ctx, `SELECT v.repository_id,v.project_id,v.commit_id,o.verified_source,b.resolved_path,p.import_status
 FROM verified_import_results v JOIN projects p ON p.id=v.project_id AND p.repository_id=v.repository_id
 JOIN import_options o ON o.project_id=p.id
 JOIN repository_imports i ON i.repository_id=p.repository_id AND i.folder_id=p.folder_id
 JOIN repository_folders b ON b.id=p.folder_id AND b.machine_id=p.machine_id AND b.repository_id=p.repository_id
 WHERE b.id=$1 AND b.machine_id=$2 AND i.state='ready' AND i.commit_id='' AND NOT v.applied
 AND NOT p.deleted AND NOT p.archived AND p.import_status IN ($3,$4) AND p.import_request_id IS NOT NULL`,
			ref.GetFolderId(), out.MachineId, int32(web.ImportStatus_IMPORT_STATUS_COMPLETE), int32(web.ImportStatus_IMPORT_STATUS_PARTIAL)).Scan(&f.repo, &project, &commit, &source, &path, &status)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err == nil {
			f.saw, err = readSetupRecords(ctx, q, f.repo, source)
		}
		return err
	})
	// A partial result is eligible only for that same unfinished import.
	// A completed result must wait for any later import.
	var allowed string
	if web.ImportStatus(status) == web.ImportStatus_IMPORT_STATUS_PARTIAL {
		allowed = project
	}
	if err != nil || commit == "" || f.saw.deliveryOnly != allowed {
		return false, err
	}
	if f.saw.works {
		return true, nil
	}
	c := checkout{machineID: out.MachineId, path: path}
	result, err := s.run(ctx, call{checkout: c}, func(call *link.MachineCall) {
		call.Kind = &link.MachineCall_RepositoryScan{RepositoryScan: &link.RepositoryScan{SetupCommit: commit}}
	})
	// Retire only this pending result on a permanent refusal. A later
	// verification or a successful merge can still deliver its own setup.
	retire := func() error {
		return s.writeSetup(ctx, func(ctx context.Context, tx *store.Tx) error {
			if err := f.hold(ctx, tx, c.machineID, source); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `DELETE FROM verified_import_results WHERE repository_id=$1 AND commit_id=$2 AND project_id=$3 AND NOT applied`, f.repo, commit, project)
			return err
		})
	}
	afterRefusal := func(err error) error {
		switch connect.CodeOf(err) {
		case connect.CodeNotFound, connect.CodeFailedPrecondition, connect.CodeInvalidArgument, connect.CodePermissionDenied:
			return retire()
		}
		return err
	}
	if err != nil {
		if connect.CodeOf(err) == connect.CodeAborted {
			return false, retire()
		}
		return false, afterRefusal(err)
	}
	inv := result.Reply.GetRepositoryScan()
	if inv == nil || inv.SetupRead == web.RepositorySetupRead_REPOSITORY_SETUP_READ_UNREADABLE {
		// The commit may still be present. Retry the setup read later.
		return true, nil
	}
	if inv.Head != commit || inv.Source != source || !newSetup(inv, f.saw.object) || f.saw.loses(inv) {
		return false, retire()
	}
	err = s.writeSetup(ctx, func(ctx context.Context, tx *store.Tx) error {
		if err := f.hold(ctx, tx, c.machineID, source); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE verified_import_results SET applied=true WHERE repository_id=$1 AND commit_id=$2 AND project_id=$7 AND NOT applied
 AND EXISTS(SELECT 1 FROM projects p JOIN repository_folders b ON b.id=p.folder_id AND b.repository_id=p.repository_id
 WHERE p.id=verified_import_results.project_id AND p.import_status=$3 AND NOT p.deleted AND NOT p.archived
 AND b.id=$4 AND b.machine_id=$5 AND b.resolved_path=$6)`, f.repo, commit, status, ref.GetFolderId(), c.machineID, c.path, project)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return setupChanged()
		}
		return s.refreshAssets(ctx, tx, f.repo, c, inv, inv.AssetIndex, f.saw.stale)
	})
	// The transaction has rolled back any partially imported assets.
	return false, afterRefusal(err)
}

// Only the asset revisions and their freshness belong to this read. The
// folder's delivery commit stays the base for the next setup, even on a branch.
func (s *fileService) refreshAssets(ctx context.Context, tx *store.Tx, repo string, c checkout, inv *web.RepositoryInventory, index []byte, stale string) error {
	if s.importAssets != nil {
		if err := s.importAssets(ctx, tx, repo, c.machineID, c.path, inv.Head, inv.Design, inv.Screens, index); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `UPDATE repository_imports SET setup_stale_assets=$3,
 setup_design=coalesce((SELECT max(revision) FROM design_file_revisions WHERE repository_id=$1),0),
 setup_mockups=coalesce((SELECT max(revision) FROM mockup_revisions WHERE scope=$2),0)
 WHERE repository_id=$1`, repo, "repository:"+repo, stale)
	if err != nil {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: "repositories", Key: repo, Change: store.Saved})
}

// setupRecords is everything that decides whether Studio can apply a setup by itself.
type setupRecords struct {
	folder, state, commit                          string
	object, stale, appliedCommit                   string
	design, mockups, appliedDesign, appliedMockups int64
	guide, appliedGuide                            string
	hasGuide, kept                                 bool
	// delivered is true when the newest drawing is the one of the import that delivered the setup.
	delivered bool
	// At most one unfinished import can hold the repository.
	deliveryOnly string
	works        bool
}

// readSetupRecords reads the records with one statement. The source is the one that the found setup names.
func readSetupRecords(ctx context.Context, q machines.Querier, repo, source string) (r setupRecords, err error) {
	var pending string
	var status int32
	var data []byte
	err = q.QueryRow(ctx, `SELECT coalesce(i.folder_id,''),coalesce(i.state,''),coalesce(i.commit_id,''),coalesce(i.setup_object,''),coalesce(i.setup_stale_assets,''),coalesce(i.setup_commit,''),
 n.design,n.mockups,coalesce(i.setup_design,0),coalesce(i.setup_mockups,0),coalesce(u.body,''),coalesce(i.setup_guide,''),u.body IS NOT NULL,
 EXISTS(SELECT 1 FROM verified_import_results v WHERE v.repository_id=$1 AND v.applied AND i.commit_id=''),
 EXISTS(SELECT 1 FROM import_design_checkouts c JOIN projects p ON p.id=c.project_id JOIN import_options o ON o.project_id=p.id
  WHERE p.repository_id=$1 AND c.revision=n.design AND o.verified_source<>'' AND o.verified_source=$3),
 EXISTS(SELECT 1 FROM projects p LEFT JOIN agents a ON a.id=p.lead_agent_id
  WHERE p.repository_id=$1 AND NOT p.archived AND NOT p.deleted AND (p.kind='repository' AND a.state IN ('starting','working','waiting')
  OR p.import_request_id IS NOT NULL AND a.state='starting')),
 coalesce(pending.id,''),coalesce(pending.import_status,0),pending.import_session
 FROM (SELECT coalesce((SELECT max(revision) FROM design_file_revisions WHERE repository_id=$1),0) AS design,
  coalesce((SELECT max(revision) FROM mockup_revisions WHERE scope=$2),0) AS mockups) n
 LEFT JOIN repository_imports i ON i.repository_id=$1 LEFT JOIN chat_read_ups u ON u.repository_id=$1
 LEFT JOIN projects pending ON pending.repository_id=$1 AND pending.import_request_id IS NOT NULL
 AND NOT pending.archived AND NOT pending.deleted AND pending.import_status<>$4`,
		repo, "repository:"+repo, source, int32(web.ImportStatus_IMPORT_STATUS_COMPLETE)).Scan(&r.folder, &r.state, &r.commit, &r.object, &r.stale, &r.appliedCommit,
		&r.design, &r.mockups, &r.appliedDesign, &r.appliedMockups, &r.guide, &r.appliedGuide, &r.hasGuide, &r.kept, &r.delivered, &r.works, &pending, &status, &data)
	if onlyDelivery(status, data) {
		r.deliveryOnly = pending
	} else if pending != "" {
		r.works = true
	}
	return r, err
}

// loses reports whether the repository has a guide, a drawing or mockups that neither the last applied
// setup left nor the found setup holds.
func (r setupRecords) loses(inv *web.RepositoryInventory) bool {
	return r.design != 0 && r.design != r.appliedDesign && !r.delivered || r.mockups != 0 && r.mockups != r.appliedMockups ||
		r.hasGuide && guideMark(r.guide) != r.appliedGuide && r.guide != setupMemory(inv.Summary, inv.RepositoryGuide)
}

func guideMark(guide string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(guide))) }

// lockSetup is the first step of each write that changes the setup of a repository or starts its import.
// The order is the machines by identifier, the repository, its setup, and its guide. The creation of an
// agent (startProjectFrom and lockRepositoryAgent) and the resume of an import (ResumeImportLead) also
// lock the machine before the repository and its records, so these writes wait and never deadlock.
func lockSetup(ctx context.Context, tx *store.Tx, repo, machine string) error {
	if _, err := tx.Exec(ctx, `SELECT id FROM machines WHERE id=$2 OR id IN (SELECT a.machine_id FROM projects p JOIN agents a ON a.id=p.lead_agent_id
 WHERE p.repository_id=$1 AND NOT p.archived AND NOT p.deleted AND (p.kind='repository' OR p.import_request_id IS NOT NULL)) ORDER BY id FOR NO KEY UPDATE`, repo, machine); err != nil {
		return err
	}
	// The drawing and the mockups of the repository are written under this lock.
	_, err := tx.Exec(ctx, "SELECT id FROM repositories WHERE id=$1 FOR NO KEY UPDATE", repo)
	return err
}

// hold takes every lock of an automatic application and refuses it when anything differs from what the
// scan decided on.
func (f *foundSetup) hold(ctx context.Context, tx *store.Tx, machine, source string) error {
	if err := lockSetup(ctx, tx, f.repo, machine); err != nil {
		return err
	}
	for _, sql := range []string{
		"SELECT state FROM repository_imports WHERE repository_id=$1 FOR NO KEY UPDATE",
		"SELECT body FROM chat_read_ups WHERE repository_id=$1 FOR NO KEY UPDATE",
	} {
		if _, err := tx.Exec(ctx, sql, f.repo); err != nil {
			return err
		}
	}
	now, err := readSetupRecords(ctx, tx, f.repo, source)
	if err == nil && now != f.saw {
		return setupChanged()
	}
	return err
}

// adoptSetup records the setup that an earlier version applied at the same commit. It approves the
// mockups of that setup and records nothing new. A commit that only a delivery recorded has no drawing
// and no mockups, and is left to the owner.
func (s *fileService) adoptSetup(ctx context.Context, found *foundSetup, out *web.RepositorySetupResponse) error {
	repo, inv := found.repo, out.Inventory
	return s.writeSetup(ctx, func(ctx context.Context, tx *store.Tx) error {
		if err := found.hold(ctx, tx, out.MachineId, inv.Source); err != nil {
			return err
		}
		var design, mockups int64
		if s.adoptAssets != nil {
			var err error
			if design, mockups, err = s.adoptAssets(ctx, tx, repo, inv.Head); err != nil {
				return err
			}
		}
		if design == 0 && mockups == 0 && (inv.Design != "" || len(inv.Screens) > 0) {
			return setupChanged()
		}
		// Only the guide of the setup counts as applied, so a guide that the owner wrote stays newer.
		if _, err := tx.Exec(ctx, "UPDATE repository_imports SET setup_object=$5,setup_stale_assets=$6,setup_commit=commit_id,setup_design=$2,setup_mockups=$3,setup_guide=$4 WHERE repository_id=$1",
			repo, design, mockups, guideMark(setupMemory(inv.Summary, inv.RepositoryGuide)), inv.SetupObject, inv.StaleAssets); err != nil {
			return err
		}
		return tx.RecordOnce(store.ChangeRef{Topic: "repositories", Key: repo, Change: store.Saved})
	})
}

func publicSentence(err error) string {
	var public *connect.Error
	if errors.As(err, &public) {
		return public.Message()
	}
	return sentenceMachineFailed
}

// committedSetup names the setup file of a commit that Studio just made. Without an answer, the next
// read applies the file like any other.
func (s *fileService) committedSetup(ctx context.Context, c checkout, commit string) string {
	reply, err := s.run(ctx, call{checkout: c}, func(call *link.MachineCall) {
		call.Kind = &link.MachineCall_RepositoryScan{RepositoryScan: &link.RepositoryScan{SetupOnly: true}}
	})
	if inv := reply.Reply.GetRepositoryScan(); err == nil && inv.GetHead() == commit {
		return inv.SetupObject
	}
	return ""
}

// setupFolder is a checkout to read while no page is open.
type setupFolder struct{ id, machine string }

// RunSetups reads the folders whose committed setup can have changed without a page: those of a new
// or changed repository, and those that an import or a merge delivered to. The read itself applies
// the setup. A folder waits for its machine and for its agent.
func (s *Service) RunSetups(ctx context.Context, follower *store.Follower, report func(error), retry time.Duration) {
	found := make(chan []setupFolder)
	followed := make(chan struct{})
	go func() {
		defer close(followed)
		for ctx.Err() == nil {
			if err := s.followSetups(ctx, follower, found); err != nil && ctx.Err() == nil {
				report(err)
			}
			select {
			case <-ctx.Done():
			case <-time.After(retry):
			}
		}
	}()
	defer func() { <-followed }()
	waiting := map[setupFolder]bool{}
	tick := time.NewTicker(retry)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case folders := <-found:
			for _, folder := range folders {
				waiting[folder] = s.setupMustWait(ctx, folder)
			}
		case <-tick.C:
			for folder := range waiting {
				waiting[folder] = s.setupMustWait(ctx, folder)
			}
		}
		for folder, wait := range waiting {
			if !wait {
				delete(waiting, folder)
			}
		}
	}
}

// followSetups sends every folder at first, and then the folders of each change, until the feed ends.
func (s *Service) followSetups(ctx context.Context, follower *store.Follower, found chan<- []setupFolder) error {
	sub, err := follower.Subscribe(ctx)
	if err != nil {
		return err
	}
	defer sub.Close()
	head, err := s.store.Snapshot(sub.Context(), func(context.Context, *store.ReadTx) error { return nil })
	if err == nil {
		err = sub.Start(head)
	}
	if err != nil {
		return err
	}
	send := func(row store.FeedRow) error {
		folders, err := s.setupFolders(sub.Context(), row)
		if err != nil || len(folders) == 0 {
			return err
		}
		select {
		case found <- folders:
		case <-sub.Context().Done():
		}
		return nil
	}
	if err := send(store.FeedRow{ChangeRef: store.ChangeRef{Topic: "repositories", Key: "refresh"}}); err != nil {
		return err
	}
	for {
		row, err := sub.Next()
		if err != nil {
			return err
		}
		if row.Change == store.Saved && (row.Topic == "repositories" || row.Topic == "projects") {
			if err := send(row); err != nil {
				return err
			}
		}
		if err := sub.Ack(row.Position); err != nil {
			return err
		}
	}
}

// setupFolders names the folders that a change can have given a setup. The folder of the applied setup
// comes first. Only a verified result waiting solely for delivery may be
// shown while the import can still resume.
func (s *Service) setupFolders(ctx context.Context, row store.FeedRow) ([]setupFolder, error) {
	var folders []setupFolder
	err := s.store.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
		rows, err := q.Query(ctx, `SELECT f.id,f.machine_id,coalesce(pending.import_status,0),pending.import_session FROM repository_folders f
 JOIN repositories r ON r.id=f.repository_id AND NOT r.scratch AND NOT r.removed
 LEFT JOIN repository_imports i ON i.repository_id=r.id
 LEFT JOIN projects pending ON pending.repository_id=r.id AND pending.import_request_id IS NOT NULL
  AND NOT pending.archived AND NOT pending.deleted AND pending.import_status<>$3
 WHERE (pending.id IS NULL OR pending.folder_id=f.id AND EXISTS(SELECT 1 FROM verified_import_results v
  WHERE v.project_id=pending.id AND v.repository_id=r.id AND NOT v.applied))
 AND ($2='refresh' OR $1='repositories' AND r.id=$2 OR $1='projects' AND EXISTS(SELECT 1 FROM projects p
  WHERE p.id=$2 AND p.repository_id=r.id AND (p.import_request_id IS NOT NULL
  OR EXISTS(SELECT 1 FROM project_merges m WHERE m.project_id=p.id AND m.state='merged'))))
 ORDER BY CASE WHEN f.id=i.folder_id THEN 0 ELSE 1 END,f.id`, row.Topic, row.Key, int32(web.ImportStatus_IMPORT_STATUS_COMPLETE))
		if err != nil {
			return err
		}
		defer rows.Close()
		folders = nil
		for rows.Next() {
			var f setupFolder
			var status int32
			var data []byte
			if err := rows.Scan(&f.id, &f.machine, &status, &data); err != nil {
				return err
			}
			if status == 0 || onlyDelivery(status, data) {
				folders = append(folders, f)
			}
		}
		return rows.Err()
	})
	return folders, err
}

// setupMustWait reads a folder as its page does, and reports whether the folder has to be read again.
// A setup that Studio could not apply is tried again by the next page, which also shows the reason.
func (s *Service) setupMustWait(ctx context.Context, folder setupFolder) bool {
	if !s.machines.Online(folder.machine) {
		return true
	}
	ctx, cancel := context.WithTimeout(ctx, setupTime)
	defer cancel()
	_, waits, err := (&fileService{Service: s}).setup(ctx, connect.NewRequest(&web.RepositorySetupRequest{
		Checkout: &web.CheckoutRef{Place: &web.CheckoutRef_FolderId{FolderId: folder.id}}, SetupOnly: true,
	}))
	if err != nil {
		return connect.CodeOf(err) == connect.CodeUnavailable
	}
	return waits
}
