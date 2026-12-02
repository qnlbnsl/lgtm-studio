package linktest

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The paired checks of stage 1, part 5: repositories in full, with the agent of a repository
// (docs/specs/2026-12-01-repositories-in-full-design.md, "Paired checks"). They run the real server
// and the real client against a real PostgreSQL, with the stand-in for the harness and a real Git, as
// the checks of sprints 7 and 9 do. A stand-in repository agent calls its tools through the real
// tool process that the client gives its session.
//
// The stand-in needed no new action for this part. Its call action already calls any tool of the
// server lgtm by name, and its arguments file lets a check name a project that it learns later.
//
// The checks choose these readings of the design:
//   - The arguments and results of a tool are the fields of its request and result in tools.proto,
//     by their names in the proto file, and an enumeration is its lowercase word, as s1-repo-C3
//     built them.
//   - A lead's model and effort from the selection registry are those of the role "lead" with the
//     complexity medium for Claude Code, opus and high. The fixture's harness offers them.
//   - A notice reaches the repository agent's thread as an item whose origin is a notice and whose
//     origin agent is the project's lead, whether it steers a running turn or begins one.

const (
	// s1RepoLeadModel and s1RepoLeadEffort are the registry's choice for a lead of medium
	// complexity on Claude Code.
	s1RepoLeadModel  = "opus"
	s1RepoLeadEffort = "high"
)

// s1RepoFixture is the fixture of sprint 9 with the watches of projects and repositories, and a
// harness that offers the registry's choice for a lead.
type s1RepoFixture struct {
	*sprintNineFixture
	projectsSeen *itemSevenWatch[*webv1.Project]
	repositories *itemSevenWatch[*webv1.Repository]
	// turns returns the turns of a start. Nil, or a nil result, answers every prompt.
	turns func(start *linkv1.StartAgent, again bool) [][]sprintNineAction
}

func newS1RepoFixture(t *testing.T, options lifecycleOptions) *s1RepoFixture {
	t.Helper()
	f := &s1RepoFixture{sprintNineFixture: newSprintNineFixture(t, options)}
	f.plan9 = func(id string, start *linkv1.StartAgent, again bool) sprintNineConfig {
		config := f.base(id, start)
		config.Options = s1RepoOptions()
		f.planMu.Lock()
		turns := f.turns
		f.planMu.Unlock()
		if turns != nil {
			config.Turns = turns(start, again)
		}
		return config
	}
	f.describeLeadChoice(t)
	f.projectsSeen = startItemSevenWatch(t,
		func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchProjectsResponse], error) {
			return f.projects.WatchProjects(ctx, connect.NewRequest(&webv1.WatchProjectsRequest{}))
		},
		func(r *webv1.WatchProjectsResponse) ([]*webv1.Project, *webv1.Project, string, bool) {
			return r.GetAll().GetProjects(), r.GetSaved(), r.GetRemovedId(), r.GetAll() != nil
		},
		(*webv1.Project).GetId)
	f.repositories = startItemSevenWatch(t,
		func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchRepositoriesResponse], error) {
			return f.projects.WatchRepositories(ctx, connect.NewRequest(&webv1.WatchRepositoriesRequest{}))
		},
		func(r *webv1.WatchRepositoriesResponse) ([]*webv1.Repository, *webv1.Repository, string, bool) {
			return r.GetAll().GetRepositories(), r.GetSaved(), r.GetRemovedId(), r.GetAll() != nil
		},
		(*webv1.Repository).GetId)
	return f
}

// setTurns installs the turns of every later start.
func (f *s1RepoFixture) setTurns(turns func(start *linkv1.StartAgent, again bool) [][]sprintNineAction) {
	f.planMu.Lock()
	f.turns = turns
	f.planMu.Unlock()
}

// s1RepoOptions are the session's options of every start: the small session of the fixture, with
// the registry's model for a lead as well.
func s1RepoOptions() []map[string]any {
	session := itemSevenSmallSession()
	session.models = append(session.models, itemSevenOption{s1RepoLeadModel, "Lead model"})
	return session.config(session.modes[0].id, session.models[0].id, session.efforts[0].id, session.efforts)
}

// describeLeadChoice rescans the machine's harness with the wider options, and waits until its
// description offers the registry's choice for a lead.
func (f *s1RepoFixture) describeLeadChoice(t *testing.T) {
	t.Helper()
	config := f.standIn("describe")
	config.SessionID, config.Journal, config.Options = sprintSixDescribe, "", s1RepoOptions()
	body, err := json.Marshal(config)
	if err != nil || writeLifecycleFile(filepath.Join(f.scripts, "describe.json"), body) != nil {
		t.Fatal("Could not write the description configuration.")
	}
	req := connect.NewRequest(&webv1.ScanClientHarnessesRequest{Id: f.id})
	req.Header().Set("Lgtm-Request-Key", newPairedID())
	if _, err := f.page.ScanClientHarnesses(t.Context(), req); err != nil {
		t.Fatalf("The protected harness rescan failed (%s).", connect.CodeOf(err))
	}
	waitFor(t, sprintSixWait, "a description that offers the registry's choice for a lead", func() bool {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		watch, err := f.agents.WatchHarnessChoices(ctx, connect.NewRequest(&webv1.WatchHarnessChoicesRequest{}))
		if err != nil {
			return false
		}
		defer watch.Close()
		if !watch.Receive() {
			return false
		}
		return slices.ContainsFunc(watch.Msg().GetAll().GetChoices(), func(choice *webv1.HarnessChoice) bool {
			description := choice.GetDescription()
			return choice.GetClientId() == f.id && choice.GetHarness() == "claude" && description.GetSignedIn() &&
				slices.ContainsFunc(description.GetModels(), func(model *webv1.HarnessModel) bool {
					return model.GetId() == s1RepoLeadModel && slices.ContainsFunc(model.GetEfforts(), func(effort *webv1.HarnessOption) bool {
						return effort.GetId() == s1RepoLeadEffort
					})
				})
		})
	})
}

// keyed makes a request with a fresh request key.
func s1RepoKeyed[T any](message *T) *connect.Request[T] {
	req := connect.NewRequest(message)
	req.Header().Set("Lgtm-Request-Key", newPairedID())
	return req
}

// create creates a project on the machine and the fixture's repository unless the request names
// others, and returns the project and its lead. It waits while the machine is not ready yet.
func (f *s1RepoFixture) create(t *testing.T, request *webv1.CreateProjectRequest) (projectID, leadID string) {
	t.Helper()
	if request.ClientId == "" {
		request.ClientId = f.id
	}
	if request.RepositoryId == "" {
		request.RepositoryId = f.repositoryID
	}
	if request.Harness == "" {
		request.Harness = "claude"
	}
	waitFor(t, sprintSixWait, "the machine to accept the project", func() bool {
		reply, err := f.projects.CreateProject(t.Context(), s1RepoKeyed(request))
		if connect.CodeOf(err) == connect.CodeUnavailable {
			return false
		}
		if err != nil || reply.Msg.GetLeadAgentId() == "" {
			t.Fatalf("CreateProject refused a project that should start (%s: %v).", connect.CodeOf(err), err)
		}
		projectID, leadID = reply.Msg.GetProjectId(), reply.Msg.GetLeadAgentId()
		return true
	})
	return projectID, leadID
}

// repositoryAgent starts the agent of the fixture's repository in its checkout, and returns it with
// its project and its first start.
func (f *s1RepoFixture) repositoryAgent(t *testing.T, goal string) (agentID, projectID, startID string) {
	t.Helper()
	projectID, agentID = f.create(t, &webv1.CreateProjectRequest{Goal: goal, Kind: webv1.ProjectKind_PROJECT_KIND_REPOSITORY})
	startID, start := f.startAgentOf(t, agentID)
	if start.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY || start.WorktreeBranch != nil ||
		sprintSevenRealPath(t, start.GetResolvedPath()) != sprintSevenRealPath(t, f.checkout) {
		t.Fatal("The repository agent did not start with the repository's tools in the main checkout.")
	}
	f.log.wait(t, sprintSixWait, "the watch to show the repository agent", agentID, func(agent *webv1.Agent) bool {
		return agent.GetRole() == webv1.AgentRole_AGENT_ROLE_REPOSITORY_AGENT
	})
	return agentID, projectID, startID
}

// project waits until the watch of projects shows the project in a state that holds.
func (f *s1RepoFixture) project(t *testing.T, projectID, what string, ready func(*webv1.Project) bool) *webv1.Project {
	t.Helper()
	return f.projectsSeen.waitItem(t, what, func(project *webv1.Project) bool {
		return project.GetId() == projectID && ready(project)
	})
}

// repository waits until the watch of repositories shows the repository in a state that holds.
func (f *s1RepoFixture) repository(t *testing.T, repositoryID, what string, ready func(*webv1.Repository) bool) *webv1.Repository {
	t.Helper()
	return f.repositories.waitItem(t, what, func(repository *webv1.Repository) bool {
		return repository.GetId() == repositoryID && ready(repository)
	})
}

// leadWorktree waits until the lead of a work project is idle in its worktree, and returns the
// worktree's path.
func (f *s1RepoFixture) leadWorktree(t *testing.T, leadID string) string {
	t.Helper()
	agent := f.log.wait(t, sprintSixWait, "the lead to be idle in its worktree", leadID, func(agent *webv1.Agent) bool {
		return sprintFiveIdle(agent) && agent.GetWorktreePath() != ""
	})
	return agent.GetWorktreePath()
}

// fields waits for a call of the stand-in that must succeed, and returns its result's fields.
func (f *s1RepoFixture) fields(t *testing.T, startID, name string) map[string]any {
	t.Helper()
	record := f.record(t, startID, name)
	requireSprintSevenGiven(t, record)
	if !record.succeeded() {
		t.Fatalf("The call %s did not succeed: %s %s", name, record.Result, record.Error)
	}
	var fields map[string]any
	if json.Unmarshal([]byte(record.text()), &fields) != nil {
		t.Fatalf("The result of the call %s is not a JSON object: %s", name, record.text())
	}
	return fields
}

// refusal waits for a call of the stand-in that must be refused, and returns the kind of the
// server's refusal of the agent's latest call of the tool.
func (f *s1RepoFixture) refusal(t *testing.T, startID, agentID, name string, match func(*linkv1.CallToolRequest) bool) linkv1.ToolRefusalKind {
	t.Helper()
	record := f.record(t, startID, name)
	requireSprintSevenGiven(t, record)
	if !record.refused() {
		t.Fatalf("The call %s was not refused: %s", name, record.Result)
	}
	kind := linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNSPECIFIED
	for _, call := range f.relay.sideCalls() {
		request, ok := call.request.(*linkv1.CallToolRequest)
		reply, answered := call.reply.(*linkv1.CallToolResponse)
		if call.method == "CallTool" && !call.failed && ok && answered && request.GetAgentId() == agentID && match(request) {
			kind = reply.GetRefusal().GetKind()
		}
	}
	return kind
}

// notice waits until the agent's thread holds a notice about the origin agent whose text holds
// every part, and returns its text.
func (f *s1RepoFixture) notice(t *testing.T, agentID, origin, what string, parts ...string) string {
	t.Helper()
	match := func(item *webv1.ThreadItem) bool {
		if item.GetOrigin() != webv1.MessageOrigin_MESSAGE_ORIGIN_NOTICE || item.GetOriginAgentId() != origin {
			return false
		}
		for _, part := range parts {
			if !strings.Contains(item.GetText(), part) {
				return false
			}
		}
		return true
	}
	items := f.waitThread(t, agentID, what, func(items []*webv1.ThreadItem) bool { return slices.ContainsFunc(items, match) })
	return items[slices.IndexFunc(items, match)].GetText()
}

// s1RepoText returns a text field of a tool's result, or an empty text.
func s1RepoText(fields map[string]any, key string) string {
	text, _ := fields[key].(string)
	return text
}

// s1RepoBranch is the server's branch of a work project, by the rule of the design: the first four
// words of the project's name in lower case, each character other than a letter or a digit a dash,
// at most 40 bytes, and the last six hexadecimal digits of the project's identifier. The checks
// name their projects in plain words, so the rule's finer points do not arise.
func s1RepoBranch(name, projectID string) string {
	words := strings.Fields(strings.ToLower(name))
	var slug strings.Builder
	for _, r := range strings.Join(words[:min(4, len(words))], " ") {
		if ('a' <= r && r <= 'z') || ('0' <= r && r <= '9') {
			slug.WriteRune(r)
		} else {
			slug.WriteByte('-')
		}
	}
	text := slug.String()
	text = strings.TrimRight(text[:min(40, len(text))], "-")
	digits := strings.ReplaceAll(projectID, "-", "")
	return "lgtm/" + text + "-" + digits[len(digits)-6:]
}

// s1RepoCommitOn makes a branch from the checkout's current commit, with one commit that writes a
// file, without touching the checkout's own branch or files. It returns the branch's commit.
func s1RepoCommitOn(t *testing.T, checkout, branch, file, text string) string {
	t.Helper()
	scratch := filepath.Join(t.TempDir(), "branch")
	sprintSevenGit(t, checkout, "worktree", "add", "--quiet", "-b", branch, scratch)
	if os.WriteFile(filepath.Join(scratch, file), []byte(text), 0o600) != nil {
		t.Fatal("Could not write the file of the new branch.")
	}
	commit := sprintNineCommit(t, scratch, "Fixture commit on "+branch)
	sprintSevenGit(t, checkout, "worktree", "remove", scratch)
	return commit
}

// s1RepoWriteCommit writes one file in a worktree and commits it, as a lead's own commit does.
func s1RepoWriteCommit(t *testing.T, worktree, file, text string) string {
	t.Helper()
	if os.WriteFile(filepath.Join(worktree, file), []byte(text), 0o600) != nil {
		t.Fatal("Could not write the lead's file in its worktree.")
	}
	return sprintNineCommit(t, worktree, "The lead's work on "+file)
}

// s1RepoCheckoutState is the branch, commit and changes of a checkout.
type s1RepoCheckoutState struct{ branch, head, status string }

func s1RepoCheckout(t *testing.T, checkout string) s1RepoCheckoutState {
	t.Helper()
	return s1RepoCheckoutState{
		branch: sprintSevenGit(t, checkout, "rev-parse", "--abbrev-ref", "HEAD"),
		head:   sprintSevenGit(t, checkout, "rev-parse", "HEAD"),
		status: sprintSevenGit(t, checkout, "status", "--porcelain"),
	}
}

// TestS1RepoBranchRule proves the checks' reading of the branch rule on the design's own form, so
// that a paired check that fails names the product and not the rule. It needs no database.
func TestS1RepoBranchRule(t *testing.T) {
	id := "01234567-89ab-cdef-0123-456789abcdef"
	for name, want := range map[string]string{
		"Build the import page now":                       "lgtm/build-the-import-page-abcdef",
		"Fix it":                                          "lgtm/fix-it-abcdef",
		"Write the 2nd release_notes, today":              "lgtm/write-the-2nd-release-notes-abcdef",
		"Reconcile extraordinarily longwinded subsystems": "lgtm/reconcile-extraordinarily-longwinded-sub-abcdef",
	} {
		if got := s1RepoBranch(name, id); got != want {
			t.Errorf("The branch of %q is %q, want %q.", name, got, want)
		}
	}
}
