package linktest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The contract limits the encoded nested HarnessDescription, including cut, to 32,768 bytes.
const itemSevenDescriptionLimit = 32768

// itemSevenDescriptionFits measures only the nested description, as the contract states.
func itemSevenDescriptionFits(description *linkv1.HarnessDescription) bool {
	return proto.Size(description) <= itemSevenDescriptionLimit
}

// itemSevenLargeSession offers more models than fit. Each model identifier and label has
// the largest allowed size, and the text is repetitive so that no display mask applies.
func itemSevenLargeSession() itemSevenSession {
	session := itemSevenSession{
		version: itemSevenAdapter,
		// The mode "weird" is not a recognized permission mode and is never described.
		modes:   []itemSevenOption{{"auto", "Auto"}, {"plan", "Plan"}, {"weird", "Weird"}},
		efforts: []itemSevenOption{{"low", "Low"}, {"high", "High"}},
		models:  []itemSevenOption{{itemSevenDefaultModel, "Standard"}},
	}
	for i := range 200 {
		id := fmt.Sprintf("model-%04d-", i)
		label := fmt.Sprintf("Model %04d ", i)
		session.models = append(session.models, itemSevenOption{
			id:   id + strings.Repeat("m", 128-len(id)),
			name: label + strings.Repeat("x", 128-len(label)),
		})
	}
	return session
}

// itemSevenExpectedDescription returns the description the runner must send according to the
// contract's priority for models and their efforts.
// Every description carries the permission levels of the harness's profile, which are all five
// for Claude Code, and they count in the budget before any option (issue 272).
func itemSevenExpectedDescription(session itemSevenSession) *linkv1.HarnessDescription {
	description := &linkv1.HarnessDescription{AdapterVersion: session.version, SignedIn: true, Cut: true,
		Levels: []linkv1.PermissionLevel{
			linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY,
			linkv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE,
			linkv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING,
			linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW,
			linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS,
		}}
	cut := false
	take := func(dst *[]*linkv1.HarnessOption, options []itemSevenOption, keep func(string) bool) {
		for _, option := range options {
			if keep != nil && !keep(option.id) {
				continue
			}
			*dst = append(*dst, &linkv1.HarnessOption{Id: option.id, Label: option.name})
			if !itemSevenDescriptionFits(description) {
				*dst = (*dst)[:len(*dst)-1]
				cut = true
				return
			}
		}
	}
	recognized := func(id string) bool {
		return slices.Contains([]string{"plan", "default", "acceptEdits", "auto", "bypassPermissions"}, id)
	}
	take(&description.Modes, session.modes, recognized)
	take(&description.DefaultModelEfforts, session.efforts, nil)
	for i, option := range session.models {
		model := &linkv1.HarnessModel{Id: option.id, Label: option.name}
		description.Models = append(description.Models, model)
		if !itemSevenDescriptionFits(description) {
			description.Models = description.Models[:len(description.Models)-1]
			cut = true
			break
		}
		if i == 0 {
			take(&model.Efforts, session.efforts, nil)
		} else {
			take(&model.Efforts, session.otherEfforts[option.id], nil)
		}
	}
	description.Cut = cut
	return description
}

// itemSevenExactDescription builds a valid signed-in description whose nested encoding is
// exactly size bytes.
func itemSevenExactDescription(t *testing.T, size int) *linkv1.HarnessDescription {
	t.Helper()
	description := &linkv1.HarnessDescription{
		AdapterVersion: itemSevenAdapter, SignedIn: true, Cut: true,
		Modes:  []*linkv1.HarnessOption{{Id: "auto", Label: "Auto"}},
		Models: []*linkv1.HarnessModel{{Id: accountUsageOpus, Label: "Opus", Efforts: []*linkv1.HarnessOption{{Id: "medium", Label: "Medium"}}}},
	}
	for n := 0; size-proto.Size(description) > 200; n++ {
		id := fmt.Sprintf("pad-%04d-", n)
		description.Models = append(description.Models, &linkv1.HarnessModel{
			Id: id + strings.Repeat("p", 70-len(id)), Label: strings.Repeat("P", 70)})
	}
	base := len(description.Models)
	for idLength := 1; idLength <= 128; idLength++ {
		for labelLength := 0; labelLength <= 128; labelLength++ {
			description.Models = append(description.Models[:base], &linkv1.HarnessModel{
				Id: strings.Repeat("e", idLength), Label: strings.Repeat("E", labelLength)})
			if proto.Size(description) == size {
				return description
			}
		}
	}
	t.Fatalf("Could not build a description of exactly %d bytes.", size)
	return nil
}

// itemSevenReferenceEvent wraps a description in the largest fixed envelope of a report.
func itemSevenReferenceEvent(description *linkv1.HarnessDescription) (*linkv1.HarnessDescribed, *linkv1.Event, *linkv1.OpenRequest) {
	report := &linkv1.HarnessDescribed{
		CommandId: "10000000-0000-4000-8000-000000000041", Harness: "claude",
		Result: &linkv1.HarnessDescribed_Description{Description: description},
	}
	event := &linkv1.Event{
		Number:     math.MaxInt64,
		HappenedAt: &timestamppb.Timestamp{Seconds: -62135596800, Nanos: 999999999},
		Report:     &linkv1.Event_HarnessDescribed{HarnessDescribed: report},
	}
	return report, event, &linkv1.OpenRequest{Kind: &linkv1.OpenRequest_Event{Event: event}}
}

// itemSevenWebDescription is the copy of a link description that the website receives. The
// two messages share their field numbers, except the permission levels, which are field 10 of
// the link message and field 7 of the website message.
func itemSevenWebDescription(t *testing.T, description *linkv1.HarnessDescription) *webv1.HarnessDescription {
	t.Helper()
	copied := proto.Clone(description).(*linkv1.HarnessDescription)
	copied.Levels = nil
	encoded, err := proto.Marshal(copied)
	web := new(webv1.HarnessDescription)
	if err != nil || proto.Unmarshal(encoded, web) != nil {
		t.Fatal("Could not copy the description to the website message.")
	}
	for _, level := range description.GetLevels() {
		web.Levels = append(web.Levels, webv1.PermissionLevel(level))
	}
	return web
}

// This group took 36 seconds alone with the race detector on 2026-11-29. Its case CutAndUnusable alone took 35
// seconds: the runner describes a session of 200 models three times, and each description took about 7.5 seconds,
// because the adapter answers one configuration request for each model. It waits for no limit of the product.
func TestSprintFiveHarnessChoices(t *testing.T) {
	t.Parallel()
	t.Run("NestedBudget", parallel(testItemSevenNestedBudget))
	t.Run("ScriptedDescription", parallel(testItemSevenScriptedDescription))
	t.Run("CutAndUnusable", parallel(testItemSevenCutAndUnusable))
}

// NestedBudget proves the oracle at the exact boundary and measures the fixed envelope apart
// from the nested description.
func testItemSevenNestedBudget(t *testing.T) {
	exact := itemSevenExactDescription(t, itemSevenDescriptionLimit)
	over := itemSevenExactDescription(t, itemSevenDescriptionLimit+1)
	if !itemSevenDescriptionFits(exact) || itemSevenDescriptionFits(over) {
		t.Fatal("The description budget does not end exactly at 32,768 nested bytes.")
	}
	if !exact.GetCut() || !exact.GetSignedIn() || exact.GetModes()[0].GetId() != "auto" {
		t.Fatal("The exact description is not a signed-in base with the required mode and cut.")
	}
	for _, item := range []struct {
		description *linkv1.HarnessDescription
		sizes       [3]int
	}{{exact, [3]int{32818, 32852, 32856}}, {over, [3]int{32819, 32853, 32857}}} {
		report, event, frame := itemSevenReferenceEvent(item.description)
		got := [3]int{proto.Size(report), proto.Size(event), proto.Size(frame)}
		if got != item.sizes {
			t.Fatalf("The reference envelope measured %v, want %v.", got, item.sizes)
		}
		// The envelope stays inside the Event and frame limits, so only the nested budget decides.
		if got[1] > 49152 || got[2] > 65536 {
			t.Fatal("The reference envelope exceeds a limit of the Event or the link frame.")
		}
	}

	session := itemSevenLargeSession()
	want := itemSevenExpectedDescription(session)
	if !want.GetCut() || !itemSevenDescriptionFits(want) || len(want.GetModels()) < 3 ||
		len(want.GetModels()) >= len(session.models) {
		t.Fatal("The large session does not produce a cut description with several models.")
	}
	if ids := []string{want.GetModes()[0].GetId(), want.GetModes()[1].GetId()}; len(want.GetModes()) != 2 || ids[0] != "auto" || ids[1] != "plan" {
		t.Fatal("The oracle kept an unrecognized permission mode or reordered the modes.")
	}
	if len(want.GetDefaultModelEfforts()) != 2 || want.GetModels()[0].GetId() != itemSevenDefaultModel || len(want.GetModels()[0].GetEfforts()) != 2 {
		t.Fatal("The oracle did not keep the default-model efforts and the default model first.")
	}
	next := proto.Clone(want).(*linkv1.HarnessDescription)
	following := session.models[len(want.GetModels())]
	next.Models = append(next.Models, &linkv1.HarnessModel{Id: following.id, Label: following.name})
	if itemSevenDescriptionFits(next) {
		t.Fatal("The oracle stopped before the first model that does not fit.")
	}
}

// ScriptedDescription drives the fixture's scenarios through the real scripted agent and
// checks that they offer what the oracle assumes.
func testItemSevenScriptedDescription(t *testing.T) {
	agent := buildItemSevenAgent(t, t.TempDir())
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	session := itemSevenLargeSession()
	write := func(name string, scenario []byte) string {
		path := filepath.Join(dir, name)
		if os.WriteFile(path, scenario, 0o600) != nil {
			t.Fatal("Could not write a description scenario.")
		}
		return path
	}
	never := filepath.Join(dir, "never")

	t.Run("Choices", func(t *testing.T) {
		// Serial. The cases use the same session.
		d := startItemSevenDriver(t, agent, write("describe.json", itemSevenDescribeScenario(session, never)), dir)
		var info struct {
			AgentInfo struct {
				Version string `json:"version"`
			} `json:"agentInfo"`
		}
		if json.Unmarshal(d.call("initialize", map[string]int{"protocolVersion": 1}), &info) != nil || info.AgentInfo.Version != session.version {
			t.Fatal("The description scenario did not report the adapter version.")
		}
		config := itemSevenConfigOf(t, d.call("session/new", map[string]any{"cwd": dir, "mcpServers": []string{}}))
		modeConfig, modes := itemSevenCategory(config, "mode")
		_, efforts := itemSevenCategory(config, "thought_level")
		modelConfig, models := itemSevenCategory(config, "model")
		if modeConfig.ID != "mode" || !slices.Equal(modes, session.modes) || !slices.Equal(efforts, session.efforts) ||
			modelConfig.CurrentValue != itemSevenDefaultModel || !slices.Equal(models, session.models) {
			t.Fatal("The description scenario did not offer the session's choices.")
		}
		for _, model := range session.models[1:] {
			applied := itemSevenConfigOf(t, d.call("session/set_config_option",
				map[string]string{"sessionId": itemSevenDescribeID, "configId": "model", "value": model.id}))
			current, _ := itemSevenCategory(applied, "model")
			if _, own := itemSevenCategory(applied, "thought_level"); current.CurrentValue != model.id || own != nil {
				t.Fatal("A non-default model did not become current without efforts of its own.")
			}
		}
	})
	t.Run("SignedOut", func(t *testing.T) {
		// Serial. The cases use the same session.
		d := startItemSevenDriver(t, agent, write("signed-out.json", itemSevenSignedOutScenario(session, never)), dir)
		d.call("initialize", map[string]int{"protocolVersion": 1})
		notice := d.frame()
		var status struct {
			State string `json:"state"`
		}
		if notice.Method != "auth/status_update" || notice.ID != nil || json.Unmarshal(notice.Params, &status) != nil || status.State != "unauthenticated" {
			t.Fatal("The signed-out scenario did not report the unauthenticated state.")
		}
		if config := itemSevenConfigOf(t, d.call("session/new", map[string]any{"cwd": dir, "mcpServers": []string{}})); len(config) != 0 {
			t.Fatal("The signed-out scenario offered choices.")
		}
	})
}

// CutAndUnusable proves the cut description, the explicit choices, the exact boundary across
// the link, an oversize description that is acknowledged but not applied, and the signed-out
// refusal.
func testItemSevenCutAndUnusable(t *testing.T) {
	requirePostgres(t)
	session := itemSevenLargeSession()
	// Keep two approved models ahead of the cut so an explicit choice can
	// differ from the saved default in both its model and its effort.
	approved := modelPolicySession()
	copy(session.models, approved.models[:2])
	session.efforts = approved.efforts
	session.otherEfforts = map[string][]itemSevenOption{session.models[1].id: approved.efforts}
	want := itemSevenExpectedDescription(session)
	f := newItemSevenFixture(t, itemSevenOptions{session: session})

	describes := func() int {
		return f.wire.countCommands(func(c itemSevenCommand) bool { return c.describe.GetHarness() == "claude" })
	}
	latest := func(after int) (itemSevenCommand, itemSevenReport) {
		t.Helper()
		var command itemSevenCommand
		waitFor(t, 30*time.Second, "a new DescribeHarness command for claude", func() bool { return describes() > after })
		commands, _, _ := f.wire.observe()
		for _, c := range commands {
			if c.describe.GetHarness() == "claude" {
				command = c
			}
		}
		report := f.wire.waitReport(t, "the HarnessDescribed report of the newest command", func(r itemSevenReport) bool {
			return r.described.GetCommandId() == command.id
		})
		f.wire.waitAck(t, report.number)
		return command, report
	}

	_, first := latest(0)
	got := first.described.GetDescription()
	if !proto.Equal(got, want) || !got.GetCut() || first.sizes[0] > itemSevenDescriptionLimit {
		t.Fatal("The real description is not the oracle's cut prefix within the nested budget.")
	}
	webWant := itemSevenWebDescription(t, want)
	choice := f.choices.waitItem(t, "the cut description in the choice watch", func(c *webv1.HarnessChoice) bool {
		return c.GetRunnerId() == f.id && c.GetHarness() == "claude" && proto.Equal(c.GetDescription(), webWant)
	})
	choiceID := choice.GetId()
	stored := func() []byte {
		return scalar[[]byte](t, f.db, "SELECT result FROM harness_choices WHERE id=$1", choiceID)
	}
	repository := func() string {
		path, _, _ := gitCheckout(t)
		return f.addCheckout(t, path).GetRepository().GetId()
	}

	// Omitted choices use the saved defaults, an explicit model and effort start, and a cut
	// model is refused before any row is written.
	lead, start := f.startLead(t, &webv1.CreateProjectRequest{RepositoryId: repository(), Goal: "item seven default choices"})
	if start.start.GetModelId() != accountUsageOpus || start.start.GetEffortId() != "medium" ||
		start.start.GetPermissionLevel() != linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW {
		t.Fatal("A project without explicit choices did not start with the saved defaults and automatic review.")
	}
	advertised := want.GetModels()[1].GetId()
	explicit, start := f.startLead(t, &webv1.CreateProjectRequest{RepositoryId: repository(), Goal: "item seven advertised model", ModelId: proto.String(advertised), EffortId: proto.String("high")})
	if start.start.GetModelId() != advertised || start.start.GetEffortId() != "high" {
		t.Fatal("The advertised model and effort did not reach the start.")
	}
	f.stopLead(t, lead.GetLeadAgentId())
	f.stopLead(t, explicit.GetLeadAgentId())
	cutModel := session.models[len(want.GetModels())].id
	cutRepo := repository()
	agentsBefore := itemSevenCount(t, f.db, "SELECT count(*) FROM agents")
	_, err := f.createProject(t.Context(), f.projects, newPairedID(), &webv1.CreateProjectRequest{
		RepositoryId: cutRepo, Goal: "item seven cut model", ModelId: proto.String(cutModel)})
	requireItemSevenRefusal(t, err, connect.CodeFailedPrecondition, itemSevenChoiceMissing, "CreateProject with a cut model")
	if itemSevenCount(t, f.db, "SELECT count(*) FROM projects WHERE repository_id=$1", cutRepo) != 0 ||
		itemSevenCount(t, f.db, "SELECT count(*) FROM agents") != agentsBefore {
		t.Fatal("A refused cut model left a project or a lead.")
	}

	// A description of exactly 32,768 nested bytes is applied.
	exact := itemSevenExactDescription(t, itemSevenDescriptionLimit)
	f.wire.setRewrite(func(event *linkv1.Event) *linkv1.Event {
		if described := event.GetHarnessDescribed(); described != nil {
			described.Result = &linkv1.HarnessDescribed_Description{Description: exact}
			return event
		}
		return nil
	})
	before := describes()
	requestScan(t, &f.commandFixture)
	_, boundary := latest(before)
	if boundary.sizes[0] != itemSevenDescriptionLimit {
		t.Fatal("The forwarded boundary description was not exactly 32,768 nested bytes.")
	}
	webExact := itemSevenWebDescription(t, exact)
	f.choices.waitItem(t, "the boundary description in the choice watch", func(c *webv1.HarnessChoice) bool {
		return c.GetId() == choiceID && proto.Equal(c.GetDescription(), webExact)
	})
	applied := stored()
	usable, _ := f.startLead(t, &webv1.CreateProjectRequest{RepositoryId: repository(), Goal: "item seven boundary choices"})
	f.stopLead(t, usable.GetLeadAgentId())

	// One byte more is acknowledged and advances the mark, and nothing is applied.
	over := itemSevenExactDescription(t, itemSevenDescriptionLimit+1)
	f.wire.setRewrite(func(event *linkv1.Event) *linkv1.Event {
		if described := event.GetHarnessDescribed(); described != nil {
			described.Result = &linkv1.HarnessDescribed_Description{Description: over}
			return event
		}
		return nil
	})
	before = describes()
	requestScan(t, &f.commandFixture)
	_, oversize := latest(before)
	if oversize.sizes[0] != itemSevenDescriptionLimit+1 {
		t.Fatal("The forwarded oversize description was not 32,769 nested bytes.")
	}
	waitFor(t, 20*time.Second, "the machine mark to cover the oversize report", func() bool {
		return scalar[int64](t, f.db, "SELECT event_mark FROM link_machines WHERE machine_id=$1", f.id) >= int64(oversize.number)
	})
	if !bytes.Equal(stored(), applied) {
		t.Fatal("The oversize description replaced the stored choice.")
	}
	if seen := f.choices.waitItem(t, "the choice watch entry", func(c *webv1.HarnessChoice) bool { return c.GetId() == choiceID }); !proto.Equal(seen.GetDescription(), webExact) {
		t.Fatal("The oversize description reached the choice watch.")
	}
	f.wire.setRewrite(nil)

	// A signed-out adapter without choices is a fixed failure and is not selectable.
	f.writeDescribe(t, itemSevenSignedOutScenario(session, f.marker("signed-out", "never")))
	before = describes()
	requestScan(t, &f.commandFixture)
	_, signedOut := latest(before)
	if signedOut.described.GetFailure() != linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_SIGNED_OUT {
		t.Fatal("The signed-out adapter did not report the fixed signed-out failure.")
	}
	f.choices.waitItem(t, "the signed-out failure in the choice watch", func(c *webv1.HarnessChoice) bool {
		return c.GetId() == choiceID && c.GetFailure() == webv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_SIGNED_OUT
	})
	signedOutRepo := repository()
	_, err = f.createProject(t.Context(), f.projects, newPairedID(), &webv1.CreateProjectRequest{RepositoryId: signedOutRepo, Goal: "item seven signed out"})
	requireItemSevenRefusal(t, err, connect.CodeFailedPrecondition,
		"Claude Code is signed out on Item seven fixture. The provider refused the sign-in Personal.", "CreateProject on a signed-out harness")
	if itemSevenCount(t, f.db, "SELECT count(*) FROM projects WHERE repository_id=$1", signedOutRepo) != 0 {
		t.Fatal("A refused signed-out project left a row.")
	}
	if itemSevenCount(t, f.db, "SELECT count(*) FROM harness_choices WHERE machine_id=$1 AND harness='claude'", f.id) != 1 {
		t.Fatal("The machine and harness pair lost its single stable choice record.")
	}
}
