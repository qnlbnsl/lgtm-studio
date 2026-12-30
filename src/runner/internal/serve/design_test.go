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
	"testing/synctest"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/designroom"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/designsession"
)

type testEditor struct{ *designroom.Manager }

func (e testEditor) Prepare(ctx context.Context, c *checkout.Checkout, req *linkv1.PrepareDesign) ([]byte, json.RawMessage, *designroom.Proposal, error) {
	f, err := c.ReadDesign(req.Path)
	if err != nil {
		return nil, nil, nil, err
	}
	if len(req.BaseSha256) > 0 && !bytes.Equal(req.BaseSha256, f.Info.Sha256) {
		return nil, nil, nil, designChanged()
	}
	result, update, err := e.Call(ctx, req.Path, f.Data, req.Actor, req.Tool, json.RawMessage(req.ArgumentsJson), len(req.BaseSha256) > 0)
	var proposal *designroom.Proposal
	if update != nil {
		proposal = &designroom.Proposal{Data: update}
	}
	return f.Info.Sha256, result, proposal, err
}
func (e testEditor) Commit(ctx context.Context, c *checkout.Checkout, req *linkv1.CommitDesign, p *designroom.Proposal) error {
	_, err := c.WriteFile(&linkv1.WriteFile{Path: req.Path, BaseSha256: req.BaseSha256, Size: uint64(len(p.Data)), DesignFile: true}, p.Data)
	return err
}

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

// Delay both workers longer than the grace period for a pending save.
type delayedDesignEditor struct{ testEditor }

func (e delayedDesignEditor) Prepare(ctx context.Context, c *checkout.Checkout, req *linkv1.PrepareDesign) ([]byte, json.RawMessage, *designroom.Proposal, error) {
	if req.Actor == "A" || req.Actor == "B" {
		time.Sleep(2 * designProposalWait)
	}
	return e.testEditor.Prepare(ctx, c, req)
}

func TestDesignProposalQueue(t *testing.T) {
	t.Parallel()
	_, root := start(t)
	locator := checkout.Locator{Workspace: filepath.Dir(filepath.Dir(root))}
	opened, err := locator.Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	for _, action := range []string{"commit", "discard", "expiry", "error", "cancel", "busy", "changed"} {
		t.Run(action, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkDesignQueue(t, opened, action) })
		})
	}
}

func checkDesignQueue(t *testing.T, opened *checkout.Checkout, action string) {
	s := New(Options{Designs: delayedDesignEditor{}})
	seed := []byte("original")
	type result struct {
		reply *linkv1.PreparedDesign
		err   error
	}
	prepare := func(ctx context.Context, actor, tool string) <-chan result {
		t.Helper()
		name := actor + ".fig"
		if err := os.WriteFile(filepath.Join(opened.Path, name), seed, 0600); err != nil {
			t.Fatal(err)
		}
		ch := make(chan result, 1)
		go func() {
			reply, err := s.prepareDesign(ctx, opened, &linkv1.PrepareDesign{
				Path: name, Actor: actor, Tool: tool, ArgumentsJson: "{}", BaseSha256: sha(seed),
			})
			ch <- result{reply, err}
		}()
		synctest.Wait()
		return ch
	}
	firstTool := "write"
	if action == "error" {
		firstTool = "internal"
	}
	a := prepare(t.Context(), "A", firstTool)
	b := prepare(t.Context(), "B", "write")
	if action == "expiry" {
		// Start C just before the two unanswered proposals time out.
		time.Sleep(2*designProposalWait + changeLimit - designProposalWait/2)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := prepare(ctx, "C", "write")
	first, second := <-a, <-b
	synctest.Wait()
	if second.err != nil || (first.err != nil) != (action == "error") {
		t.Fatal(first, second)
	}
	if action != "error" {
		if len(c) != 0 || len(s.designs.running) != 0 {
			t.Fatal("Queued edit finished early or blocked a reader")
		}
		if _, err := s.prepareDesign(ctx, opened, &linkv1.PrepareDesign{Path: "C.fig", Actor: "reader", Tool: "read", ArgumentsJson: "{}"}); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now()
	guard := &linkv1.CommitDesign{
		Path: "A.fig", Actor: "A", Token: first.reply.GetToken(),
		BaseSha256: first.reply.GetBaseSha256(), UpdatedSha256: first.reply.GetUpdatedSha256(),
	}
	switch action {
	case "commit":
		if _, err := s.commitDesign(t.Context(), opened, guard); err != nil {
			t.Fatal(err)
		}
	case "changed":
		// A queued request must take its first snapshot only after admission.
		if err := os.WriteFile(filepath.Join(opened.Path, "C.fig"), []byte("owner"), 0600); err != nil {
			t.Fatal(err)
		}
		fallthrough
	case "discard":
		if _, err := s.designs.take(opened.Path, guard); err != nil {
			t.Fatal(err)
		}
	case "cancel":
		cancel()
	}
	got := <-c
	elapsed := time.Since(start)
	switch action {
	case "cancel":
		if !errors.Is(got.err, context.Canceled) || elapsed != 0 {
			t.Fatal(got, elapsed)
		}
	case "busy":
		if got.err == nil || checkout.AsCallError(got.err).GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_BUSY || elapsed != designProposalWait {
			t.Fatal(got, elapsed)
		}
	case "changed":
		if got.err == nil || checkout.AsCallError(got.err).GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED {
			t.Fatal(got)
		}
	default:
		if got.err != nil || got.reply.GetToken() == "" || elapsed >= designProposalWait {
			t.Fatal(got, elapsed)
		}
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
	var rooms *designroom.Manager
	f, root := startConfigured(t, Options{}, func(opts *Options) {
		opts.Locator.StateDir = t.TempDir()
		rooms = designroom.New(editor, opts.Locator)
		opts.Designs = rooms
	})
	defer rooms.Close()
	s := designStream{f, root, t}
	seed, err := os.ReadFile("../../../../design/lgtm.fig")
	if err != nil {
		t.Fatal(err)
	}
	s.replace(seed)
	// Both agents inspect the same version and retain independent proposals.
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
	for _, step := range []struct {
		n     int
		actor string
		p     *linkv1.PreparedDesign
	}{{5, "A", a}, {6, "B", b}} {
		if result := s.commit(step.n, step.actor, step.p); !bytes.Equal(result.GetCommitDesign().GetSha256(), step.p.UpdatedSha256) {
			t.Fatal(result)
		}
	}
	current := s.prepare(7, "B", "list_pages", "{}", nil).GetPrepareDesign()
	if !strings.Contains(current.GetResultJson(), "Orders") || !strings.Contains(current.GetResultJson(), "Billing") {
		t.Fatal(current)
	}
	for i, req := range []*linkv1.PrepareDesign{
		{Save: true, Tool: "create_page"}, {Save: true, ArgumentsJson: "{}"}, {Save: true, BaseSha256: sha(seed)}, {Save: true, ActorName: strings.Repeat("x", 129)}, {Save: true},
	} {
		req.Path, req.Actor = "team.fig", "A"
		reply := s.call(8+i, &linkv1.MachineCall{Kind: &linkv1.MachineCall_PrepareDesign{PrepareDesign: req}})
		if i < 4 {
			if reply.GetError() == nil {
				t.Fatal("invalid save", reply)
			}
			continue
		}
		p := reply.GetPrepareDesign()
		if !bytes.Equal(p.GetBaseSha256(), sha(s.bytes())) || bytes.Equal(p.BaseSha256, sha(seed)) || p.ResultJson != "" || p.Token != "" || len(p.UpdatedSha256) > 0 {
			t.Fatal("save did not confirm the checkout", reply)
		}
	}
	rooms.Close()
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
	if n != 4 || string(data) != current.ResultJson {
		t.Fatalf("reopened %s", data)
	}
}
