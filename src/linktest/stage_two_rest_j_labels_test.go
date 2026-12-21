package linktest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// J1 checks the sandbox, two owner decisions, and a separate owner attachment in one worker session.
func TestStageTwoRestJ1PersonalFile(t *testing.T) {
	t.Parallel()
	requirePostgres(t)
	// The isolation fixture adds the system directories to the client's scan path.
	for _, dir := range []string{"/usr/bin", "/bin"} {
		for _, program := range []string{"gemini", "cursor-agent", "agent"} {
			if _, err := os.Stat(filepath.Join(dir, program)); err == nil {
				t.Skipf("The system search path contains %s, which the client's scan could run.", program)
			}
		}
	}
	f := newIsolationFixture(t, isolationBubblewrap(t))
	const (
		goal = "Check a personal file."
		task = "Read the personal file when allowed."
		path = "notes/private.md"
		body = "The fixture's personal note.\n"
	)
	if err := os.Mkdir(filepath.Join(f.homeCheckout, "notes"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Commit the fixture files so that they are present before either sandbox starts. The design
	// permits reading earlier commits through Git. These reads target the working tree.
	restAWrite(t, f.homeCheckout, path, []byte(body))
	restAWrite(t, f.homeCheckout, "notes/public.md", []byte("The public control.\n"))
	sprintSevenGit(t, f.homeCheckout, "add", "notes")
	sprintSevenGit(t, f.homeCheckout, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
		"-c", "commit.gpgsign=false", "commit", "-m", "Plant the fixture notes")

	httpClient := copyProjectHTTPClient(f.server.HTTPClient)
	files := lgtmv1connect.NewFileServiceClient(httpClient, f.server.URL)
	requests := lgtmv1connect.NewRequestServiceClient(httpClient, f.server.URL)
	attachments := &stageTwoAttachmentFixture{
		sprintSevenFixture: f.sprintSevenFixture,
		files:              lgtmv1connect.NewAttachmentServiceClient(httpClient, f.server.URL),
	}
	checkouts, err := files.ListCheckouts(t.Context(), connect.NewRequest(&webv1.ListCheckoutsRequest{RepositoryId: f.homeID}))
	if err != nil || len(checkouts.Msg.GetCheckouts()) != 1 || checkouts.Msg.GetCheckouts()[0].GetRef().GetFolderId() == "" {
		t.Fatalf("The personal-file repository did not list its main checkout: %v (%v).", checkouts, err)
	}
	main := checkouts.Msg.GetCheckouts()[0].GetRef()
	waitFor(t, 5*time.Second, "the sandboxed client's Files service", func() bool {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		_, err := files.ListFolder(ctx, connect.NewRequest(&webv1.ListFolderRequest{Checkout: main}))
		return err == nil
	})
	restJSetLabel(t, files, f.homeID, path, webv1.FileLabel_FILE_LABEL_PERSONAL)
	restJWaitForStoredLabel(t, f.opts.StateDir, main.GetFolderId(), path)

	ask := func(name string) isolationAction {
		return isoCall(sprintSevenCall{Tool: "request_personal_file", Arguments: map[string]any{"path": path}, Result: name})
	}
	f.mu.Lock()
	f.plan = func(id string, start *linkv1.StartAgent, _ bool) isolationConfig {
		switch f.goalOf(start) {
		case goal:
			return f.config(id, start, []isolationAction{isoNine(nine(restJStartWorker(task)))})
		case task:
			// Each owner answer arrives as its own prompt after the request turn ends.
			return f.config(id, start,
				[]isolationAction{isoChecks("visibility", isoRead("notes/public.md"), isoRead(path), isoRun("cat", path)), ask("ask-first")},
				[]isolationAction{ask("allowed"), isoChecksLater("read-copy"), ask("ask-again")},
				[]isolationAction{ask("denied")},
				[]isolationAction{isoChecksLater("read-attachment")})
		}
		return f.config(id, start)
	}
	f.mu.Unlock()
	lead, leadStart, _ := f.leadOn(t, f.homeID, goal)
	f.started(t, leadStart, "started")
	worker := f.workerWithTask(t, lead, task).GetId()
	start, _ := f.startAgentOf(t, worker)
	checks := f.outcomes(t, start, "visibility")
	if len(checks) != 3 {
		t.Fatalf("The worker returned %d read outcomes, want three.", len(checks))
	}
	if !checks[0].OK || checks[0].Text != "The public control.\n" {
		t.Fatalf("The worker could not read the public control: %+v.", checks[0])
	}
	original := filepath.Join(f.worktreeOf(t, worker).GetWorktreePath(), path)
	restJRequireContents(t, original, body)
	// The orchestrator's decision of 2026-12-03 makes J1 expect the permission error
	// from the empty unreadable mount specified for Linux.
	const permissionDenied = "permission denied"
	if checks[1].OK || checks[1].Text != "" || checks[1].Error != permissionDenied {
		t.Errorf("The harness read of the personal file returned %+v, want no bytes and %q.", checks[1], permissionDenied)
	}
	if checks[2].OK || !strings.Contains(strings.ToLower(checks[2].Text), permissionDenied) || strings.Contains(checks[2].Text, body) {
		t.Errorf("The shell read of the personal file returned %+v, want no file contents and %q.", checks[2], permissionDenied)
	}

	answer := func(name, previous string, decision webv1.RequestDecision) string {
		t.Helper()
		asked := f.record(t, start, name)
		if !asked.refused() {
			t.Fatalf("The unanswered tool call returned %s, want it to wait for owner permission.", asked.Result)
		}
		request := stageOneWaitRequest(t, requests, "the personal file in the owner's request list", stageOneOpen(func(r *webv1.Request) bool {
			return r.GetAgentId() == worker && r.GetId() != previous &&
				r.GetPermission().GetAction() == webv1.RequestAction_REQUEST_ACTION_PERSONAL_FILE
		}))
		if !slices.Equal(request.GetPermission().GetFiles().GetPaths(), []string{path}) || len(request.GetRuleOptions()) != 0 {
			t.Fatalf("The request has the wrong file or offers a standing rule: %v.", request)
		}
		f.idle(t, worker)
		answered, err := stageOneAnswer(t, requests, &webv1.AnswerRequestRequest{
			RequestId: request.GetId(), Answer: &webv1.AnswerRequestRequest_Decision{Decision: decision},
		})
		if err != nil || answered.GetState() != webv1.RequestState_REQUEST_STATE_CLOSED {
			t.Fatalf("The owner could not answer %s: %v (%v).", decision, answered, err)
		}
		return request.GetId()
	}

	first := answer("ask-first", "", webv1.RequestDecision_REQUEST_DECISION_ALLOW)
	allowed := f.record(t, start, "allowed")
	var copy struct {
		Path string `json:"copy_path"`
	}
	root := filepath.Join(f.opts.StateDir, "attachments", worker)
	if !allowed.succeeded() || json.Unmarshal([]byte(allowed.text()), &copy) != nil {
		t.Fatalf("The allowed call returned %s, want the copy's path.", allowed.Result)
	}
	rel, err := filepath.Rel(root, copy.Path)
	if err != nil || !filepath.IsAbs(copy.Path) || !filepath.IsLocal(rel) || rel == "." {
		t.Fatalf("The allowed copy is outside the worker's attachments folder: %q.", copy.Path)
	}
	f.writeChecks(t, start, "read-copy", isoRead(copy.Path))
	restJRequireAgentRead(t, f.outcomes(t, start, "read-copy"), body)

	answer("ask-again", first, webv1.RequestDecision_REQUEST_DECISION_DENY)
	denied := f.record(t, start, "denied")
	if !denied.refused() || denied.text() != "The owner denied a copy of "+path+"." {
		t.Errorf("The denied call returned %s, want the owner's refusal for %s.", denied.Result, path)
	}

	f.idle(t, worker)
	attachment := attachments.upload(t, worker, stageTwoAttachmentFile{
		name: filepath.Base(path), declared: "text/plain", data: []byte(body),
	})
	sent, err := attachments.sendFiles(t, worker, "Here is the personal note.", attachment.GetId())
	if err != nil {
		t.Fatalf("The owner could not attach the personal file: %v.", err)
	}
	staged := filepath.Join(root, fmt.Sprint(sent.GetItem()), "1.txt")
	f.writeChecks(t, start, "read-attachment", isoRead(staged))
	restJRequireAgentRead(t, f.outcomes(t, start, "read-attachment"), body)
	for _, prompt := range sprintSixCalls(f.journal(t, start), "session/prompt") {
		for _, block := range attachmentPrompt(t, prompt) {
			if block.Type == "text" && strings.Contains(block.Text, staged) {
				return
			}
		}
	}
	t.Error("The owner's prompt did not give the worker the path of the attachment it could read.")
}

// J2 checks real Git, the client's scratch sweep, and the owner's archive interface.
func TestStageTwoRestJ2ScratchArchive(t *testing.T) {
	t.Parallel()
	f := newRestAFixture(t, true)
	const (
		task    = "Write scratch fixtures."
		restore = "scratch/restore.txt"
		expire  = "scratch/expire.txt"
		recent  = "scratch/recent.txt"
		content = "The worker's scratch notes.\n"
	)
	_, err := f.files.SetFileLabel(t.Context(), s1RepoKeyed(&webv1.SetFileLabelRequest{
		RepositoryId: f.repositoryID, Path: "subfolder/tracked", Label: webv1.FileLabel_FILE_LABEL_SCRATCH,
	}))
	restARequireError(t, err, connect.CodeFailedPrecondition, "The file is in Git.")
	restart := func() {
		t.Helper()
		f.run.stop(t)
		f.run = startClient(t, f.opts)
		f.leg = f.nextWelcomed(t, "the scratch client's next Welcome")
		f.waitService(t)
	}
	getenv := f.opts.Getenv
	f.opts.Getenv = func(name string) string {
		if name == "LGTM_CLIENT_SCRATCH_SWEEP_INTERVAL" {
			return "250ms"
		}
		return getenv(name)
	}
	restart()
	restJSetLabel(t, f.files, f.repositoryID, "scratch", webv1.FileLabel_FILE_LABEL_SCRATCH)
	waitFor(t, 5*time.Second, "Git to ignore scratch files in the main checkout", func() bool {
		git := exec.CommandContext(t.Context(), "git", "check-ignore", "--quiet", "--", restore)
		git.Dir, git.Env = f.checkout, fixtureGitEnv()
		return git.Run() == nil
	})

	standIn := &sprintNineFixture{sprintSevenFixture: f.sprintSevenFixture, starts: make(map[string]int)}
	standIn.plan9 = func(id string, start *linkv1.StartAgent, _ bool) sprintNineConfig {
		config := standIn.base(id, start)
		if start.GetGoal() == task {
			config.Turns = [][]sprintNineAction{{
				nineWriteFile(restore, content), nineWriteFile(expire, content), nineWriteFile(recent, content),
				nineWriteFile("outside-scratch.txt", "An ordinary change.\n"),
			}}
		} else {
			config.Turns = [][]sprintNineAction{{nine(restJStartWorker(task))}}
		}
		return config
	}
	life := f.lifecycleFixture
	life.mu.Lock()
	life.scenario = standIn.scenario
	life.mu.Unlock()
	lead, _, leadPath := f.lead(t, "Start the scratch worker.")
	worker := f.workerWithTask(t, lead, task).GetId()
	workerPath := f.idle(t, worker).GetWorktreePath()
	for _, path := range []string{restore, expire, recent} {
		restJRequireContents(t, filepath.Join(workerPath, path), content)
	}

	// Put a scratch file and an ordinary change in every checkout so each Git observation can fail.
	for _, checkout := range []string{f.checkout, leadPath, workerPath} {
		if checkout != workerPath {
			if err := os.Mkdir(filepath.Join(checkout, "scratch"), 0o700); err != nil {
				t.Fatal(err)
			}
			restAWrite(t, checkout, "scratch/local.txt", []byte(content))
			restAWrite(t, checkout, "outside-scratch.txt", []byte("An ordinary change.\n"))
		}
		status := sprintSevenGit(t, checkout, "status", "--porcelain", "--untracked-files=all")
		if strings.Contains(status, "scratch/") || !strings.Contains(status, "?? outside-scratch.txt") {
			t.Errorf("Git status in %s should list the ordinary change and omit the scratch folder, got %q.", filepath.Base(checkout), status)
		}
	}

	oldEnough := time.Now().Truncate(time.Second).Add(-7*24*time.Hour - time.Hour)
	restJSetMtime(t, filepath.Join(workerPath, recent), oldEnough.Add(2*time.Hour))
	for _, path := range []string{restore, expire} {
		restJSetMtime(t, filepath.Join(workerPath, path), oldEnough)
	}
	list := &webv1.ListArchiveRequest{Checkout: f.main}
	archive := func() map[string]*webv1.ArchivedFile {
		t.Helper()
		response, err := f.files.ListArchive(t.Context(), connect.NewRequest(list))
		if err != nil {
			t.Fatalf("The owner could not list the scratch archive: %v.", err)
		}
		byPath := make(map[string]*webv1.ArchivedFile)
		for _, file := range response.Msg.GetFiles() {
			byPath[file.GetPath()] = file
		}
		return byPath
	}
	waitFor(t, 5*time.Second, "both seven-day-old scratch files in the archive", func() bool {
		got := archive()
		return got[restore] != nil && got[expire] != nil
	})
	for _, path := range []string{restore, expire} {
		file := archive()[path]
		if file.GetSize() != uint64(len(content)) || !file.GetChangedAt().AsTime().Equal(oldEnough) {
			t.Errorf("The archived file %s did not preserve its size and last change: %v.", path, file)
		}
		if _, err := os.Stat(filepath.Join(workerPath, path)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("The archived file %s is still in the worker's checkout or could not be checked: %v.", path, err)
		}
	}
	restJRequireContents(t, filepath.Join(workerPath, recent), content)
	if archive()[recent] != nil {
		t.Error("A scratch file younger than seven days was archived.")
	}

	archived := filepath.Join(f.opts.StateDir, "scratch-archive", f.main.GetFolderId())
	pastThirty := time.Now().Add(-30*24*time.Hour - time.Hour)
	restJSetMtime(t, filepath.Join(archived, restore), pastThirty.Add(2*time.Hour))
	restJSetMtime(t, filepath.Join(archived, expire), pastThirty)
	waitFor(t, 5*time.Second, "the 30-day-old scratch file to be deleted", func() bool {
		return archive()[expire] == nil
	})
	if archive()[restore] == nil {
		t.Fatal("The archive deleted a file before it was 30 days old.")
	}

	// Give the remaining entry a recent change time so the next accelerated sweep leaves the
	// restored file in place while the checkout and the archive are read.
	restJSetMtime(t, filepath.Join(archived, restore), time.Now())
	if _, err := f.files.RestoreArchived(t.Context(), s1RepoKeyed(&webv1.RestoreArchivedRequest{
		Checkout: f.main, Path: restore,
	})); err != nil {
		t.Fatalf("The owner could not restore the scratch file: %v.", err)
	}
	restJRequireContents(t, filepath.Join(f.checkout, restore), content)
	if archive()[restore] != nil {
		t.Error("The restored scratch file is still listed in the archive.")
	}
}

// J3 checks repository-wide labels and the command on a later Welcome from another real client.
func TestStageTwoRestJ3LabelsAcrossCheckouts(t *testing.T) {
	t.Parallel()
	f := newRestAFixture(t, true)
	const path, task = "subfolder/tracked", "Use a separate worker checkout."
	f.setPlan(func(_ int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		if start.GetToolSet() == linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD {
			config.Turns = [][]sprintSevenAction{{restJStartWorker(task)}}
		}
		return config
	})
	lead, _, leadPath := f.lead(t, "Start the second checkout worker.")
	worker := f.workerWithTask(t, lead, task).GetId()
	workerPath := f.idle(t, worker).GetWorktreePath()
	if workerPath == "" || workerPath == leadPath || workerPath == f.checkout {
		t.Fatalf("The worker did not get its own worktree: %q.", workerPath)
	}
	getLabel := func(ref *webv1.CheckoutRef) webv1.FileLabel {
		t.Helper()
		list, err := f.files.ListFolder(t.Context(), connect.NewRequest(&webv1.ListFolderRequest{Checkout: ref, Path: "subfolder"}))
		if err != nil {
			t.Fatalf("Could not list subfolder in %v: %v.", ref, err)
		}
		for _, entry := range list.Msg.GetEntries() {
			if entry.GetName() == "tracked" {
				return entry.GetLabel()
			}
		}
		t.Fatalf("The tracked fixture is missing in %v.", ref)
		return webv1.FileLabel_FILE_LABEL_UNSPECIFIED
	}
	if got := getLabel(restAAgent(lead)); got != webv1.FileLabel_FILE_LABEL_UNSPECIFIED {
		t.Fatalf("The lead's fixture already has the label %s.", got)
	}

	opts := newClient(t, new(diagnostics))
	root := opts.Getenv("HOME")
	checkout := filepath.Join(root, "checkout")
	sprintSevenGit(t, root, "clone", "--quiet", f.checkout, checkout)
	commands := make(chan *linkv1.Command, 4)
	wire := startRelayWithControls(t, f.server.Link(), relayControls{
		beforeReply: func(ctx context.Context, frame *linkv1.OpenResponse) bool {
			if command := frame.GetCommand(); command.GetFileLabels() != nil {
				select {
				case commands <- command:
				case <-ctx.Done():
					return false
				}
			}
			return true
		},
	})
	machine := join(t, f.page, opts, wire.address)
	writeItemSevenSettings(t, opts.StateDir, root, 4)
	approve(t, f.page, machine, "Second file labels machine")
	run := startClient(t, opts)
	leg := receive(t, wire.legs, "the second machine's first stream")
	waitFor(t, 5*time.Second, "the second machine's first Welcome", func() bool { return leg.observe().welcomed })
	waitForClient(t, f.page, machine, webv1.ClientState_CLIENT_STATE_ONLINE)
	added, err := f.projects.AddRepository(t.Context(), s1RepoKeyed(&webv1.AddRepositoryRequest{
		ClientId: machine, Path: checkout, RepositoryId: proto.String(f.repositoryID),
	}))
	if err != nil || added.Msg.GetRepository().GetId() != f.repositoryID || added.Msg.GetFolder().GetClientId() != machine {
		t.Fatalf("The second machine did not attach to the same repository: %v (%v).", added, err)
	}

	restJSetLabel(t, f.files, f.repositoryID, path, webv1.FileLabel_FILE_LABEL_PERSONAL)
	for _, ref := range []*webv1.CheckoutRef{restAAgent(lead), restAAgent(worker), f.main} {
		if got := getLabel(ref); got != webv1.FileLabel_FILE_LABEL_PERSONAL {
			t.Errorf("The label in %v is %s, want Personal.", ref, got)
		}
	}
	first := receive(t, commands, "the label change on the second machine")
	folder := added.Msg.GetFolder().GetId()
	labels := first.GetFileLabels()
	if labels.GetFolderId() != folder || labels.GetCheckoutPath() != checkout || labels.GetRevision() == 0 ||
		len(labels.GetPaths()) != 1 || labels.GetPaths()[0].GetPath() != path ||
		labels.GetPaths()[0].GetLabel() != linkv1.FileLabel_FILE_LABEL_PERSONAL {
		t.Fatalf("The second machine received the wrong labels: %v.", labels)
	}
	restJWaitForLabelDone(t, leg, first.GetId())
	restJWaitForStoredLabel(t, opts.StateDir, folder, path)
	run.stop(t)
	receive(t, leg.done, "the second machine's first stream to close")
	startClient(t, opts)
	next := receive(t, wire.legs, "the second machine's next stream")
	waitFor(t, 5*time.Second, "the second machine's next Welcome", func() bool { return next.observe().welcomed })
	refreshed := receive(t, commands, "the labels sent after the next Welcome")
	if refreshed.GetId() == first.GetId() || !proto.Equal(refreshed.GetFileLabels(), labels) {
		t.Fatalf("The new Welcome did not deliver a new command with the current labels: %v.", refreshed)
	}
	restJWaitForLabelDone(t, next, refreshed.GetId())
}

func restJStartWorker(task string) sprintSevenAction {
	return sevenCall(sprintSevenCall{Tool: "start_worker", Result: "started",
		Arguments: sprintSevenStartArguments("builder", task, nil)})
}

func restJSetLabel(t *testing.T, files lgtmv1connect.FileServiceClient, repository, path string, label webv1.FileLabel) {
	t.Helper()
	_, err := files.SetFileLabel(t.Context(), s1RepoKeyed(&webv1.SetFileLabelRequest{
		RepositoryId: repository, Path: path, Label: label,
	}))
	if err != nil {
		t.Fatalf("Could not set the label %s on %s: %v.", label, path, err)
	}
}

func restJWaitForStoredLabel(t *testing.T, state, folder, path string) {
	t.Helper()
	waitFor(t, 5*time.Second, "the personal label to reach the client before a start", func() bool {
		data, err := os.ReadFile(filepath.Join(state, "labels", folder+".json"))
		var record struct {
			Revision uint64
			Paths    []struct{ Path, Label string }
		}
		return err == nil && json.Unmarshal(data, &record) == nil && record.Revision > 0 &&
			slices.ContainsFunc(record.Paths, func(entry struct{ Path, Label string }) bool {
				return entry.Path == path && entry.Label == "personal"
			})
	})
}

func restJWaitForLabelDone(t *testing.T, leg *relayLeg, id string) {
	t.Helper()
	waitFor(t, 5*time.Second, "the client to apply a FileLabels command", func() bool {
		for _, reply := range leg.observe().results {
			if reply.id == id {
				if reply.outcome != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
					t.Fatalf("The client refused a FileLabels command: %s.", reply.outcome)
				}
				return true
			}
		}
		return false
	})
}

func restJRequireContents(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != want {
		t.Fatalf("Reading %s returned %q (%v), want %q.", filepath.Base(path), got, err, want)
	}
}

func restJRequireAgentRead(t *testing.T, outcomes []isolationOutcome, want string) {
	t.Helper()
	if len(outcomes) != 1 || !outcomes[0].OK || outcomes[0].Text != want {
		t.Fatalf("The harness returned %+v, want the original contents %q.", outcomes, want)
	}
}

func restJSetMtime(t *testing.T, path string, changedAt time.Time) {
	t.Helper()
	if err := os.Chtimes(path, changedAt, changedAt); err != nil {
		t.Fatal(err)
	}
}
