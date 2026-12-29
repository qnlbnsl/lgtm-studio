package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/designsession"
)

type testEditor struct{}

func (testEditor) Call(_ context.Context, key string, data []byte, actor, tool string, args json.RawMessage, save bool) (json.RawMessage, []byte, error) {
	switch tool {
	case "invalid":
		return nil, nil, designsession.ToolError("Unknown layer: private" + strings.Repeat("界", 340))
	case "internal":
		return nil, nil, errors.New("path to worker binary")
	case "unsupported":
		return nil, nil, designsession.ErrUnsupported
	case "read":
		return json.RawMessage(`{"layer":"private"}`), nil, nil
	}
	return json.RawMessage(`{"changed":true}`), append(data, actor...), nil
}

type designStream struct {
	*fakeStream
	root string
	t    *testing.T
}

func (s designStream) call(n int, req *linkv1.MachineCall) *linkv1.CallReply {
	s.t.Helper()
	req.CheckoutPath = s.root
	req.CallId = callID(n)
	s.fakeStream.call(req)
	r := s.next(s.t).GetReply()
	if r.GetCallId() != req.CallId {
		s.t.Fatalf("wrong reply %v", r)
	}
	return r
}
func (s designStream) prepare(n int, actor, tool, args string, base []byte) *linkv1.CallReply {
	s.t.Helper()
	return s.call(n, &linkv1.MachineCall{Kind: &linkv1.MachineCall_PrepareDesign{PrepareDesign: &linkv1.PrepareDesign{
		Path: "team.fig", Actor: actor, Tool: tool, ArgumentsJson: args, BaseSha256: base,
	}}})
}
func (s designStream) commit(n int, actor string, p *linkv1.PreparedDesign) *linkv1.CallReply {
	s.t.Helper()
	return s.call(n, &linkv1.MachineCall{Changes: true, Kind: &linkv1.MachineCall_CommitDesign{CommitDesign: &linkv1.CommitDesign{
		Path: "team.fig", Actor: actor, Token: p.Token, BaseSha256: p.BaseSha256, UpdatedSha256: p.UpdatedSha256,
	}}})
}
func (s designStream) discard(n int, actor string, p *linkv1.PreparedDesign) *linkv1.CallReply {
	s.t.Helper()
	return s.call(n, &linkv1.MachineCall{Kind: &linkv1.MachineCall_DiscardDesign{DiscardDesign: &linkv1.CommitDesign{
		Path: "team.fig", Actor: actor, Token: p.Token, BaseSha256: p.BaseSha256, UpdatedSha256: p.UpdatedSha256,
	}}})
}
func (s designStream) replace(data []byte) {
	s.t.Helper()
	if err := os.WriteFile(filepath.Join(s.root, "team.fig"), data, 0600); err != nil {
		s.t.Fatal(err)
	}
}
func (s designStream) bytes() []byte {
	s.t.Helper()
	b, err := os.ReadFile(filepath.Join(s.root, "team.fig"))
	if err != nil {
		s.t.Fatal(err)
	}
	return b
}
func TestDesignProposalGuard(t *testing.T) {
	t.Parallel()
	f, root := startWithOptions(t, Options{Designs: testEditor{}, Screen: func(data []byte) ([]byte, error) {
		return bytes.ReplaceAll(data, []byte("private"), []byte("masked")), nil
	}})
	s := designStream{f, root, t}
	initial := bytes.Repeat([]byte("f"), (1<<20)+10)
	s.replace(initial)
	read := s.prepare(1, "A", "read", "{}", nil).GetPrepareDesign()
	if read.GetToken() != "" || read.GetResultJson() != `{"layer":"masked"}` || !bytes.Equal(read.BaseSha256, sha(initial)) {
		t.Fatalf("read %v", read)
	}
	if r := s.prepare(2, "A", "write", "{}", nil); r.GetError() == nil {
		t.Fatal("worker bypassed read-only guard")
	}
	if r := s.prepare(3, "A", "unsupported", "{}", nil); r.GetError().GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED {
		t.Fatal(r)
	}
	if r := s.prepare(4, "A", "write", "{}", sha([]byte("old"))); r.GetError().GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED {
		t.Fatal(r)
	}
	p := s.prepare(5, "A", "write", "{}", read.BaseSha256).GetPrepareDesign()
	if len(p.GetToken()) != 32 || !bytes.Equal(s.bytes(), initial) {
		t.Fatal("preparation must leave checkout untouched")
	}
	if r := s.commit(6, "B", p); r.GetError() == nil {
		t.Fatal("another actor could spend the proposal")
	}
	s.replace([]byte("owner"))
	if r := s.commit(7, "A", p); r.GetError().GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED || string(s.bytes()) != "owner" {
		t.Fatal(r)
	}
	p = s.prepare(8, "B", "write", "{}", sha(s.bytes())).GetPrepareDesign()
	for range 2 {
		if r := s.commit(9, "B", p); !bytes.Equal(r.GetCommitDesign().GetSha256(), sha([]byte("ownerB"))) || string(s.bytes()) != "ownerB" {
			t.Fatal(r)
		}
	}
	if r := s.commit(10, "B", p); r.GetError() == nil {
		t.Fatal("token could be reused under a new call ID")
	}
}

func TestDesignProposalDiscard(t *testing.T) {
	t.Parallel()
	f, root := startWithOptions(t, Options{Designs: testEditor{}})
	s := designStream{f, root, t}
	s.replace([]byte("owner"))
	base := sha(s.bytes())
	a := s.prepare(1, "A", "write", "{}", base).GetPrepareDesign()
	b := s.prepare(2, "B", "write", "{}", base).GetPrepareDesign()
	if a.GetToken() == "" || b.GetToken() == "" {
		t.Fatal("Could not stage two edits")
	}
	if r := s.discard(3, "B", a); r.GetError().GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED {
		t.Fatal("Another actor could discard the proposal", r)
	}
	mismatch := &linkv1.PreparedDesign{Token: a.Token, BaseSha256: base, UpdatedSha256: b.UpdatedSha256}
	if r := s.discard(4, "A", mismatch); r.GetError().GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED {
		t.Fatal("A mismatched digest could discard the proposal", r)
	}
	// A full queue must refuse before running even an unsupported edit.
	if r := s.prepare(5, "C", "unsupported", "{}", base); r.GetError().GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_BUSY {
		t.Fatal(r)
	}
	if r := s.prepare(6, "C", "read", "{}", nil); r.GetPrepareDesign() == nil {
		t.Fatal("Outstanding edits blocked inspection", r)
	}
	for n := 7; n <= 8; n++ {
		if r := s.discard(n, "A", a); r.GetDiscardDesign() == nil {
			t.Fatal("Discard was not idempotent", r)
		}
	}
	if r := s.commit(9, "A", a); r.GetError().GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED || string(s.bytes()) != "owner" {
		t.Fatal("Discarded edit reached disk", r)
	}
	if r := s.prepare(10, "C", "write", "{}", base); r.GetPrepareDesign().GetToken() == "" {
		t.Fatal("Discard did not free a slot", r)
	}
	if r := s.commit(11, "B", b); r.GetCommitDesign() == nil || string(s.bytes()) != "ownerB" {
		t.Fatal("Discard interfered with another edit", r)
	}
}

func TestDesignProposalToolErrors(t *testing.T) {
	t.Parallel()
	f, root := startWithOptions(t, Options{Designs: testEditor{}, Screen: func(data []byte) ([]byte, error) {
		return bytes.ReplaceAll(data, []byte("private"), []byte("masked")), nil
	}})
	s := designStream{f, root, t}
	s.replace([]byte("owner"))
	base := sha(s.bytes())
	want := "Unknown layer: masked"
	want += strings.Repeat("界", (1024-len(want))/3)
	for n := 1; n <= 3; n++ {
		p := s.prepare(n, "A", "invalid", "{}", base).GetPrepareDesign()
		if p.GetToolError() != want || p.ResultJson != "" || p.Token != "" || p.UpdatedSha256 != nil || !bytes.Equal(p.BaseSha256, base) {
			t.Fatal("Tool refusal was not screened and bounded", p)
		}
	}
	if r := s.prepare(4, "A", "internal", "{}", base); r.GetError() == nil || strings.Contains(r.GetError().Detail, "worker binary") {
		t.Fatal("Worker failure leaked diagnostics", r)
	}
	if r := s.prepare(5, "A", "unsupported", "{}", base); r.GetError().GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED {
		t.Fatal(r)
	}
	if r := s.prepare(6, "A", "read", "{}", base); r.GetPrepareDesign() == nil {
		t.Fatal(r)
	}
	for n := 7; n <= 8; n++ {
		if r := s.prepare(n, "A", "write", "{}", base); r.GetPrepareDesign().GetToken() == "" {
			t.Fatal("Non-mutating operations leaked slots", r)
		}
	}
}

func TestDesignProposalExpires(t *testing.T) {
	t.Parallel()
	now := time.Now()
	f, root := startWithOptions(t, Options{Designs: testEditor{}, Now: func() time.Time { return now }})
	s := designStream{f, root, t}
	s.replace([]byte("owner"))
	p := s.prepare(1, "A", "write", "{}", sha(s.bytes())).GetPrepareDesign()
	now = now.Add(changeLimit)
	if r := s.commit(2, "A", p); r.GetError() == nil || string(s.bytes()) != "owner" {
		t.Fatal(r)
	}
}

// With the installed helper, exercise the service stream, real file exports,
// two distinct agents and a cold reopen. No browser or desktop is involved.
func TestDesignSessionOpenPencil(t *testing.T) {
	worker := os.Getenv("LGTM_TEST_OPENPENCIL_WORKER")
	if worker == "" {
		t.Skip("Set LGTM_TEST_OPENPENCIL_WORKER to the installed runner helper")
	}
	editor := designsession.New([]string{worker})
	defer editor.Close()
	f, root := startWithOptions(t, Options{Designs: editor})
	s := designStream{f, root, t}
	seed, err := os.ReadFile("../../../../design/lgtm.fig")
	if err != nil {
		t.Fatal(err)
	}
	s.replace(seed)
	// Both agents inspect the same version. Only the first save can win.
	first := s.prepare(1, "A", "list_pages", "{}", nil).GetPrepareDesign()
	second := s.prepare(2, "B", "list_pages", "{}", nil).GetPrepareDesign()
	if !bytes.Equal(first.GetBaseSha256(), sha(seed)) || !bytes.Equal(second.GetBaseSha256(), sha(seed)) {
		t.Fatal("agents read different starting files")
	}
	a := s.prepare(3, "A", "create_page", `{"name":"Orders"}`, first.BaseSha256).GetPrepareDesign()
	b := s.prepare(4, "B", "create_page", `{"name":"Billing"}`, second.BaseSha256).GetPrepareDesign()
	if a.GetToken() == "" || b.GetToken() == "" || !bytes.Equal(seed, s.bytes()) {
		t.Fatal("an agent saved before confirmation")
	}
	if result := s.commit(5, "A", a); !bytes.Equal(result.GetCommitDesign().GetSha256(), sha(s.bytes())) {
		t.Fatal(result)
	}
	if r := s.commit(6, "B", b); r.GetError().GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED {
		t.Fatal(r)
	}
	// Re-read after the conflict, then reapply only B's intended edit.
	current := s.prepare(7, "B", "list_pages", "{}", nil).GetPrepareDesign()
	if !bytes.Equal(current.GetBaseSha256(), sha(s.bytes())) || !strings.Contains(current.ResultJson, "Orders") || strings.Contains(current.ResultJson, "Billing") {
		t.Fatalf("the losing proposal escaped: %v", current)
	}
	b = s.prepare(8, "B", "create_page", `{"name":"Billing"}`, current.BaseSha256).GetPrepareDesign()
	if b.GetToken() == "" {
		t.Fatal("retry failed")
	}
	if result := s.commit(9, "B", b); !bytes.Equal(result.GetCommitDesign().GetSha256(), sha(s.bytes())) {
		t.Fatal(result)
	}
	if err := editor.Close(); err != nil {
		t.Fatal(err)
	}
	cold := designsession.New([]string{worker})
	defer cold.Close()
	data, _, err := cold.Call(t.Context(), "cold", s.bytes(), "reader", "list_pages", json.RawMessage("{}"), false)
	if err != nil {
		t.Fatal(err)
	}
	var result struct{ Pages []struct{ Name string } }
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	n := len(result.Pages)
	if n < 2 || result.Pages[n-2].Name != "Orders" || result.Pages[n-1].Name != "Billing" {
		t.Fatalf("reopened %s", data)
	}
}
