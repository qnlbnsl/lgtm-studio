package addons

import (
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
)

// Each call returns independent installation records. A saved choice overrides
// the initial on state when the server assembles the catalog.
func builtins() []*webv1.Addon {
	waiting := listView("requests", "Open requests", "{agent} · {title}", "{asked}", "Project", "project")
	waiting.Where = []*webv1.ViewCondition{{Field: "answered", Operator: "=", Value: structpb.NewBoolValue(false)}}
	waiting.Sort = []*webv1.ViewSort{{Field: "asked", Direction: "asc"}}

	coming := listView("tasks", "Queued tasks", "{title}", "{project}", "Sprint", "sprint")
	coming.Where = []*webv1.ViewCondition{{Field: "state", Operator: "=", Value: structpb.NewStringValue("queue")}}

	working := listView("agents", "Active agents", "{name}", "{project}", "Role", "role")
	working.Where = []*webv1.ViewCondition{{Field: "state", Operator: "=", Value: structpb.NewStringValue("working")}}
	working.Tone = &webv1.ViewTone{Field: "state", Map: map[string]string{"working": "working"}}

	runs := listView("runs", "Workflow runs", "{name} · {branch}", "{state}", "Repository", "repository")
	runs.Small.GetFigure().Line = "Failed runs"
	runs.Small.GetFigure().GetCount().Where = []*webv1.ViewCondition{{Field: "state", Operator: "=", Value: structpb.NewStringValue("failed")}}
	runs.Sort = []*webv1.ViewSort{{Field: "started", Direction: "desc"}}
	runs.Tone = &webv1.ViewTone{Field: "state", Map: map[string]string{"running": "working", "failed": "failed", "errored": "failed", "queued": "waiting", "passed": "idle"}}

	usage := &webv1.View{
		From: "usage", GroupBy: proto.String("project"),
		Sort:   []*webv1.ViewSort{{Field: "tokens", Direction: "desc"}},
		Small:  &webv1.ViewDrawing{Drawing: &webv1.ViewDrawing_Figure{Figure: &webv1.ViewFigure{Aggregate: &webv1.ViewFigure_Sum{Sum: "tokens"}, Line: "Tokens in 7 days"}}},
		Medium: tokenBars(5), Large: tokenBars(12),
	}

	return []*webv1.Addon{
		// These two widgets have native controls for taking action in Studio.
		homeAddon("needs-attention", "Needs attention", "Review requests and respond directly from Home.", nil, "requests.read", "requests.answer"),
		homeAddon("recommendations", "Recommendations", "Review improvements suggested by session reports.", nil),
		homeAddon("waiting-on-you", "Agents waiting on you", "See outstanding requests, oldest first.", waiting),
		homeAddon("coming-up", "Coming up", "See tasks queued for your projects.", coming),
		homeAddon("working-now", "Working now", "See the agents working on your projects.", working),
		homeAddon("usage", "Usage", "Compare token usage by project over the last seven days.", usage),
		homeAddon("workflow-runs", "Workflow runs", "Check the latest workflow results by branch.", runs),
	}
}

func listView(from, line, text, end, title, field string) *webv1.View {
	endTitle := map[string]string{"requests": "Asked", "runs": "Status", "tasks": "Project", "agents": "Project"}[from]
	return &webv1.View{
		From:   from,
		Small:  &webv1.ViewDrawing{Drawing: &webv1.ViewDrawing_Figure{Figure: &webv1.ViewFigure{Aggregate: &webv1.ViewFigure_Count{Count: &webv1.ViewCount{}}, Line: line}}},
		Medium: &webv1.ViewDrawing{Drawing: &webv1.ViewDrawing_List{List: &webv1.ViewList{Text: text, End: end}}},
		Large: &webv1.ViewDrawing{Drawing: &webv1.ViewDrawing_Table{Table: &webv1.ViewTable{Columns: []*webv1.ViewColumn{
			{Title: line, Value: text},
			{Title: title, Value: "{" + field + "}"},
			{Title: endTitle, Value: end, Align: proto.String("end")},
		}}}},
	}
}

func tokenBars(limit uint32) *webv1.ViewDrawing {
	return &webv1.ViewDrawing{Drawing: &webv1.ViewDrawing_Bars{Bars: &webv1.ViewBars{Label: "group", Value: "tokens", Limit: limit}}}
}

func homeAddon(id, name, line string, view *webv1.View, grants ...string) *webv1.Addon {
	const version = "1.0.0"
	w := &webv1.ManifestWidget{Id: id, Name: name, Sizes: []string{"S", "M", "L"}, Size: "M", View: view}
	if id == "needs-attention" || id == "recommendations" {
		w.Sizes = []string{"M", "L"}
	}
	if id == "needs-attention" {
		w.Size = "L"
	}
	if view != nil {
		grants = append(grants, view.From+".read")
	}
	addonID := "studio-" + id
	return &webv1.Addon{
		Id: addonID, Shipped: true,
		Manifest: &webv1.Manifest{
			Schema: 1, Id: addonID, Name: name, Kind: "widget", Version: version,
			Line: line, By: "LGTM Studio", Studio: ">=0.1.0", May: grants,
			Provides: &webv1.AddonContributions{Widgets: []*webv1.ManifestWidget{w}},
		},
		Installed: &webv1.Installation{
			Origin: "shipped", SourceLabel: "Ships with Studio", Version: version,
			Desired: "on", Effective: "on", RunsOn: &webv1.AddonLocation{Where: "browser"},
		},
	}
}

// Activity is a layout. Its widgets remain individually configurable, so
// hiding any one of them does not take down the other two.
func activityDashboard() *webv1.Addon {
	const version = "1.0.0"
	center := &webv1.ManifestCenter{Id: "activity", Name: "Activity", Widgets: []*webv1.WidgetPlacement{
		{Widget: "studio/working-now", Size: "M"},
		{Widget: "studio/workflow-runs", Size: "L"},
		{Widget: "studio/usage", Size: "M"},
	}}
	m := &webv1.Manifest{Schema: 1, Id: "studio-activity", Name: "Activity", Kind: "dashboard", Version: version, Line: "See active agents, workflow runs and usage together on Home.", By: "LGTM Studio", Studio: ">=0.1.0", Provides: &webv1.AddonContributions{Centers: []*webv1.ManifestCenter{center}}}
	return &webv1.Addon{Id: m.Id, Shipped: true, Listed: true, Manifest: m, Installed: &webv1.Installation{Origin: "shipped", SourceLabel: "Ships with Studio", Version: version, Desired: "on", RunsOn: &webv1.AddonLocation{Where: "browser"}}}
}
