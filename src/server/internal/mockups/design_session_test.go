package mockups

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

type designRunner func(context.Context, string, machinecalls.Request) (machinecalls.Result, error)

func (d designRunner) SupportsDesignSession(id string) bool { return id == "machine" }
func (d designRunner) Call(ctx context.Context, id string, req machinecalls.Request) (machinecalls.Result, error) {
	return d(ctx, id, req)
}

// Exercise both passes of the actual import tool, including a permission change
// between them. The fixture's legacy machine will perform the next ordinary save.
func checkRunnerDesign(t *testing.T, ctx context.Context, tx *store.Tx, s *Service, legacy *importPencilMachine, call func(string, string) *linkv1.CallToolResponse, base string) {
	t.Helper()
	defer func() { s.options.Machines = legacy }()
	before := sha256.Sum256(legacy.data)
	after := sha256.Sum256([]byte("proposed"))
	const token = "1234567890abcdef1234567890abcdef"
	var prepares, commits, downloads, discards int
	var toolError string
	var refusal linkv1.CallErrorKind
	var lower, stale, wrongDigest, busy, lost bool
	s.options.Machines = designRunner(func(ctx context.Context, id string, req machinecalls.Request) (machinecalls.Result, error) {
		c := req.Call
		if c.GetReadFile() != nil && refusal == linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED {
			downloads++
			return legacy.Call(ctx, id, req)
		}
		if id != "machine" || c.CheckoutPath != "/checkout" || req.Upload != nil || req.Download != 0 {
			t.Fatalf("The session left its checkout or transferred a file: %v", c)
		}
		reply := new(linkv1.CallReply)
		switch {
		case c.GetPrepareDesign() != nil:
			prepares++
			p := c.GetPrepareDesign()
			if c.Changes || p.Actor != "team" || p.ActorName != "Team" || p.Path != "design/archive.fig" || (!p.Save && p.ArgumentsJson != "{}") {
				t.Fatalf("Unexpected preparation: %v", c)
			}
			if refusal != 0 {
				reply.Result = &linkv1.CallReply_Error{Error: &linkv1.CallError{Kind: refusal}}
				break
			}
			prepared := &linkv1.PreparedDesign{ResultJson: `{"ok":true}`, BaseSha256: before[:]}
			if p.Save {
				if p.Tool != "" || p.ArgumentsJson != "" || len(p.BaseSha256) != 0 {
					t.Fatal("invalid save", p)
				}
				prepared.ResultJson = ""
			} else if toolError != "" && !stale {
				prepared.ResultJson, prepared.ToolError = "", toolError
			} else if p.Tool == "create_page" {
				if !bytes.Equal(p.BaseSha256, before[:]) {
					t.Fatal("Missing edit base")
				}
				prepared.Token, prepared.UpdatedSha256 = token, after[:]
				if lower {
					if _, err := tx.Exec(ctx, "UPDATE agents SET permission_level=2 WHERE id='team'"); err != nil {
						t.Fatal(err)
					}
				}
			} else if p.Tool != "list_pages" || len(p.BaseSha256) != 0 {
				t.Fatalf("Unexpected inspection: %v", p)
			}
			reply.Result = &linkv1.CallReply_PrepareDesign{PrepareDesign: prepared}
		case c.GetDiscardDesign() != nil:
			discards++
			p := c.GetDiscardDesign()
			_, bounded := ctx.Deadline()
			if !bounded || ctx.Err() != nil || c.Changes || c.CallId != "" || p.Actor != "team" || p.Path != "design/archive.fig" || p.Token != token ||
				!bytes.Equal(p.BaseSha256, before[:]) || !bytes.Equal(p.UpdatedSha256, after[:]) {
				t.Fatalf("Discard omitted the guard or reused a cancelled request: %v", c)
			}
			reply.Result = &linkv1.CallReply_DiscardDesign{DiscardDesign: &linkv1.EntryDone{}}
		case c.GetCommitDesign() != nil:
			commits++
			p := c.GetCommitDesign()
			if !c.Changes || c.CallId != "call" || p.Actor != "team" || p.Path != "design/archive.fig" || p.Token != token ||
				!bytes.Equal(p.BaseSha256, before[:]) || !bytes.Equal(p.UpdatedSha256, after[:]) {
				t.Fatalf("Commit omitted the guard or receipt: %v", c)
			}
			if lost {
				return machinecalls.Result{}, context.DeadlineExceeded
			}
			if busy {
				reply.Result = &linkv1.CallReply_Error{Error: &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_BUSY}}
				break
			}
			digest := after[:]
			if wrongDigest {
				digest = before[:]
			}
			reply.Result = &linkv1.CallReply_CommitDesign{CommitDesign: &linkv1.WriteFileReply{Sha256: digest}}
			if stale {
				reply.Result = &linkv1.CallReply_Error{Error: &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED, Detail: toolError}}
			}
		default:
			t.Fatalf("Unexpected file call %v", c)
		}
		return machinecalls.Result{Reply: reply}, nil
	})
	if got := call("team", "").GetOpenpencil(); got.GetSha256() != base || got.GetSaved() || got.ResultJson != `{"ok":true}` || commits != 0 {
		t.Fatal("Inspection failed", got)
	}
	refusal = linkv1.CallErrorKind_CALL_ERROR_KIND_READ_ONLY
	if got := call("team", base); got.GetRefusal() == nil || commits != 0 {
		t.Fatal("Refusal lost", got)
	}
	refusal = linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED
	if got := call("team", "").GetOpenpencil(); got.GetSha256() != base || got.ResultJson != "{}" || downloads != 1 {
		t.Fatal("Unsupported tool did not use the adapter", got)
	}
	refusal = linkv1.CallErrorKind_CALL_ERROR_KIND_BUSY
	checkBusy := func(got *linkv1.CallToolResponse) {
		t.Helper()
		if got.GetRefusal().GetKind() != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER || !strings.Contains(got.GetRefusal().GetSentence(), "retry") {
			t.Fatal("Expected a retryable refusal", got)
		}
	}
	checkBusy(call("team", base))
	refusal = 0
	toolError = "Unknown layer. Select a layer first."
	if got := call("team", base); got.GetRefusal().GetSentence() != toolError || commits != 0 || discards != 0 {
		t.Fatal("Tool error lost or executed", got)
	}
	toolError = ""
	lower = true
	if got := call("team", base); !strings.Contains(got.GetRefusal().GetSentence(), "owner") || commits != 0 || discards != 1 {
		t.Fatal("Permission was not checked after preparing", got)
	}
	if _, err := tx.Exec(ctx, "UPDATE agents SET permission_level=3 WHERE id='team'"); err != nil {
		t.Fatal(err)
	}
	lower = false

	// Leave after preparation, before another authorization pass.
	abandoned, cancel := context.WithCancel(ctx)
	defer cancel()
	asking, q := link.WithQuestions(abandoned)
	_, err := s.CallTool(asking, tx, "machine", &linkv1.CallToolRequest{AgentId: "team", CallId: "abandoned", Tool: &linkv1.CallToolRequest_Openpencil{Openpencil: &linkv1.OpenPencilRequest{Operation: "call", Tool: "create_page", BaseSha256: base}}})
	if err != nil || !q.Open() {
		t.Fatal("Could not start edit", err)
	}
	q.Answer(abandoned)
	cancel()
	q.Close()
	if discards != 2 || commits != 0 {
		t.Fatal("Cancelled edit was not discarded")
	}

	stale = true
	if got := call("team", base); got.GetRefusal().GetSentence() != errPencilChanged.Error() || commits != 1 {
		t.Fatal("Stale proposal was not refused", got)
	}
	stale, wrongDigest = false, true
	if got := call("team", base); got.GetRefusal() == nil || commits != 2 {
		t.Fatal("Wrong commit digest accepted", got)
	}
	wrongDigest = false
	if got := call("team", base).GetOpenpencil(); got.GetSaved() || got.GetSha256() != hex.EncodeToString(after[:]) || got.ResultJson != `{"ok":true}` || prepares != 10 || commits != 3 || downloads != 1 || discards != 2 {
		t.Fatal("Runner edit failed", got, prepares, commits, downloads, discards)
	}
	busy = true
	checkBusy(call("team", base))
	if discards != 3 || commits != 4 {
		t.Fatal("Busy reply left a pending edit")
	}
	busy, lost = false, true
	if got := call("team", base); got.GetRefusal() == nil || discards != 3 || commits != 5 || downloads != 1 {
		t.Fatal("Unconfirmed commit raced a discard or was replayed", got)
	}
	lost, stale, toolError = false, true, "Layer 12:4 or its page was removed."
	if got := call("team", base); got.GetRefusal().GetSentence() != toolError {
		t.Fatal("missing layer", got)
	}
	toolError = "unexpected diagnostic"
	if got := call("team", base); got.GetRefusal().GetSentence() != errPencilChanged.Error() {
		t.Fatal("diagnostic exposed", got)
	}
	save := func() *linkv1.CallToolResponse {
		t.Helper()
		reply, err := fixtureTool(ctx, tx, s, &linkv1.CallToolRequest{AgentId: "team", CallId: "save", Tool: &linkv1.CallToolRequest_Openpencil{Openpencil: &linkv1.OpenPencilRequest{Operation: "save"}}})
		if err != nil {
			t.Fatal(err)
		}
		return reply
	}
	if got := save().GetOpenpencil(); !got.GetSaved() || got.GetSha256() != base || got.ResultJson != "" {
		t.Fatal("save", got)
	}
	refusal = linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED
	if got := save(); got.GetRefusal() == nil || downloads != 1 {
		t.Fatal("save fell through", got)
	}
	count := prepares
	if _, err := tx.Exec(ctx, "UPDATE agents SET permission_level=2 WHERE id='team'"); err != nil {
		t.Fatal(err)
	}
	if got := save(); !strings.Contains(got.GetRefusal().GetSentence(), "permission") || prepares != count {
		t.Fatal("save without permission", got)
	}
	if _, err := tx.Exec(ctx, "UPDATE agents SET permission_level=3 WHERE id='team'"); err != nil {
		t.Fatal(err)
	}
}

func TestRunnerDesignRejectsMalformedProposals(t *testing.T) {
	t.Parallel()
	const token = "1234567890abcdef1234567890abcdef"
	digest := sha256.Sum256([]byte("original"))
	for _, test := range []struct {
		name  string
		read  bool
		reply *linkv1.PreparedDesign
	}{
		{"empty", false, nil},
		{"mixed result", false, &linkv1.PreparedDesign{ToolError: "invalid", BaseSha256: digest[:], ResultJson: "{}"}},
		{"mixed proposal", false, &linkv1.PreparedDesign{ToolError: "invalid", BaseSha256: digest[:], Token: token, UpdatedSha256: digest[:]}},
		{"oversize error", false, &linkv1.PreparedDesign{ToolError: strings.Repeat("x", 1025), BaseSha256: digest[:]}},
		{"unsafe error", false, &linkv1.PreparedDesign{ToolError: "invalid\x00", BaseSha256: digest[:]}},
		{"short base", false, &linkv1.PreparedDesign{ResultJson: "{}", BaseSha256: digest[:4]}},
		{"partial json", true, &linkv1.PreparedDesign{ResultJson: "{", BaseSha256: digest[:]}},
		{"oversize", true, &linkv1.PreparedDesign{ResultJson: "{}" + strings.Repeat(" ", pencilResultLimit), BaseSha256: digest[:]}},
		{"read mutation", true, &linkv1.PreparedDesign{ResultJson: "{}", BaseSha256: digest[:], Token: token, UpdatedSha256: digest[:]}},
		{"missing token", false, &linkv1.PreparedDesign{ResultJson: "{}", BaseSha256: digest[:], UpdatedSha256: digest[:]}},
		{"bad token", false, &linkv1.PreparedDesign{ResultJson: "{}", BaseSha256: digest[:], Token: strings.ToUpper(token), UpdatedSha256: digest[:]}},
		{"missing digest", false, &linkv1.PreparedDesign{ResultJson: "{}", BaseSha256: digest[:], Token: token}},
		{"short digest", false, &linkv1.PreparedDesign{ResultJson: "{}", BaseSha256: digest[:], Token: token, UpdatedSha256: digest[:3]}},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := New(Options{Machines: designRunner(func(context.Context, string, machinecalls.Request) (machinecalls.Result, error) {
				return machinecalls.Result{Reply: &linkv1.CallReply{Result: &linkv1.CallReply_PrepareDesign{PrepareDesign: test.reply}}}, nil
			})})
			result, err := s.prepareDesign(t.Context(), caller{place: place{machine: "machine", checkout: "/checkout", agent: "agent"}}, "design.fig", openPencilInput{CanSave: !test.read}, hex.EncodeToString(digest[:]))
			if result != nil || !errors.Is(err, errMachineReply) {
				t.Fatal(result, err)
			}
		})
	}
}
