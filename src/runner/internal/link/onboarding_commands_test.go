package link

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/signing"
)

// Tests of the commands of the guided first run of 2026-12-07 in the link: ScanFolder and
// ListChildren report in pages that each fit the event budget, and MakeSigningKey reports the
// machine's public key.

func onboardingCommand(n int, action any) *linkv1.Command {
	cmd := folderOperationCommand(n, nil)
	switch action := action.(type) {
	case *linkv1.ScanFolder:
		cmd.Action = &linkv1.Command_ScanFolder{ScanFolder: action}
	case *linkv1.ListChildren:
		cmd.Action = &linkv1.Command_ListChildren{ListChildren: action}
	case *linkv1.MakeSigningKey:
		cmd.Action = &linkv1.Command_MakeSigningKey{MakeSigningKey: action}
	}
	return cmd
}

// pages reads the pages of one report until the last, and checks that each is valid, fits the
// budget and passes the filter.
func (f *folderOperationFixture) pages(t *testing.T) []*linkv1.Event {
	t.Helper()
	var events []*linkv1.Event
	for {
		event := f.event(t)
		if handled, valid := validOnboardingReport(event); !handled || !valid {
			t.Fatalf("page %d is not a valid report: %v", len(events), event)
		}
		if size := proto.Size(event) + 11; size > eventWireLimit {
			t.Fatalf("page %d has %d bytes, more than the budget", len(events), size)
		}
		if _, err := f.handler.filter.screenRunnerReport(proto.CloneOf(event)); err != nil {
			t.Fatalf("the filter refused page %d: %v", len(events), err)
		}
		events = append(events, event)
		var page, pages uint32
		if scanned := event.GetFolderScanned(); scanned != nil {
			page, pages = scanned.GetPage(), scanned.GetPages()
		} else {
			page, pages = event.GetChildrenListed().GetPage(), event.GetChildrenListed().GetPages()
		}
		if page != uint32(len(events)-1) {
			t.Fatalf("page %d says it is page %d", len(events)-1, page)
		}
		if page+1 == pages {
			return events
		}
	}
}

func TestScanFolderReportsInPages(t *testing.T) {
	// Serial. This test replaces the package-wide scanFolder function.
	f := newFolderOperationFixture(t)
	f.events = make(chan *linkv1.Event, 64)
	// 500 repositories with long paths need several pages.
	var repositories []*linkv1.ScannedRepository
	long := "/" + strings.Repeat("p", 600)
	for i := range folders.ScanRepositoryLimit {
		branch := "main"
		repositories = append(repositories, &linkv1.ScannedRepository{
			Path: fmt.Sprintf("%s/r%03d", long, i), Name: fmt.Sprintf("r%03d", i), Branch: &branch, Clean: i%2 == 0,
		})
	}
	var asked string
	replaceFolderOperation(t, &scanFolder, func(_ context.Context, path, home string, _ folders.ScanOptions) (folders.ScanResult, linkv1.FolderRefusal) {
		asked = path
		return folders.ScanResult{ResolvedPath: long, Repositories: repositories, Cut: true, Worktrees: 126}, 0
	})
	cmd := onboardingCommand(1, &linkv1.ScanFolder{OperationId: sprint5ID(2), Path: "~/projects"})
	requireContinues(t, f.commandFixture, cmd)
	events := f.pages(t)
	f.finish(t)
	f.reply(t, cmd, commandDone)
	if asked != "~/projects" || len(events) < 2 {
		t.Fatalf("the scan of %q made %d pages, want several", asked, len(events))
	}
	var got []*linkv1.ScannedRepository
	for _, event := range events {
		scanned := event.GetFolderScanned()
		if scanned.GetOperationId() != sprint5ID(2) || scanned.GetCommandId() != cmd.GetId() ||
			scanned.GetPages() != uint32(len(events)) || scanned.GetResolvedPath() != long || !scanned.GetCut() ||
			scanned.GetWorktreesLeftOut() != 126 {
			t.Fatalf("page %d = %v", scanned.GetPage(), scanned)
		}
		got = append(got, scanned.GetRepositories()...)
	}
	if len(got) != len(repositories) {
		t.Fatalf("the pages hold %d repositories, want %d", len(got), len(repositories))
	}
	for i := range got {
		if !proto.Equal(got[i], repositories[i]) {
			t.Fatalf("repository %d = %v, want %v", i, got[i], repositories[i])
		}
	}
}

func TestScanFolderOfARealFolder(t *testing.T) {
	t.Parallel()
	f := newFolderOperationFixture(t)
	home := t.TempDir()
	f.handler.folderHome = home
	cmd := onboardingCommand(1, &linkv1.ScanFolder{OperationId: sprint5ID(2), Path: "~/absent"})
	requireContinues(t, f.commandFixture, cmd)
	events := f.pages(t)
	f.finish(t)
	f.reply(t, cmd, commandDone)
	scanned := events[0].GetFolderScanned()
	if len(events) != 1 || scanned.GetRefusal() != linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_FOUND || scanned.GetResolvedPath() != "" {
		t.Fatalf("a missing folder = %v; want a single page with NOT_FOUND", scanned)
	}

	if err := os.Mkdir(filepath.Join(home, "empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd = onboardingCommand(3, &linkv1.ScanFolder{OperationId: sprint5ID(4), Path: "~/empty"})
	requireContinues(t, f.commandFixture, cmd)
	events = f.pages(t)
	f.finish(t)
	f.reply(t, cmd, commandDone)
	scanned = events[0].GetFolderScanned()
	if len(events) != 1 || scanned.GetRefusal() != 0 || scanned.GetResolvedPath() != filepath.Join(home, "empty") ||
		len(scanned.GetRepositories()) != 0 {
		t.Fatalf("an empty folder = %v; want one page without repositories", scanned)
	}
}

func TestScanFolderRefusalHasNoWorktrees(t *testing.T) {
	t.Parallel()
	refused := folderScannedPages(sprint5ID(2), sprint5ID(1), folders.ScanResult{Worktrees: 3},
		linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_READABLE)[0].GetFolderScanned()
	if refused.GetWorktreesLeftOut() != 0 || !validFolderScanned(refused) {
		t.Fatalf("a refusal = %v; want a valid page without worktrees", refused)
	}
	refused.WorktreesLeftOut = 3
	if validFolderScanned(refused) {
		t.Fatal("a refusal that counts worktrees is valid, want invalid")
	}
	filter := NewOutgoingFilter()
	filter.AddSecrets("hush-hush-secret")
	event := folderScannedPages(sprint5ID(2), sprint5ID(1), folders.ScanResult{ResolvedPath: "/hush-hush-secret", Worktrees: 3}, 0)[0]
	screened, err := filter.screenRunnerReport(event)
	if got := screened.GetFolderScanned(); err != nil || got.GetRefusal() != linkv1.FolderRefusal_FOLDER_REFUSAL_PATH_NOT_USABLE ||
		got.GetWorktreesLeftOut() != 0 {
		t.Fatalf("a secret folder = %v, %v; want PATH_NOT_USABLE without worktrees", got, err)
	}
}

func TestScanFolderScreensSecrets(t *testing.T) {
	t.Parallel()
	filter := NewOutgoingFilter()
	filter.AddSecrets("hush-hush-secret")
	branch, remote := "main", "https://user:pw@example.invalid/team/repo.git"
	event := folderScannedPages(sprint5ID(2), sprint5ID(1), folders.ScanResult{ResolvedPath: "/work", Repositories: []*linkv1.ScannedRepository{
		{Path: "/work/a", Name: "a", Branch: &branch, Remote: &remote},
		{Path: "/work/hush-hush-secret", Name: "hush-hush-secret"},
		{Path: "/work/c", Name: "c", Remote: proto.String("https://example.invalid/hush-hush-secret.git")},
	}}, 0)[0]
	screened, err := filter.screenRunnerReport(event)
	if err != nil {
		t.Fatal(err)
	}
	got := screened.GetFolderScanned().GetRepositories()
	if len(got) != 2 || got[0].GetRemote() != "https://example.invalid/team/repo.git" || got[1].Remote != nil {
		t.Fatalf("screened = %v; want a without its user, the secret left out and c without its origin", got)
	}
	listed := childrenListedPages(sprint5ID(2), sprint5ID(1), folders.ListResult{ResolvedPath: "/work", Folders: []*linkv1.ChildFolder{
		{Name: "a"}, {Name: "hush-hush-secret", IsRepository: true},
	}}, 0)[0]
	screened, err = filter.screenRunnerReport(listed)
	if err != nil || len(screened.GetChildrenListed().GetFolders()) != 1 {
		t.Fatalf("screened = %v, %v; want the secret folder left out", screened, err)
	}
}

func TestListChildrenReportsInPages(t *testing.T) {
	// Serial. This test replaces the package-wide listChildren function.
	f := newFolderOperationFixture(t)
	f.events = make(chan *linkv1.Event, 64)
	var children []*linkv1.ChildFolder
	for i := range folders.ChildFolderLimit {
		children = append(children, &linkv1.ChildFolder{Name: fmt.Sprintf("%04d%s", i, strings.Repeat("n", 251)), IsRepository: i%3 == 0})
	}
	replaceFolderOperation(t, &listChildren, func(context.Context, string, string, int) (folders.ListResult, linkv1.FolderRefusal) {
		return folders.ListResult{ResolvedPath: "/home/u/projects", Folders: children, Cut: true}, 0
	})
	cmd := onboardingCommand(1, &linkv1.ListChildren{OperationId: sprint5ID(2), Path: "~/projects"})
	requireContinues(t, f.commandFixture, cmd)
	events := f.pages(t)
	f.finish(t)
	f.reply(t, cmd, commandDone)
	total := 0
	for _, event := range events {
		listed := event.GetChildrenListed()
		if listed.GetCommandId() != cmd.GetId() || listed.GetResolvedPath() != "/home/u/projects" || !listed.GetCut() {
			t.Fatalf("page %d = %v", listed.GetPage(), listed)
		}
		for _, folder := range listed.GetFolders() {
			if !proto.Equal(folder, children[total]) {
				t.Fatalf("folder %d = %v", total, folder)
			}
			total++
		}
	}
	if len(events) < 2 || total != len(children) {
		t.Fatalf("%d pages hold %d folders, want several pages and %d", len(events), total, len(children))
	}
}

func TestMakeSigningKeyReportsThePublicKey(t *testing.T) {
	// Serial. This test replaces the package-wide makeKey function.
	f := newFolderOperationFixture(t)
	var state string
	replaceFolderOperation(t, &makeKey, func(_ context.Context, stateDir string) (string, linkv1.SigningKeyRefusal) {
		state = stateDir
		return "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExample", 0
	})
	cmd := onboardingCommand(1, &linkv1.MakeSigningKey{})
	requireContinues(t, f.commandFixture, cmd)
	made := f.event(t).GetSigningKeyMade()
	f.finish(t)
	f.reply(t, cmd, commandDone)
	if made.GetCommandId() != cmd.GetId() || made.GetPublicKey() != "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExample" ||
		state == "" || filepath.Join(state, "runner.db") != f.store.db.Path() {
		t.Fatalf("report = %v from the state folder %q", made, state)
	}

	replaceFolderOperation(t, &makeKey, func(context.Context, string) (string, linkv1.SigningKeyRefusal) {
		return "", linkv1.SigningKeyRefusal_SIGNING_KEY_REFUSAL_NOT_WRITABLE
	})
	cmd = onboardingCommand(2, &linkv1.MakeSigningKey{})
	requireContinues(t, f.commandFixture, cmd)
	event := f.event(t)
	f.finish(t)
	f.reply(t, cmd, commandDone)
	if event.GetSigningKeyMade().GetRefusal() != linkv1.SigningKeyRefusal_SIGNING_KEY_REFUSAL_NOT_WRITABLE {
		t.Fatalf("refusal report = %v", event)
	}
	if _, valid := validOnboardingReport(event); !valid {
		t.Fatal("the refusal is not a valid report")
	}
}

func TestMakeSigningKeyMakesTheKeyInTheStateFolder(t *testing.T) {
	t.Parallel()
	f := newFolderOperationFixture(t)
	cmd := onboardingCommand(1, &linkv1.MakeSigningKey{})
	requireContinues(t, f.commandFixture, cmd)
	made := f.event(t).GetSigningKeyMade()
	f.finish(t)
	f.reply(t, cmd, commandDone)
	if made.GetRefusal() == linkv1.SigningKeyRefusal_SIGNING_KEY_REFUSAL_FAILED {
		t.Skip("ssh-keygen is not installed.")
	}
	if !strings.HasPrefix(made.GetPublicKey(), "ssh-ed25519 ") || signing.ReadyKey(f.handler.runnerStateDir()) == "" {
		t.Fatalf("report = %v; want a public key and a ready key in the state folder", made)
	}
}

func TestOnboardingCommandShapes(t *testing.T) {
	t.Parallel()
	f := newFolderOperationFixture(t)
	for name, action := range map[string]any{
		"scan without an operation": &linkv1.ScanFolder{Path: "/x"},
		"list without an operation": &linkv1.ListChildren{OperationId: "x", Path: "/x"},
	} {
		if _, err := f.handler.handle(t.Context(), onboardingCommand(1, action)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	for name, page := range map[string]*linkv1.FolderScanned{
		"no pages":          {OperationId: sprint5ID(2), CommandId: sprint5ID(1), ResolvedPath: "/x"},
		"page past the end": {OperationId: sprint5ID(2), CommandId: sprint5ID(1), ResolvedPath: "/x", Page: 1, Pages: 1},
		"refusal with path": {OperationId: sprint5ID(2), CommandId: sprint5ID(1), ResolvedPath: "/x", Pages: 1,
			Refusal: linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_READABLE},
		"another refusal": {OperationId: sprint5ID(2), CommandId: sprint5ID(1), Pages: 1,
			Refusal: linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_A_GIT_REPOSITORY},
		"relative path": {OperationId: sprint5ID(2), CommandId: sprint5ID(1), ResolvedPath: "x", Pages: 1},
	} {
		if _, valid := validOnboardingReport(&linkv1.Event{Report: &linkv1.Event_FolderScanned{FolderScanned: page}}); valid {
			t.Errorf("%s: valid", name)
		}
	}
	if validSigningKeyMade(&linkv1.SigningKeyMade{CommandId: sprint5ID(1), Result: &linkv1.SigningKeyMade_PublicKey{PublicKey: "ssh-rsa AAAA"}}) {
		t.Error("an RSA key is valid")
	}
}
