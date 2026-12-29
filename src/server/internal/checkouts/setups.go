package checkouts

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"connectrpc.com/connect"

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

func agentBusy(out *web.RepositorySetupResponse) bool {
	return out.AgentState == "starting" || out.AgentState == "working" || out.AgentState == "waiting"
}

// newSetup reports whether a scan found a valid committed setup other than the applied one. A runner
// that does not name the object of the file leaves the choice to the owner.
func newSetup(inv *web.RepositoryInventory, applied string) bool {
	return inv.SetupObject != "" && inv.SetupObject != applied && inv.Summary != "" && importscope.SetupProblem(inv) == ""
}

// foundSetup is a committed setup that Studio did not apply yet and can apply by itself.
type foundSetup struct {
	repo string
	// waits is true while an import, a reviewed commit or the agent holds the repository.
	waits bool
	// adopt is true when an earlier version applied the setup and did not record its object.
	adopt bool
	// base is the commit of the applied setup. Only a checkout that contains it is newer, so neither an
	// older branch nor a second folder replaces the setup.
	base string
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
		failure = s.adoptSetup(work, found.repo, req.Msg.Checkout.GetFolderId(), first.Msg)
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
		again.Msg.SavedSetupDiffers = true
	default:
		again.Msg.SetupProblem = publicSentence(failure)
	}
	return again, found != nil && agentBusy(again.Msg), nil
}

// setupLoses reports whether the repository has a guide, a drawing or mockups that neither the last
// applied setup left nor the found setup holds. An import records its drawing before it delivers the
// setup, so the source of the setup tells that drawing from a newer one.
func setupLoses(ctx context.Context, q machines.Querier, repo string, inv *web.RepositoryInventory) (bool, error) {
	var design, mockups, keptDesign, keptMockups int64
	var guide *string
	var keptGuide string
	var delivered bool
	err := q.QueryRow(ctx, `SELECT n.design,n.mockups,u.body,coalesce(i.setup_design,0),coalesce(i.setup_mockups,0),coalesce(i.setup_guide,''),
 EXISTS(SELECT 1 FROM import_design_checkouts c JOIN projects p ON p.id=c.project_id JOIN import_options o ON o.project_id=p.id
  WHERE p.repository_id=$1 AND c.revision=n.design AND o.verified_source<>'' AND o.verified_source=$3)
 FROM (SELECT coalesce((SELECT max(revision) FROM design_file_revisions WHERE repository_id=$1),0) AS design,
  coalesce((SELECT max(revision) FROM mockup_revisions WHERE scope=$2),0) AS mockups) n
 LEFT JOIN repository_imports i ON i.repository_id=$1 LEFT JOIN chat_read_ups u ON u.repository_id=$1`,
		repo, "repository:"+repo, inv.Source).Scan(&design, &mockups, &guide, &keptDesign, &keptMockups, &keptGuide, &delivered)
	return design != 0 && design != keptDesign && !delivered || mockups != 0 && mockups != keptMockups ||
		guide != nil && guideMark(*guide) != keptGuide && *guide != setupMemory(inv.Summary, inv.RepositoryGuide), err
}

func guideMark(guide string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(guide))) }

// holdRepository refuses an automatic change of the setup while an agent or an import of the repository
// works. It takes the machine locks of an agent start and of a resumed import, so neither begins before
// the write ends. The row of the setup is locked first, as at the start of an import.
func holdRepository(ctx context.Context, tx *store.Tx, repo, machine string) error {
	if _, err := tx.Exec(ctx, `SELECT id FROM machines WHERE id=$2 OR id IN (SELECT a.machine_id FROM projects p JOIN agents a ON a.id=p.lead_agent_id
 WHERE p.repository_id=$1 AND NOT p.archived AND NOT p.deleted AND (p.kind='repository' OR p.import_request_id IS NOT NULL)) ORDER BY id FOR NO KEY UPDATE`, repo, machine); err != nil {
		return err
	}
	// The drawing and the mockups of the repository are written under this lock.
	if _, err := tx.Exec(ctx, "SELECT id FROM repositories WHERE id=$1 FOR NO KEY UPDATE", repo); err != nil {
		return err
	}
	var works bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM projects p LEFT JOIN agents a ON a.id=p.lead_agent_id
 WHERE p.repository_id=$1 AND NOT p.archived AND NOT p.deleted AND (p.kind='repository' AND a.state IN ('starting','working','waiting')
 OR p.import_request_id IS NOT NULL AND (p.import_status<>$2 OR a.state='starting')))`, repo, int32(web.ImportStatus_IMPORT_STATUS_COMPLETE)).Scan(&works); err != nil {
		return err
	}
	if works {
		return setupChanged()
	}
	return nil
}

// adoptSetup records the setup that an earlier version applied at the same commit. It approves the
// mockups of that setup and records nothing new. A commit that only a delivery recorded has no drawing
// and no mockups, and is left to the owner.
func (s *fileService) adoptSetup(ctx context.Context, repo, folder string, out *web.RepositorySetupResponse) error {
	inv := out.Inventory
	return s.writeSetup(ctx, func(ctx context.Context, tx *store.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE repository_imports SET setup_object=$4,setup_commit=commit_id
 WHERE repository_id=$1 AND folder_id=$2 AND commit_id=$3 AND state='ready' AND setup_object=''`, repo, folder, inv.Head, inv.SetupObject)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return setupChanged()
		}
		if err := holdRepository(ctx, tx, repo, out.MachineId); err != nil {
			return err
		}
		var design, mockups int64
		if s.adoptAssets != nil {
			if design, mockups, err = s.adoptAssets(ctx, tx, repo, inv.Head); err != nil {
				return err
			}
		}
		if design == 0 && mockups == 0 && (inv.Design != "" || len(inv.Screens) > 0) {
			return setupChanged()
		}
		// Only the guide of the setup counts as applied, so a guide that the owner wrote stays newer.
		if _, err := tx.Exec(ctx, "UPDATE repository_imports SET setup_design=$2,setup_mockups=$3,setup_guide=$4 WHERE repository_id=$1",
			repo, design, mockups, guideMark(setupMemory(inv.Summary, inv.RepositoryGuide))); err != nil {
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
// comes first. A repository with an unfinished import has none, because the end of the import is a
// change of its own.
func (s *Service) setupFolders(ctx context.Context, row store.FeedRow) ([]setupFolder, error) {
	var folders []setupFolder
	err := s.store.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
		rows, err := q.Query(ctx, `SELECT f.id,f.machine_id FROM repository_folders f
 JOIN repositories r ON r.id=f.repository_id AND NOT r.scratch AND NOT r.removed
 LEFT JOIN repository_imports i ON i.repository_id=r.id
 WHERE NOT EXISTS(SELECT 1 FROM projects p WHERE p.repository_id=r.id AND p.import_request_id IS NOT NULL
  AND NOT p.archived AND NOT p.deleted AND p.import_status<>$3)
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
			if err := rows.Scan(&f.id, &f.machine); err != nil {
				return err
			}
			folders = append(folders, f)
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
