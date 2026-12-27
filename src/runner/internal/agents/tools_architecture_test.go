package agents

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
)

// wantArchitectureTools are the ten tools of the dedicated Architecture agent, in the order of
// the list that the agent reads.
var wantArchitectureTools = []string{
	"architecture_overview", "architecture_find", "architecture_show", "architecture_path",
	"architecture_files", "architecture_read_source", "architecture_submit_plan", "architecture_describe",
	"architecture_answer", "architecture_submit_review",
}

// TestArchitectureToolSet checks that the Architecture set has exactly its ten tools and that no
// other set, and no repository chat, lists one of them.
func TestArchitectureToolSet(t *testing.T) {
	t.Parallel()
	scope := testScope{toolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_ARCHITECTURE}.scope()
	if !slices.Equal(scope.names(), wantArchitectureTools) {
		t.Fatalf("the Architecture set names %q, want %q", scope.names(), wantArchitectureTools)
	}
	var listed []string
	for _, definition := range scope.definitions() {
		name, _ := definition["name"].(string)
		listed = append(listed, name)
		description, _ := definition["description"].(string)
		schema, _ := definition["inputSchema"].(map[string]any)
		if len(description) < 80 || schema["type"] != "object" || schema["additionalProperties"] != false {
			t.Errorf("the tool %s has no full description or no closed schema", name)
		}
		if _, err := json.Marshal(definition); err != nil {
			t.Errorf("the definition of %s cannot be written as JSON: %v", name, err)
		}
	}
	if !slices.Equal(listed, wantArchitectureTools) {
		t.Fatalf("the Architecture set lists %q, want %q", listed, wantArchitectureTools)
	}
	for number := range linkv1.AgentToolSet_name {
		set := linkv1.AgentToolSet(number)
		if set == linkv1.AgentToolSet_AGENT_TOOL_SET_ARCHITECTURE {
			continue
		}
		for _, other := range []testScope{{toolSet: set}, {toolSet: set, repositoryChat: true}} {
			for _, name := range other.names() {
				if strings.HasPrefix(name, "architecture_") {
					t.Errorf("the set %s (repository chat %t) lists %s", set, other.repositoryChat, name)
				}
			}
			for _, definition := range other.definitions() {
				if name, _ := definition["name"].(string); strings.HasPrefix(name, "architecture_") {
					t.Errorf("the set %s (repository chat %t) defines %s", set, other.repositoryChat, name)
				}
			}
		}
	}
	// The Architecture agent has none of the tools that act on a checkout, a board or a browser.
	for _, name := range slices.Concat(wantLeadTools, wantWorkerTools, wantRepositoryTools) {
		if slices.Contains(scope.names(), name) {
			t.Errorf("the Architecture set lists %s", name)
		}
	}
}

// TestArchitectureToolSchemas checks what the schemas promise the agent: the paging argument of
// the five reading tools, the limit of a source read, the words of each enumeration, and the whole
// shape of a plan with an example that the contract accepts.
func TestArchitectureToolSchemas(t *testing.T) {
	t.Parallel()
	schemas := map[string]map[string]any{}
	descriptions := map[string]string{}
	for _, definition := range toolsOfSet(linkv1.AgentToolSet_AGENT_TOOL_SET_ARCHITECTURE) {
		data, err := json.Marshal(definition)
		if err != nil {
			t.Fatal(err)
		}
		var read struct {
			Name        string         `json:"name"`
			Description string         `json:"description"`
			Schema      map[string]any `json:"inputSchema"`
		}
		if err := json.Unmarshal(data, &read); err != nil {
			t.Fatal(err)
		}
		schemas[read.Name], descriptions[read.Name] = read.Schema, read.Description
	}
	properties := func(schema map[string]any) map[string]any {
		found, _ := schema["properties"].(map[string]any)
		return found
	}
	required := func(schema map[string]any) []string {
		var names []string
		list, _ := schema["required"].([]any)
		for _, name := range list {
			names = append(names, name.(string))
		}
		slices.Sort(names)
		return names
	}
	for name, want := range map[string][]string{
		"architecture_overview": nil, "architecture_find": {"query"}, "architecture_show": {"item"},
		"architecture_path": {"from", "to"}, "architecture_files": nil, "architecture_read_source": {"path"},
		"architecture_submit_plan": {"areas", "name", "summary"}, "architecture_answer": {"follow_ups", "items", "text", "title"},
	} {
		if got := required(schemas[name]); !slices.Equal(got, want) {
			t.Errorf("the tool %s requires %q, want %q", name, got, want)
		}
	}
	for _, name := range wantArchitectureTools[:5] {
		if _, paged := properties(schemas[name])["page"]; !paged || !strings.Contains(descriptions[name], "page") {
			t.Errorf("the reading tool %s does not explain its pages", name)
		}
	}
	count, _ := properties(schemas["architecture_read_source"])["line_count"].(map[string]any)
	if count["maximum"] != float64(400) || !strings.Contains(descriptions["architecture_read_source"], "400 lines") ||
		!strings.Contains(descriptions["architecture_read_source"], "Git tracks") {
		t.Errorf("architecture_read_source does not state its limits: %v", count)
	}

	plan := properties(schemas["architecture_submit_plan"])
	planFields := (&webv1.ArchitecturePlan{}).ProtoReflect().Descriptor().Fields()
	if len(plan) != planFields.Len() {
		t.Errorf("the plan schema has %d fields, and the contract has %d", len(plan), planFields.Len())
	}
	// Every message of the plan lists exactly the fields of the contract.
	for field, message := range map[string]proto.Message{
		"areas": &webv1.ArchitecturePlanArea{}, "links": &webv1.ArchitecturePlanLink{}, "flows": &webv1.ArchitecturePlanFlow{},
		"tour": &webv1.ArchitecturePlanStep{}, "descriptions": &webv1.ArchitecturePlanDescription{},
	} {
		list, _ := plan[field].(map[string]any)
		items, _ := list["items"].(map[string]any)
		fields := message.ProtoReflect().Descriptor().Fields()
		var want, got []string
		for i := range fields.Len() {
			want = append(want, string(fields.Get(i).Name()))
		}
		for name := range properties(items) {
			got = append(got, name)
		}
		slices.Sort(want)
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("the schema of %s has the fields %q, and the contract has %q", field, got, want)
		}
	}
	areas, _ := plan["areas"].(map[string]any)
	area, _ := areas["items"].(map[string]any)
	kind, _ := properties(area)["kind"].(map[string]any)
	kinds, _ := kind["enum"].([]any)
	if len(kinds) != len(webv1.ArchitectureAreaKind_name)-1 || !slices.Contains(kinds, any("service")) || slices.Contains(kinds, any("unspecified")) {
		t.Errorf("the area kinds of the schema are %v", kinds)
	}
	status, _ := properties(area)["status"].(map[string]any)
	if statuses, _ := status["enum"].([]any); len(statuses) != len(webv1.ArchitectureStatus_name)-1 || !slices.Contains(statuses, any("legacy")) {
		t.Errorf("the statuses of the schema are %v", status["enum"])
	}
	links, _ := plan["links"].(map[string]any)
	link, _ := links["items"].(map[string]any)
	linkKind, _ := properties(link)["kind"].(map[string]any)
	if linkKinds, _ := linkKind["enum"].([]any); len(linkKinds) != len(webv1.ArchitectureLinkKind_name)-1 || !slices.Contains(linkKinds, any("rpc")) {
		t.Errorf("the link kinds of the schema are %v", linkKind["enum"])
	}

	// The description shows the example, and the example is a plan that the conversion accepts.
	description := descriptions["architecture_submit_plan"]
	if !strings.Contains(description, architecturePlanExample) {
		t.Fatal("the description of architecture_submit_plan does not show the example")
	}
	for _, word := range []string{"name", "summary", "areas", "parent", "label", "kind", "status", "details", "paths", "exclude",
		"links", "from", "to", "reason", "flows", "steps", "tour", "ignore", "descriptions"} {
		if !strings.Contains(architecturePlanExample, `"`+word+`"`) {
			t.Errorf("the example of a plan does not show %s", word)
		}
	}
	request, refusal := toolRequest("architecture_submit_plan", json.RawMessage(architecturePlanExample))
	if refusal != "" {
		t.Fatalf("the example of a plan was refused: %s", refusal)
	}
	example := request.GetArchitecture().GetSubmitPlan()
	if example.GetName() != "Shop" || len(example.GetAreas()) != 4 || len(example.GetLinks()) != 1 || len(example.GetFlows()) != 1 ||
		len(example.GetFlows()[0].GetSteps()) != 2 || len(example.GetTour()) != 1 || len(example.GetIgnore()) != 1 || len(example.GetDescriptions()) != 1 {
		t.Fatalf("the example of a plan lost a part: %v", example)
	}
	if area := example.GetAreas()[3]; area.GetKind() != webv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_TOOLING ||
		area.GetStatus() != webv1.ArchitectureStatus_ARCHITECTURE_STATUS_LEGACY {
		t.Fatalf("the example's words were not read: %v", area)
	}
	if area := example.GetAreas()[1]; area.GetParent() != "web" || area.GetDetails() == "" || !slices.Equal(area.GetPaths(), []string{"web/src/checkout/**"}) {
		t.Fatalf("the example's nested area was not read: %v", area)
	}
	if example.GetAreas()[0].GetExclude()[0] != "web/src/**/*.test.ts" || example.GetLinks()[0].GetKind() != webv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_MESSAGE {
		t.Fatalf("the example's link or exclusion was not read: %v", example)
	}
}

// TestArchitectureToolRequests checks the typed request of each tool.
func TestArchitectureToolRequests(t *testing.T) {
	t.Parallel()
	convert := func(name, arguments string) *linkv1.ArchitectureToolRequest {
		t.Helper()
		request, refusal := toolRequest(name, json.RawMessage(arguments))
		if refusal != "" {
			t.Fatalf("%s %s was refused: %s", name, arguments, refusal)
		}
		if request.GetArchitecture() == nil {
			t.Fatalf("%s did not become an Architecture request", name)
		}
		return request.GetArchitecture()
	}
	lookups := []struct {
		name, arguments string
		want            *linkv1.ArchitectureLookup
	}{
		{"architecture_overview", `{}`, &linkv1.ArchitectureLookup{Kind: linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_OVERVIEW}},
		{"architecture_overview", `{"section":"endpoints","page":2}`, &linkv1.ArchitectureLookup{
			Kind: linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_OVERVIEW, Query: "endpoints", Page: 2}},
		{"architecture_find", `{"query":"OrderStore"}`, &linkv1.ArchitectureLookup{
			Kind: linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_FIND, Query: "OrderStore"}},
		{"architecture_show", `{"item":"server/orders/store.go","page":1}`, &linkv1.ArchitectureLookup{
			Kind: linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_SHOW, Item: "server/orders/store.go", Page: 1}},
		{"architecture_path", `{"from":"web","to":"api","page":null}`, &linkv1.ArchitectureLookup{
			Kind: linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_PATH, Item: "web", To: "api"}},
		{"architecture_files", `{"item":"server/orders"}`, &linkv1.ArchitectureLookup{
			Kind: linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_FILES, Item: "server/orders"}},
		{"architecture_files", `{}`, &linkv1.ArchitectureLookup{Kind: linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_FILES}},
	}
	for _, tc := range lookups {
		if got := convert(tc.name, tc.arguments).GetLookup(); !proto.Equal(got, tc.want) {
			t.Errorf("%s %s became %v, want %v", tc.name, tc.arguments, got, tc.want)
		}
	}
	if got := convert("architecture_read_source", `{"path":"server/main.go"}`).GetReadSource(); !proto.Equal(got,
		&linkv1.ArchitectureSourceRead{Path: "server/main.go", StartLine: 1, LineCount: 200}) {
		t.Errorf("a source read without a range became %v", got)
	}
	if got := convert("architecture_read_source", `{"path":"server/main.go","start_line":41,"line_count":400}`).GetReadSource(); !proto.Equal(got,
		&linkv1.ArchitectureSourceRead{Path: "server/main.go", StartLine: 41, LineCount: 400}) {
		t.Errorf("a source read with a range became %v", got)
	}
	answer := convert("architecture_answer", `{"text":"The order is saved by the store.",
		"items":[{"item_id":"f:server/orders/store.go","note":"Writes the row."},"a:api"],"walkthrough":true,
		"title":"Saving an order","follow_ups":["Who reads the row?","What fails?"]}`).GetAnswer()
	if answer.GetText() != "The order is saved by the store." || !answer.GetWalkthrough() || len(answer.GetItems()) != 2 ||
		answer.GetTitle() != "Saving an order" || !slices.Equal(answer.GetFollowUps(), []string{"Who reads the row?", "What fails?"}) ||
		answer.GetItems()[0].GetItemId() != "f:server/orders/store.go" || answer.GetItems()[0].GetNote() != "Writes the row." ||
		answer.GetItems()[1].GetItemId() != "a:api" {
		t.Errorf("an answer became %v", answer)
	}
	if answer := convert("architecture_answer", `{"text":"Short."}`).GetAnswer(); answer.GetText() != "Short." || len(answer.GetItems()) != 0 || answer.GetWalkthrough() {
		t.Errorf("an answer without items became %v", answer)
	}

	many := make([]string, 25)
	for i := range many {
		many[i] = `"a:x"`
	}
	refusals := []struct{ name, arguments, want string }{
		{"architecture_find", `{}`, "The argument query is required."},
		{"architecture_find", `{"query":"   "}`, "The argument query is required."},
		{"architecture_find", `{"query":7}`, "The argument query must be text."},
		{"architecture_find", `{"query":"x","limit":5}`, "The tool architecture_find has no argument limit."},
		{"architecture_find", `{"query":"` + strings.Repeat("x", 513) + `"}`, "The argument query is longer than 512 bytes."},
		{"architecture_find", `["x"]`, "The arguments must be an object."},
		{"architecture_find", `{"query":`, "The arguments could not be read."},
		{"architecture_show", `{"item":"x","page":-1}`, "The argument page must be a whole number from 0."},
		{"architecture_show", `{"item":"x","page":1.5}`, "The argument page must be a whole number from 0."},
		{"architecture_show", `{"item":"x","page":"2"}`, "The argument page must be a whole number from 0."},
		{"architecture_path", `{"from":"web"}`, "The argument to is required."},
		{"architecture_read_source", `{}`, "The argument path is required."},
		{"architecture_read_source", `{"path":"a.go","line_count":401}`, "The argument line_count must be a whole number from 1 to 400."},
		{"architecture_read_source", `{"path":"a.go","line_count":0}`, "The argument line_count must be a whole number from 1 to 400."},
		{"architecture_read_source", `{"path":"a.go","start_line":0}`, "The argument start_line must be a whole number from 1."},
		{"architecture_read_source", `{"path":"a.go","checkout_path":"/fixture"}`, "The tool architecture_read_source has no argument checkout_path."},
		{"architecture_answer", `{}`, "The argument text is required."},
		{"architecture_answer", `{"text":"` + strings.Repeat("x", 6001) + `"}`, "The argument text is longer than 6000 bytes."},
		{"architecture_answer", `{"text":"x","walkthrough":"yes"}`, "The argument walkthrough must be true or false."},
		{"architecture_answer", `{"text":"x","items":"a:api"}`, "The argument items must be a list."},
		{"architecture_answer", `{"text":"x","items":[` + strings.Join(many, ",") + `]}`, "The argument items holds more than 24 items."},
		{"architecture_answer", `{"text":"x","items":[{"id":"a:api"}]}`, "items[1] has no field id. Its fields are item_id and note."},
		{"architecture_answer", `{"text":"x","items":[{"note":"x"}]}`, "The field items[1].item_id is required."},
		{"architecture_answer", `{"text":"x","items":[7]}`, "items[1] must be an object with item_id and note."},
		{"architecture_answer", `{"text":"x","title":"` + strings.Repeat("t", 81) + `"}`, "The argument title is longer than 80 bytes."},
		{"architecture_answer", `{"text":"x","follow_ups":"Why?"}`, "The argument follow_ups must be a list of texts."},
		{"architecture_answer", `{"text":"x","follow_ups":["a","b","c","d"]}`, "The argument follow_ups holds more than 3 texts."},
		{"architecture_answer", `{"text":"x","follow_ups":["a",2]}`, "follow_ups[2] must be a text of at most 200 bytes."},
	}
	for _, tc := range refusals {
		if request, refusal := toolRequest(tc.name, json.RawMessage(tc.arguments)); request != nil || refusal != tc.want {
			t.Errorf("%s %.60s was answered %q, want %q", tc.name, tc.arguments, refusal, tc.want)
		}
	}
}

// TestArchitecturePlanConversion checks the conversion of a plan: an enumeration is accepted by
// its short word and by its full name, and a plan that cannot be read is refused with a sentence
// that names the field.
func TestArchitecturePlanConversion(t *testing.T) {
	t.Parallel()
	plan := func(arguments string) (*webv1.ArchitecturePlan, string) {
		request, refusal := toolRequest("architecture_submit_plan", json.RawMessage(arguments))
		return request.GetArchitecture().GetSubmitPlan(), refusal
	}
	const head = `{"name":"Shop","summary":"A shop.",`
	for _, tc := range []struct {
		word   string
		kind   webv1.ArchitectureAreaKind
		status webv1.ArchitectureStatus
		link   webv1.ArchitectureLinkKind
	}{
		{`"kind":"service","status":"legacy"`, webv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_SERVICE,
			webv1.ArchitectureStatus_ARCHITECTURE_STATUS_LEGACY, webv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_RPC},
		{`"kind":"ARCHITECTURE_AREA_KIND_SERVICE","status":"ARCHITECTURE_STATUS_LEGACY"`, webv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_SERVICE,
			webv1.ArchitectureStatus_ARCHITECTURE_STATUS_LEGACY, webv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_RPC},
		{`"kind":" Service ","status":"Legacy"`, webv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_SERVICE,
			webv1.ArchitectureStatus_ARCHITECTURE_STATUS_LEGACY, webv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_RPC},
		{`"kind":"architecture_area_kind_data","status":""`, webv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_DATA,
			webv1.ArchitectureStatus_ARCHITECTURE_STATUS_UNSPECIFIED, webv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_RPC},
		{`"kind":"infrastructure","status":null`, webv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_INFRASTRUCTURE,
			webv1.ArchitectureStatus_ARCHITECTURE_STATUS_UNSPECIFIED, webv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_RPC},
	} {
		got, refusal := plan(head + `"areas":[{"id":"api","label":"Order server",` + tc.word + `,"summary":"Saves orders.","paths":["server/**"]}],
			"links":[{"from":"api","to":"web","kind":"rpc","reason":"Generated runner."}]}`)
		if refusal != "" {
			t.Errorf("%s was refused: %s", tc.word, refusal)
			continue
		}
		if area := got.GetAreas()[0]; area.GetKind() != tc.kind || area.GetStatus() != tc.status || got.GetLinks()[0].GetKind() != tc.link {
			t.Errorf("%s became kind %s, status %s and link kind %s", tc.word, area.GetKind(), area.GetStatus(), got.GetLinks()[0].GetKind())
		}
	}
	// Every short word of the three enumerations is read, and so is a word with a dash.
	for number, name := range webv1.ArchitectureLinkKind_name {
		if number == 0 {
			continue
		}
		for _, word := range []string{strings.ToLower(strings.TrimPrefix(name, "ARCHITECTURE_LINK_KIND_")), name,
			strings.ReplaceAll(strings.ToLower(strings.TrimPrefix(name, "ARCHITECTURE_LINK_KIND_")), "_", "-")} {
			got, refusal := plan(head + `"areas":[{"id":"a","label":"A","kind":"library","summary":"x"}],"links":[{"from":"a","to":"a","kind":"` + word + `","reason":"x"}]}`)
			if refusal != "" || int32(got.GetLinks()[0].GetKind()) != number {
				t.Errorf("the link kind %q became %v (%s)", word, got.GetLinks(), refusal)
			}
		}
	}

	// A plan that a model wrapped in one argument is read, as an object and as its JSON text.
	const inner = `{"name":"Shop","summary":"A shop.","areas":[{"id":"api","label":"Order server","kind":"service","summary":"Saves orders."}]}`
	text, _ := json.Marshal(inner)
	for _, wrapped := range []string{`{"plan":` + inner + `}`, `{"plan":` + string(text) + `}`} {
		if got, refusal := plan(wrapped); refusal != "" || got.GetName() != "Shop" || len(got.GetAreas()) != 1 {
			t.Errorf("the wrapped plan %.30s became %v (%s)", wrapped, got, refusal)
		}
	}
	// One pattern written as text is a list of one pattern.
	if got, refusal := plan(head + `"areas":[{"id":"api","label":"A","kind":"service","summary":"x","paths":"server/**"}],"ignore":"**/testdata/**"}`); refusal != "" ||
		!slices.Equal(got.GetAreas()[0].GetPaths(), []string{"server/**"}) || !slices.Equal(got.GetIgnore(), []string{"**/testdata/**"}) {
		t.Errorf("a single pattern became %v (%s)", got, refusal)
	}

	const area = `{"id":"api","label":"Order server","kind":"service","summary":"Saves orders."}`
	for _, tc := range []struct{ arguments, want string }{
		{`{"summary":"A shop.","areas":[` + area + `]}`, "The field name of the plan is required."},
		{`{"name":"Shop","summary":"A shop."}`, "The field areas of the plan is required. A plan needs at least one area."},
		{`{"name":"Shop","summary":"A shop.","areas":[]}`, "The field areas of the plan is required. A plan needs at least one area."},
		{head + `"areas":[` + area + `],"modules":[]}`,
			"The plan has no field modules. Its fields are name, summary, areas, links, flows, tour, ignore and descriptions."},
		{head + `"areas":[` + area + `,{"id":"web","title":"Browser app"}]}`,
			"areas[2] has no field title. Its fields are id, parent, label, kind, status, summary, details, paths, exclude and technical."},
		{head + `"areas":[{"id":"api","label":"A","kind":"microservice","summary":"x"}]}`,
			`The field areas[1].kind is "microservice", which is not a known value. Use interface, service, worker, library, feature, data, contract, configuration, test, tooling, infrastructure or documentation.`},
		{head + `"areas":[{"id":"api","label":"A","kind":"service","status":"dead","summary":"x"}]}`,
			`The field areas[1].status is "dead", which is not a known value. Use shipped, test, generated, vendored, legacy, experiment, documentation or tooling.`},
		{head + `"areas":[{"id":"api","label":"A","kind":3,"summary":"x"}]}`,
			"The field areas[1].kind must be interface, service, worker, library, feature, data, contract, configuration, test, tooling, infrastructure or documentation."},
		{head + `"areas":[` + area + `],"links":[{"from":"api","to":"web","kind":"grpc","reason":"x"}]}`,
			`The field links[1].kind is "grpc", which is not a known value. Use import, call, http, rpc, message, store_read, store_write, queue, external or other.`},
		{head + `"areas":{"api":` + area + `}}`, "The field areas must be a list."},
		{head + `"areas":["api"]}`, "The field areas[1] must be an object."},
		{head + `"areas":[{"id":7,"label":"A","kind":"service","summary":"x"}]}`, "The field areas[1].id must be text."},
		{head + `"areas":[{"id":"api","label":"A","kind":"service","summary":"x","paths":[["server"]]}]}`, "The field areas[1].paths[1] must be text."},
		{head + `"areas":[{"id":"api","label":"A","kind":"service","summary":"x","paths":{"a":"b"}}]}`, "The field areas[1].paths must be a list."},
		{head + `"areas":[` + area + `],"flows":[{"id":"f","title":"F","steps":[{"item":"api","title":"One"},{"item":"api","step":2}]}]}`,
			"flows[1].steps[2] has no field step. Its fields are item, title and note."},
		{head + `"areas":[` + area + `],"flows":[{"id":"f","title":"F","steps":"api"}]}`, "The field flows[1].steps must be a list."},
		{head + `"areas":[` + area + `],"tour":[null]}`, "The field tour[1] is empty."},
		{head + `"areas":[` + area + `],"descriptions":[{"item":"a.go","label":["A"]}]}`, "The field descriptions[1].label must be text."},
		{`{"plan":"not json"}`, "The argument plan could not be read as a JSON object."},
		{`"plan"`, "The arguments must be an object."},
	} {
		if got, refusal := plan(tc.arguments); got != nil || refusal != tc.want {
			t.Errorf("the plan %.70s was answered %q, want %q", tc.arguments, refusal, tc.want)
		}
	}
}

// TestArchitectureToolResults checks what the agent reads: the server's text as it is, an error
// for a plan that was not accepted, and a refusal with its sentence.
func TestArchitectureToolResults(t *testing.T) {
	t.Parallel()
	read := func(result map[string]any) (string, bool) {
		t.Helper()
		content, _ := result["content"].([]map[string]string)
		isError, _ := result["isError"].(bool)
		if len(content) != 1 {
			t.Fatalf("the result has %d texts", len(content))
		}
		return content[0]["text"], isError
	}
	lookup := &linkv1.ArchitectureToolRequest{Action: &linkv1.ArchitectureToolRequest_Lookup{Lookup: &linkv1.ArchitectureLookup{}}}
	submit := &linkv1.ArchitectureToolRequest{Action: &linkv1.ArchitectureToolRequest_SubmitPlan{SubmitPlan: &webv1.ArchitecturePlan{}}}
	answer := &linkv1.ArchitectureToolRequest{Action: &linkv1.ArchitectureToolRequest_Answer{Answer: &linkv1.ArchitectureAnswerDraft{}}}
	for _, tc := range []struct {
		name    string
		request *linkv1.ArchitectureToolRequest
		result  *linkv1.ArchitectureToolResult
		text    string
		isError bool
	}{
		{"a lookup", lookup, &linkv1.ArchitectureToolResult{Text: "Programs:\n  api  server/main.go:12\n"}, "Programs:\n  api  server/main.go:12\n", false},
		{"an empty lookup", lookup, &linkv1.ArchitectureToolResult{}, "LGTM Studio's server returned no result.", false},
		{"an accepted plan", submit, &linkv1.ArchitectureToolResult{Text: "The plan was accepted.", Accepted: true}, "The plan was accepted.", false},
		{"a refused plan", submit, &linkv1.ArchitectureToolResult{Text: "areas[2].paths[1] matches no file."}, "areas[2].paths[1] matches no file.", true},
		{"a refused plan without a text", submit, &linkv1.ArchitectureToolResult{}, "The plan was not accepted.", true},
		{"an answer", answer, &linkv1.ArchitectureToolResult{Accepted: true}, "Done.", false},
	} {
		if text, isError := read(architectureResult(tc.request, tc.result)); text != tc.text || isError != tc.isError {
			t.Errorf("%s reads %q (error %t), want %q (error %t)", tc.name, text, isError, tc.text, tc.isError)
		}
	}
	// The general result path gives the text too, never a JSON value around it.
	if text, isError := read(toolResult(&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_Architecture{
		Architecture: &linkv1.ArchitectureToolResult{Text: "one\ntwo"}}})); text != "one\ntwo" || isError {
		t.Errorf("the general result path reads %q", text)
	}
}

// TestArchitectureDescribeRequest checks how a batch of descriptions reaches the server: an empty
// call asks for the next items, a batch keeps every field, and a batch above the bound or with an
// unknown field is refused before the server sees it.
func TestArchitectureDescribeRequest(t *testing.T) {
	t.Parallel()
	request, refusal := architectureToolRequest(architectureDescribeTool, json.RawMessage(`{}`))
	if refusal != "" || request.GetArchitecture().GetDescribe() == nil || len(request.GetArchitecture().GetDescribe().GetDescriptions()) != 0 {
		t.Fatalf("an empty call was read as %v, %q", request, refusal)
	}
	request, refusal = architectureToolRequest(architectureDescribeTool, json.RawMessage(
		`{"descriptions":[{"item":"server/orders/store.go","label":"Order store","summary":"Reads and writes the saved orders."}]}`))
	got := request.GetArchitecture().GetDescribe().GetDescriptions()
	if refusal != "" || len(got) != 1 || got[0].GetItem() != "server/orders/store.go" || got[0].GetLabel() != "Order store" ||
		got[0].GetSummary() != "Reads and writes the saved orders." {
		t.Fatalf("a batch was read as %v, %q", got, refusal)
	}
	var many []string
	for i := range architectureDescribeBatch + 1 {
		many = append(many, fmt.Sprintf(`{"item":"f%d.go","label":"File %d","summary":"Does one thing."}`, i, i))
	}
	if _, refusal = architectureToolRequest(architectureDescribeTool, json.RawMessage(`{"descriptions":[`+strings.Join(many, ",")+`]}`)); refusal == "" {
		t.Error("a batch above the bound was accepted")
	}
	if _, refusal = architectureToolRequest(architectureDescribeTool, json.RawMessage(`{"descriptions":[{"item":"a.go","label":"A","colour":"red"}]}`)); refusal == "" {
		t.Error("a description with an unknown field was accepted")
	}
	// Notes of changed cards travel in the same call, also without descriptions.
	request, refusal = architectureToolRequest(architectureDescribeTool, json.RawMessage(
		`{"notes":[{"item":"server/orders/store.go","note":"Keeps each refund beside its order."}]}`))
	notes := request.GetArchitecture().GetDescribe().GetNotes()
	if refusal != "" || len(notes) != 1 || notes[0].GetItem() != "server/orders/store.go" || notes[0].GetNote() != "Keeps each refund beside its order." {
		t.Fatalf("a batch of notes was read as %v, %q", notes, refusal)
	}
	many = many[:0]
	for i := range architectureNotes + 1 {
		many = append(many, fmt.Sprintf(`{"item":"f%d.go","note":"Changed for the task."}`, i))
	}
	if _, refusal = architectureToolRequest(architectureDescribeTool, json.RawMessage(`{"notes":[`+strings.Join(many, ",")+`]}`)); refusal == "" {
		t.Error("a batch of notes above the bound was accepted")
	}
	if _, refusal = architectureToolRequest(architectureDescribeTool, json.RawMessage(`{"notes":[{"item":"a.go","note":"A note.","why":"none"}]}`)); refusal == "" {
		t.Error("a note with an unknown field was accepted")
	}
}

// TestArchitectureReviewRequest checks how a design review of a blueprint reaches the server: the
// kind of a finding is read from its short word, every field is kept, and a review without a
// summary or with an unknown field is refused before the server sees it.
func TestArchitectureReviewRequest(t *testing.T) {
	t.Parallel()
	request, refusal := architectureToolRequest(architectureReviewTool, json.RawMessage(
		`{"summary":"Sound, but the day list is missing.","findings":[{"kind":"risky_dependency","item_id":"orders","to_item_id":"records",`+
			`"title":"One store","detail":"A slow store stops the shop."},{"kind":"missing-part","item_id":"web","title":"No day list","detail":"The bakery sees nothing."}]}`))
	review := request.GetArchitecture().GetSubmitReview()
	if refusal != "" || review.GetSummary() != "Sound, but the day list is missing." || len(review.GetFindings()) != 2 {
		t.Fatalf("a review was read as %v, %q", review, refusal)
	}
	first, second := review.GetFindings()[0], review.GetFindings()[1]
	if first.GetKind() != webv1.ArchitectureReviewFindingKind_ARCHITECTURE_REVIEW_FINDING_KIND_RISKY_DEPENDENCY || first.GetItemId() != "orders" ||
		first.GetToItemId() != "records" || first.GetDetail() != "A slow store stops the shop." ||
		second.GetKind() != webv1.ArchitectureReviewFindingKind_ARCHITECTURE_REVIEW_FINDING_KIND_MISSING_PART {
		t.Fatalf("the findings were read as %v", review.GetFindings())
	}
	if _, refusal = architectureToolRequest(architectureReviewTool, json.RawMessage(`{"findings":[]}`)); refusal == "" {
		t.Error("a review without a summary was accepted")
	}
	if _, refusal = architectureToolRequest(architectureReviewTool, json.RawMessage(`{"summary":"Fine.","findings":[{"kind":"gap","item_id":"web","title":"T","detail":"D"}]}`)); !strings.Contains(refusal, "findings[1].kind") {
		t.Errorf("a finding of an unknown kind was answered %q", refusal)
	}
	if _, refusal = architectureToolRequest(architectureReviewTool, json.RawMessage(`{"summary":"Fine.","colour":"red"}`)); !strings.Contains(refusal, "The review has no field colour") {
		t.Errorf("a review with an unknown field was answered %q", refusal)
	}
	failed := architectureResult(request.GetArchitecture(), &linkv1.ArchitectureToolResult{})
	if failed["isError"] != true {
		t.Errorf("a refused review reached the agent as %v", failed)
	}
}

// TestArchitectureDescribeLimitsMatchTheContract checks that the bounds of one architecture_describe
// call are the ones that the link contract states, 40 descriptions and 15 notes, and that the text
// the agent reads keeps the guidance for both the descriptions and the notes.
func TestArchitectureDescribeLimitsMatchTheContract(t *testing.T) {
	t.Parallel()
	source, err := os.ReadFile("../../../contracts/proto/lgtm/link/v1/architecture.proto")
	if err != nil {
		t.Fatal(err)
	}
	bound := func(pattern string) int {
		match := regexp.MustCompile(pattern).FindSubmatch(source)
		if match == nil {
			t.Fatalf("The link contract states no bound for %q.", pattern)
		}
		n, _ := strconv.Atoi(string(match[1]))
		return n
	}
	if got := bound(`// At most (\d+) descriptions\.`); got != architectureDescribeBatch {
		t.Errorf("The contract allows %d descriptions in one call, the runner %d.", got, architectureDescribeBatch)
	}
	if got := bound(`// At most (\d+) notes on changed cards`); got != architectureNotes {
		t.Errorf("The contract allows %d notes in one call, the runner %d.", got, architectureNotes)
	}
	for _, definition := range toolDefinitions() {
		if name, _ := definition["name"].(string); name != architectureDescribeTool {
			continue
		}
		encoded, _ := json.Marshal(definition)
		text := string(encoded)
		for _, want := range []string{
			"Send at most 40 descriptions per call", "usually 3 to 15", "a sixteenth note",
			`"maxItems":40`, `"maxItems":15`, "at most 15. Absent or empty when you write none",
			// The explicit mark of a package as an outside service, which no name of a package replaces.
			"marks that package as an outside service", "never for its name alone",
		} {
			if !strings.Contains(text, want) {
				t.Errorf("The text of architecture_describe lost %q.", want)
			}
		}
		return
	}
	t.Fatal("No architecture_describe tool is listed.")
}
