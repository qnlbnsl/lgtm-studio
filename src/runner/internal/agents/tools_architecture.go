package agents

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// The owner decided on 2026-12-15 that Architecture owns a dedicated agent. It is a global chat
// with the tool set AGENT_TOOL_SET_ARCHITECTURE and nothing else. It has ten tools. The server
// answers all of them from the scan and the saved graph. The agent has no folder of the checkout,
// so it cannot run repository code or read an untracked file. For architecture_read_source the
// server returns a grant, and the runner reads the lines itself (architecture_source.go).
//
// The modes do not differ here. In every mode the agent runs on the runner that holds the
// checkout, and that runner reads the source lines.

// The names of the ten tools of the dedicated Architecture agent. Since 2026-12-18 the agent of a
// design review submits its findings with architecture_submit_review; the server takes that tool
// only from the agent of a running review, and refuses every other tool to that agent.
const (
	architectureOverviewTool   = "architecture_overview"
	architectureFindTool       = "architecture_find"
	architectureShowTool       = "architecture_show"
	architecturePathTool       = "architecture_path"
	architectureFilesTool      = "architecture_files"
	architectureReadSourceTool = "architecture_read_source"
	architectureSubmitPlanTool = "architecture_submit_plan"
	architectureAnswerTool     = "architecture_answer"
	architectureDescribeTool   = "architecture_describe"
	architectureReviewTool     = "architecture_submit_review"
)

// The names of the three map tools of a lead, a team lead and a builder. Since 2026-12-18 these
// agents look things up in the newest saved Architecture map of their repository, with the owner's
// consent. Each tool sends the lookup of the dedicated agent's tool of the same kind, and the
// server answers it from the saved map only. They read no source and change nothing.
const (
	mapFindTool = "map_find"
	mapShowTool = "map_show"
	mapPathTool = "map_path"
)

// mapToolNames are the map tools, which only a start with map_tools offers.
var mapToolNames = []string{mapFindTool, mapShowTool, mapPathTool}

// mapToolLookups maps each map tool to the dedicated agent's tool whose arguments it takes.
var mapToolLookups = map[string]string{mapFindTool: architectureFindTool, mapShowTool: architectureShowTool, mapPathTool: architecturePathTool}

// mapToolOf returns the map tool whose lookup a request is, or an empty text.
func mapToolOf(request *linkv1.ArchitectureToolRequest) string {
	switch request.GetLookup().GetKind() {
	case linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_FIND:
		return mapFindTool
	case linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_SHOW:
		return mapShowTool
	case linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_PATH:
		return mapPathTool
	}
	return ""
}

// mapToolDefinitions returns the schemas of the map tools: the arguments of the dedicated agent's
// tools of the same kind, with descriptions for an agent that works on the code.
func mapToolDefinitions(architecture []toolSchema) []toolSchema {
	descriptions := map[string]string{
		mapFindTool: "Find files, named definitions, endpoints, stores, outside services and areas in the saved " +
			"Architecture map of this repository whose name, path, address or description holds your words. Each " +
			"match comes with its identifier, its kind, and its path and line. Use it before a wide search of the " +
			"code. The answer says which commit the map was drawn at, and whether the checkout has changed since.",
		mapShowTool: "Show one item of the saved Architecture map of this repository: what it is for, its named " +
			"definitions, the endpoints that it answers, and its connections in both directions, each with a path " +
			"and a line. Check the code of anything that you change, because the map can be older than the checkout.",
		mapPathTool: "Trace a path of connections in the saved Architecture map of this repository from one item " +
			"to another, for example from a screen to the request that it sends, the handler that answers and the " +
			"table that it writes. The answer says so when the map shows no path.",
	}
	list := []toolSchema{}
	for _, name := range mapToolNames {
		for _, schema := range architecture {
			if schema.name != mapToolLookups[name] {
				continue
			}
			copied := maps.Clone(schema.schema)
			copied["description"] = descriptions[name]
			list = append(list, toolSchema{name: name, schema: copied})
		}
	}
	return list
}

// architectureDescribeBatch bounds one call of architecture_describe. The server checks it again.
const architectureDescribeBatch = 40

// architectureNoteBytes bounds the note of one changed card, and architectureNotes the notes of
// one call, which is also the most that one graph carries. The server checks both again, and the
// comment on ArchitectureDescriptionBatch in the link contract names the same bound.
const (
	architectureNoteBytes = 300
	architectureNotes     = 15
)

// architectureToolNames is the whole tool set of the dedicated Architecture agent. No other set
// lists any of these tools.
var architectureToolNames = []string{
	architectureOverviewTool, architectureFindTool, architectureShowTool, architecturePathTool,
	architectureFilesTool, architectureReadSourceTool, architectureSubmitPlanTool, architectureDescribeTool,
	architectureAnswerTool, architectureReviewTool,
}

// architectureLookups maps the five reading tools to the kind of their lookup.
var architectureLookups = map[string]linkv1.ArchitectureLookupKind{
	architectureOverviewTool: linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_OVERVIEW,
	architectureFindTool:     linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_FIND,
	architectureShowTool:     linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_SHOW,
	architecturePathTool:     linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_PATH,
	architectureFilesTool:    linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_FILES,
}

// Limits of the arguments. The server checks every value again.
const (
	architectureTextLimit    = 512
	architecturePathLimit    = 4096
	architectureAnswerBytes  = 6000
	architectureAnswerItems  = 24
	architectureAnswerTitle  = 80
	architectureFollowUp     = 200
	architectureDefaultLines = 200
)

// architecturePlanExample is the compact example that the description of architecture_submit_plan
// shows. A test decodes it, so it always matches the contract.
const architecturePlanExample = `{"name":"Shop","summary":"A web shop with a browser app and one server.",` +
	`"areas":[{"id":"web","label":"Browser app","kind":"interface","summary":"Shows the catalogue and the basket.",` +
	`"paths":["web/src/**"],"exclude":["web/src/**/*.test.ts"]},` +
	`{"id":"web.checkout","parent":"web","label":"Checkout screens","kind":"feature",` +
	`"summary":"Collects the address and the payment.","details":"Three steps, each a screen.","paths":["web/src/checkout/**"]},` +
	`{"id":"api","label":"Order server","kind":"service","summary":"Answers the app and saves orders.","paths":["server/**"]},` +
	`{"id":"old","label":"Old importer","kind":"tooling","status":"legacy","summary":"Kept for reference only.","paths":["tools/import-v1"]}],` +
	`"links":[{"from":"api","to":"web","kind":"message","label":"order events",` +
	`"reason":"The server pushes events over a socket whose address is built at run time."}],` +
	`"flows":[{"id":"place-order","title":"Placing an order","description":"From the button to the saved row.",` +
	`"steps":[{"item":"web/src/checkout/Pay.tsx","title":"Press Pay","note":"Sends the basket."},` +
	`{"item":"api","title":"Save the order","note":"Writes the orders table."}]}],` +
	`"tour":[{"item":"web","title":"Start in the browser","note":"Every request begins here."}],` +
	`"ignore":["**/testdata/**"],` +
	`"descriptions":[{"item":"server/orders/store.go","label":"Order store","summary":"Reads and writes orders."}]}`

// architectureEnumWords returns the short lower-case words of an enumeration, without the value
// for "unspecified".
func architectureEnumWords(enum protoreflect.EnumDescriptor) []string {
	prefix := enumPrefix(enum)
	words := make([]string, 0, enum.Values().Len())
	for i := range enum.Values().Len() {
		value := enum.Values().Get(i)
		if value.Number() == 0 {
			continue
		}
		words = append(words, enumWord(string(value.Name()), prefix))
	}
	return words
}

// architectureToolDefinitions returns the schemas of the ten tools. str and object are the
// helpers of toolDefinitions. The model reads the descriptions, so each says what the tool
// returns and where its limits are.
func architectureToolDefinitions(str func(string) map[string]any,
	object func(string, map[string]any, ...string) map[string]any) []toolSchema {
	text := func(limit int, description string) map[string]any {
		return map[string]any{"type": "string", "maxLength": limit, "description": description}
	}
	words := func(enum protoreflect.EnumDescriptor, description string) map[string]any {
		return map[string]any{"type": "string", "enum": architectureEnumWords(enum), "description": description}
	}
	list := func(limit int, items map[string]any, description string) map[string]any {
		return map[string]any{"type": "array", "items": items, "maxItems": limit, "description": description}
	}
	record := func(properties map[string]any, required ...string) map[string]any {
		return map[string]any{"type": "object", "additionalProperties": false, "properties": properties, "required": required}
	}
	page := map[string]any{"type": "integer", "minimum": 0,
		"description": "The page of a long answer, from 0. Absent for 0. An answer that has another page says so."}
	item := text(architecturePathLimit, "An item identifier from another tool, an area identifier of the graph, "+
		"or the path of a file or a folder relative to the repository root.")
	pattern := text(architecturePathLimit, "A path pattern relative to the repository root, with forward slashes.")

	area := (&webv1.ArchitecturePlanArea{}).ProtoReflect().Descriptor().Fields()
	link := (&webv1.ArchitecturePlanLink{}).ProtoReflect().Descriptor().Fields()
	step := record(map[string]any{
		"item":  item,
		"title": text(200, "A short title of the step."),
		"note":  text(1000, "What happens at this step, in one or two sentences."),
	}, "item", "title")
	planArea := record(map[string]any{
		"id": map[string]any{"type": "string", "maxLength": 64, "pattern": "^[A-Za-z0-9._-]+$",
			"description": "A stable identifier. A child starts with its parent's identifier and a dot."},
		"parent":    text(64, "The identifier of the enclosing area. Absent or empty for an area of the system view."),
		"label":     text(120, "A plain name of two to five words."),
		"kind":      words(area.ByName("kind").Enum(), "The role of the area."),
		"status":    words(area.ByName("status").Enum(), "Whether the area is part of the shipped product. Absent means shipped."),
		"summary":   text(400, "One sentence on what the area is responsible for today."),
		"details":   text(4000, "A longer explanation. May be absent."),
		"technical": text(400, "One sentence in developer terms: the mechanism, the protocol or the pattern. Shown when a person asks for technical detail. It may not repeat the summary."),
		"paths": list(64, pattern, "The patterns that claim files for the area. ** crosses folders, * stays in one folder, "+
			"and a pattern without a wildcard also claims the folder of that name. The deepest matching area wins."),
		"exclude": list(64, pattern, "The patterns that give files back to the enclosing area."),
	}, "id", "label", "kind", "summary")
	planLink := record(map[string]any{
		"from":   item,
		"to":     item,
		"kind":   words(link.ByName("kind").Enum(), "What the connection carries."),
		"label":  text(200, "A few words that name the connection."),
		"reason": text(1000, "Why you believe the connection exists although the scan did not find it. Required."),
	}, "from", "to", "kind", "reason")
	flow := record(map[string]any{
		"id":          map[string]any{"type": "string", "maxLength": 64, "description": "A stable identifier of the flow."},
		"title":       text(200, "The title of the flow, as a person would ask for it."),
		"description": text(1000, "One or two sentences on what the flow shows."),
		"steps":       list(16, step, "The steps in order, from 2 to 16."),
	}, "id", "title", "steps")
	description := record(map[string]any{
		"item":      item,
		"label":     text(120, "A plain name."),
		"summary":   text(400, "One sentence on what it does."),
		"technical": text(400, "One sentence in developer terms on how it works. It may name identifiers, and it may not repeat the summary."),
	}, "item", "label")
	finding := (&webv1.ArchitectureReviewFinding{}).ProtoReflect().Descriptor().Fields()
	reviewFinding := record(map[string]any{
		"kind":       words(finding.ByName("kind").Enum(), "What the finding says about the blueprint."),
		"item_id":    text(64, "The area identifier of the planned part that the finding is about. A missing part names the planned part that would hold it or call it."),
		"to_item_id": text(64, "For a risky dependency only: the area identifier of the planned part on the other end."),
		"title":      text(120, "A short title of a few words."),
		"detail":     text(600, "Why the finding matters, in one or two sentences."),
	}, "kind", "item_id", "title", "detail")
	answerItem := record(map[string]any{
		"item_id": text(architecturePathLimit, "The identifier of an item of the graph, as architecture_find or architecture_show returns it."),
		"note":    text(400, "What the item does in the answer."),
	}, "item_id")

	lookup := func(properties map[string]any) map[string]any {
		properties["page"] = page
		return properties
	}
	return []toolSchema{
		{architectureOverviewTool, object("Read the summary of the scan of this repository. Start here. "+
			"It lists the programs that run on their own, the folder tree with sizes, the entry points, the heaviest "+
			"connections between folders, the endpoints with their callers, the stores and the services outside the "+
			"repository, and what the scan could not cover. The scan holds facts that the source shows, each with a path "+
			"and a line. It holds no file content. The summary names its sections, and section reads one of them alone. One answer is at most 48 KiB, and a longer one names the next page.",
			lookup(map[string]any{
				"section": text(architectureTextLimit, "One part of the summary to read alone, by the name that the summary gives it. "+
					"Absent for the whole summary."),
			}))},
		{architectureFindTool, object("Find items of the scan and of the saved graph whose name, path, address or description "+
			"holds your words: files, named definitions, endpoints, stores, outside services and areas. Each match comes "+
			"with its identifier, its kind, and its path and line. Use the identifier with architecture_show and "+
			"architecture_path, and in a plan or an answer. A long list of matches comes in pages.",
			lookup(map[string]any{
				"query": text(architectureTextLimit, "The words to find, such as a function name, a part of a path or an address."),
			}), "query")},
		{architectureShowTool, object("Show one item with everything the scan knows about it: its named definitions, the "+
			"endpoints that it answers, and its connections in both directions, each with the path and the line that show "+
			"it. A connection that the scan observed is marked apart from one that was inferred. A long answer comes in pages.",
			lookup(map[string]any{"item": item}), "item")},
		{architecturePathTool, object("Find a path of connections from one item to another and return its steps in order, "+
			"each with the path and the line that show it. Use it to trace a flow across processes, for example from a "+
			"screen to the request that it sends, the handler that answers and the table that the handler writes. The "+
			"answer says so when the scan shows no path. A long path comes in pages.",
			lookup(map[string]any{
				"from": item,
				"to":   item,
			}), "from", "to")},
		{architectureFilesTool, object("List the files under a folder or inside an area of the graph. Each file comes with "+
			"its category, its language, its size and its named definitions. A large folder comes in pages.",
			lookup(map[string]any{
				"item": text(architecturePathLimit, "A folder path relative to the repository root, or an area identifier. "+
					"Absent for the root."),
			}))},
		{architectureReadSourceTool, object("Read lines of one source file of the repository, with their line numbers. "+
			"Only a file that Git tracks and that the scan lists can be read. A file that may hold secrets, a binary file "+
			"and an untracked file are refused. One call returns at most 400 lines and about 40 KiB, and the answer says "+
			"where to continue. Values that look like secrets are replaced by [redacted]. Read source when names and connections do not "+
			"tell what an item does, and to confirm what the scan suggests. The scan already names every definition and connection with its line.",
			map[string]any{
				"path": text(architecturePathLimit, "The path of the file relative to the repository root, with forward slashes."),
				"start_line": map[string]any{"type": "integer", "minimum": 1,
					"description": "The first line to read, from 1. Absent for 1."},
				"line_count": map[string]any{"type": "integer", "minimum": 1, "maximum": architectureSourceLines,
					"description": "The number of lines to read, at most 400. Absent for 200."},
			}, "path")},
		{architectureSubmitPlanTool, object("Submit the boundaries of the repository and their explanation. LGTM Studio "+
			"checks every reference against the scan and then draws the graph from the plan. The answer says that the plan "+
			"was accepted, or it lists each problem by its field, so that you can correct the plan and submit it again. "+
			"Send the whole plan each time: a later plan replaces an earlier one, and the request may hold at most 60 KiB.\n\n"+
			"Shape. name and summary describe the product. areas are its responsibilities, at most 120, nested through "+
			"parent: give each an id, a label of two to five plain words, a kind, a summary of one sentence, and the paths "+
			"that it owns. A status is needed only for an area that does not ship: test, generated, vendored, legacy, "+
			"experiment, documentation or tooling. links, at most 80, are connections that the scan cannot see, and each "+
			"needs a reason. flows, at most 12, walk through the product in 2 to 16 steps. tour, at most 10 stops, "+
			"introduces the repository to a newcomer. ignore names files to leave off the graph, such as fixtures. "+
			"descriptions may stay empty: after the boundaries are accepted, describe the files and routes in batches "+
			"with architecture_describe. "+
			"An item is an area id, a path, or an identifier that another tool returned.\n\n"+
			"Example: "+architecturePlanExample,
			map[string]any{
				"name":         text(120, "The name of the product."),
				"summary":      text(1000, "What the product does, in one or two sentences."),
				"areas":        list(120, planArea, "The areas, at most 120. Each top-level area appears in the system view."),
				"links":        list(80, planLink, "The connections that you state because the scan cannot see them, at most 80."),
				"flows":        list(12, flow, "The flows through the product, at most 12."),
				"tour":         list(10, step, "The stops of the guided tour, at most 10."),
				"ignore":       list(200, pattern, "The patterns of files to leave off the graph."),
				"descriptions": list(400, description, "Plain names for single files, endpoints, stores and outside services, at most 400."),
			}, "name", "summary", "areas")},
		{architectureDescribeTool, object("Name and describe files and routes in batches, after LGTM Studio accepted "+
			"your boundaries. The important files and routes, which the answer lists, need a plain name of two to six words "+
			"and one sentence that says what only that item does for the product today. Read its source when the facts do "+
			"not say it. A name that repeats the file name, a sentence that only restates the path or the defined names, "+
			"one sentence used for many items, and a pattern in which only the names differ are refused. Send an item that "+
			"you cannot describe without label and summary, and the map shows the comment of its code. Send at most "+
			"40 descriptions per call. The server checks and saves each one on its own, so sending an item again only "+
			"replaces it. The answer lists the refused items with the reason, the progress, and the next items that still "+
			"need a description, with the facts that the scan found for each. Call it with no descriptions to read the "+
			"next items. Keep going until the answer says that nothing is missing. When the answer lists files and routes "+
			"that changed through a task of a team, choose the ones whose behaviour changed for the task, usually 3 to "+
			"15, skip tests and drive-by edits, and give each its own note in notes: one or two plain sentences on how "+
			"the card relates to what the task asked for. A note on a test, a sixteenth note, a note that another card "+
			"carries, one that copies the task's words, and one that names another file, holds a secret or quotes "+
			"source are refused. A description whose item is a package that the scan recorded, such as "+
			"x:npm:<name>, marks that package as an outside service with the name of the service. Mark a package only "+
			"when the code calls a service of another company or system through it, never for its name alone.",
			map[string]any{
				"descriptions": list(architectureDescribeBatch, record(map[string]any{
					"item":      item,
					"label":     text(120, "A plain name of two to six words, such as Order store."),
					"summary":   text(400, "One sentence on what only this item does for the product today."),
					"technical": text(400, "One sentence in developer terms on how it works. It may name identifiers, and it may not repeat the summary."),
				}, "item"), "The descriptions of this batch, at most 40. Absent or empty to read the next items."),
				"notes": list(architectureNotes, record(map[string]any{
					"item": item,
					"note": text(architectureNoteBytes, "One or two plain sentences: what changed on this card and why the task needed it."),
				}, "item", "note"), "The notes of the changed cards that you chose, at most 15. Absent or empty when you write none."),
			})},
		{architectureAnswerTool, object("Show your answer to the person's question on the graph. The text appears beside "+
			"the graph, and the items that you name are highlighted. Call it once per question, after you have found the "+
			"items with the reading tools. The answer returns a short confirmation, or the reason why an item is unknown.",
			map[string]any{
				"text": map[string]any{"type": "string", "minLength": 1, "maxLength": architectureAnswerBytes,
					"description": "The answer in plain language, at most 6,000 bytes."},
				"items": list(architectureAnswerItems, answerItem, "The items to highlight: 3 to 14 that the graph holds, the most "+
					"important first. For a walkthrough they are the steps in order."),
				"walkthrough": map[string]any{"type": "boolean",
					"description": "True when the items are the steps of a path, in order. The graph then walks through them."},
				"title": map[string]any{"type": "string", "minLength": 1, "maxLength": architectureAnswerTitle,
					"description": "A short title of the answer, at most 80 bytes."},
				"follow_ups": map[string]any{"type": "array", "minItems": 2, "maxItems": 3,
					"items":       map[string]any{"type": "string", "minLength": 1, "maxLength": architectureFollowUp},
					"description": "Two or three questions that the person may ask next, each at most 200 bytes."},
			}, "text", "title", "items", "follow_ups")},
		{architectureReviewTool, object("Submit the design review of a blueprint, during a review only. LGTM Studio checks "+
			"that every finding names a planned part of the reviewed blueprint by its area identifier, and shows the findings "+
			"on the planned cards. The answer says that the review was accepted, or it lists each problem by its field, so that "+
			"you can correct the review and submit it again. Send the whole review each time.",
			map[string]any{
				"summary":  text(1000, "The verdict on the blueprint in one to three sentences."),
				"findings": list(40, reviewFinding, "The findings, at most 40, the most important first. Empty when the blueprint is sound."),
			}, "summary")},
	}
}

// architectureArguments reads the arguments of an Architecture tool as an object. A refusal is the
// sentence that the agent reads.
func architectureArguments(raw json.RawMessage) (map[string]any, string) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if decoder.Decode(&value) != nil {
		return nil, "The arguments could not be read."
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, "The arguments could not be read."
	}
	arguments, isObject := value.(map[string]any)
	if !isObject {
		return nil, "The arguments must be an object."
	}
	return arguments, ""
}

// architectureToolRequest turns the name and the arguments of an Architecture tool into the typed
// request. A refusal is the sentence that the agent reads. It names the argument or the field of
// the plan that is wrong.
func architectureToolRequest(name string, raw json.RawMessage) (*linkv1.CallToolRequest, string) {
	arguments, refusal := architectureArguments(raw)
	if refusal != "" {
		return nil, refusal
	}
	if name == architectureSubmitPlanTool {
		// A model sometimes wraps the plan in one argument, as an object or as its JSON text.
		if wrapped, only := arguments["plan"]; only && len(arguments) == 1 {
			if encoded, isText := wrapped.(string); isText {
				if arguments, refusal = architectureArguments(json.RawMessage(encoded)); refusal != "" {
					return nil, "The argument plan could not be read as a JSON object."
				}
			} else if object, isObject := wrapped.(map[string]any); isObject {
				arguments = object
			}
		}
		plan, refusal := architecturePlan(arguments)
		if refusal != "" {
			return nil, refusal
		}
		return architectureRequest(&linkv1.ArchitectureToolRequest{
			Action: &linkv1.ArchitectureToolRequest_SubmitPlan{SubmitPlan: plan}}), ""
	}
	if name == architectureReviewTool {
		review := &webv1.ArchitectureReviewDraft{}
		normal, refusal := architectureMessageJSON(arguments, review.ProtoReflect().Descriptor(), "")
		if refusal != "" {
			return nil, strings.Replace(refusal, "The plan has", "The review has", 1)
		}
		encoded, err := json.Marshal(normal)
		if err != nil {
			return nil, "The review could not be read."
		}
		if err := protojson.Unmarshal(encoded, review); err != nil {
			return nil, "The review could not be read: " + architectureDecodeError(err)
		}
		if strings.TrimSpace(review.GetSummary()) == "" {
			return nil, "The field summary of the review is required."
		}
		return architectureRequest(&linkv1.ArchitectureToolRequest{
			Action: &linkv1.ArchitectureToolRequest_SubmitReview{SubmitReview: review}}), ""
	}
	if name == architectureDescribeTool {
		batch := &linkv1.ArchitectureDescriptionBatch{}
		normal, refusal := architectureMessageJSON(arguments, batch.ProtoReflect().Descriptor(), "")
		if refusal != "" {
			return nil, refusal
		}
		encoded, err := json.Marshal(normal)
		if err != nil {
			return nil, "The descriptions could not be read."
		}
		if err := protojson.Unmarshal(encoded, batch); err != nil {
			return nil, "The descriptions could not be read: " + architectureDecodeError(err)
		}
		if len(batch.GetDescriptions()) > architectureDescribeBatch {
			return nil, fmt.Sprintf("The batch holds %d descriptions. Send at most %d per call.", len(batch.GetDescriptions()), architectureDescribeBatch)
		}
		if len(batch.GetNotes()) > architectureNotes {
			return nil, fmt.Sprintf("The batch holds %d notes, more than the %d that a graph carries. Send at most %d notes, for the files and routes whose behaviour changed most for the task.",
				len(batch.GetNotes()), architectureNotes, architectureNotes)
		}
		return architectureRequest(&linkv1.ArchitectureToolRequest{
			Action: &linkv1.ArchitectureToolRequest_Describe{Describe: batch}}), ""
	}
	encoded, _ := json.Marshal(arguments)
	if refusal := undeclaredToolArgument(name, encoded); refusal != "" {
		return nil, refusal
	}
	read := architectureReader{arguments: arguments}
	var request *linkv1.ArchitectureToolRequest
	switch name {
	case architectureOverviewTool, architectureFindTool, architectureShowTool, architecturePathTool, architectureFilesTool:
		lookup := &linkv1.ArchitectureLookup{Kind: architectureLookups[name], Page: read.whole("page", 0, math.MaxUint32, 0)}
		switch name {
		case architectureOverviewTool:
			lookup.Query = read.text("section", architectureTextLimit, false)
		case architectureFindTool:
			lookup.Query = read.text("query", architectureTextLimit, true)
		case architectureShowTool:
			lookup.Item = read.text("item", architecturePathLimit, true)
		case architecturePathTool:
			lookup.Item = read.text("from", architecturePathLimit, true)
			lookup.To = read.text("to", architecturePathLimit, true)
		case architectureFilesTool:
			lookup.Item = read.text("item", architecturePathLimit, false)
		}
		request = &linkv1.ArchitectureToolRequest{Action: &linkv1.ArchitectureToolRequest_Lookup{Lookup: lookup}}
	case architectureReadSourceTool:
		request = &linkv1.ArchitectureToolRequest{Action: &linkv1.ArchitectureToolRequest_ReadSource{
			ReadSource: &linkv1.ArchitectureSourceRead{
				Path:      read.text("path", architecturePathLimit, true),
				StartLine: read.whole("start_line", 1, math.MaxUint32, 1),
				LineCount: read.whole("line_count", 1, architectureSourceLines, architectureDefaultLines),
			}}}
	case architectureAnswerTool:
		draft := &linkv1.ArchitectureAnswerDraft{Text: read.text("text", architectureAnswerBytes, true), Walkthrough: read.flag("walkthrough"),
			Title: read.text("title", architectureAnswerTitle, false)}
		draft.Items = read.answerItems()
		draft.FollowUps = read.texts("follow_ups", 3, architectureFollowUp)
		request = &linkv1.ArchitectureToolRequest{Action: &linkv1.ArchitectureToolRequest_Answer{Answer: draft}}
	default:
		return nil, fmt.Sprintf("The tool %q does not exist.", strings.ToValidUTF8(truncateUTF8(name, 128), ""))
	}
	if read.refusal != "" {
		return nil, read.refusal
	}
	return architectureRequest(request), ""
}

func architectureRequest(request *linkv1.ArchitectureToolRequest) *linkv1.CallToolRequest {
	return &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_Architecture{Architecture: request}}
}

// architectureReader reads typed arguments and keeps the first refusal.
type architectureReader struct {
	arguments map[string]any
	refusal   string
}

func (r *architectureReader) refuse(sentence string) {
	if r.refusal == "" {
		r.refusal = sentence
	}
}

// text reads a text argument. A required one must hold more than blanks.
func (r *architectureReader) text(key string, limit int, required bool) string {
	value, present := r.arguments[key]
	if !present || value == nil {
		if required {
			r.refuse(fmt.Sprintf("The argument %s is required.", key))
		}
		return ""
	}
	text, isText := value.(string)
	switch {
	case !isText:
		r.refuse(fmt.Sprintf("The argument %s must be text.", key))
	case strings.ContainsRune(text, 0):
		r.refuse("An argument holds a zero byte.")
	case len(text) > limit:
		r.refuse(fmt.Sprintf("The argument %s is longer than %d bytes.", key, limit))
	case required && strings.TrimSpace(text) == "":
		r.refuse(fmt.Sprintf("The argument %s is required.", key))
	default:
		return text
	}
	return ""
}

// whole reads a whole number between minimum and maximum. An absent argument is fallback.
func (r *architectureReader) whole(key string, minimum, maximum, fallback uint32) uint32 {
	value, present := r.arguments[key]
	if !present || value == nil {
		return fallback
	}
	refusal := fmt.Sprintf("The argument %s must be a whole number from %d to %d.", key, minimum, maximum)
	if maximum == math.MaxUint32 {
		refusal = fmt.Sprintf("The argument %s must be a whole number from %d.", key, minimum)
	}
	number, isNumber := value.(json.Number)
	if !isNumber {
		r.refuse(refusal)
		return fallback
	}
	parsed, err := number.Int64()
	if err != nil || parsed < int64(minimum) || parsed > int64(maximum) {
		r.refuse(refusal)
		return fallback
	}
	return uint32(parsed)
}

func (r *architectureReader) flag(key string) bool {
	value, present := r.arguments[key]
	if !present || value == nil {
		return false
	}
	flag, isFlag := value.(bool)
	if !isFlag {
		r.refuse(fmt.Sprintf("The argument %s must be true or false.", key))
	}
	return flag
}

// answerItems reads the items of an answer. An item may be an object with item_id and note, or
// the identifier alone.
// texts reads an optional list of short texts.
func (r *architectureReader) texts(key string, most, limit int) []string {
	value, present := r.arguments[key]
	if !present || value == nil {
		return nil
	}
	list, isList := value.([]any)
	if !isList {
		r.refuse(fmt.Sprintf("The argument %s must be a list of texts.", key))
		return nil
	}
	if len(list) > most {
		r.refuse(fmt.Sprintf("The argument %s holds more than %d texts.", key, most))
		return nil
	}
	out := make([]string, 0, len(list))
	for i, entry := range list {
		text, isText := entry.(string)
		if !isText || len(text) > limit {
			r.refuse(fmt.Sprintf("%s[%d] must be a text of at most %d bytes.", key, i+1, limit))
			return nil
		}
		out = append(out, text)
	}
	return out
}

func (r *architectureReader) answerItems() []*webv1.ArchitectureAnswerItem {
	value, present := r.arguments["items"]
	if !present || value == nil {
		return nil
	}
	list, isList := value.([]any)
	if !isList {
		r.refuse("The argument items must be a list.")
		return nil
	}
	if len(list) > architectureAnswerItems {
		r.refuse(fmt.Sprintf("The argument items holds more than %d items.", architectureAnswerItems))
		return nil
	}
	items := make([]*webv1.ArchitectureAnswerItem, 0, len(list))
	for i, entry := range list {
		place := fmt.Sprintf("items[%d]", i+1)
		item := &webv1.ArchitectureAnswerItem{}
		switch typed := entry.(type) {
		case string:
			item.ItemId = typed
		case map[string]any:
			for key := range typed {
				if key != "item_id" && key != "note" {
					r.refuse(fmt.Sprintf("%s has no field %s. Its fields are item_id and note.", place, strings.ToValidUTF8(truncateUTF8(key, 128), "")))
					return nil
				}
			}
			inner := architectureReader{arguments: typed}
			item.ItemId = inner.text("item_id", architecturePathLimit, true)
			item.Note = inner.text("note", 400, false)
			if inner.refusal != "" {
				r.refuse(strings.Replace(inner.refusal, "The argument ", "The field "+place+".", 1))
				return nil
			}
		default:
			r.refuse(fmt.Sprintf("%s must be an object with item_id and note.", place))
			return nil
		}
		if strings.TrimSpace(item.ItemId) == "" || strings.ContainsRune(item.ItemId, 0) {
			r.refuse(fmt.Sprintf("The field %s.item_id is required.", place))
			return nil
		}
		items = append(items, item)
	}
	return items
}

// architecturePlan turns the arguments of architecture_submit_plan into the plan of the contract.
// It first checks the shape by the contract's own description, so that a refusal names the field,
// and writes each enumeration word as the contract's name. The JSON decoding of Protocol Buffers
// then fills the message.
func architecturePlan(arguments map[string]any) (*webv1.ArchitecturePlan, string) {
	plan := &webv1.ArchitecturePlan{}
	normal, refusal := architectureMessageJSON(arguments, plan.ProtoReflect().Descriptor(), "")
	if refusal != "" {
		return nil, refusal
	}
	encoded, err := json.Marshal(normal)
	if err != nil {
		return nil, "The plan could not be read."
	}
	if err := protojson.Unmarshal(encoded, plan); err != nil {
		return nil, "The plan could not be read: " + architectureDecodeError(err)
	}
	if strings.TrimSpace(plan.GetName()) == "" {
		return nil, "The field name of the plan is required."
	}
	if len(plan.GetAreas()) == 0 {
		return nil, "The field areas of the plan is required. A plan needs at least one area."
	}
	return plan, ""
}

// architectureDecodeError returns the message of a decoding error without the library's prefix,
// whose spacing differs between runs.
func architectureDecodeError(err error) string {
	message := strings.Join(strings.Fields(strings.ReplaceAll(err.Error(), " ", " ")), " ")
	message = strings.TrimPrefix(message, "proto: ")
	message = strings.ToValidUTF8(truncateUTF8(message, 400), "")
	if !strings.HasSuffix(message, ".") {
		message += "."
	}
	return message
}

// architectureFieldNames lists the fields of a message for a refusal.
func architectureFieldNames(message protoreflect.MessageDescriptor) string {
	names := make([]string, 0, message.Fields().Len())
	for i := range message.Fields().Len() {
		names = append(names, string(message.Fields().Get(i).Name()))
	}
	return oneOfWords(names)
}

// architectureMessageJSON checks one JSON object against a message of the contract and returns it
// under the contract's field names. place names the object for a refusal, such as "areas[2]"; it
// is empty for the plan itself. An index counts from 1, as in the other tools.
func architectureMessageJSON(object map[string]any, message protoreflect.MessageDescriptor, place string) (map[string]any, string) {
	where := "The plan"
	prefix := ""
	if place != "" {
		where, prefix = place, place+"."
	}
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	normal := make(map[string]any, len(object))
	for _, key := range keys {
		field := message.Fields().ByName(protoreflect.Name(key))
		if field == nil {
			field = message.Fields().ByJSONName(key)
		}
		if field == nil {
			return nil, fmt.Sprintf("%s has no field %s. Its fields are %s.", where,
				strings.ToValidUTF8(truncateUTF8(key, 128), ""), strings.Replace(architectureFieldNames(message), " or ", " and ", 1))
		}
		value := object[key]
		if value == nil {
			// null is an absent field.
			continue
		}
		name := string(field.Name())
		if !field.IsList() {
			single, refusal := architectureValueJSON(value, field, prefix+name)
			if refusal != "" {
				return nil, refusal
			}
			if single != nil {
				normal[name] = single
			}
			continue
		}
		items, isList := value.([]any)
		if !isList {
			if _, isText := value.(string); !isText || field.Kind() != protoreflect.StringKind {
				return nil, fmt.Sprintf("The field %s must be a list.", prefix+name)
			}
			// One pattern written as text is a list of one pattern.
			items = []any{value}
		}
		list := make([]any, 0, len(items))
		for i, item := range items {
			if item == nil {
				return nil, fmt.Sprintf("The field %s%s[%d] is empty.", prefix, name, i+1)
			}
			single, refusal := architectureValueJSON(item, field, fmt.Sprintf("%s%s[%d]", prefix, name, i+1))
			if refusal != "" {
				return nil, refusal
			}
			if single == nil {
				return nil, fmt.Sprintf("The field %s%s[%d] is empty.", prefix, name, i+1)
			}
			list = append(list, single)
		}
		normal[name] = list
	}
	return normal, ""
}

// architectureValueJSON checks one value of a field at place. It returns nil for an enumeration
// word that means "unspecified", which is an absent field.
func architectureValueJSON(value any, field protoreflect.FieldDescriptor, place string) (any, string) {
	switch {
	case field.Message() != nil:
		object, isObject := value.(map[string]any)
		if !isObject {
			return nil, fmt.Sprintf("The field %s must be an object.", place)
		}
		normal, refusal := architectureMessageJSON(object, field.Message(), place)
		if refusal != "" {
			return nil, refusal
		}
		return normal, ""
	case field.Enum() != nil:
		return architectureEnumJSON(value, field.Enum(), place)
	case field.Kind() == protoreflect.StringKind:
		text, isText := value.(string)
		if !isText {
			return nil, fmt.Sprintf("The field %s must be text.", place)
		}
		if strings.ContainsRune(text, 0) {
			return nil, fmt.Sprintf("The field %s holds a zero byte.", place)
		}
		return text, ""
	case field.Kind() == protoreflect.BoolKind:
		if _, isFlag := value.(bool); !isFlag {
			return nil, fmt.Sprintf("The field %s must be true or false.", place)
		}
		return value, ""
	default:
		if _, isNumber := value.(json.Number); !isNumber {
			return nil, fmt.Sprintf("The field %s must be a number.", place)
		}
		return value, ""
	}
}

// architectureEnumJSON accepts the word that a model writes for a value of an enumeration: the
// short lower-case word such as "service", "legacy" or "rpc", the same word with dashes or blanks,
// or the full name of the contract in any case. It returns the full name.
func architectureEnumJSON(value any, enum protoreflect.EnumDescriptor, place string) (any, string) {
	refusal := fmt.Sprintf("The field %s must be %s.", place, oneOfWords(architectureEnumWords(enum)))
	word, isText := value.(string)
	if !isText {
		return nil, refusal
	}
	prefix := enumPrefix(enum)
	normal := strings.ToUpper(strings.NewReplacer("-", "_", " ", "_").Replace(strings.TrimSpace(word)))
	if normal == "" {
		return nil, ""
	}
	for _, candidate := range []string{normal, prefix + normal} {
		if found := enum.Values().ByName(protoreflect.Name(candidate)); found != nil {
			if found.Number() == 0 {
				return nil, ""
			}
			return string(found.Name()), ""
		}
	}
	return nil, fmt.Sprintf("The field %s is %q, which is not a known value. Use %s.", place,
		strings.ToValidUTF8(truncateUTF8(word, 64), ""), oneOfWords(architectureEnumWords(enum)))
}

// architectureResult turns the result of an Architecture tool into what the agent reads: the
// server's text as it is. A plan that was not accepted is an error, so that the agent corrects it.
func architectureResult(request *linkv1.ArchitectureToolRequest, result *linkv1.ArchitectureToolResult) map[string]any {
	text := result.GetText()
	if (request.GetSubmitPlan() != nil || request.GetSubmitReview() != nil) && !result.GetAccepted() {
		if strings.TrimSpace(text) == "" {
			text = "The plan was not accepted."
			if request.GetSubmitReview() != nil {
				text = "The review was not accepted."
			}
		}
		return toolError(text)
	}
	if strings.TrimSpace(text) == "" {
		text = "Done."
		if request == nil || request.GetLookup() != nil || request.GetReadSource() != nil {
			text = "LGTM Studio's server returned no result."
		}
	}
	return map[string]any{"content": []map[string]string{{"type": "text", "text": text}}, "isError": false}
}
