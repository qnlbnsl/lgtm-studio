package serve

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/addonpkg"
)

func addonRequest(id int, folder, kind, name string) *linkv1.MachineCall {
	return &linkv1.MachineCall{CallId: callID(id), Changes: kind != "", Kind: &linkv1.MachineCall_AddonFolder{
		AddonFolder: &linkv1.AddonFolder{Folder: folder, TemplateKind: kind, Name: name},
	}}
}

func receiveAddon(t *testing.T, stream *fakeStream, req *linkv1.MachineCall) []byte {
	t.Helper()
	stream.call(req)
	reply := stream.next(t).GetReply()
	if reply.GetCallId() != req.CallId || reply.GetAddonFolder() == nil {
		t.Fatalf("missing add-on reply: %v", reply)
	}
	var data []byte
	for {
		frame := stream.next(t)
		if end := frame.GetEnd(); end != nil {
			if end.Error != nil || end.CallId != req.CallId || uint64(len(data)) != reply.GetAddonFolder().Size {
				t.Fatalf("incomplete manifest: %v after %d bytes", end, len(data))
			}
			return data
		}
		chunk := frame.GetBytes()
		if chunk.GetCallId() != req.CallId || chunk.GetOffset() != uint64(len(data)) || len(chunk.GetData()) > ChunkBytes {
			t.Fatal("invalid manifest chunk")
		}
		data = append(data, chunk.Data...)
	}
}

func TestAddonFolderTemplateReceiptAndRefresh(t *testing.T) {
	t.Parallel()
	stream, _ := start(t)
	folder := filepath.Join(t.TempDir(), "widget")
	req := addonRequest(1, folder, "widget", "Active requests")
	created := receiveAddon(t, stream, req)
	m, err := addonpkg.Parse(created)
	if err != nil || m.GetName() != "Active requests" || m.GetKind() != "widget" {
		t.Fatalf("invalid template: %v, %v", m, err)
	}
	path := filepath.Join(folder, "addon.json")
	// Exceed the ordinary 64 KiB link frame and ensure a fresh read observes
	// edits even while the template receipt remains available.
	changed := append(bytes.ReplaceAll(created, []byte("Active requests"), []byte("Recent requests")), bytes.Repeat([]byte(" "), 3*ChunkBytes)...)
	if err := os.WriteFile(path, changed, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "private.txt"), []byte("stays here"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := receiveAddon(t, stream, addonRequest(2, folder, "", "")); !bytes.Equal(got, changed) {
		t.Fatal("refresh did not send exactly the current manifest")
	}
	if got := receiveAddon(t, stream, req); !bytes.Equal(got, created) {
		t.Fatal("replay lost its receipt")
	}
	stream.call(addonRequest(3, folder, "dashboard", "New dashboard"))
	if stream.next(t).GetReply().GetError() == nil {
		t.Fatal("created a template in a non-empty folder")
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, changed) {
		t.Fatal("repeated creation modified the package")
	}
}

func TestAddonFolderRejectsUnsafeRequests(t *testing.T) {
	t.Parallel()
	state := t.TempDir()
	opts := Options{Screen: func(data []byte) ([]byte, error) {
		return bytes.ReplaceAll(data, []byte("Sensitive"), []byte("***")), nil
	}}
	opts.Locator.StateDir = state
	stream, _ := startWithOptions(t, opts)
	root := t.TempDir()
	folder := filepath.Join(root, "example")
	request := addonRequest(1, folder, "widget", "Example")
	request.Changes = false
	for _, req := range []*linkv1.MachineCall{
		request, addonRequest(2, filepath.Join(state, "widget"), "widget", "Example"),
		addonRequest(3, root+"/../other", "widget", "Example"), addonRequest(4, folder, "control", "Example"),
		addonRequest(5, "relative", "widget", "Example"), addonRequest(6, folder, "", "Unexpected"),
	} {
		stream.call(req)
		if stream.next(t).GetReply().GetError() == nil {
			t.Fatalf("unsafe request succeeded: %v", req)
		}
	}
	for _, dir := range []string{state, root} {
		if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
			t.Fatal("a refused request wrote files")
		}
	}
	manifest, err := addonpkg.CreateTemplateBytes(t.Context(), folder, "widget", "Sensitive")
	if err != nil {
		t.Fatal(err)
	}
	escaped := bytes.ReplaceAll(manifest, []byte("Sensitive"), []byte(`Sensitiv\u0065`))
	if err := os.WriteFile(filepath.Join(folder, "addon.json"), escaped, 0600); err != nil {
		t.Fatal(err)
	}
	stream.call(addonRequest(7, folder, "", ""))
	if stream.next(t).GetReply().GetError().GetDetail() != detailScreen {
		t.Fatal("the manifest was not screened after decoding")
	}
}

func TestAddonPathUsesMachineHomeAndRejectsPrivateAliases(t *testing.T) {
	// Serial. This case changes the process environment.
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	state := filepath.Join(home, "state")
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	if got := addonPath("~/widget", state); got != filepath.Join(home, "widget") {
		t.Fatalf("wrong home: %q", got)
	}
	alias := filepath.Join(home, "alias")
	if err := os.Symlink(state, alias); err != nil {
		t.Skip("symbolic links unavailable")
	}
	if got := addonPath(filepath.Join(alias, "widget"), state); got != "" {
		t.Fatal("accepted an alias of Studio's private data")
	}
}
