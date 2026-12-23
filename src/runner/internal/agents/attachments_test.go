package agents

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Sample files of a message, with the types that the server's sniffing gives them.
var (
	attachmentPNG  = []byte("\x89PNG\r\n\x1a\nfixture picture")
	attachmentPDF  = []byte("%PDF-1.7\nfixture document")
	attachmentText = []byte("Notes of the owner.\n")
)

const (
	attachmentAgent = "0190a000-0000-7000-8000-0000000000a1"
	typePNG         = "image/png"
	typePDF         = "application/pdf"
	typeText        = "text/plain"
)

func attachmentID(n int) string { return fmt.Sprintf("0190a000-0000-7000-8000-%012d", n) }

func attachmentOf(n int, name, mediaType string, kind linkv1.AttachmentKind, data []byte) *linkv1.MessageAttachment {
	digest := sha256.Sum256(data)
	return &linkv1.MessageAttachment{
		AttachmentId: attachmentID(n), Name: name, MediaType: mediaType, Kind: kind,
		Size: uint64(len(data)), Sha256: digest[:],
	}
}

// attachmentServer answers ReadAttachment from a map, in parts of three bytes, and counts the reads.
type attachmentServer struct {
	mu    sync.Mutex
	files map[string][]byte
	reads int
}

func (s *attachmentServer) read(_ context.Context, id string, offset uint64) ([]byte, uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads++
	data, ok := s.files[id]
	if !ok || offset > uint64(len(data)) {
		return nil, 0, errors.New("fixture: no such attachment")
	}
	end := min(offset+3, uint64(len(data)))
	return append([]byte(nil), data[offset:end]...), uint64(len(data)), nil
}

func (s *attachmentServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reads
}

func requireMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil || info.Mode().Perm() != want {
		t.Fatalf("%s has the mode %v, want %v (%v)", path, info.Mode().Perm(), want, err)
	}
}

// The runner fetches every file of a message into the message's folder, private to the user, as
// <n><extension>, checks its size, digest and type, and fetches again only a file that is missing or
// that does not match (s2-extras-C2).
func TestFetchMessageFiles(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	root := AttachmentsRoot(t.TempDir())
	list := []*linkv1.MessageAttachment{
		attachmentOf(1, "photo.png", typePNG, linkv1.AttachmentKind_ATTACHMENT_KIND_IMAGE, attachmentPNG),
		attachmentOf(2, "plan.pdf", typePDF, linkv1.AttachmentKind_ATTACHMENT_KIND_FILE, attachmentPDF),
		attachmentOf(3, "notes", typeText, linkv1.AttachmentKind_ATTACHMENT_KIND_FILE, attachmentText),
	}
	server := &attachmentServer{files: map[string][]byte{
		attachmentID(1): attachmentPNG, attachmentID(2): attachmentPDF, attachmentID(3): attachmentText,
	}}
	if err := FetchMessageFiles(ctx, root, attachmentAgent, 7, list, server.read); err != nil {
		t.Fatalf("the files were not fetched: %v", err)
	}
	folder := filepath.Join(root, attachmentAgent, "7")
	for _, path := range []string{root, filepath.Join(root, attachmentAgent), folder} {
		requireMode(t, path, 0o700)
	}
	for name, want := range map[string][]byte{"1.png": attachmentPNG, "2.pdf": attachmentPDF, "3.txt": attachmentText} {
		got, err := os.ReadFile(filepath.Join(folder, name))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("%s holds %q, want %q (%v)", name, got, want, err)
		}
		requireMode(t, filepath.Join(folder, name), 0o600)
	}
	if entries, _ := os.ReadDir(folder); len(entries) != 3 {
		t.Fatalf("the message's folder holds %d entries, want the three files", len(entries))
	}

	before := server.count()
	if err := FetchMessageFiles(ctx, root, attachmentAgent, 7, list, server.read); err != nil || server.count() != before {
		t.Fatalf("matching files were fetched again: %d reads, %v", server.count()-before, err)
	}

	// A file that does not match is fetched again.
	if err := os.WriteFile(filepath.Join(folder, "2.pdf"), []byte("%PDF-1.7\nfixture documenT"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := FetchMessageFiles(ctx, root, attachmentAgent, 7, list, server.read); err != nil || server.count() == before {
		t.Fatalf("a changed file was not fetched again: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(folder, "2.pdf")); !bytes.Equal(got, attachmentPDF) {
		t.Fatal("the file fetched again does not hold the upload")
	}

	// The second check: a flipped byte, a wrong size and a type that the bytes do not have fail the
	// fetch, and no file of them stays.
	flipped := append([]byte(nil), attachmentText...)
	flipped[4] ^= 1
	html := []byte("<html><body>fixture</body></html>")
	for _, tc := range []struct {
		name   string
		served []byte
		file   *linkv1.MessageAttachment
	}{
		{"a flipped byte", flipped, attachmentOf(4, "notes", typeText, linkv1.AttachmentKind_ATTACHMENT_KIND_FILE, attachmentText)},
		{"a shorter file", attachmentText[:5], attachmentOf(4, "notes", typeText, linkv1.AttachmentKind_ATTACHMENT_KIND_FILE, attachmentText)},
		{"another type", html, attachmentOf(4, "a.png", typePNG, linkv1.AttachmentKind_ATTACHMENT_KIND_IMAGE, html)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := AttachmentsRoot(t.TempDir())
			server := &attachmentServer{files: map[string][]byte{attachmentID(4): tc.served}}
			err := FetchMessageFiles(t.Context(), root, attachmentAgent, 9, []*linkv1.MessageAttachment{tc.file}, server.read)
			if err == nil {
				t.Fatal("a file that does not match its message was taken")
			}
			if entries, _ := os.ReadDir(filepath.Join(root, attachmentAgent, "9")); len(entries) != 0 {
				t.Fatalf("the refused file left %d entries in the message's folder", len(entries))
			}
		})
	}
}

// The prompt holds the owner's text, one fixed text block that lists every file with its number,
// name, size, type and path, and one image block for each picture of at most 5 MiB. The check before
// the write refuses a file that changed after its fetch (s2-extras-C2).
func TestMessagePromptBlocks(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	root := AttachmentsRoot(t.TempDir())
	large := append(append([]byte(nil), attachmentPNG...), make([]byte, attachmentImageBlockLimit)...)
	list := []*linkv1.MessageAttachment{
		attachmentOf(1, "photo.png", typePNG, linkv1.AttachmentKind_ATTACHMENT_KIND_IMAGE, attachmentPNG),
		attachmentOf(2, "plan.pdf", typePDF, linkv1.AttachmentKind_ATTACHMENT_KIND_FILE, attachmentPDF),
		attachmentOf(3, "large.png", typePNG, linkv1.AttachmentKind_ATTACHMENT_KIND_IMAGE, large),
	}
	server := &attachmentServer{files: map[string][]byte{attachmentID(1): attachmentPNG, attachmentID(2): attachmentPDF, attachmentID(3): large}}
	if err := FetchMessageFiles(ctx, root, attachmentAgent, 4, list[:2], server.read); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(root, attachmentAgent, "4")
	if err := os.WriteFile(filepath.Join(folder, "3.png"), large, 0o600); err != nil {
		t.Fatal(err)
	}
	files := &messageFiles{dir: folder, list: list}

	blocks, err := promptBlocks("Look at these.", files)
	if err != nil {
		t.Fatalf("the blocks were not made: %v", err)
	}
	if len(blocks) != 3 || blocks[0]["type"] != "text" || blocks[0]["text"] != "Look at these." ||
		blocks[1]["type"] != "text" || blocks[2]["type"] != "image" {
		t.Fatalf("the prompt's blocks are %v, want the text, the list and one picture", blockTypes(blocks))
	}
	listing := blocks[1]["text"]
	for _, want := range []string{
		"1. photo.png", fmt.Sprint(len(attachmentPNG)), typePNG, filepath.Join(folder, "1.png"),
		"2. plan.pdf", fmt.Sprint(len(attachmentPDF)), typePDF, filepath.Join(folder, "2.pdf"),
		"3. large.png", fmt.Sprint(len(large)), filepath.Join(folder, "3.png"),
	} {
		if !strings.Contains(listing, want) {
			t.Fatalf("the list of files does not name %q:\n%s", want, listing)
		}
	}
	if blocks[2]["mimeType"] != typePNG || blocks[2]["data"] != base64.StdEncoding.EncodeToString(attachmentPNG) {
		t.Fatal("the picture's block does not hold the picture")
	}

	if err := FetchMessageFiles(ctx, root, attachmentAgent, 5, list[1:2], server.read); err != nil {
		t.Fatal(err)
	}
	blank, err := promptBlocks("  ", &messageFiles{dir: filepath.Join(root, attachmentAgent, "5"), list: list[1:2]})
	if err != nil || len(blank) != 1 || !strings.Contains(blank[0]["text"], "1. plan.pdf") {
		t.Fatalf("a message of blank text did not begin with the list of files: %v, %v", blockTypes(blank), err)
	}
	if plain, err := promptBlocks("Only text.", nil); err != nil || len(plain) != 1 || plain[0]["text"] != "Only text." {
		t.Fatal("a message without files is not one text block")
	}

	// The keeper's check.
	if err := os.WriteFile(filepath.Join(folder, "2.pdf"), []byte("%PDF-1.7\nfixture documenT"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := promptBlocks("Look at these.", files); err == nil {
		t.Fatal("a file that changed after its fetch reached the prompt")
	}
	if err := os.Remove(filepath.Join(folder, "2.pdf")); err != nil {
		t.Fatal(err)
	}
	if _, err := promptBlocks("Look at these.", files); err == nil {
		t.Fatal("a missing file reached the prompt")
	}
}

func blockTypes(blocks []map[string]string) []string {
	var types []string
	for _, block := range blocks {
		types = append(types, block["type"])
	}
	return types
}

// The sweep at the runner's start removes an agent's folder 30 days after its newest file was
// written, and keeps a folder with a newer file (s2-extras-C2).
func TestSweepAttachments(t *testing.T) {
	t.Parallel()
	root := AttachmentsRoot(t.TempDir())
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	old, recent := now.Add(-31*24*time.Hour), now.Add(-29*24*time.Hour)
	write := func(agent, item, name string, at time.Time) {
		t.Helper()
		dir := filepath.Join(root, agent, item)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	write("agent-old", "3", "1.png", old)
	write("agent-old", "5", "1.txt", old)
	write("agent-mixed", "3", "1.png", old)
	write("agent-mixed", "8", "1.pdf", recent)
	write("agent-new", "2", "1.bin", recent)

	if err := SweepAttachments(root, now); err != nil {
		t.Fatalf("the sweep failed: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(root, "agent-old")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the folder whose newest file is 31 days old was kept")
	}
	for _, kept := range []string{"agent-mixed/3/1.png", "agent-mixed/8/1.pdf", "agent-new/2/1.bin"} {
		if _, err := os.Lstat(filepath.Join(root, kept)); err != nil {
			t.Fatalf("the sweep removed %s of a folder with a newer file", kept)
		}
	}
	if err := SweepAttachments(filepath.Join(t.TempDir(), "missing"), now); err != nil {
		t.Fatalf("a state folder without attachments failed the sweep: %v", err)
	}
}

// The agent's folder of attachments is an additional directory of every session that the runner
// opens, resumes or loads (s2-extras-C2). Codex reads the folder without it, and would try to write
// into it (issue 2553).
func TestAttachmentsAdditionalDirectory(t *testing.T) {
	t.Parallel()
	const folder = "/state/attachments/" + attachmentAgent
	for _, harness := range []string{"", codexHarness} {
		session := &acpSession{harness: harness, setup: acpSessionSetup{Harness: harness, Attachments: folder}}
		params, ok := session.sessionParams("/work/checkout").(map[string]any)
		if !ok {
			t.Fatal("the session's parameters are not an object")
		}
		if _, named := params["additionalDirectories"]; harness == codexHarness {
			if named {
				t.Fatal("a Codex session names the folder of attached files as one to write")
			}
			continue
		}
		if got, _ := params["additionalDirectories"].([]string); len(got) != 1 || got[0] != folder {
			t.Fatalf("the session of %q names the additional directories %v", harness, params["additionalDirectories"])
		}
		without := (&acpSession{harness: harness, setup: acpSessionSetup{Harness: harness}}).sessionParams("/work/checkout").(map[string]any)
		if _, named := without["additionalDirectories"]; named {
			t.Fatalf("a session of %q without a folder names additional directories", harness)
		}
	}
}

// A prompt and a steered message with files reach the adapter as the owner's text, the list and the
// pictures, and a file that changed after its fetch fails the prompt before any byte is written
// (s2-extras-C2).
func TestAttachmentsReachTheAdapter(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	f := newRunnerFixture(t, build, 1)
	dir := f.repo(t, "lead")
	root := AttachmentsRoot(f.root)
	picture := attachmentOf(1, "photo.png", typePNG, linkv1.AttachmentKind_ATTACHMENT_KIND_IMAGE, attachmentPNG)
	document := attachmentOf(2, "plan.pdf", typePDF, linkv1.AttachmentKind_ATTACHMENT_KIND_FILE, attachmentPDF)
	server := &attachmentServer{files: map[string][]byte{attachmentID(1): attachmentPNG, attachmentID(2): attachmentPDF}}
	for item, list := range map[uint64][]*linkv1.MessageAttachment{2: {picture}, 3: {document, picture}, 4: {document}} {
		if err := FetchMessageFiles(f.ctx, root, runnerAgent, item, list, server.read); err != nil {
			t.Fatal(err)
		}
	}
	steered, err := promptBlocks("Turn left.", &messageFiles{dir: filepath.Join(root, runnerAgent, "2"), list: []*linkv1.MessageAttachment{picture}})
	if err != nil {
		t.Fatal(err)
	}
	prompted, err := promptBlocks("", &messageFiles{dir: filepath.Join(root, runnerAgent, "3"), list: []*linkv1.MessageAttachment{document, picture}})
	if err != nil {
		t.Fatal(err)
	}
	f.script(t, runnerStart, acpSteeringScript().turn(runnerGoal).mark("first-read").
		expect(acpSteerMethod, acpFields{
			"sessionId": acpFixtureSession, "prompt": steered,
			"_meta": acpFields{"steering": acpFields{"idleBehavior": "promptRequired"}},
		}).reply(acpFields{"outcome": "injected"}).
		promptReply(acpFields{"stopReason": "end_turn"}).
		expect("session/prompt", acpFields{"sessionId": acpFixtureSession, "prompt": prompted}).
		reply(acpFields{"stopReason": "end_turn"}).wait("stay"), false)
	f.start(t, runnerAgent, runnerStart, dir, nil).require(t, runnerDone)
	f.marker(t, dir, "first-read")

	f.admit(t, &linkv1.Command{Id: "steer-2", Action: &linkv1.Command_Steer{Steer: &linkv1.Steer{
		AgentId: runnerAgent, StartId: runnerStart, Turn: 1, Item: 2, Text: "Turn left.",
		Attachments: []*linkv1.MessageAttachment{picture},
	}}}, nil).require(t, runnerDone)
	f.turnEnded(t, runnerStart, 1, runnerFinished)

	f.admit(t, &linkv1.Command{Id: "prompt-3", Action: &linkv1.Command_Prompt{Prompt: &linkv1.Prompt{
		AgentId: runnerAgent, StartId: runnerStart, Turn: 3, Attachments: []*linkv1.MessageAttachment{document, picture},
	}}}, nil).require(t, runnerDone)
	f.turnEnded(t, runnerStart, 3, runnerFinished)

	// The keeper's check: the file of the next message changed after its fetch.
	if err := os.WriteFile(filepath.Join(root, runnerAgent, "4", "1.pdf"), []byte("%PDF-1.7\nfixture documenT"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.admit(t, &linkv1.Command{Id: "prompt-4", Action: &linkv1.Command_Prompt{Prompt: &linkv1.Prompt{
		AgentId: runnerAgent, StartId: runnerStart, Turn: 4, Text: "And this.", Attachments: []*linkv1.MessageAttachment{document},
	}}}, nil).require(t, linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED)
}

func TestDotenvAttachments(t *testing.T) {
	t.Parallel()
	if validAttachmentName(".env") || validAttachmentName(".env.prod") || !validAttachmentName(".env.example") {
		t.Fatal("wrong environment attachment policy")
	}
}
