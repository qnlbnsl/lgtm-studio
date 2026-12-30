package linktest

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// TestStageTwoAttachmentsReachAgent is the paired half of E6. The resized JPEG enters through the
// owner interface with its original size. The website's check owns resizing and opening pictures.
func TestStageTwoAttachmentsReachAgent(t *testing.T) {
	t.Parallel()
	const message = "Please read the four attachments."
	const finished = "The attachment turn finished."
	f := newStageTwoAttachmentFixture(t)
	f.planMu.Lock()
	f.plan7 = func(_ int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		config.Turns = [][]sprintSevenAction{
			{sevenText("The goal arrived.")},
			{sevenCall(sprintSevenCall{Server: stageTwoExtrasServer, Tool: "read_attachment",
				Arguments: map[string]any{"name": "3.pdf"}}), sevenText(finished)},
		}
		return config
	}
	f.planMu.Unlock()
	lead, start, _ := f.createLead(t, "Send files to the stand-in.")
	f.idle(t, lead)
	files := stageTwoSampleAttachments(t)
	var uploaded []*webv1.Attachment
	var ids []string
	for _, file := range files {
		record := f.upload(t, lead, file)
		uploaded = append(uploaded, record)
		ids = append(ids, record.GetId())
	}
	sent, err := f.sendFiles(t, lead, message, ids...)
	if err != nil {
		t.Errorf("The server refused the message with four attachments: %v.", err)
		return
	}
	items := f.waitThread(t, lead, "the attachment turn to finish or fail", func(items []*webv1.ThreadItem) bool {
		return sprintSixItem(items, sprintSixAgentText(sent.GetTurn(), finished)) != nil || attachmentNotDelivered(items, sent)
	})
	if attachmentNotDelivered(items, sent) {
		t.Errorf("The runner did not deliver the four attachments to the stand-in.")
	}
	read := fmt.Sprintf("Attachment digest %x.", sha256.Sum256(files[2].data))
	if sprintSixItem(items, sprintSixAgentText(sent.GetTurn(), read)) == nil {
		t.Errorf("The stand-in did not report reading the PDF through its additional directory.")
	}

	journal := f.journal(t, start)
	opening := sprintSevenOpening(t, journal)
	var session struct {
		CWD                   string   `json:"cwd"`
		AdditionalDirectories []string `json:"additionalDirectories"`
	}
	if err := json.Unmarshal(opening.Params, &session); err != nil {
		t.Errorf("The stand-in received invalid session parameters: %v.", err)
	}
	root := filepath.Join(f.opts.StateDir, "attachments")
	agentDir := filepath.Join(root, lead)
	dir := filepath.Join(agentDir, strconv.FormatUint(sent.GetItem(), 10))
	relative, err := filepath.Rel(session.CWD, dir)
	if !slices.Contains(session.AdditionalDirectories, agentDir) || err != nil || filepath.IsLocal(relative) {
		t.Errorf("The stand-in's session does not name the agent's attachment directory outside its worktree.")
	}
	for _, path := range []string{root, agentDir, dir} {
		if info, err := os.Lstat(path); err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
			t.Errorf("The attachment directory %q is missing or has the wrong mode: %v (%v).", path, info, err)
		}
	}
	prompts := sprintSixCalls(journal, "session/prompt")
	var blocks []stageTwoAttachmentBlock
	if len(prompts) == 2 {
		blocks = attachmentPrompt(t, prompts[1])
	}
	if len(blocks) != 4 || blocks[0].Type != "text" || blocks[0].Text != message || blocks[1].Type != "text" {
		t.Errorf("The stand-in received %d prompts and %d message blocks, want the owner's text, a file list and two images.", len(prompts), len(blocks))
		blocks = nil
	}
	for i, file := range files {
		path := filepath.Join(dir, fmt.Sprintf("%d%s", i+1, file.ext))
		checkAttachmentDiskFile(t, path, file.data)
		wantLine := fmt.Sprintf("%d. %s, %d bytes, %s: %s", i+1, file.name, len(file.data), file.mediaType, path)
		if blocks != nil && !slices.Contains(strings.Split(blocks[1].Text, "\n"), wantLine) {
			t.Errorf("The stand-in's file list lacks the entry for %q.", file.name)
		}
		if blocks != nil && i < 2 {
			block := blocks[i+2]
			if block.Type != "image" || block.Media != file.mediaType || !bytes.Equal(block.Image, file.data) {
				t.Errorf("The stand-in did not receive the uploaded %q as an image block.", file.name)
			}
		}
	}

	checkThread := func(items []*webv1.ThreadItem) {
		item := sprintSixItem(items, func(item *webv1.ThreadItem) bool { return item.GetNumber() == sent.GetItem() })
		records := item.GetAttachments()
		if !sprintSixUser(message)(item) || len(records) != len(files) {
			t.Errorf("The thread's user item did not keep the original text and four attachment records.")
			return
		}
		for i, record := range records {
			file := files[i]
			if !proto.Equal(uploaded[i], record) || record.GetName() != file.name || record.GetSize() != uint64(len(file.data)) ||
				record.GetKind() != file.kind || record.GetMediaType() != file.mediaType ||
				record.GetResizedFromBytes() != uploadedValue(file.resizedFrom) {
				t.Errorf("The thread's attachment record for %q is %v.", file.name, record)
			}
		}
	}
	checkThread(items)
	f.server.Restart(t)
	checkThread(f.thread(t, lead))
	for i, id := range ids[:2] {
		part, err := f.readPart(t, id, 0)
		if err != nil || part.GetMediaType() != files[i].mediaType || part.GetSize() != uint64(len(files[i].data)) || !bytes.Equal(part.GetData(), files[i].data) {
			t.Errorf("The owner could not read the same %q after the server restart: %v.", files[i].name, err)
		}
	}
}

// TestStageTwoAttachmentsRejectInvalid is the paired half of E7. The relay alters one byte on the
// way to the real runner, and a timestamp in the disposable database controls the sweep's age.
func TestStageTwoAttachmentsRejectInvalid(t *testing.T) {
	t.Parallel()
	f := newStageTwoAttachmentFixture(t)
	lead, start, _ := f.createLead(t, "Check each attachment before it is used.")
	f.idle(t, lead)

	masquerade := stageTwoAttachmentFile{name: "../../a.png", declared: "image/png", data: []byte("<!doctype html><title>Attachment</title>")}
	html := f.upload(t, lead, masquerade)
	if html.GetName() != "a.png" || html.GetMediaType() != "text/html" || html.GetKind() != webv1.AttachmentKind_ATTACHMENT_KIND_FILE {
		t.Errorf("The server stored the disguised HTML as %v, want a file named a.png with type text/html.", html)
	}
	if sent, err := f.sendFiles(t, lead, "", html.GetId()); err != nil {
		t.Errorf("The server refused a blank-text message with a file: %v.", err)
	} else {
		items := f.waitThread(t, lead, "the disguised HTML turn to finish or fail", func(items []*webv1.ThreadItem) bool {
			return sprintSixItem(items, sprintSixAgentText(sent.GetTurn(), sprintSixAnswer)) != nil || attachmentNotDelivered(items, sent)
		})
		item := sprintSixItem(items, func(item *webv1.ThreadItem) bool { return item.GetNumber() == sent.GetItem() })
		if records := item.GetAttachments(); len(records) != 1 || !proto.Equal(records[0], html) {
			t.Errorf("The thread did not keep the disguised HTML as the uploaded file record.")
		}
		prompts := sprintSixCalls(f.journal(t, start), "session/prompt")
		if len(prompts) != 2 {
			t.Errorf("The stand-in received %d prompts through the HTML message, want 2.", len(prompts))
		} else if blocks := attachmentPrompt(t, prompts[1]); len(blocks) != 1 || blocks[0].Type != "text" || !strings.Contains(blocks[0].Text, "a.png") {
			t.Errorf("The disguised HTML did not reach the stand-in as one file-list block.")
		}
	}

	limit, err := f.createUpload(t, lead, "limit.txt", "text/plain", attachmentFileBytes, nil)
	if err != nil {
		t.Errorf("The server refused an upload declared as exactly 100 mebibytes: %v.", err)
	} else {
		_, err = f.putPart(t, limit, 1, []byte("wrong offset"))
		checkAttachmentRefusal(t, err, "The part does not match the upload.")
		// PutAttachmentPart checks the offset and declared size before writing bytes. Seed the
		// counter one byte from the limit so the test need not upload 100 mebibytes first.
		if _, err := f.db.Exec(t.Context(), "UPDATE attachments SET received = size - 1 WHERE id = $1", limit); err != nil {
			t.Fatal(err)
		}
		_, err = f.putPart(t, limit, attachmentFileBytes-1, []byte("xx"))
		checkAttachmentRefusal(t, err, "The part does not match the upload.")
		if count := scalar[int](t, f.db, "SELECT count(*) FROM attachment_parts WHERE attachment_id=$1", limit); count != 0 {
			t.Errorf("The rejected upload stored %d parts.", count)
		}
		_, err = f.sendFiles(t, lead, "Keep the incomplete upload out of the thread.", limit)
		checkAttachmentRefusal(t, err, "An attachment is not ready to send.")
	}

	f.idle(t, lead)
	corrupt := f.upload(t, lead, stageTwoAttachmentFile{name: "corrupt.txt", declared: "text/plain", data: []byte("Attachment integrity example.")})
	flipped := new(atomic.Bool)
	attachmentFaults.Store(corrupt.GetId(), flipped)
	t.Cleanup(func() { attachmentFaults.Delete(corrupt.GetId()) })
	before := len(sprintSixCalls(f.journal(t, start), "session/prompt"))
	sent, err := f.sendFiles(t, lead, "Reject the changed part.", corrupt.GetId())
	if err != nil {
		t.Errorf("The server refused the message before the runner could check its part: %v.", err)
	} else {
		items := f.waitThread(t, lead, "the corrupt attachment to fail or receive an answer", func(items []*webv1.ThreadItem) bool {
			return attachmentNotDelivered(items, sent) || sprintSixItem(items, sprintSixAgentText(sent.GetTurn(), sprintSixAnswer)) != nil
		})
		if !flipped.Load() || !attachmentNotDelivered(items, sent) {
			t.Errorf("The corrupted reply did not produce the message-not-delivered note (part flipped: %t).", flipped.Load())
		}
		if after := len(sprintSixCalls(f.journal(t, start), "session/prompt")); after != before {
			t.Errorf("The stand-in received %d new prompts after the fetched bytes changed.", after-before)
		}
	}

	foreign := f.upload(t, lead, stageTwoAttachmentFile{name: "foreign.txt", declared: "text/plain", data: []byte("Belongs to the first agent.")})
	checkout, _, _ := gitCheckout(t)
	repository := requireAddReply(t, addFolder(t.Context(), f.projects, f.id, newPairedID(), checkout), f.id, checkout).GetRepository().GetId()
	other := f.createLeadOn(t, repository, "Use a second agent for the ownership check.", nil)
	f.idle(t, other)
	_, err = f.sendFiles(t, other, "Check the attachment's owner.", foreign.GetId())
	checkAttachmentRefusal(t, err, "An attachment is not ready to send.")

	if _, err := f.db.Exec(t.Context(), "UPDATE attachments SET created_at = transaction_timestamp() - interval '25 hours' WHERE id IN ($1, $2)", foreign.GetId(), html.GetId()); err != nil {
		t.Fatal(err)
	}
	f.server.Restart(t) // The sweep runs at startup with the production age limit.
	waitFor(t, 5*time.Second, "the sweep to remove the aged unsent attachment", func() bool {
		_, err := f.readPart(t, foreign.GetId(), 0)
		if err != nil && connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("Reading the aged unsent attachment returned %v, want not_found.", err)
		}
		return err != nil
	})
	if _, err := f.readPart(t, html.GetId(), 0); err != nil {
		t.Errorf("The sweep removed an aged attachment that belongs to a message: %v.", err)
	}
}

func attachmentNotDelivered(items []*webv1.ThreadItem, sent *webv1.SendMessageResponse) bool {
	return sprintSixItem(items, func(item *webv1.ThreadItem) bool {
		return item.GetTurn() == sent.GetTurn() && item.GetNote().GetKind() == webv1.ThreadNoteKind_THREAD_NOTE_KIND_MESSAGE_NOT_DELIVERED
	}) != nil
}

func checkAttachmentRefusal(t *testing.T, err error, message string) {
	t.Helper()
	var refusal *connect.Error
	if !errors.As(err, &refusal) || refusal.Code() != connect.CodeFailedPrecondition || refusal.Message() != message {
		t.Errorf("The request returned %v, want failed_precondition with %q.", err, message)
	}
}

func uploadedValue(value *uint64) uint64 {
	if value == nil {
		return 0
	}
	return *value
}

func stageTwoSampleAttachments(t *testing.T) []stageTwoAttachmentFile {
	t.Helper()
	var picture, photo bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(&photo, image.NewRGBA(image.Rect(0, 0, 2048, 1365)), &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	var pdf bytes.Buffer
	pdf.WriteString("%PDF-1.7\n%")
	pdf.Write(bytes.Repeat([]byte("a"), attachmentPartBytes))
	pdf.WriteString("\n%%EOF\n")
	imageKind, fileKind := webv1.AttachmentKind_ATTACHMENT_KIND_IMAGE, webv1.AttachmentKind_ATTACHMENT_KIND_FILE
	originalSize := uint64(3 * attachmentPartBytes)
	return []stageTwoAttachmentFile{
		{name: "picture.png", declared: "image/png", mediaType: "image/png", ext: ".png", kind: imageKind, data: picture.Bytes()},
		{name: "photo.jpg", declared: "image/jpeg", mediaType: "image/jpeg", ext: ".jpg", kind: imageKind, data: photo.Bytes(), resizedFrom: &originalSize},
		{name: "document.pdf", declared: "application/pdf", mediaType: "application/pdf", ext: ".pdf", kind: fileKind, data: pdf.Bytes()},
		{name: "drawing.svg", declared: "image/svg+xml", mediaType: "text/plain", ext: ".txt", kind: fileKind, data: []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="2" height="2"></svg>`)},
	}
}

// checkStageTwoAttachmentsStandIn checks the scripted reader without starting the runner or database.
func checkStageTwoAttachmentsStandIn(t *testing.T) {
	t.Parallel()
	const finished = "The attachment turn finished."
	root := t.TempDir()
	file := []byte("A file found through the additional directory.\n")
	if err := os.Mkdir(filepath.Join(root, "2"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "2", "3.pdf"), file, 0o600); err != nil {
		t.Fatal(err)
	}
	standIn := buildSprintSixStandIn(t, t.TempDir())
	config := sprintSevenControlConfig([]sprintSevenAction{
		sevenCall(sprintSevenCall{Server: stageTwoExtrasServer, Tool: "read_attachment", Arguments: map[string]any{"name": "3.pdf"}}),
		sevenText(finished),
	})
	d := startSprintSevenDriver(t, standIn, config, nil)
	d.result(d.send("initialize", map[string]any{"protocolVersion": 1}), new(json.RawMessage))
	params := sprintFiveSessionNew("/fixture/checkout")
	params["additionalDirectories"] = []string{root}
	d.result(d.send("session/new", params), new(json.RawMessage))
	id := d.send("session/prompt", map[string]any{"sessionId": sprintSixSession, "prompt": []map[string]string{
		{"type": "text", "text": "Read the file."}, {"type": "image", "mimeType": "image/png", "data": "AQI="},
	}})
	d.startReport(t)
	d.chunk(fmt.Sprintf("Attachment digest %x.\n", sha256.Sum256(file)))
	d.chunk(finished)
	if d.stopReason(id) != "end_turn" {
		t.Fatal("The stand-in did not end the attachment turn.")
	}
	journal := readSprintSixJournal(t, filepath.Join(filepath.Dir(d.marks), "journal"))
	prompts := sprintSixCalls(journal, "session/prompt")
	if len(prompts) != 1 {
		t.Fatalf("The stand-in journal has %d prompt frames, want 1.", len(prompts))
	}
	blocks := attachmentPrompt(t, prompts[0])
	if len(blocks) != 2 || blocks[0].Text != "Read the file." || blocks[1].Media != "image/png" || !bytes.Equal(blocks[1].Image, []byte{1, 2}) {
		t.Errorf("The journal did not keep the text and image blocks of the prompt.")
	}
}
