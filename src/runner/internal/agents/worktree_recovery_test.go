package agents

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	keeperv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/keeper/v1"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestManagedWorktreeSurvivesPrune(t *testing.T) {
	t.Parallel()
	f := newWorktreeFixture(t)
	path := f.worktreeOf(t, "lead", "lgtm/import")
	team := f.worktreeOf(t, "team", "lgtm/team")
	hidden := path + "-hidden"
	if err := os.Rename(path, hidden); err != nil {
		t.Fatal(err)
	}
	f.run(t, team, "worktree", "prune", "--expire", "now")
	if err := os.Rename(hidden, path); err != nil {
		t.Fatal(err)
	}
	if f.run(t, path, "rev-parse", "HEAD") != f.head {
		t.Fatal("lost the lead")
	}
	if err := os.WriteFile(filepath.Join(path, "draft"), []byte("unsaved"), 0600); err != nil {
		t.Fatal(err)
	}
	if removeWorktree(nil, f.workspace, "lead", path) {
		t.Fatal("removed a dirty checkout")
	}
	if !strings.Contains(f.run(t, team, "worktree", "list", "--porcelain"), "locked "+worktreeLockReason) {
		t.Fatal("lost protection")
	}
	if !removeWorktree(nil, f.workspace, "team", team) {
		t.Fatal("could not release the team")
	}
	if !strings.Contains(f.run(t, path, "worktree", "list", "--porcelain"), "locked "+worktreeLockReason) {
		t.Fatal("lost protection on a dirty checkout")
	}
}

func TestRecoverManagedCheckout(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"clean", "dirty", "untracked", "wrong attachment", "other branch owner", "wrong pointer", "foreign lock", "legacy"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			f := newWorktreeFixture(t)
			agent := strings.ReplaceAll(scenario, " ", "-")
			branch := "lgtm/" + agent
			path := f.worktreeOf(t, agent, branch)
			name := filepath.Join(path, "demo")
			if err := os.WriteFile(name, []byte("page"), 0644); err != nil {
				t.Fatal(err)
			}
			f.run(t, path, "add", "demo")
			f.run(t, path, "commit", "-qm", "add page")
			tip := f.run(t, path, "rev-parse", "HEAD")
			g := &linkv1.CheckoutRecovery{AgentId: agent, Branch: branch, WorktreePath: path, RepositoryPath: f.lead, RepositoryTarget: attachedTarget(&f.first)}
			reg := filepath.Join(f.lead, ".git", "worktrees", agent)
			if scenario == "legacy" || scenario == "foreign lock" {
				f.run(t, f.lead, "worktree", "unlock", path)
				if scenario == "foreign lock" {
					f.run(t, f.lead, "worktree", "lock", "--reason", "owner", path)
				}
				if changed, err := recoverCheckout(t.Context(), f.workspace, g); err != nil || changed {
					t.Fatal(changed, err)
				}
				if scenario == "foreign lock" && removeWorktree(nil, f.workspace, agent, path) {
					t.Fatal("removed owner lock")
				}
				if _, err := os.Stat(filepath.Join(reg, "locked")); err != nil {
					t.Fatal(err)
				}
				return
			}
			if err := os.Rename(reg, filepath.Join(t.TempDir(), "old")); err != nil {
				t.Fatal(err)
			}
			switch scenario {
			case "dirty":
				if err := os.WriteFile(name, []byte("draft"), 0644); err != nil {
					t.Fatal(err)
				}
			case "untracked":
				if err := os.WriteFile(filepath.Join(path, "draft"), []byte("new"), 0600); err != nil {
					t.Fatal(err)
				}
			case "wrong attachment":
				g.RepositoryTarget.RootCommits = []string{strings.Repeat("f", 40)}
			case "other branch owner":
				f.run(t, f.lead, "worktree", "add", "-q", filepath.Join(t.TempDir(), "other"), branch)
			case "wrong pointer":
				if err := os.WriteFile(filepath.Join(path, ".git"), []byte("gitdir: elsewhere\n"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			changed, err := recoverCheckout(t.Context(), f.workspace, g)
			if scenario != "clean" {
				if err == nil || changed {
					t.Fatal("unsafe repair")
				}
				if _, err := os.Stat(reg); !os.IsNotExist(err) {
					t.Fatal("unexpected metadata", err)
				}
				if scenario == "dirty" {
					if b, _ := os.ReadFile(name); string(b) != "draft" {
						t.Fatal("lost draft")
					}
				}
				return
			}
			if err != nil || !changed {
				t.Fatal(changed, err)
			}
			if f.run(t, path, "rev-parse", "HEAD") != tip || f.run(t, path, "status", "--porcelain") != "" {
				t.Fatal("bad registration")
			}
			if changed, err := recoverCheckout(t.Context(), f.workspace, g); err != nil || changed {
				t.Fatal("second repair", changed, err)
			}
			if !removeWorktree(nil, f.workspace, agent, path) {
				t.Fatal("could not release repaired worktree")
			}
		})
	}
}

func TestRepairCheckoutScope(t *testing.T) {
	t.Parallel()
	for _, role := range []linkv1.AgentToolSet{linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD, linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER, linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY, linkv1.AgentToolSet_AGENT_TOOL_SET_PROJECT_CHAT} {
		scope := startToolScope(withTools(&linkv1.StartAgent{ToolSet: role, TeamLead: true, ImportLead: true}))
		if slices.Contains(scope.names(), "repair_checkout") != (role == linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD) {
			t.Fatal(role)
		}
	}
	requireToolDefinition(t, "repair_checkout")
	if _, why := toolRequest("repair_checkout", []byte(`{"branch":"main"}`)); why == "" {
		t.Fatal("caller supplied branch")
	}
	if req, why := toolRequest("repair_checkout", []byte(`{"worker_id":"worker"}`)); why != "" || req.GetRepairCheckout().GetWorkerId() != "worker" {
		t.Fatal(why)
	}
}

func TestResumeAndRepairToolRestoreCleanCheckout(t *testing.T) {
	t.Parallel()
	f := newWorktreeFixture(t)
	const agent, branch = "lead", "lgtm/import"
	path := f.worktreeOf(t, agent, branch)
	g := &linkv1.CheckoutRecovery{AgentId: agent, Branch: branch, WorktreePath: path, RepositoryPath: f.lead, RepositoryTarget: attachedTarget(&f.first)}
	dropRegistration := func() {
		t.Helper()
		f.run(t, f.lead, "worktree", "unlock", path)
		hidden := path + "-hidden"
		if err := os.Rename(path, hidden); err != nil {
			t.Fatal(err)
		}
		f.run(t, f.lead, "worktree", "prune", "--expire", "now")
		if err := os.Rename(hidden, path); err != nil {
			t.Fatal(err)
		}
	}
	dropRegistration()
	request := &linkv1.StartAgent{AgentId: agent, ResolvedPath: path, FolderTarget: &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE, RootCommits: []string{f.first}}, CheckoutRecovery: g}
	checkout, reason, err := openResumedCheckout(t.Context(), f.workspace, agent, request)
	if err != nil || checkout == nil {
		t.Fatal(reason, err)
	}
	checkout.Dir.Close()
	dropRegistration()
	r := &Runner{opts: Options{Workspace: f.workspace}}
	grant := &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_RepairCheckout{RepairCheckout: &linkv1.RepairCheckoutResult{Assignment: g}}}
	call := &linkv1.CallToolRequest{AgentId: "project", Tool: &linkv1.CallToolRequest_RepairCheckout{RepairCheckout: &linkv1.RepairCheckoutRequest{WorkerId: agent}}}
	if got := toolResultText(t, r.repairToolResult(t.Context(), call, grant)); got != `{"ready":true,"repaired":true}` {
		t.Fatal(got)
	}
	if got := toolResultText(t, r.repairToolResult(t.Context(), call, grant)); got != `{"ready":true,"repaired":false}` {
		t.Fatal(got)
	}
	if f.run(t, path, "rev-parse", "HEAD") != f.head {
		t.Fatal("wrong commit")
	}
}

func TestKeeperRepairCheckout(t *testing.T) {
	t.Parallel()
	f := newWorktreeFixture(t)
	path := f.worktreeOf(t, "worker", "lgtm/worker")
	if err := os.Rename(filepath.Join(f.lead, ".git", "worktrees", "worker"), filepath.Join(t.TempDir(), "removed")); err != nil {
		t.Fatal(err)
	}
	g := &linkv1.CheckoutRecovery{AgentId: "worker", Branch: "lgtm/worker", WorktreePath: path, RepositoryPath: f.lead, RepositoryTarget: attachedTarget(&f.first)}
	r, l, link, keeperSide := keeperToolClient(t, t.Context(), &fakeTools{call: func(_ context.Context, req *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
		if req.AgentId != "agent-tools" || req.GetRepairCheckout().GetWorkerId() != "worker" {
			t.Error("incorrect caller or worker")
		}
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_RepairCheckout{RepairCheckout: &linkv1.RepairCheckoutResult{Assignment: g}}}, nil
	}})
	r.opts.Workspace = f.workspace
	link.mu.Lock()
	link.tools++
	link.mu.Unlock()
	go r.answerKeeperTool(l, link, &keeperv1.ToolCall{CallId: toolCallIDAt(time.Now()), Request: &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_RepairCheckout{RepairCheckout: &linkv1.RepairCheckoutRequest{WorkerId: "worker"}}}})
	frame, err := readFrameWithin(t, keeperSide, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	got := frame.GetToolAnswer().GetResponse().GetRepairCheckout()
	if !got.GetRepaired() || got.GetAssignment() != nil {
		t.Fatal("keeper did not receive a status-only repair result", got)
	}
}

func TestHealthyWorktreeResumeKeepsLocalChanges(t *testing.T) {
	t.Parallel()
	f := newWorktreeFixture(t)
	const agent, branch = "lead", "lgtm/import"
	path := f.worktreeOf(t, agent, branch)
	f.run(t, f.lead, "worktree", "unlock", path)
	if err := os.WriteFile(filepath.Join(path, "draft"), []byte("unsaved"), 0600); err != nil {
		t.Fatal(err)
	}
	g := &linkv1.CheckoutRecovery{AgentId: agent, Branch: branch, WorktreePath: path, RepositoryPath: filepath.Join(f.lead, "offline"), RepositoryTarget: attachedTarget(nil)}
	start := &linkv1.StartAgent{AgentId: agent, ResolvedPath: path, FolderTarget: &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE}, CheckoutRecovery: g}
	checkout, _, err := openResumedCheckout(t.Context(), f.workspace, agent, start)
	if err != nil {
		t.Fatal(err)
	}
	checkout.Dir.Close()
	if f.run(t, path, "status", "--porcelain") != "?? draft" || !strings.Contains(f.run(t, path, "worktree", "list", "--porcelain"), "locked "+worktreeLockReason) {
		t.Fatal("expected a protected checkout with the draft intact")
	}
	g.Branch = "lgtm/elsewhere"
	if _, _, err := openResumedCheckout(t.Context(), f.workspace, agent, start); err == nil {
		t.Fatal("accepted the wrong branch")
	}
}
