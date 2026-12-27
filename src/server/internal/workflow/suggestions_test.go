package workflow_test

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow/workflowtest"
)

type headerCallIDs struct{}

func (headerCallIDs) CallID(_ context.Context, h http.Header, _ string, _ proto.Message) (string, error) {
	return h.Get("Lgtm-Request-Key"), nil
}

type suggestionsFixture struct {
	t       *testing.T
	db      *store.Store
	service *workflow.Service
	page    lgtmv1connect.WorkflowServiceClient
	// approved holds the suggestions that a saved version approved.
	approved []string
	keys     int
}

func newSuggestionsFixture(t *testing.T, db *store.Store) *suggestionsFixture {
	return newSuggestionsFixtureOn(t, db, nil)
}

func newSuggestionsFixtureOn(t *testing.T, db *store.Store, machines workflow.Machines) *suggestionsFixture {
	f := &suggestionsFixture{t: t, db: db, service: workflow.NewService(db)}
	f.service.ApplySuggestion = func(_ context.Context, _ *store.Tx, id, text string) ([]string, error) {
		f.approved = append(f.approved, id+": "+text)
		return []string{"report-of-" + id}, nil
	}
	path, handler := lgtmv1connect.NewWorkflowServiceHandler(workflow.NewWorkflows(f.service, machines, headerCallIDs{}, nil, nil, nil))
	mux := http.NewServeMux()
	mux.Handle(path, handler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	f.page = lgtmv1connect.NewWorkflowServiceClient(server.Client(), server.URL)
	workflowtest.Exec(t, db, "ALTER TABLE projects ADD COLUMN name text")
	workflowtest.Exec(t, db, "ALTER TABLE agents ADD COLUMN name text")
	return f
}

func agentRef(scope webv1.DefinitionScope, repository, id string) *webv1.DefinitionRef {
	return &webv1.DefinitionRef{Kind: webv1.DefinitionKind_DEFINITION_KIND_AGENT, Scope: scope, RepositoryId: repository, Id: id}
}

func globalAgent(id string) *webv1.DefinitionRef {
	return agentRef(webv1.DefinitionScope_DEFINITION_SCOPE_GLOBAL, "", id)
}

func (f *suggestionsFixture) draft(ref *webv1.DefinitionRef) *webv1.GetDefinitionResponse {
	f.t.Helper()
	reply, err := f.page.GetDefinition(f.t.Context(), connect.NewRequest(&webv1.GetDefinitionRequest{Ref: ref, Draft: true}))
	if err != nil {
		f.t.Fatal(err)
	}
	return reply.Msg
}

// base names a version of a definition as the page read it. Version 0 is the version in force of a
// wider scope, and without one the base is absent.
func (f *suggestionsFixture) base(ref *webv1.DefinitionRef, version uint32) (*webv1.DefinitionVersionRef, []byte) {
	f.t.Helper()
	if version > 0 {
		reply, err := f.page.GetDefinition(f.t.Context(), connect.NewRequest(&webv1.GetDefinitionRequest{Ref: ref, Version: &version}))
		if err != nil {
			f.t.Fatal(err)
		}
		return &webv1.DefinitionVersionRef{Ref: ref, Version: version}, reply.Msg.GetVersion().GetSha256()
	}
	list, err := f.page.ListDefinitions(f.t.Context(), connect.NewRequest(&webv1.ListDefinitionsRequest{}))
	if err != nil {
		f.t.Fatal(err)
	}
	var found *webv1.DefinitionEntry
	for _, e := range list.Msg.GetEntries() {
		if e.GetRef().GetKind() == ref.GetKind() && e.GetRef().GetId() == ref.GetId() && e.GetCurrent() != nil && e.GetRef().GetScope() < ref.GetScope() &&
			(found == nil || e.GetRef().GetScope() == webv1.DefinitionScope_DEFINITION_SCOPE_GLOBAL) {
			found = e
		}
	}
	if found == nil {
		return nil, nil
	}
	return &webv1.DefinitionVersionRef{Ref: found.GetRef(), Version: found.GetCurrent().GetVersion()}, found.GetCurrent().GetSha256()
}

// request makes the save that a page sends for a draft with the prompt.
func (f *suggestionsFixture) request(ref *webv1.DefinitionRef, draft *webv1.GetDefinitionResponse, cause *webv1.DefinitionCause, prompt string) *connect.Request[webv1.SaveDefinitionRequest] {
	p := proto.CloneOf(draft.GetProfile())
	p.Prompt = prompt
	m := &webv1.SaveDefinitionRequest{Ref: ref, Definition: &webv1.SaveDefinitionRequest_Profile{Profile: p}, Cause: cause,
		Base: draft.GetBase(), BaseSha256: draft.GetBaseSha256()}
	f.keys++
	req := connect.NewRequest(m)
	req.Header().Set("Lgtm-Request-Key", fmt.Sprint("key-", f.keys))
	return req
}

func (f *suggestionsFixture) save(ref *webv1.DefinitionRef, cause *webv1.DefinitionCause, change func(string) string) uint32 {
	f.t.Helper()
	draft := f.draft(ref)
	reply, err := f.page.SaveDefinition(f.t.Context(), f.request(ref, draft, cause, change(draft.GetProfile().GetPrompt())))
	if err != nil {
		f.t.Fatal(err)
	}
	return reply.Msg.GetVersion()
}

func suggestion(id string) *webv1.DefinitionCause {
	return &webv1.DefinitionCause{Cause: &webv1.DefinitionCause_Suggestion{Suggestion: &webv1.AppliedSuggestion{Id: id, Text: "Text " + id}}}
}

func withdrawal(ref *webv1.DefinitionRef, version uint32) *webv1.DefinitionCause {
	return &webv1.DefinitionCause{Cause: &webv1.DefinitionCause_Withdraws{Withdraws: &webv1.DefinitionVersionRef{Ref: ref, Version: version}}}
}

func add(text string) func(string) string {
	return func(prompt string) string { return prompt + "\n\n" + text }
}

func take(text string) func(string) string {
	return func(prompt string) string { return strings.Replace(prompt, "\n\n"+text, "", 1) }
}

func (f *suggestionsFixture) write(run func(context.Context, *store.Tx) error) {
	f.t.Helper()
	var inner error
	if err := f.db.Write(f.t.Context(), func(ctx context.Context, tx *store.Tx) error {
		inner = run(ctx, tx)
		return inner
	}); err != nil {
		f.t.Fatal(err, inner)
	}
}

func (f *suggestionsFixture) project(id, repository string) {
	f.t.Helper()
	workflowtest.Exec(f.t, f.db, "INSERT INTO projects (id, repository_id, name) VALUES ($1, $2, $3)", id, repository, "Project "+id)
	f.write(func(ctx context.Context, tx *store.Tx) error { return f.service.OpenRun(ctx, tx, id, "") })
}

// agent gives a new agent a place of a project's run and returns the prompt that a start would get.
func (f *suggestionsFixture) agent(id, project, place string) string {
	f.t.Helper()
	workflowtest.Exec(f.t, f.db, "INSERT INTO agents (id, name, holds_folder) VALUES ($1, $2, true)", id, "Agent "+id)
	var prompt string
	f.write(func(ctx context.Context, tx *store.Tx) error {
		run, err := workflowtest.RunOf(ctx, tx, project)
		if err != nil {
			return err
		}
		a, err := f.service.Assign(ctx, tx, run, id, place, "", 0)
		if err == nil {
			prompt = a.Profile.GetPrompt()
		}
		return err
	})
	return prompt
}

func (f *suggestionsFixture) received(agent string) {
	f.t.Helper()
	f.write(func(ctx context.Context, tx *store.Tx) error { return f.service.Received(ctx, tx, agent) })
}

func (f *suggestionsFixture) changes(repository string) []*webv1.SuggestedChange {
	f.t.Helper()
	reply, err := f.page.ListSuggestedChanges(f.t.Context(), connect.NewRequest(&webv1.ListSuggestedChangesRequest{RepositoryId: repository}))
	if err != nil {
		f.t.Fatal(err)
	}
	return reply.Msg.GetChanges()
}

// prompt returns the instructions of one version.
func (f *suggestionsFixture) prompt(ref *webv1.DefinitionRef, version uint32) string {
	f.t.Helper()
	reply, err := f.page.GetDefinition(f.t.Context(), connect.NewRequest(&webv1.GetDefinitionRequest{Ref: ref, Version: &version}))
	if err != nil {
		f.t.Fatal(err)
	}
	return reply.Msg.GetProfile().GetPrompt()
}

// change returns the change of the suggestion in the profile.
func (f *suggestionsFixture) change(ref *webv1.DefinitionRef, id string) *webv1.SuggestedChange {
	f.t.Helper()
	list := f.changes("")
	i := slices.IndexFunc(list, func(c *webv1.SuggestedChange) bool {
		return proto.Equal(c.GetRef(), ref) && c.GetSuggestion().GetId() == id
	})
	if i < 0 {
		f.t.Fatalf("The change %s is not listed: %v", id, list)
	}
	return list[i]
}

const (
	active   = webv1.SuggestedChangeState_SUGGESTED_CHANGE_STATE_ACTIVE
	proposed = webv1.SuggestedChangeState_SUGGESTED_CHANGE_STATE_PROPOSED
	ended    = webv1.SuggestedChangeState_SUGGESTED_CHANGE_STATE_ENDED
)

// An approved suggestion becomes a global version of a shipped profile. It keeps the suggestion, its
// reports, the base and the text before. A run pins the version once, so every later agent of an older
// run keeps the older text whatever is saved, withdrawn or reverted meanwhile.
func TestSuggestionBecomesAVersion(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newSuggestionsFixture(t, db)
		workflowtest.Exec(t, db, "INSERT INTO role_texts (role, text) VALUES ($1, 'The owner''s builder.')", int32(webv1.AgentRole_AGENT_ROLE_BUILDER))
		builder := globalAgent("builder")
		f.project("before", "repository")
		first := f.agent("before-1", "before", "builder")
		if draft := f.draft(builder); draft.GetProfile().GetPrompt() != "The owner's builder." || draft.GetBase().GetRef().GetScope() != webv1.DefinitionScope_DEFINITION_SCOPE_SHIPPED ||
			draft.GetVersion().GetVersion() != 0 || len(draft.GetVersion().GetSha256()) != 32 {
			t.Fatalf("The draft does not start from the owner's version of the shipped profile: %v", draft)
		}
		if v := f.save(builder, suggestion("one"), add("Rule one.")); v != 1 || !slices.Equal(f.approved, []string{"one: Text one"}) {
			t.Fatalf("The version is %d, and the approved suggestions are %q.", v, f.approved)
		}
		reply, err := f.page.GetDefinition(t.Context(), connect.NewRequest(&webv1.GetDefinitionRequest{Ref: builder}))
		if err != nil {
			t.Fatal(err)
		}
		origin := reply.Msg.GetOrigin()
		if s := origin.GetCause().GetSuggestion(); s.GetText() != "Text one" || !slices.Equal(s.GetReportIds(), []string{"report-of-one"}) ||
			origin.GetBefore().GetPrompt() != "The owner's builder." || origin.GetBase().GetRef().GetScope() != webv1.DefinitionScope_DEFINITION_SCOPE_SHIPPED ||
			reply.Msg.GetVersion().GetState() != webv1.DefinitionState_DEFINITION_STATE_APPROVED {
			t.Fatalf("The version records %v.", reply.Msg)
		}

		f.project("after", "repository")
		if text := f.agent("after-1", "after", "builder"); !strings.HasSuffix(text, "Rule one.") {
			t.Fatalf("A run after the approval starts with %q.", text)
		}
		if again := f.agent("before-2", "before", "builder"); again != first || strings.Contains(again, "Rule one.") {
			t.Fatalf("A later agent of the older run got %q.", again)
		}

		// Nothing is received before a session opened, and each run counts once.
		if c := f.change(builder, "one"); c.GetState() != active || c.GetReceived() != 0 {
			t.Fatalf("The change is %v before a session opened.", c)
		}
		f.received("before-1")
		f.received("after-1")
		f.received("after-1")
		f.agent("after-2", "after", "builder")
		f.received("after-2")
		if c := f.change(builder, "one"); c.GetReceived() != 1 || c.GetReceivers()[0].GetProjectId() != "after" || c.GetReceivers()[0].GetName() != "Project after" ||
			c.GetReceivers()[0].GetRunNumber() != 1 || c.GetReceivers()[0].GetProfileVersion() != 1 {
			t.Fatalf("The receivers are %v.", c.GetReceivers())
		}

		// Another suggestion and an edit of the owner keep the first change. The withdrawal takes out one.
		f.save(builder, suggestion("two"), add("Rule two."))
		p := f.draft(builder)
		edit := f.request(builder, p, nil, p.GetProfile().GetPrompt()+"\n\nMine.")
		if _, err := f.page.SaveDefinition(t.Context(), edit); err != nil {
			t.Fatal(err)
		}
		f.project("both", "repository")
		f.agent("both-1", "both", "builder")
		f.received("both-1")
		if v := f.save(builder, withdrawal(builder, 1), take("Rule one.")); v != 4 {
			t.Fatalf("The withdrawal is version %d.", v)
		}
		one, two := f.change(builder, "one"), f.change(builder, "two")
		if one.GetState() != ended || one.GetReceived() != 2 || two.GetState() != active || two.GetReceived() != 1 {
			t.Fatalf("After the withdrawal the changes are %v and %v.", one, two)
		}
		if text := f.draft(builder).GetProfile().GetPrompt(); text != "The owner's builder.\n\nRule two.\n\nMine." {
			t.Fatalf("The version after the withdrawal is %q.", text)
		}
		if text := f.agent("after-3", "after", "builder"); !strings.HasSuffix(text, "Rule one.") {
			t.Fatalf("The withdrawal reached the running run: %q", text)
		}

		// A change that the profile does not have cannot be withdrawn again.
		draft := f.draft(builder)
		if _, err := f.page.SaveDefinition(t.Context(), f.request(builder, draft, withdrawal(builder, 1), "Other.")); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("A second withdrawal gave %v.", err)
		}

		// A revert is a new version with the content of an earlier one, and brings its changes back.
		back := &webv1.DefinitionCause{Cause: &webv1.DefinitionCause_RevertsTo{RevertsTo: 1}}
		if _, err := f.page.SaveDefinition(t.Context(), f.request(builder, draft, back, "Another text.")); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("A revert with another content gave %v.", err)
		}
		if v := f.save(builder, back, func(string) string { return "The owner's builder.\n\nRule one." }); v != 5 {
			t.Fatalf("The revert is version %d.", v)
		}
		if one, two := f.change(builder, "one"), f.change(builder, "two"); one.GetState() != active || two.GetState() != ended {
			t.Fatalf("After the revert the changes are %v and %v.", one, two)
		}
	})
}

// The later agents of an import, such as its test writer, keep the text of their run too.
func TestSuggestionReachesTheNextImport(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newSuggestionsFixture(t, db)
		start := func(id string) {
			workflowtest.Exec(t, db, "INSERT INTO projects (id, repository_id, name, import_request_id) VALUES ($1, 'repository', $1, $1)", id)
			f.write(func(ctx context.Context, tx *store.Tx) error {
				return f.service.OpenRun(ctx, tx, id, workflow.RepositoryImport)
			})
		}
		start("older")
		f.save(globalAgent("import-test-writer"), suggestion("one"), add("Rule one."))
		start("newer")
		if text := f.agent("older-tests", "older", "test-writer"); text == "" || strings.Contains(text, "Rule one.") {
			t.Fatalf("The test writer of the older import got %q.", text)
		}
		if text := f.agent("newer-tests", "newer", "test-writer"); !strings.HasSuffix(text, "Rule one.") {
			t.Fatalf("The test writer of the newer import got %q.", text)
		}
	})
}

// A save whose base changed is refused, whatever changed it, and it does not use up the suggestion.
// The same request again returns its own version.
func TestStaleSuggestionIsRefused(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newSuggestionsFixture(t, db)
		reviewer := globalAgent("reviewer")
		stale := func(what string, draft *webv1.GetDefinitionResponse) {
			t.Helper()
			before := len(f.approved)
			if _, err := f.page.SaveDefinition(t.Context(), f.request(reviewer, draft, suggestion("late"), "Late.")); connect.CodeOf(err) != connect.CodeAborted {
				t.Fatalf("A save after %s gave %v.", what, err)
			}
			if len(f.approved) != before {
				t.Fatalf("The refused save after %s approved its suggestion.", what)
			}
		}
		draft := f.draft(reviewer)
		workflowtest.Exec(t, db, "INSERT INTO role_texts (role, text) VALUES ($1, 'The owner''s reviewer.')", int32(webv1.AgentRole_AGENT_ROLE_REVIEWER))
		stale("a change of the owner's text", draft)

		draft = f.draft(reviewer)
		request := f.request(reviewer, draft, suggestion("one"), "The owner's reviewer. One.")
		for range 2 {
			if reply, err := f.page.SaveDefinition(t.Context(), request); err != nil || reply.Msg.GetVersion() != 1 || len(f.approved) != 1 {
				t.Fatalf("The save gave %v, %v, and approved %q.", reply, err, f.approved)
			}
		}
		stale("the first global version", draft)

		// A repository's first version starts from the global one, and is refused when that one changes.
		own := agentRef(webv1.DefinitionScope_DEFINITION_SCOPE_REPOSITORY, "repository", "reviewer")
		draft = f.draft(own)
		if draft.GetBase().GetRef().GetScope() != webv1.DefinitionScope_DEFINITION_SCOPE_GLOBAL || draft.GetVersion().GetVersion() != 1 {
			t.Fatalf("The draft of the repository starts from %v.", draft)
		}
		f.save(reviewer, suggestion("two"), add("Two."))
		if _, err := f.page.SaveDefinition(t.Context(), f.request(own, draft, suggestion("late"), "Late.")); connect.CodeOf(err) != connect.CodeAborted {
			t.Fatalf("A save over a changed global base gave %v.", err)
		}
		// An empty change is refused, and so is a repository's version of a chat without a repository.
		draft = f.draft(reviewer)
		if _, err := f.page.SaveDefinition(t.Context(), f.request(reviewer, draft, suggestion("none"), draft.GetProfile().GetPrompt())); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("A suggestion without a change gave %v.", err)
		}
		for _, id := range []string{workflow.ProfileGlobalChat, workflow.ProfileStarterChat} {
			f.draft(globalAgent(id))
			ref := agentRef(webv1.DefinitionScope_DEFINITION_SCOPE_REPOSITORY, "repository", id)
			if _, err := f.page.GetDefinition(t.Context(), connect.NewRequest(&webv1.GetDefinitionRequest{Ref: ref, Draft: true})); connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Fatalf("The draft of %s for a repository gave %v.", id, err)
			}
		}
	})
}

// A suggestion for a repository's profile is only proposed. It has no effect on a run, it cannot be
// approved before a commit has it, and it shows the edit of the files. The next suggestion builds on it.
func TestSuggestionForARepositoryIsProposed(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newSuggestionsFixture(t, db)
		builder, own := globalAgent("builder"), agentRef(webv1.DefinitionScope_DEFINITION_SCOPE_REPOSITORY, "repository", "builder")
		f.save(builder, suggestion("global"), add("Global rule."))
		if v := f.save(own, suggestion("one"), add("Rule one.")); v != 1 {
			t.Fatalf("The proposal is version %d.", v)
		}
		f.project("proposal", "repository")
		if text := f.agent("agent", "proposal", "builder"); !strings.HasSuffix(text, "Global rule.") {
			t.Fatalf("A proposal without a commit reached a run: %q", text)
		}
		approve := connect.NewRequest(&webv1.DecideDefinitionRequest{Ref: own, Version: 1, Decision: webv1.DefinitionDecision_DEFINITION_DECISION_APPROVE})
		approve.Header().Set(store.RequestKeyHeader, "0198c4a5-1111-7000-8000-000000000001")
		if _, err := f.page.DecideDefinition(t.Context(), approve); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "not in a commit") {
			t.Fatalf("The approval of a version without a commit gave %v.", err)
		}
		reply, err := f.page.GetDefinition(t.Context(), connect.NewRequest(&webv1.GetDefinitionRequest{Ref: own}))
		if err != nil {
			t.Fatal(err)
		}
		files := reply.Msg.GetFiles()
		if len(files) != 2 || files[0].GetPath() != ".lgtm/agents/builder/agent.yaml" || files[0].Before != nil ||
			files[1].GetPath() != ".lgtm/agents/builder/prompt.md" || !strings.HasSuffix(files[1].GetContent(), "Global rule.\n\nRule one.") {
			t.Fatalf("The edit of the files is %v.", files)
		}
		if v := f.save(own, suggestion("two"), add("Rule two.")); v != 2 {
			t.Fatalf("The second proposal is version %d.", v)
		}
		for _, id := range []string{"global", "one", "two"} {
			if c := f.change(own, id); c.GetState() != proposed || c.GetReceived() != 0 {
				t.Fatalf("The change %s of the repository is %v.", id, c)
			}
		}
		if c := f.change(builder, "global"); c.GetState() != active {
			t.Fatalf("The global change is %v.", c)
		}
		if list := f.changes("another"); len(list) != 1 {
			t.Fatalf("Another repository lists %v.", list)
		}
		if v := f.save(own, withdrawal(own, 1), take("Rule one.")); v != 3 {
			t.Fatalf("The withdrawal is version %d.", v)
		}
		if one, two := f.change(own, "one"), f.change(own, "two"); one.GetState() != ended || two.GetState() != proposed {
			t.Fatalf("After the withdrawal the changes are %v and %v.", one, two)
		}
	})
}

// The withdrawal of a suggestion takes its text out, whatever it changes besides. The server refuses one
// that leaves the text in force, and the change stays active.
func TestWithdrawalTakesTheTextOut(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newSuggestionsFixture(t, db)
		workflowtest.Exec(t, db, "INSERT INTO role_texts (role, text) VALUES ($1, 'The owner''s builder.  ')", int32(webv1.AgentRole_AGENT_ROLE_BUILDER))
		builder := globalAgent("builder")
		// A second suggestion has the same text.
		f.save(builder, suggestion("one"), add("Text one"))
		f.save(builder, &webv1.DefinitionCause{Cause: &webv1.DefinitionCause_Suggestion{Suggestion: &webv1.AppliedSuggestion{Id: "again", Text: "Text one"}}}, add("Text one"))
		f.save(builder, suggestion("two"), add("The owner's words for two."))
		refused := func(what string, version uint32, prompt string, code connect.Code) {
			t.Helper()
			draft := f.draft(builder)
			if _, err := f.page.SaveDefinition(t.Context(), f.request(builder, draft, withdrawal(builder, version), prompt)); connect.CodeOf(err) != code {
				t.Fatalf("A withdrawal with %s gave %v.", what, err)
			}
		}
		full := f.draft(builder).GetProfile().GetPrompt()
		if full != "The owner's builder.  \n\nText one\n\nText one\n\nThe owner's words for two." {
			t.Fatalf("The instructions are %q.", full)
		}
		refused("the same text", 3, full, connect.CodeFailedPrecondition)
		refused("another edit that keeps the text", 3, "New. "+full, connect.CodeFailedPrecondition)
		refused("both copies", 1, "New. "+full, connect.CodeFailedPrecondition)
		if c := f.change(builder, "two"); c.GetState() != active {
			t.Fatalf("The refused withdrawal left the change %v.", c.GetState())
		}
		// One copy goes and the other change keeps its own.
		f.save(builder, withdrawal(builder, 1), take("Text one"))
		if one, again := f.change(builder, "one"), f.change(builder, "again"); one.GetState() != ended || again.GetState() != active {
			t.Fatalf("After the withdrawal of one copy the changes are %v and %v.", one, again)
		}
		// The owner takes the text out in another way.
		f.save(builder, withdrawal(builder, 3), func(string) string { return "Rewritten.\n\nText one" })
		if two, again := f.change(builder, "two"), f.change(builder, "again"); two.GetState() != ended || again.GetState() != active {
			t.Fatalf("After the edited withdrawal the changes are %v and %v.", two, again)
		}
	})
}

// A suggestion and its withdrawal change the instructions and nothing else, and white space alone is no
// change of them. A refused save leaves no version and approves nothing. A revert restores all of a version.
func TestSuggestionChangesOnlyTheInstructions(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newSuggestionsFixture(t, db)
		builder := globalAgent("builder")
		f.save(builder, suggestion("one"), add("Rule one."))
		draft := f.draft(builder)
		full := draft.GetProfile().GetPrompt()
		refused := func(what string, cause *webv1.DefinitionCause, prompt string, change func(*webv1.AgentProfile), code connect.Code) {
			t.Helper()
			request := f.request(builder, draft, cause, prompt)
			change(request.Msg.GetProfile())
			if _, err := f.page.SaveDefinition(t.Context(), request); connect.CodeOf(err) != code {
				t.Errorf("%s gave %v.", what, err)
			}
			if now := f.draft(builder); now.GetVersion().GetVersion() != 1 || len(f.approved) != 1 {
				t.Fatalf("%s left version %d and approved %q.", what, now.GetVersion().GetVersion(), f.approved)
			}
		}
		nothing := func(*webv1.AgentProfile) {}
		tool := func(p *webv1.AgentProfile) { p.Tools = append(p.Tools, "propose_starter") }
		permission := func(p *webv1.AgentProfile) { p.Permissions = append(p.Permissions, "map.plan") }
		name := func(p *webv1.AgentProfile) { p.Name = "Another" }
		without := strings.Replace(full, "\n\nRule one.", "", 1)
		for what, change := range map[string]func(*webv1.AgentProfile){"a tool": tool, "a permission": permission, "a name": name} {
			refused("A suggestion with only "+what, suggestion("two"), full, change, connect.CodeInvalidArgument)
			refused("A suggestion with a text and "+what, suggestion("two"), full+"\n\nText two", change, connect.CodeInvalidArgument)
			refused("A withdrawal with only "+what, withdrawal(builder, 1), full, change, connect.CodeInvalidArgument)
			refused("A withdrawal with the text and "+what, withdrawal(builder, 1), without, change, connect.CodeInvalidArgument)
		}
		spaces := strings.ReplaceAll(full, " ", "\n  ") + "\n\n"
		refused("A suggestion with white space", suggestion("two"), spaces, nothing, connect.CodeInvalidArgument)
		refused("A withdrawal with white space", withdrawal(builder, 1), spaces, nothing, connect.CodeFailedPrecondition)

		// The owner's ordinary edit changes the tools and the white space, and the change stays. The revert takes both back.
		request := f.request(builder, draft, nil, spaces)
		tool(request.Msg.GetProfile())
		if _, err := f.page.SaveDefinition(t.Context(), request); err != nil {
			t.Fatal(err)
		}
		if c := f.change(builder, "one"); c.GetState() != active {
			t.Fatalf("Other white space left the change %v.", c.GetState())
		}
		edited := f.draft(builder)
		back := f.request(builder, edited, &webv1.DefinitionCause{Cause: &webv1.DefinitionCause_RevertsTo{RevertsTo: 1}}, full)
		back.Msg.GetProfile().Tools = draft.GetProfile().GetTools()
		if reply, err := f.page.SaveDefinition(t.Context(), back); err != nil || reply.Msg.GetVersion() != 3 {
			t.Fatalf("The revert gave %v, %v.", reply, err)
		}
	})
}

// A suggestion can only take text out. It holds while that text is absent, its receivers are the runs
// that did not have the text, and its withdrawal brings the text back. The text of the suggestion can be
// what the instructions then say, which changes none of this.
func TestSuggestionThatTakesTextOut(t *testing.T) {
	t.Parallel()
	const before = "Build well.\n\n- Be brief and polite.\n- Ask first.\n\nKeep the tests. Never push."
	texts := map[string]string{"some words": "Be brief.", "a word before a dot": "Ask.", "everything": "Go."}
	for what, after := range map[string]string{
		"one sentence":        "Build well.\n\n- Be brief and polite.\n- Ask first.\n\nKeep the tests.",
		"some words":          "Build well.\n\n- Be brief.\n- Ask first.\n\nKeep the tests. Never push.",
		"a word before a dot": "Build well.\n\n- Be brief and polite.\n- Ask.\n\nKeep the tests. Never push.",
		"only a full stop":    "Build well.\n\n- Be brief and polite.\n- Ask first\n\nKeep the tests. Never push.",
		"two separate places": "Build well.\n\n- Ask first.\n\nKeep the tests.",
		"everything":          "Go.",
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			onBothDatabases(t, func(t *testing.T, db *store.Store) {
				f := newSuggestionsFixture(t, db)
				first := before
				if what == "everything" {
					first = before + " Go."
				}
				workflowtest.Exec(t, db, "INSERT INTO role_texts (role, text) VALUES ($1, $2)", int32(webv1.AgentRole_AGENT_ROLE_BUILDER), first)
				builder := globalAgent("builder")
				edit := func(prompt string) {
					t.Helper()
					if _, err := f.page.SaveDefinition(t.Context(), f.request(builder, f.draft(builder), nil, prompt)); err != nil {
						t.Fatal(err)
					}
				}
				open := func(id string) {
					f.project(id, "repository")
					f.agent(id+"-1", id, "builder")
					f.received(id + "-1")
				}
				is := func(when string, state webv1.SuggestedChangeState, received uint32) {
					t.Helper()
					if c := f.change(builder, "one"); c.GetState() != state || c.GetReceived() != received {
						t.Fatalf("%s the change is %v with %d runs, want %v with %d.", when, c.GetState(), c.GetReceived(), state, received)
					}
				}
				refused := func(when, prompt string) {
					t.Helper()
					if _, err := f.page.SaveDefinition(t.Context(), f.request(builder, f.draft(builder), withdrawal(builder, 1), prompt)); connect.CodeOf(err) != connect.CodeFailedPrecondition {
						t.Fatalf("%s the withdrawal gave %v.", when, err)
					}
				}
				open("older")
				cause := suggestion("one")
				cause.GetSuggestion().Text = cmp.Or(texts[what], cause.GetSuggestion().Text)
				f.save(builder, cause, func(string) string { return after })
				open("first")
				is("After the save", active, 1)
				refused("With another text", after+"\n\nMine.")
				refused("Without a change", after)
				if text := texts[what]; text != "" {
					refused("Without the suggested words", strings.Replace(after, text, "", 1)+"\n\nMine.")
				}

				// An ordinary edit keeps the change while the text is absent, and ends it with the text.
				edit(after + "\n\nMine.")
				open("second")
				is("After another edit", active, 2)
				edit(first)
				open("whole")
				is("With the text again", ended, 2)
				refused("After the end", first+"\n\nMine.")
				edit(after)
				open("third")
				is("Without the text again", active, 3)
				f.save(builder, withdrawal(builder, 1), func(string) string { return "Mine.\n\n" + strings.ReplaceAll(first, "\n\n", "\n") })
				open("late")
				is("After the withdrawal", ended, 3)
			})
		})
	}
}

// Each of two suggestions that did the same to a text is withdrawn on its own, in both orders.
func TestSameSuggestionTwice(t *testing.T) {
	t.Parallel()
	const twice, once, none = "Build.\n\nRule.\n\nRule.", "Build.\n\nRule.", "Build."
	for _, texts := range [][3]string{{none, once, twice}, {twice, once, none}} {
		for _, first := range []uint32{1, 2} {
			t.Run(fmt.Sprintf("%d words, %d first", len(strings.Fields(texts[0])), first), func(t *testing.T) {
				t.Parallel()
				onBothDatabases(t, func(t *testing.T, db *store.Store) {
					f := newSuggestionsFixture(t, db)
					workflowtest.Exec(t, db, "INSERT INTO role_texts (role, text) VALUES ($1, $2)", int32(webv1.AgentRole_AGENT_ROLE_BUILDER), texts[0])
					builder := globalAgent("builder")
					same := func(id string) *webv1.DefinitionCause {
						return &webv1.DefinitionCause{Cause: &webv1.DefinitionCause_Suggestion{Suggestion: &webv1.AppliedSuggestion{Id: id, Text: "Rule."}}}
					}
					f.save(builder, same("1"), func(string) string { return texts[1] })
					f.save(builder, same("2"), func(string) string { return texts[2] })
					other := 3 - first
					for i, version := range []uint32{first, other} {
						if _, err := f.page.SaveDefinition(t.Context(), f.request(builder, f.draft(builder), withdrawal(builder, version), texts[2-i]+" Mine.")); connect.CodeOf(err) != connect.CodeFailedPrecondition {
							t.Fatalf("Withdrawal %d with the change still there gave %v.", i+1, err)
						}
						f.save(builder, withdrawal(builder, version), func(string) string { return texts[1-i] })
						if i == 0 {
							if gone, stays := f.change(builder, fmt.Sprint(first)), f.change(builder, fmt.Sprint(other)); gone.GetState() != ended || stays.GetState() != active {
								t.Fatalf("After the first withdrawal the changes are %v and %v.", gone.GetState(), stays.GetState())
							}
						}
					}
					if c := f.change(builder, fmt.Sprint(other)); c.GetState() != ended {
						t.Fatalf("After both withdrawals the second change is %v.", c.GetState())
					}
				})
			})
		}
	}
}

// Only a run whose instructions had the text received a change, and each of those runs can be read, also
// after the withdrawal.
func TestEveryReceiverHadTheText(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newSuggestionsFixture(t, db)
		builder := globalAgent("builder")
		open := func(id string) {
			f.project(id, "repository")
			f.agent(id+"-1", id, "builder")
			f.received(id + "-1")
		}
		reached := func(what string, want int) {
			t.Helper()
			c := f.change(builder, "one")
			seen := map[string]bool{}
			for offset := 0; offset < want+20; offset += 20 {
				reply, err := f.page.ListSuggestedChanges(t.Context(), connect.NewRequest(&webv1.ListSuggestedChangesRequest{Ref: c.GetRef(), Change: c.GetChange(), ReceiverOffset: uint32(offset)}))
				if err != nil || len(reply.Msg.GetChanges()) != 1 || len(reply.Msg.GetChanges()[0].GetReceivers()) > 20 || reply.Msg.GetChanges()[0].GetReceived() != uint32(want) {
					t.Fatalf("%s: the page from %d is %v, %v.", what, offset, reply, err)
				}
				for _, r := range reply.Msg.GetChanges()[0].GetReceivers() {
					seen[r.GetProjectId()] = true
				}
			}
			if len(seen) != want || c.GetReceived() != uint32(want) || seen["replaced"] {
				t.Fatalf("%s: %d runs are reached of %d: %v", what, len(seen), want, seen)
			}
		}
		f.save(builder, suggestion("one"), add("Rule one."))
		f.save(builder, suggestion("two"), add("Rule two."))
		for i := range 45 {
			open(fmt.Sprintf("run-%02d", i))
		}
		reached("after 45 runs", 45)

		// The owner replaces the whole text with an ordinary edit.
		draft := f.draft(builder)
		if _, err := f.page.SaveDefinition(t.Context(), f.request(builder, draft, nil, "Another builder.")); err != nil {
			t.Fatal(err)
		}
		open("replaced")
		if c := f.change(builder, "one"); c.GetState() != ended {
			t.Fatalf("The change is %v although the instructions lost it.", c.GetState())
		}
		reached("after the text was replaced", 45)
		draft = f.draft(builder)
		if _, err := f.page.SaveDefinition(t.Context(), f.request(builder, draft, withdrawal(builder, 1), "Third.")); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("The withdrawal of a change that is gone gave %v.", err)
		}

		// The owner brings the earlier version back, runs get it again, and then it is withdrawn.
		f.save(builder, &webv1.DefinitionCause{Cause: &webv1.DefinitionCause_RevertsTo{RevertsTo: 2}}, func(string) string {
			return f.prompt(builder, 2)
		})
		open("again")
		f.save(builder, withdrawal(builder, 1), take("Rule one."))
		open("late")
		reached("after the withdrawal", 46)
		if two := f.change(builder, "two"); two.GetState() != active || two.GetReceived() != 47 {
			t.Fatalf("The other change is %v with %d runs.", two.GetState(), two.GetReceived())
		}
	})
}

// Every active change stays on the page, however many there are.
func TestEverySuggestedChangeIsListed(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newSuggestionsFixture(t, db)
		const count = 210
		scribe := globalAgent("test-writer")
		f.save(scribe, suggestion("0"), add("Rule 0."))
		// Each further version starts from the one before it.
		f.write(func(ctx context.Context, tx *store.Tx) error {
			for i := 1; i < count; i++ {
				origin, err := proto.Marshal(&webv1.DefinitionOrigin{Cause: suggestion(fmt.Sprint(i)), Base: &webv1.DefinitionVersionRef{Ref: scribe, Version: uint32(i)}})
				if err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `INSERT INTO definitions (kind, scope, repository_id, id, version, name, body, sha256, state, origin, before_body, saved_at)
SELECT kind, scope, repository_id, id, $1, name, body, sha256, state, $2, before_body, saved_at FROM definitions WHERE version = 1`, i+1, origin); err != nil {
					return err
				}
			}
			return nil
		})
		list := f.changes("")
		if len(list) != count || slices.ContainsFunc(list, func(c *webv1.SuggestedChange) bool { return c.GetState() != active }) {
			t.Fatalf("%d of %d changes are listed.", len(list), count)
		}
		f.save(scribe, withdrawal(scribe, 1), take("Rule 0."))
		if c := f.change(scribe, "0"); c.GetState() != ended {
			t.Fatalf("The oldest change is %v after its withdrawal.", c)
		}
	})
}

// A repository's own agent has one run for as long as the repository exists. Its next conversation takes
// the newest versions, and so do the agents that it starts from then on. The change names the run once,
// and only after a session opened with it. The agent of a project keeps its version.
func TestRepositoryAgentTakesTheNewestVersion(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newSuggestionsFixture(t, db)
		workflowtest.Exec(t, db, "INSERT INTO projects (id, repository_id, name, kind) VALUES ('own', 'repository', 'Own', 'repository')")
		f.write(func(ctx context.Context, tx *store.Tx) error { return f.service.OpenRun(ctx, tx, "own", "") })
		f.project("work", "repository")
		lead, builder := globalAgent("repository-agent"), globalAgent("builder")
		f.agent("own-lead", "own", "lead")
		f.agent("old-helper", "own", "builder")
		f.agent("project-lead", "work", "lead")
		f.received("own-lead")
		told := func(agent string) string {
			t.Helper()
			var prompt string
			f.write(func(ctx context.Context, tx *store.Tx) error {
				a, err := workflow.ReadAssignment(ctx, tx, agent)
				if err == nil {
					prompt = a.Profile.GetPrompt()
				}
				return err
			})
			return prompt
		}
		renew := func(agent string) {
			t.Helper()
			f.write(func(ctx context.Context, tx *store.Tx) error { return f.service.RenewProfiles(ctx, tx, agent) })
		}
		f.save(lead, suggestion("one"), add("Rule one."))
		f.save(globalAgent("lead"), suggestion("project"), add("Rule one."))
		f.save(builder, suggestion("helper"), add("Rule one."))
		if strings.Contains(told("own-lead"), "Rule one.") {
			t.Fatal("The change reached the conversation that runs.")
		}
		for _, agent := range []string{"own-lead", "old-helper", "project-lead"} {
			renew(agent)
		}
		for agent, want := range map[string]bool{"own-lead": true, "old-helper": false, "project-lead": false} {
			if got := strings.Contains(told(agent), "Rule one."); got != want {
				t.Errorf("The next conversation of %s has the change: %t, want %t.", agent, got, want)
			}
		}
		if text := f.agent("new-helper", "own", "builder"); !strings.HasSuffix(text, "Rule one.") {
			t.Errorf("An agent that starts after the new conversation got %q.", text)
		}
		is := func(ref *webv1.DefinitionRef, id string, version uint32) {
			t.Helper()
			c := f.change(ref, id)
			if c.GetReceived() != min(version, 1) || version > 0 && (c.GetReceivers()[0].GetProjectId() != "own" || c.GetReceivers()[0].GetProfileVersion() != version) {
				t.Fatalf("The change %s was received by %v, want version %d of one run.", id, c.GetReceivers(), version)
			}
		}
		is(lead, "one", 0)
		f.received("old-helper")
		is(builder, "helper", 0)
		f.received("own-lead")
		f.received("new-helper")
		is(lead, "one", 1)
		is(builder, "helper", 1)
		f.save(lead, suggestion("two"), add("Rule two."))
		renew("own-lead")
		is(lead, "one", 1)
		f.received("own-lead")
		is(lead, "one", 2)
		is(lead, "two", 2)
	})
}
