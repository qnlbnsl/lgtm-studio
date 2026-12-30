package linktest

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

func TestStageTwoRestAProxyKeepsServeOpen(t *testing.T) {
	t.Parallel()
	config, err := os.ReadFile("../../../../deploy/Caddyfile")
	if err != nil {
		t.Fatal(err)
	}
	config = regexp.MustCompile(`(?m)#.*$`).ReplaceAll(config, nil)
	route := regexp.QuoteMeta(linkv1connect.LinkServiceServeProcedure)
	if !regexp.MustCompile(`(?m)^\s*timeouts\s+` + route + `\s*\{\s*read_timeout\s+10m\s*\}`).Match(config) {
		t.Error("The service stream needs the same ten-minute proxy read timeout as the link that owns it.")
	}
	attach := regexp.QuoteMeta(lgtmv1connect.TerminalServiceAttachTerminalProcedure)
	if regexp.MustCompile(`(?m)^\s*timeouts\s+[^{\n]*(` + attach + `|/lgtm\.v1\.\*)`).Match(config) {
		t.Error("A timeout would end a quiet terminal attachment.")
	}
	if !regexp.MustCompile(`@server\s+path\s+(?:\S+\s+)*/lgtm\.v1\.\*\s`).Match(config) ||
		!regexp.MustCompile(`handle\s+@server\s*\{\s*reverse_proxy\s+h2c://server:8080\s*\{[^}]*\bflush_interval\s+-1\s`).Match(config) {
		t.Error("The terminal proxy must flush immediately.")
	}
}

func TestStageTwoRestA6RefusesUnsafeCheckoutOperations(t *testing.T) {
	t.Parallel()
	f := newRestAFixture(t, false)
	const path = "subfolder/tracked"
	outside := t.TempDir()
	restAWrite(t, outside, "other.txt", []byte("A separate fixture file.\n"))
	if err := os.Symlink(outside, filepath.Join(f.checkout, "other-folder")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"subfolder/../subfolder/tracked", "other-folder/other.txt", ".git/HEAD"} {
		_, err := f.files.ReadFile(t.Context(), connect.NewRequest(&webv1.ReadFileRequest{Checkout: f.main, Path: p}))
		restARequireError(t, err, connect.CodeInvalidArgument, "The path is not valid.")
	}

	for _, ref := range []*webv1.CheckoutRef{
		{Place: &webv1.CheckoutRef_FolderId{FolderId: newPairedID()}},
		restAAgent(newPairedID()),
	} {
		_, err := f.files.ListFolder(t.Context(), connect.NewRequest(&webv1.ListFolderRequest{Checkout: ref}))
		restARequireError(t, err, connect.CodeNotFound, "")
	}
	// Deliver a normal read with a valid Git folder that this machine never enrolled. The server
	// resolved the real checkout, so only the runner's independent checkout check can refuse it.
	unknown, _, _ := gitCheckout(t)
	f.wire.checkoutPath.Store(&unknown)
	_, err := f.files.ReadFile(t.Context(), connect.NewRequest(&webv1.ReadFileRequest{Checkout: f.main, Path: path}))
	f.wire.checkoutPath.Store(nil)
	restARequireError(t, err, connect.CodeNotFound, "")

	const readOnly = "The main checkout is read-only here."
	head := sprintSevenGit(t, f.checkout, "rev-parse", "HEAD")
	_, err = f.files.WriteFile(t.Context(), s1RepoKeyed(&webv1.WriteFileRequest{
		Checkout: f.main, Path: path, Text: "An owner edit.\n", BaseSha256: restADigest("fixture\n"),
	}))
	restARequireError(t, err, connect.CodeFailedPrecondition, readOnly)
	_, err = f.git.CommitChanges(t.Context(), s1RepoKeyed(&webv1.CommitChangesRequest{
		Checkout: f.main, Message: "Commit from Files", OnlyPaths: []string{path},
	}))
	restARequireError(t, err, connect.CodeFailedPrecondition, readOnly)
	// A2 also requires the main checkout to refuse each editor entry operation.
	_, err = f.files.CreateEntry(t.Context(), s1RepoKeyed(&webv1.CreateEntryRequest{
		Checkout: f.main, Path: "new.txt", Kind: webv1.FileEntryKind_FILE_ENTRY_KIND_FILE,
	}))
	restARequireError(t, err, connect.CodeFailedPrecondition, readOnly)
	_, err = f.files.RenameEntry(t.Context(), s1RepoKeyed(&webv1.RenameEntryRequest{
		Checkout: f.main, FromPath: path, ToPath: "moved.txt",
	}))
	restARequireError(t, err, connect.CodeFailedPrecondition, readOnly)
	_, err = f.files.DeleteEntry(t.Context(), s1RepoKeyed(&webv1.DeleteEntryRequest{Checkout: f.main, Path: path}))
	restARequireError(t, err, connect.CodeFailedPrecondition, readOnly)
	if sprintNineRead(t, filepath.Join(f.checkout, path)) != "fixture\n" ||
		sprintSevenGit(t, f.checkout, "rev-parse", "HEAD") != head ||
		!sprintNineMissing(filepath.Join(f.checkout, "new.txt")) || !sprintNineMissing(filepath.Join(f.checkout, "moved.txt")) {
		t.Error("A refused change affected the main checkout.")
	}

	// Register the same folder through the owner's normal AddRepository call. A saved checkout
	// outside the workspace must become readable even before an agent has a worktree there.
	saved := f.addCheckout(t, unknown).GetFolder().GetId()
	savedRef := &webv1.CheckoutRef{Place: &webv1.CheckoutRef_FolderId{FolderId: saved}}
	if read := f.read(t, savedRef, path, 0); string(read.GetData()) != "fixture\n" || !read.GetDetails().GetReadOnly() {
		t.Error("The added checkout outside the workspace did not become readable.")
	}
}

func TestStageTwoRestA7OfflineAndBack(t *testing.T) {
	t.Parallel()
	f := newRestAFixture(t, false)
	const path = "subfolder/tracked"
	list := &webv1.ListFolderRequest{Checkout: f.main, Path: "subfolder"}
	status := &webv1.GetGitStatusRequest{Checkout: f.main}
	readListing := func() *webv1.ListFolderResponse {
		return restARPC(t, "read the main listing", f.files.ListFolder, list)
	}
	if got := readListing().GetEntries(); len(got) != 1 || got[0].GetName() != "tracked" {
		t.Errorf("The online listing returned %v, want the tracked file.", got)
	}
	before := f.status(t, f.main)
	if before.GetBranch() != "main" || before.GetHead() == "" {
		t.Errorf("The online status returned %v, want main's head.", before)
	}
	f.run.stop(t)
	receive(t, f.leg.done, "the stopped runner's link to end")
	var rows []*webv1.Checkout
	waitFor(t, 5*time.Second, "the main checkout's service stream to go offline", func() bool {
		rows = f.checkouts(t, &webv1.ListCheckoutsRequest{RepositoryId: f.repositoryID})
		return len(rows) == 1 && !rows[0].GetOnline()
	})

	_, err := f.files.ListFolder(t.Context(), connect.NewRequest(list))
	restARequireError(t, err, connect.CodeUnavailable, "The machine is not connected.")
	_, err = f.git.GetGitStatus(t.Context(), connect.NewRequest(status))
	restARequireError(t, err, connect.CodeUnavailable, "The machine is not connected.")
	if rows[0].GetRef().GetFolderId() != f.main.GetFolderId() {
		t.Errorf("Offline checkout records = %v, want the same main checkout marked offline.", rows)
	}

	sprintNineHead := s1RepoWriteCommit(t, f.checkout, path, "The checkout changed while offline.\n")
	f.run = startRunner(t, f.opts)
	f.leg = f.nextWelcomed(t, "the restarted runner's Welcome")
	f.waitService(t)
	if got := f.read(t, f.main, path, 0).GetData(); string(got) != "The checkout changed while offline.\n" {
		t.Errorf("Files returned %q after restarting the runner, want the new text.", got)
	}
	if after := f.status(t, f.main); after.GetHead() != sprintNineHead || after.GetBranch() != "main" {
		t.Errorf("Git returned %v after restarting the runner, want the new head %s.", after, sprintNineHead)
	}
}

func TestStageTwoRestA8ServiceStream(t *testing.T) {
	t.Parallel()
	f := newRestAFixture(t, false)
	const openCalls = 64
	const disconnected = "The machine is not connected."
	startRead := func(ctx context.Context, done chan<- error) {
		_, err := f.files.ListFolder(ctx, connect.NewRequest(&webv1.ListFolderRequest{Checkout: f.main, Path: "subfolder"}))
		done <- err
	}
	ctx, cancel := fixtureContext(t, 10*time.Second)
	defer cancel()
	held := f.wire.holdCalls(t)
	done := make(chan error, openCalls)
	for range openCalls {
		go startRead(ctx, done)
	}
	ids := make(map[string]bool, openCalls)
	for range openCalls {
		select {
		case id := <-held:
			if id == "" || ids[id] {
				t.Errorf("An open machine call sent a missing or repeated identifier %q.", id)
			}
			ids[id] = true
		case err := <-done:
			t.Fatalf("A read ended before 64 calls were in flight: %v.", err)
		case <-ctx.Done():
			t.Fatal("The relay did not see 64 open calls.")
		}
	}
	_, err := f.files.ListFolder(ctx, connect.NewRequest(&webv1.ListFolderRequest{Checkout: f.main}))
	restARequireError(t, err, connect.CodeResourceExhausted, "The machine is busy.")

	f.wire.hold.Store(nil)
	f.cutService()
	for range openCalls {
		restARequireError(t, receive(t, done, "a read interrupted by the service stream drop"), connect.CodeUnavailable, disconnected)
	}
	f.waitService(t)
	if data := f.read(t, f.main, "subfolder/tracked", 0).GetData(); string(data) != "fixture\n" {
		t.Errorf("The reopened service stream returned %q, want the tracked text.", data)
	}

	restartCtx, cancelRestart := fixtureContext(t, 10*time.Second)
	defer cancelRestart()
	held = f.wire.holdCalls(t)
	go startRead(restartCtx, done)
	select {
	case <-held:
	case err := <-done:
		t.Fatalf("The read ended before the server restart: %v.", err)
	case <-restartCtx.Done():
		t.Fatal("No read reached the service stream before the server restart.")
	}
	f.wire.hold.Store(nil)
	f.server.Restart(t)
	restARequireError(t, receive(t, done, "the read interrupted by the server restart"), connect.CodeUnavailable, disconnected)
	f.leg = f.nextWelcomed(t, "the runner's Welcome after the server restart")
	f.waitService(t)
	if status := f.status(t, f.main); status.GetBranch() != "main" || status.GetHead() == "" {
		t.Errorf("The new service stream returned Git status %v, want main's head.", status)
	}
}
