package link

import (
	"bytes"
	"net/http"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
)

// TestFindAttachedFolderCall holds issue 1977 and review M1: the call beside the stream names the
// attached folder that the server holds for the calling machine at a resolved path, with its stored
// mark, and nothing at another path or for another machine's folder. A path that is not clean and
// absolute, and a call without the current token, are refused.
func TestFindAttachedFolderCall(t *testing.T) {
	f := newHandshakeFixture(t, handshakeFixtureOptions{})
	unary := f.route()
	client := f.wire(t, handshakeWireOptions{wrap: func(open http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.URL.Path == linkv1connect.LinkServiceOpenProcedure {
				open.ServeHTTP(w, req)
				return
			}
			unary.ServeHTTP(w, req)
		})
	}})
	machine, key := f.register(t, "folder fixture")
	f.approve(t, machine.ID)
	other := f.machine(t, bytes.Repeat([]byte{9}, 32), "another machine")
	peer := startHandshake(t, client, nil)
	hello := helloFrame(machine.ID, LinkRevision, 1)
	sendHandshake(t, peer, hello)
	challenge := requireChallenge(t, peer, f.serverKey, hello.GetHello())
	sendHandshake(t, peer, proofFrame(key, hello.GetHello(), challenge))
	token := requireWelcome(t, peer).GetConnectionToken()

	const folder, mark = "0b6a9b4e-3f1c-4d2a-9c11-5e7f00a1b2c3", "0123456789abcdef0123456789abcdef"
	outboxFixtureExec(t, f.obs, `
CREATE TABLE repository_folders (id text PRIMARY KEY, machine_id text, resolved_path text, first_commit text,
    attachment_mark text)`)
	outboxFixtureExec(t, f.obs, `
INSERT INTO repository_folders VALUES ($1, $2, '/work/checkout', NULL, $3),
    ('7c1d2e3f-4a5b-4c6d-8e7f-901a2b3c4d5e', $4, '/work/elsewhere', NULL, $3)`, folder, machine.ID, mark, other.ID)
	find := func(token, path string) (*linkv1.FolderTarget, error) {
		t.Helper()
		req := connect.NewRequest(&linkv1.FindAttachedFolderRequest{ResolvedPath: path})
		req.Header().Set("Lgtm-Link-Token", token)
		reply, err := client.FindAttachedFolder(t.Context(), req)
		if err != nil {
			return nil, err
		}
		return reply.Msg.GetAttached(), nil
	}

	attached, err := find(token, "/work/checkout")
	if err != nil || attached.GetKind() != linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED ||
		attached.GetFolderId() != folder || attached.GetAttachmentMark() != mark {
		t.Fatalf("the saved folder was named %v (%v), want the row and its stored mark", attached, err)
	}
	for _, path := range []string{"/work/checkout/sub", "/work/elsewhere"} {
		if attached, err := find(token, path); err != nil || attached != nil {
			t.Errorf("the path %s named %v (%v), want none", path, attached, err)
		}
	}
	for _, path := range []string{"", "work/checkout", "/work/checkout/", "/work/../work/checkout"} {
		if _, err := find(token, path); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("the path %q gave %v, want invalid_argument", path, err)
		}
	}
	if _, err := find("not-the-token", "/work/checkout"); err == nil {
		t.Error("a call without the current token was answered")
	}
}
