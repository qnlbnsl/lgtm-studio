package linktest

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// A1 starts two scripted agents and builds the fixture executables, which can exceed 20 seconds
// on a loaded host.
func TestStageTwoRestA1ReadsCheckouts(t *testing.T) {
	t.Parallel()
	const goal, task = "Read the checkouts.", "Show the worker's file."
	const text = "The lead edited this file.\n"
	f := newRestAFixture(t, true)
	f.setPlan(func(_ int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		if openingGoal(start) == goal {
			config.Turns = [][]sprintSevenAction{{sevenCall(sprintSevenCall{
				Tool: "start_worker", Result: "worker",
				Arguments: sprintSevenStartArguments("builder", task, nil),
			}), sevenText("The worker has started.")}}
		}
		return config
	})
	leadID, startID, project := f.createLead(t, goal)
	workerID := partThreeAText(f.work.succeeded(t, startID, "worker"), "worker_id")
	lead := f.idle(t, leadID)
	worker := f.idle(t, workerID)
	if lead.GetWorktreePath() == "" || worker.GetWorktreePath() == "" {
		t.Fatal("The fixture's lead or worker has no worktree.")
	}
	restAWrite(t, lead.GetWorktreePath(), "subfolder/tracked", []byte(text))
	restAWrite(t, lead.GetWorktreePath(), "a-first.txt", []byte("A root file.\n"))
	restAWrite(t, worker.GetWorktreePath(), "worker.txt", []byte("Only in the worker's worktree.\n"))

	checkouts := f.checkouts(t, &webv1.ListCheckoutsRequest{ProjectId: project})
	kinds := make(map[webv1.CheckoutKind]*webv1.Checkout)
	for _, checkout := range checkouts {
		kinds[checkout.GetKind()] = checkout
	}
	main := kinds[webv1.CheckoutKind_CHECKOUT_KIND_MAIN]
	leadCheckout := kinds[webv1.CheckoutKind_CHECKOUT_KIND_PROJECT]
	workerCheckout := kinds[webv1.CheckoutKind_CHECKOUT_KIND_WORKER]
	if len(checkouts) != 3 || main.GetRef().GetFolderId() != f.main.GetFolderId() || !main.GetReadOnly() ||
		leadCheckout.GetRef().GetAgentId() != leadID || workerCheckout.GetRef().GetAgentId() != workerID {
		t.Errorf("Project checkouts = %v, want the read-only main checkout and both agent worktrees.", checkouts)
	}
	mainFile := f.read(t, f.main, "subfolder/tracked", 0)
	workerFile := f.read(t, restAAgent(workerID), "worker.txt", 0)
	if string(mainFile.GetData()) != "fixture\n" || !mainFile.GetDetails().GetReadOnly() ||
		string(workerFile.GetData()) != "Only in the worker's worktree.\n" {
		t.Error("The main and worker checkouts did not return their own files.")
	}

	ref := restAAgent(leadID)
	files := restARPC(t, "list the lead's root folder", f.files.ListFolder, &webv1.ListFolderRequest{Checkout: ref}).GetEntries()
	if len(files) != 2 || files[0].GetName() != "subfolder" ||
		files[0].GetKind() != webv1.FileEntryKind_FILE_ENTRY_KIND_FOLDER || files[0].GetMark() != webv1.FileMark_FILE_MARK_MODIFIED ||
		files[1].GetName() != "a-first.txt" || files[1].GetMark() != webv1.FileMark_FILE_MARK_UNTRACKED {
		t.Errorf("Root entries = %v, want a modified folder followed by the untracked file.", files)
	}
	search := restARPC(t, "search by part of the file name", f.files.SearchFiles,
		&webv1.SearchFilesRequest{Checkout: ref, Query: "ACK", Limit: 20}).GetPaths()
	if !slices.Equal(search, []string{"subfolder/tracked"}) {
		t.Errorf("Search paths = %v, want subfolder/tracked.", search)
	}

	var picture, zipped bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(&zipped)
	entry, err := archive.Create("contents.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write([]byte("The zipped file.\n")); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	for _, sample := range []struct {
		path string
		body []byte
		kind webv1.FileKind
	}{
		{"subfolder/tracked", []byte(text), webv1.FileKind_FILE_KIND_TEXT},
		{"image.png", picture.Bytes(), webv1.FileKind_FILE_KIND_IMAGE},
		{"image.svg", []byte("<svg></svg>\n"), webv1.FileKind_FILE_KIND_BINARY},
		{"archive.zip", zipped.Bytes(), webv1.FileKind_FILE_KIND_BINARY},
	} {
		restAWrite(t, lead.GetWorktreePath(), sample.path, sample.body)
		got := f.read(t, ref, sample.path, 0)
		if got.GetDetails().GetKind() != sample.kind || got.GetDetails().GetSize() != uint64(len(sample.body)) ||
			got.GetDetails().GetMediaType() == "" || got.GetMore() || !bytes.Equal(got.GetData(), sample.body) {
			t.Errorf("Read %s returned metadata %v and %d bytes, want %s and %d original bytes.",
				sample.path, got.GetDetails(), len(got.GetData()), sample.kind, len(sample.body))
		}
	}

	const partSize = 1 << 20
	payload := make([]byte, 3*partSize)
	for i := range 3 {
		copy(payload[i*partSize:(i+1)*partSize], bytes.Repeat([]byte{0, byte(i + 1)}, partSize/2))
	}
	restAWrite(t, lead.GetWorktreePath(), "large.bin", payload)
	wantDigest := sha256.Sum256(payload)
	var downloaded []byte
	for i := range 3 {
		page := f.read(t, ref, "large.bin", uint64(i*partSize))
		if len(page.GetData()) != partSize || page.GetDetails().GetSize() != uint64(len(payload)) ||
			!bytes.Equal(page.GetDetails().GetSha256(), wantDigest[:]) || page.GetMore() != (i < 2) {
			t.Errorf("Download part %d has %d bytes, details %v and more=%t.", i+1, len(page.GetData()), page.GetDetails(), page.GetMore())
		}
		downloaded = append(downloaded, page.GetData()...)
	}
	if len(downloaded) != len(payload) || sha256.Sum256(downloaded) != wantDigest {
		t.Errorf("Download has %d bytes and digest %x, want %d bytes and digest %x.",
			len(downloaded), sha256.Sum256(downloaded), len(payload), wantDigest)
	}
}

func (f *restAFixture) read(t *testing.T, ref *webv1.CheckoutRef, path string, offset uint64) *webv1.ReadFileResponse {
	t.Helper()
	return restARPC(t, "read "+path, f.files.ReadFile, &webv1.ReadFileRequest{Checkout: ref, Path: path, Offset: offset})
}

// A2 builds the real client helper and stand-in before starting a project lead.
func TestStageTwoRestA2SavesAndCommits(t *testing.T) {
	t.Parallel()
	const file, saved, newer = "subfolder/tracked", "The owner's edit.\n", "The agent's later edit.\n"
	f := newRestAFixture(t, true)
	nine := &sprintNineFixture{sprintSevenFixture: f.sprintSevenFixture, starts: make(map[string]int)}
	nine.plan9 = func(id string, start *linkv1.StartAgent, _ bool) sprintNineConfig {
		config := nine.base(id, start)
		config.Turns = [][]sprintNineAction{{
			nineMark("ready"), nineWait("save"), nineWriteFile(file, newer), nineMark("saved"),
			nineText("I changed the file."),
		}}
		return config
	}
	f.lifecycleFixture.mu.Lock()
	f.lifecycleFixture.scenario = nine.scenario
	f.lifecycleFixture.mu.Unlock()
	lead, start, _ := f.createLead(t, "Edit one file.")
	f.waitMarker(t, start, "ready")
	path := nine.worktreeOf(t, lead).GetWorktreePath()
	ref := restAAgent(lead)
	if err := os.Chmod(filepath.Join(path, file), 0o750); err != nil {
		t.Fatal(err)
	}
	opened := f.read(t, ref, file, 0)
	edit := &webv1.WriteFileRequest{Checkout: ref, Path: file, Text: saved, BaseSha256: opened.GetDetails().GetSha256()}
	savedReply := restAChange(t, "save a text file", f.files.WriteFile, edit)
	info, err := os.Stat(filepath.Join(path, file))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(savedReply.GetSha256(), restADigest(saved)) || info.Mode().Perm() != 0o750 ||
		sprintNineRead(t, filepath.Join(path, file)) != saved {
		t.Error("Saving did not preserve the file's mode and write the requested text and digest.")
	}
	f.release(t, start, "save")
	f.waitMarker(t, start, "saved")
	_, err = f.files.WriteFile(t.Context(), s1RepoKeyed(&webv1.WriteFileRequest{
		Checkout: ref, Path: file, Text: "A stale edit.\n", BaseSha256: savedReply.GetSha256(),
	}))
	restARequireError(t, err, connect.CodeAborted, "The file changed since you opened it.")
	if sprintNineRead(t, filepath.Join(path, file)) != newer {
		t.Error("A stale save changed the file on disk.")
	}
	refreshed := f.read(t, ref, file, 0)
	restAChange(t, "save after reopening the changed file", f.files.WriteFile, &webv1.WriteFileRequest{
		Checkout: ref, Path: file, Text: saved, BaseSha256: refreshed.GetDetails().GetSha256(),
	})

	restAWrite(t, path, "unrelated.txt", []byte("This file stays staged.\n"))
	sprintSevenGit(t, path, "add", "unrelated.txt")
	const message = "Save just the edited file"
	commit := restAChange(t, "commit only the saved file", f.git.CommitChanges,
		&webv1.CommitChangesRequest{Checkout: ref, Message: message, OnlyPaths: []string{file}}).GetCommit()
	if commit == "" || sprintSevenGit(t, path, "rev-parse", "HEAD") != commit ||
		sprintSevenGit(t, path, "log", "-1", "--format=%s") != message ||
		sprintSevenGit(t, path, "diff-tree", "--no-commit-id", "--name-only", "-r", "HEAD") != file ||
		sprintSevenGit(t, path, "show", "HEAD:"+file) != "The owner's edit." ||
		sprintSevenGit(t, path, "diff", "--cached", "--name-only") != "unrelated.txt" {
		t.Error("Commit from Files did not commit only the requested path with the owner's message.")
	}

	const created, folder, moved = "new.txt", "new-folder", "new-folder/renamed.txt"
	newFile := &webv1.CreateEntryRequest{Checkout: ref, Path: created, Kind: webv1.FileEntryKind_FILE_ENTRY_KIND_FILE}
	restAChange(t, "create an empty file", f.files.CreateEntry, newFile)
	if got := sprintNineRead(t, filepath.Join(path, created)); got != "" {
		t.Errorf("New file contains %q, want an empty file.", got)
	}
	_, err = f.files.CreateEntry(t.Context(), s1RepoKeyed(newFile))
	restARequireError(t, err, connect.CodeAlreadyExists, "The path already exists.")
	restAChange(t, "create an empty folder", f.files.CreateEntry,
		&webv1.CreateEntryRequest{Checkout: ref, Path: folder, Kind: webv1.FileEntryKind_FILE_ENTRY_KIND_FOLDER})
	restAChange(t, "rename the new file into the folder", f.files.RenameEntry,
		&webv1.RenameEntryRequest{Checkout: ref, FromPath: created, ToPath: moved})
	if !sprintNineMissing(filepath.Join(path, created)) || sprintNineRead(t, filepath.Join(path, moved)) != "" {
		t.Error("Renaming did not move the empty file.")
	}
	_, err = f.files.DeleteEntry(t.Context(), s1RepoKeyed(
		&webv1.DeleteEntryRequest{Checkout: ref, Path: folder, ExpectedEntries: 0}))
	restARequireError(t, err, connect.CodeAborted, "The folder changed since you opened it.")
	if sprintNineMissing(filepath.Join(path, moved)) {
		t.Error("A deletion with a stale entry count removed the file.")
	}
	restAChange(t, "delete the folder and its file", f.files.DeleteEntry,
		&webv1.DeleteEntryRequest{Checkout: ref, Path: folder, ExpectedEntries: 1})
	if !sprintNineMissing(filepath.Join(path, folder)) {
		t.Error("Deleting the folder left it in the checkout.")
	}
	wantNotices := []string{"The owner changed " + file + ".", "The owner created " + created + ".",
		"The owner created " + folder + ".", "The owner renamed " + created + " to " + moved + ".",
		"The owner deleted " + folder + "."}
	waitFor(t, 5*time.Second, "the file-change notices in the lead's thread", func() bool {
		items := f.thread(t, lead)
		for _, notice := range wantNotices {
			if !slices.ContainsFunc(items, func(item *webv1.ThreadItem) bool {
				return item.GetOrigin() == webv1.MessageOrigin_MESSAGE_ORIGIN_NOTICE && item.GetText() == notice
			}) {
				return false
			}
		}
		return true
	})
}
