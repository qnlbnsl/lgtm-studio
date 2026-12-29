package checkouts

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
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

// foundSetup is a committed setup that Studio did not apply yet.
type foundSetup struct {
	// waits is true while an import, a reviewed commit or the agent holds the repository.
	waits bool
	// base is the commit of the setup that another folder gave the repository. Only a folder that
	// contains it is newer, so two folders never replace the setup of each other in turn.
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
	applied, _, failure := s.repositorySetup(work, connect.NewRequest(&web.RepositorySetupRequest{
		Checkout: req.Msg.Checkout, Action: "restore", Head: inv.Head, ExpectedBranch: &inv.Branch,
	}), found)
	if found.base != "" && connect.CodeOf(failure) == connect.CodeAborted {
		// The folder is not newer than the applied setup, or another read was first.
		return first, false, nil
	}
	again, found, err := s.repositorySetup(ctx, req, nil)
	if err != nil {
		return nil, false, err
	}
	switch {
	case failure == nil:
		again.Msg.ProposedDefinitions, again.Msg.DefinitionProblems = applied.Msg.ProposedDefinitions, applied.Msg.DefinitionProblems
	case found != nil && !found.waits:
		// Without a found setup, another read was first and its result is in the answer.
		again.Msg.SetupProblem = publicSentence(failure)
	}
	return again, found != nil && agentBusy(again.Msg), nil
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
