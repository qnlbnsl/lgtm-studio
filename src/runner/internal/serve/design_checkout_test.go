package serve

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testgit"
)

func TestStatFileUsesTheRequestedCommit(t *testing.T) {
	t.Parallel()
	stream, worktree := start(t)
	const name = "design.pen"
	file := filepath.Join(worktree, name)
	original := []byte("Recorded design")
	if err := os.WriteFile(file, original, 0o644); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = worktree
		cmd.Env = append(testgit.Env(), "HOME="+worktree)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("Git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("add", "--", name)
	git("-c", "user.name=Owner", "-c", "user.email=owner@example.com", "commit", "-qm", "Record a design")
	commit := git("rev-parse", "HEAD")
	if err := os.WriteFile(file, []byte("Edited design"), 0o644); err != nil {
		t.Fatal(err)
	}
	stream.call(&linkv1.MachineCall{CallId: callID(1), CheckoutPath: worktree,
		Kind: &linkv1.MachineCall_StatFile{StatFile: &linkv1.StatFile{Path: name, Commit: &commit}}})
	info := stream.next(t).GetReply().GetStatFile()
	if !bytes.Equal(info.GetSha256(), sha(original)) || !info.GetReadOnly() || info.GetModifiedAt() != nil {
		t.Fatalf("The recorded design returned %v.", info)
	}
}

func TestRepeatedDesignSaveReceivesUploadAndReturnsReceipt(t *testing.T) {
	t.Parallel()
	stream, worktree := start(t)
	const name = "design.pen"
	file := filepath.Join(worktree, name)
	original := []byte("Recorded design")
	if err := os.WriteFile(file, original, 0o644); err != nil {
		t.Fatal(err)
	}
	design := bytes.Repeat([]byte("d"), 9*ChunkBytes)
	for range 2 {
		id := callID(1)
		stream.call(&linkv1.MachineCall{CallId: id, CheckoutPath: worktree,
			Kind: &linkv1.MachineCall_WriteFile{WriteFile: &linkv1.WriteFile{
				Path: name, BaseSha256: sha(original), Size: uint64(len(design)), DesignFile: true,
			}}})
		for offset := 0; offset < len(design); offset += ChunkBytes {
			stream.down <- &linkv1.ServeResponse{Down: &linkv1.ServeResponse_Bytes{Bytes: &linkv1.CallBytes{
				CallId: id, Offset: uint64(offset), Data: design[offset : offset+ChunkBytes],
			}}}
			if frame := stream.next(t); frame.GetCredit().GetChunks() != 1 {
				t.Fatalf("The runner did not credit the upload at byte %d: %v.", offset, frame)
			}
		}
		stream.down <- &linkv1.ServeResponse{Down: &linkv1.ServeResponse_End{End: &linkv1.CallEnd{CallId: id}}}
		if reply := stream.next(t).GetReply(); !bytes.Equal(reply.GetWriteFile().GetSha256(), sha(design)) {
			t.Fatalf("The runner did not acknowledge the save: %v.", reply)
		}
	}
}

func TestWorkingDesignReadCannotFollowALinkToGitMetadata(t *testing.T) {
	t.Parallel()
	stream, worktree := start(t)
	const name = "design.pen"
	if err := os.Symlink(".git", filepath.Join(worktree, name)); err != nil {
		t.Fatal(err)
	}
	stream.call(&linkv1.MachineCall{CallId: callID(1), CheckoutPath: worktree,
		Kind: &linkv1.MachineCall_ReadFile{ReadFile: &linkv1.ReadFile{Path: name, Length: 1024}}})
	if reply := stream.next(t).GetReply(); reply.GetError().GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_OUTSIDE {
		t.Fatalf("The working file read returned %v.", reply)
	}
}
