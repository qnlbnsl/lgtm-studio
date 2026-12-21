package machinecalls

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/addonpkg"
)

func TestAddonFolderUsesOnlySelectedMachine(t *testing.T) {
	t.Parallel()
	hub := NewHub(Limits{})
	other, _, cancelOther := serveStream(t, hub, "other")
	defer cancelOther()
	remote, _, cancel := serveStream(t, hub, "chosen")
	defer cancel()
	const folder = "~/dashboard"
	if _, err := hub.AddonFolder(t.Context(), "offline", folder, "", ""); connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("offline: %v", err)
	}
	if _, err := hub.AddonFolder(t.Context(), "chosen", folder, "control", "Example"); connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatalf("control: %v", err)
	}
	raw, err := addonpkg.CreateTemplateBytes(t.Context(), filepath.Join(t.TempDir(), "fixture"), "dashboard", "Example")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		kind, name string
		data       []byte
		size       int
		code       connect.Code
	}{
		{"dashboard", "Example", raw, len(raw), 0},
		{"", "", raw, len(raw), 0},
		{"", "", nil, 0, connect.CodeUnimplemented},
		{"", "", raw, len(raw) + 1, connect.CodeDataLoss},
		{"", "", []byte("{}"), 2, connect.CodeInvalidArgument},
	} {
		done := make(chan error, 1)
		go func() {
			manifest, err := hub.AddonFolder(t.Context(), "chosen", folder, tc.kind, tc.name)
			if err == nil && manifest.GetName() != "Example" {
				t.Error("lost the checked manifest")
			}
			done <- err
		}()
		call := remote.next(t).GetCall()
		req := call.GetAddonFolder()
		if req.GetFolder() != folder || req.TemplateKind != tc.kind || req.Name != tc.name || call.Changes != (tc.kind != "") || call.CheckoutPath != "" {
			t.Fatalf("unexpected call: %v", call)
		}
		reply := &linkv1.CallReply{CallId: call.CallId, Result: &linkv1.CallReply_AddonFolder{AddonFolder: &linkv1.AddonFolderReply{Size: uint64(tc.size)}}}
		if tc.data == nil {
			reply.Result = &linkv1.CallReply_Error{Error: &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED, Detail: "private detail"}}
		}
		remote.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Reply{Reply: reply}})
		if tc.data != nil {
			remote.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Bytes{Bytes: &linkv1.CallBytes{CallId: call.CallId, Data: tc.data}}})
			remote.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_End{End: &linkv1.CallEnd{CallId: call.CallId}}})
		}
		select {
		case err := <-done:
			if (err == nil) != (tc.code == 0) || err != nil && (connect.CodeOf(err) != tc.code || strings.Contains(err.Error(), "private detail")) {
				t.Fatalf("expected %s, got %v", tc.code, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no folder result")
		}
	}
	other.quiet(t, "the other machine should receive no call")
}
