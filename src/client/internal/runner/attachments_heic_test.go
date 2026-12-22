package runner

import (
	"bytes"
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestHEICAttachments(t *testing.T) {
	// Serial. This case changes the process environment.
	// The copied test binary implements the actual guard and keeps its fixture files separate.
	const child = "LGTM_TEST_HEIC_CHILD=1"
	if os.Getenv("LGTM_TEST_HEIC_CHILD") == "" {
		fixture := newGuardFixture(t)
		cmd := exec.CommandContext(t.Context(), fixture.path("helper"), "-test.run=^TestHEICAttachments$", "-test.v")
		cmd.Env = append(os.Environ(), child)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("the guarded attachment cases failed: %v\n%s", err, output)
		}
		return
	}

	const jpeg = "\xff\xd8\xfffixture picture"
	const writeJPEG = `printf '\377\330\377fixture picture' > "$output"` + "\n"
	for _, tc := range []struct {
		name, script string
		kept, inline bool
	}{
		{"converted", writeJPEG, true, true},
		{"file only", writeJPEG + `dd if=/dev/zero bs=1048576 count=5 >> "$output" 2>/dev/null`, true, false},
		{"missing", "", false, false},
		{"nonzero exit", writeJPEG + "exit 1", false, false},
		{"wrong type", `printf 'not a picture' > "$output"`, false, false},
		{"write limit", writeJPEG + `if dd if=/dev/zero bs=1048576 seek=100 count=1 of="$output" 2>/dev/null; then
    : > "${input%/*}/over-limit"
fi
exit 1`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Serial. This case changes the process environment.
			bin := t.TempDir()
			t.Setenv("PATH", bin)
			tool, checkArgs := "heif-convert", `test "$#" -eq 2 || exit 2; input=$1; output=$2`
			if runtime.GOOS == "darwin" {
				tool, checkArgs = "sips", `test "$#" -eq 6 && test "$1 $2 $3 $5" = '-s format jpeg --out' || exit 2; input=$4; output=$6`
			}
			if tc.script != "" {
				script := "#!/bin/sh\nPATH=/usr/bin:/bin\n" + checkArgs + `
test -f guard.json || exit 2
: > "${input%/*}/converter-ran"
` + tc.script + "\n"
				if err := os.WriteFile(filepath.Join(bin, tool), []byte(script), 0o700); err != nil {
					t.Fatal(err)
				}
			}

			root := AttachmentsRoot(claimTestRoot(t))
			original := []byte("\x00\x00\x00\x18ftypheicfixture")
			photo := attachmentOf(1, "photo.heic", "image/heic", linkv1.AttachmentKind_ATTACHMENT_KIND_FILE, original)
			server := &attachmentServer{files: map[string][]byte{photo.GetAttachmentId(): original}}
			list := []*linkv1.MessageAttachment{photo}
			if err := FetchMessageFiles(t.Context(), root, attachmentAgent, 1, list, server.read); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(root, attachmentAgent, "1")
			source, converted := filepath.Join(dir, "1.bin"), filepath.Join(dir, "1.jpg")
			if got, err := os.ReadFile(source); err != nil || !bytes.Equal(got, original) {
				t.Fatalf("the source changed: %v", err)
			}
			if tc.script != "" && os.Remove(filepath.Join(dir, "converter-ran")) != nil {
				t.Error("the stand-in did not run with the guard and the expected command arguments")
			}
			if tc.kept {
				if info, err := os.Stat(converted); err != nil || info.Mode().Perm() != 0o600 {
					t.Fatalf("the converted picture was not published with mode 0600: %v, %v", info, err)
				}
			} else if _, err := os.Lstat(converted); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("a failed conversion left a published picture: %v", err)
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 1+btoi(tc.kept) {
				t.Fatalf("the conversion left unexpected files: %v, %v", entries, err)
			}

			blocks, err := promptBlocks("", &messageFiles{dir: dir, list: list})
			if err != nil || len(blocks) != 1+btoi(tc.inline) {
				t.Fatalf("the prompt has block types %v: %v", blockTypes(blocks), err)
			}
			listing := blocks[0]["text"]
			if tc.kept && !strings.Contains(listing, "image/jpeg: "+converted) {
				t.Fatalf("the listing does not name the converted picture: %s", listing)
			}
			if !tc.kept && !strings.Contains(listing, "image/heic: "+source+" (sent as a file)") {
				t.Fatalf("the listing does not explain the fallback: %s", listing)
			}
			if tc.inline && (blocks[1]["mimeType"] != "image/jpeg" || blocks[1]["data"] != base64.StdEncoding.EncodeToString([]byte(jpeg))) {
				t.Fatal("the image block does not contain the converted picture")
			}
		})
	}
}

func btoi(value bool) int {
	if value {
		return 1
	}
	return 0
}
