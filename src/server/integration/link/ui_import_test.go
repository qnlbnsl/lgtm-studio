package linktest

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

type orderDrawing struct {
	master, home, receipt *pb.UiItem
	instance              string
}

func (a *uiActor) inventory(team *uiActor) *orderDrawing {
	t := a.t
	t.Helper()
	items := func(owner *uiActor, args uiArgs, n int) []*pb.UiItem {
		rows := owner.call("record_ui_inventory", args).GetRecordUiInventory().GetItems()
		if len(rows) != n {
			t.Fatal("inventory", rows)
		}
		for _, row := range rows {
			if row.Key == "" {
				t.Fatal("missing item key")
			}
		}
		return rows
	}
	component := func(file, name string) uiArgs {
		return uiArgs{"cell": "src", "components": []uiArgs{{"source_path": file, "name": name, "states": []string{"Default"}}}}
	}
	a.refused("record_ui_inventory", component(detailPath, "Detail"), "")
	skip := component("skipped/Archive.jsx", "Archive")
	skip["cell"] = "skipped"
	a.refused("record_ui_inventory", skip, "")
	master := items(a, component(masterPath, "Button"), 1)[0]
	screens := items(team, uiArgs{"cell": "shop", "screens": []uiArgs{
		{"source_path": "shop/Orders.jsx", "route": "/", "states": []string{"Order"}},
		{"source_path": "shop/Orders.jsx", "route": "/receipt", "states": []string{"Paid"}},
	}}, 2)
	if screens[0].Route != "/" || screens[1].Route != "/receipt" {
		t.Fatal(screens)
	}
	return &orderDrawing{master: master, home: screens[0], receipt: screens[1]}
}

// Exercise the same list submission and saved detail reads as the harness.
// Wait on the fixture database so the agent sends no calls between states.
func (a *uiActor) runUIList(tool, preview string, state uiArgs) {
	a.t.Helper()
	id := fmt.Sprintf("%s-%d", a.start, a.seq)
	a.call(tool, uiArgs{"list_id": id, "preview_id": preview, "states": []uiArgs{state}})
	waitFor(a.t, 95*time.Second, "the interface list", func() bool {
		return scalar[bool](a.t, a.db, "SELECT status='finished' FROM ui_lists WHERE project_id=$1 AND list_id=$2", a.project, id)
	})
}

func (d *orderDrawing) capture(a *uiActor, item *pb.UiItem, preview, label string, edited bool) {
	t := a.t
	t.Helper()
	script := uiArgs{"route": item.Route}
	switch item {
	case d.master:
		script = uiArgs{"route": "/button", "selector": "button", "defaults": []uiArgs{{"property": "Label", "value": label}}}
	case d.home:
		script["instances"] = []uiArgs{{"key": d.master.Key, "selector": "button", "overrides": []uiArgs{{"property": "Label", "value": ""}}}}
	}
	a.runUIList("capture_ui_page", preview, uiArgs{"key": item.Key, "script": script})
	got := a.call("capture_ui_page", uiArgs{"detail_key": item.Key}).GetCaptureUiPage()
	if got.GetNodeId() == "" || got.DesignPath != drawing || got.PreservedEdit != edited || got.Recreated || item.NodeId != "" && item.NodeId != got.NodeId {
		t.Fatalf("capture of %v: %v", item, got)
	}
	item.NodeId = got.NodeId
	if item == d.home {
		if len(got.Instances) != 1 || got.Instances[0].Key != d.master.Key || got.Instances[0].NodeId == "" || d.instance != "" && d.instance != got.Instances[0].NodeId {
			t.Fatal("placement", got)
		}
		d.instance = got.Instances[0].NodeId
	}
}

func (d *orderDrawing) editor(f *uiFixture, dir, mode string) {
	t := f.t
	t.Helper()
	script := uiRead(t, "../../../../deploy/test", "ui-import-editor.mjs")
	data := f.editor(uiRead(t, dir, drawing), uiArgs{"mode": mode, "master": d.master.NodeId, "home": d.home.NodeId, "instance": d.instance, "receipt": d.receipt.NodeId}, string(script))
	if mode == "edit" {
		if len(data) == 0 {
			t.Fatal("empty editor save")
		}
		restAWrite(t, dir, drawing, data)
	}
}

// Finishing releases the lead's clean worktree. The owner edits the committed
// drawing on the retained branch and releases that branch before the refresh.
func (d *orderDrawing) editKeptBranch(f *uiFixture, approved []byte) string {
	t := f.t
	t.Helper()
	branch := scalar[string](t, f.db, "SELECT branch FROM projects WHERE id=$1", f.project)
	dir := filepath.Join(t.TempDir(), "owner")
	sprintSevenGit(t, f.checkout, "worktree", "add", "--quiet", dir, branch)
	defer sprintSevenGit(t, f.checkout, "worktree", "remove", dir)
	if !bytes.Equal(uiRead(t, dir, drawing), approved) {
		t.Fatalf("the committed %s on %s differs from the approved drawing", drawing, branch)
	}
	d.editor(f, dir, "edit")
	commit := sprintNineCommit(t, dir, "Owner edits the order instance")
	return sprintSevenGit(t, f.checkout, "rev-parse", commit+":"+drawing)
}

// Compare the website's totals AND its rows against independent expectations
// for each stable key. An unchecked state counts as drawn, never as verified.
func (d *orderDrawing) progress(a *uiActor, documented bool, passed ...*pb.UiItem) {
	t := a.t
	t.Helper()
	reply, err := a.work.work.GetImportProgress(t.Context(), connect.NewRequest(&web.GetImportProgressRequest{ProjectId: a.project}))
	if err != nil {
		t.Fatalf("WorkService.GetImportProgress for project %s failed: %v", a.project, err)
	}
	if reply == nil || reply.Msg == nil {
		t.Fatalf("WorkService.GetImportProgress returned no response for project %s", a.project)
	}
	p := reply.Msg
	stage := web.ImportProgressPart_TESTING_STAGE_DOCUMENTATION
	if documented {
		stage = web.ImportProgressPart_TESTING_STAGE_DOCUMENTED
	}
	count := func(b bool) uint32 {
		if b {
			return 1
		}
		return 0
	}
	measure := func(field string, m *web.ImportMeasure, n, total uint32) {
		t.Helper()
		if m == nil {
			t.Fatalf("GetImportProgress for project %s omitted %s, wanted %d/%d", a.project, field, n, total)
		}
		if !m.TotalKnown || m.Count != n || m.Total != total {
			t.Fatalf("GetImportProgress %s wanted %d/%d, got %v", field, n, total, m)
		}
	}
	drawn := func(item *pb.UiItem) uint32 { return count(item.NodeId != "") }
	checked := func(item *pb.UiItem) uint32 { return count(slices.Contains(passed, item)) }
	measure("components_recorded", p.ComponentsRecorded, drawn(d.master), 1)
	measure("components_verified", p.ComponentsVerified, checked(d.master), 1)
	measure("screens_recorded", p.ScreensRecorded, drawn(d.home)+drawn(d.receipt), 2)
	measure("screens_verified", p.ScreensVerified, checked(d.home)+checked(d.receipt), 2)
	if len(p.Parts) != 4 || len(p.LeftOut) != 0 {
		t.Fatal("unexpected scope", p)
	}
	missing := map[string]*pb.UiItem{d.home.Key: d.home, d.receipt.Key: d.receipt, d.master.Key: d.master}
	tests := 0
	for i, part := range p.Parts {
		if part == nil {
			t.Fatalf("GetImportProgress for project %s returned a nil part at index %d", a.project, i)
		}
		switch part.Capability {
		case web.ImportPart_IMPORT_PART_TESTS:
			tests++
			if part.Component != "shop" || part.TestingStage != stage {
				t.Fatal(part)
			}
		case web.ImportPart_IMPORT_PART_INTERFACE:
			key := part.ComponentId + part.ScreenId
			item := missing[key]
			if item == nil {
				t.Fatal("unexpected state", part)
			}
			delete(missing, key)
			if item == d.master {
				if part.Component != "src" || part.ComponentId != key {
					t.Fatal(part)
				}
				measure(key+".components_recorded", part.ComponentsRecorded, drawn(item), 1)
				measure(key+".components_verified", part.ComponentsVerified, checked(item), 1)
			} else {
				if part.Component != "shop" || part.ScreenId != key {
					t.Fatal(part)
				}
				measure(key+".screens_recorded", part.ScreensRecorded, drawn(item), 1)
				measure(key+".screens_verified", part.ScreensVerified, checked(item), 1)
			}
		default:
			t.Fatal(part)
		}
	}
	if len(missing) > 0 || tests != 1 {
		t.Fatal("missing records", p)
	}
}

func (a *uiActor) check(item *pb.UiItem, preview string, interaction bool) {
	t := a.t
	t.Helper()
	check := func() *pb.CheckUiItemResult {
		a.runUIList("check_ui_item", preview, uiArgs{"key": item.Key})
		return a.call("check_ui_item", uiArgs{"detail_key": item.Key}).GetCheckUiItem()
	}
	got := check()
	// Only a split vote confined to the tiny glyphs can be font rasterization
	// noise. Never waive a unanimous defect, a structural error or a bad click.
	if !got.VisualOk && item.Route != "/receipt" {
		for _, entry := range got.Entries {
			if entry.Verdict != pb.UiVerdict_UI_VERDICT_REVIEW || entry.X > 24 || entry.Y > 40 || entry.Width > 24 || entry.Height > 32 {
				continue
			}
			a.call("decide_ui_region", uiArgs{"evidence_hash": entry.EvidenceHash, "verdict": "false_positive", "reason": "The small counter glyph differs at its rasterized edges between Chromium and OpenPencil. The saved label and hint are checked separately."})
		}
		got = check()
	}
	if !got.PlacementOk || got.InteractionOk != interaction || !got.VisualOk || got.NextOffset != nil {
		t.Fatalf("checking %v: %.1500s", item, got.String())
	}
}

func (a *uiActor) reviewColor(receipt *pb.UiItem, red string) {
	t := a.t
	a.runUIList("check_ui_item", red, uiArgs{"key": receipt.Key})
	got := a.call("check_ui_item", uiArgs{"detail_key": receipt.Key}).GetCheckUiItem()
	if !got.PlacementOk || !got.InteractionOk || got.VisualOk {
		t.Fatal("the planted theme difference did not fail only visual comparison")
	}
	for _, e := range got.Entries {
		if e.Element != "status" || e.X != 0 || e.Y != 0 || e.Width < 80 || e.Height < 32 || e.Scores == nil {
			continue
		}
		for i, crop := range [][]byte{e.BrowserPng, e.DesignPng} {
			picture, err := png.Decode(bytes.NewReader(crop))
			if err != nil {
				t.Fatal(err)
			}
			r, g, b, _ := picture.At(12, 12).RGBA()
			color := (r>>8)<<16 | (g>>8)<<8 | b>>8
			if color != [2]uint32{0xe03020, 0x184080}[i] {
				t.Fatalf("unexpected crop %d status color #%06x", i, color)
			}
		}
		const reason = "The team launch used a red order status. Use the approved blue paid sample for integration."
		result := a.call("decide_ui_region", uiArgs{"evidence_hash": e.EvidenceHash, "reason": reason, "verdict": "defect"}).GetDecideUiRegion()
		if result.GetLocations() < 1 || scalar[string](t, a.db, "SELECT reason FROM ui_evidence WHERE repository_id=$1 AND evidence_hash=$2 AND verdict='defect'", a.repositoryID, e.EvidenceHash) != reason {
			t.Fatal("lost decision")
		}
		return
	}
	t.Fatal("no paired evidence for the red order status")
}

func (a *uiActor) register(message string) {
	t := a.t
	t.Helper()
	head := sprintNineCommit(t, a.dir, message)
	a.call("record_design", uiArgs{"file": drawing, "commit": head})
	digest := sha256.Sum256(uiRead(t, a.dir, drawing))
	if !bytes.Equal(digest[:], scalar[[]byte](t, a.db, "SELECT content_digest FROM design_file_revisions WHERE repository_id=$1 AND design_path=$2 ORDER BY revision DESC LIMIT 1", a.repositoryID, drawing)) {
		t.Fatal("registration did not bind the committed drawing")
	}
}

func TestUIImportEndToEnd(t *testing.T) {
	f := newUIFixture(t)
	lead := f.startImport()
	lead.chooseExtras()
	worker := lead.call("start_worker", uiArgs{
		"role": "team_lead", "sprint_id": f.sprint, "work_area": "backend",
		"task": "Inventory the order screens and document the test command.",
	}).GetStartWorker()
	team := f.actor(worker.WorkerId)
	if team.dir == lead.dir || !f.scripts.command(team.start).TeamLead {
		t.Fatal("team checkout")
	}
	main := lead.launch("Orders", false)
	d := lead.inventory(team)
	d.progress(lead, false)

	// A failed launch blocks this team. The lead can still draw a master.
	failed := team.launch("Paid orders", true)
	failure := lead.call("read_import_extras", nil).GetReadImportExtras().PreviewFailure
	blocked := team.refused("capture_ui_page", uiArgs{"list_id": "blocked", "preview_id": main, "states": []uiArgs{{"key": d.receipt.Key, "script": uiArgs{"route": "/receipt"}}}}, "")
	if failure.GetPreviewId() != failed || !proto.Equal(failure, blocked.PreviewFailure) {
		t.Fatal("different team and lead blockers", failure, blocked)
	}
	d.capture(lead, d.master, main, "1", false)
	// A passed check counts at once, before the drawing is registered.
	d.progress(lead, false, d.master)
	old := f.previews.state(t, 10*time.Second, failed, web.PreviewState_PREVIEW_STATE_FAILED)
	restAWrite(t, team.dir, "ready", []byte("ready"))
	restAWrite(t, team.dir, "red", []byte("red"))
	retry := team.call("start_import_preview", uiArgs{"name": old.Name, "component": "shop", "command": old.Command, "port": old.Port, "retry_failed": true}).GetStartImportPreview()
	if retry.PreviewId != failed {
		t.Fatal("retry changed preview", retry)
	}
	team.running(failed)
	if lead.call("read_import_extras", nil).GetReadImportExtras().PreviewFailure != nil {
		t.Fatal("failure survived recovery")
	}
	d.progress(lead, false, d.master)
	d.capture(team, d.home, main, "", false)
	d.capture(team, d.receipt, main, "", false)
	placed := uiArgs{"instance_id": d.instance, "destination_key": d.receipt.Key}
	orders := uiArgs{"layer_name": "orders", "destination_key": d.receipt.Key}
	links := func(entries ...uiArgs) uiArgs { return uiArgs{"screen_key": d.home.Key, "links": entries} }
	originalDrawing := uiRead(t, lead.dir, drawing)
	for _, name := range []string{"missing", "duplicate", "status", "+"} {
		lead.refused("add_ui_flow", links(placed, uiArgs{"layer_name": name, "destination_key": d.receipt.Key}), "layer_name")
	}
	if !bytes.Equal(originalDrawing, uiRead(t, lead.dir, drawing)) {
		t.Fatal("a refused batch changed the drawing")
	}
	second := uiArgs{"layer_name": "duplicate", "layer_number": 2, "destination_key": d.receipt.Key}
	pages := lead.call("add_ui_flow", uiArgs{"pages": []uiArgs{
		links(second),
		{"screen_key": d.receipt.Key, "links": []uiArgs{{"layer_name": "status", "destination_key": d.home.Key}}},
	}}).GetAddUiFlow().GetPages()
	if len(pages) != 2 || pages[0].ScreenKey != d.home.Key || len(pages[0].Links) != 1 || pages[0].Links[0].DestinationNodeId != d.receipt.NodeId ||
		pages[1].ScreenKey != d.receipt.Key || len(pages[1].Links) != 1 || pages[1].Links[0].DestinationNodeId != d.home.NodeId {
		t.Fatal("two-page save", pages)
	}
	lead.call("add_ui_flow", uiArgs{"screen_key": d.receipt.Key, "links": []uiArgs{{"layer_name": "status", "remove": true}}})
	removeSecond := links(uiArgs{"layer_name": "duplicate", "layer_number": 2, "remove": true})
	lead.call("add_ui_flow", removeSecond)
	lead.call("add_ui_flow", removeSecond)
	flow := lead.call("add_ui_flow", links(placed, orders)).GetAddUiFlow()
	if len(flow.GetLinks()) != 2 || flow.Links[0].SourceNodeId != d.instance || flow.Links[1].SourceNodeId == "" ||
		flow.Links[0].DestinationNodeId != d.receipt.NodeId || flow.Links[1].DestinationNodeId != d.receipt.NodeId {
		t.Fatal("prototype", flow)
	}
	d.capture(team, d.home, main, "", false)
	d.editor(f, lead.dir, "initial")
	lead.call("add_ui_flow", links(uiArgs{"layer_name": "orders", "remove": true}))
	lead.call("add_ui_flow", links(orders))
	lead.register("Draw order and receipt")
	d.editor(f, lead.dir, "initial")
	lead.refused("check_ui_item", uiArgs{"detail_key": d.home.Key}, "")
	lead.check(d.master, main, true)
	team.reviewColor(d.receipt, failed)
	d.progress(lead, false, d.master)
	lead.check(d.receipt, main, true)
	lead.check(d.home, main, false)
	d.progress(lead, false, d.master, d.receipt)
	want := &pb.ImportRemainder{Delivery: true, Cells: []*web.ImportExtraChoice{
		{Component: "shop", Part: web.ImportPart_IMPORT_PART_INTERFACE, Timing: web.ImportExtraChoice_TIMING_NOW},
		{Component: "shop", Part: web.ImportPart_IMPORT_PART_TESTS, Timing: web.ImportExtraChoice_TIMING_NOW},
	}}
	lead.end(want)
	left := lead.finish(web.ImportStatus_IMPORT_STATUS_PARTIAL)
	if !proto.Equal(left, want) {
		t.Fatal("partial remainder", left)
	}

	lead = f.startImport()
	if !proto.Equal(lead.call("read_import_extras", nil).GetReadImportExtras().Remaining, left) {
		t.Fatal("lost typed remainder on restart")
	}
	restAWrite(t, lead.dir, "target.txt", []byte("/receipt\n"))
	if err := os.MkdirAll(filepath.Join(lead.dir, ".lgtm"), 0700); err != nil {
		t.Fatal(err)
	}
	restAWrite(t, lead.dir, ".lgtm/repository.md", []byte("# Orders\n\nRun the receipt test with `node --test shop/receipt.test.js`.\n"))
	fixed := lead.launch("Integrated orders", false)
	lead.check(d.master, fixed, true)
	lead.check(d.home, fixed, true)
	lead.check(d.receipt, fixed, true)
	d.progress(lead, false, d.master, d.home, d.receipt)
	lead.acceptGuide()
	d.progress(lead, true, d.master, d.home, d.receipt)

	// First challenge the committed bytes against a valid registration.
	// Then challenge a new registration against the original check results.
	original := uiRead(t, lead.dir, drawing)
	move := uiArgs{"to_phase_id": "delivery", "output": "The combined drawing and guide are ready."}
	restAWrite(t, lead.dir, drawing, nil)
	empty := sprintNineCommit(t, lead.dir, "Empty the drawing")
	// The zero-byte drawing fails on Link before the server saves a revision.
	lead.invoke("record_design", uiArgs{"file": drawing, "commit": empty}, "The mockups name no design file.")
	lead.refused("move_project", move, "Check it and record the current version before delivery.")
	restAWrite(t, lead.dir, drawing, []byte("replaced"))
	lead.register("Replace the checked drawing")
	// The shown count keeps the checks, and the delivery refuses the drawing that they do not describe.
	d.progress(lead, true, d.master, d.home, d.receipt)
	lead.refused("move_project", move, "different drawing")
	restAWrite(t, lead.dir, drawing, original)
	lead.register("Restore the approved drawing")
	d.progress(lead, true, d.master, d.home, d.receipt)
	lead.call("move_project", move)
	restAChange(t, "keep the verified import branch", f.work.work.MoveProject, &web.MoveProjectRequest{ProjectId: f.project, ToPhaseId: "handover"})
	if left := lead.finish(web.ImportStatus_IMPORT_STATUS_COMPLETE); !proto.Equal(left, new(pb.ImportRemainder)) {
		t.Fatal(left)
	}

	// Save a real editor override and a separate canvas rename. The base
	// checkout changes only the source of the imported master.
	editedBlob := d.editKeptBranch(f, original)
	source := strings.Replace(string(uiRead(t, f.checkout, masterPath)), `label = "1"`, `label = "2"`, 1)
	restAWrite(t, f.checkout, masterPath, []byte(source))
	external := sprintNineCommit(t, f.checkout, "Change the default order count")
	left = f.session(web.ImportStatus_IMPORT_STATUS_NEEDS_REFRESH)
	// The screens in the shop show the changed button, so both interface cells need the refresh.
	scope := map[string]bool{}
	for _, cell := range left.Cells {
		if cell.Part == web.ImportPart_IMPORT_PART_INTERFACE {
			scope[cell.Component] = true
		}
	}
	if left.Revision != external || !slices.Contains(left.ChangedPaths, masterPath) || len(left.Cells) != 2 || !scope["src"] || !scope["shop"] {
		t.Fatal("refresh scope", left)
	}
	lead = f.startImport()
	if got := sprintSevenGit(t, lead.dir, "rev-parse", "HEAD:"+drawing); got != editedBlob {
		t.Fatalf("refresh changed the owner's %s before capture: got %s, want %s", drawing, got, editedBlob)
	}
	if string(uiRead(t, lead.dir, masterPath)) != source {
		t.Fatal("refresh did not bring the changed source into the checkout")
	}
	again := lead.inventory(lead)
	for _, pair := range [][2]*pb.UiItem{{again.master, d.master}, {again.home, d.home}, {again.receipt, d.receipt}} {
		if !proto.Equal(pair[0], pair[1]) {
			t.Fatalf("reimport changed identity: %v", pair)
		}
	}
	refreshed := lead.launch("Refreshed orders", false)
	d.capture(lead, d.master, refreshed, "2", false)
	d.capture(lead, d.home, refreshed, "", true)
	d.capture(lead, d.receipt, refreshed, "", false)
	d.editor(f, lead.dir, "inspect")
	f.deferredEdit()
}

func (f *uiFixture) deferredEdit() {
	t := f.t
	agent, _, project := f.createLead(t, "Edit the deferred order detail screen.")
	lead := f.actor(agent)
	head := sprintSevenGit(t, lead.dir, "rev-parse", "HEAD")
	restAChange(t, "agree the detail task", f.work.work.AgreeEndResult, &web.AgreeEndResultRequest{ProjectId: project})
	lead.call("write_end_result", uiArgs{"screens_change": true})
	mocks := lead.call("record_mocks", uiArgs{
		"commit":     head,
		"screens":    []uiArgs{{"id": "detail", "name": "Order detail", "kind": "desktop", "path": "detail.html"}},
		"components": []uiArgs{{"id": "detail-panel", "name": "Detail", "source_path": detailPath, "real": true, "screen_ids": []string{"detail"}}},
	}).GetRecordMocks()
	owner := lgtmv1connect.NewMockupServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	restAChange(t, "approve the detail screen", owner.ApproveDesign, &web.ApproveDesignRequest{ProjectId: project, Revision: mocks.Revision})
	sprint := lead.call("plan_sprint", uiArgs{"name": "Detail", "goal": "Edit the order heading."}).GetPlanSprint()
	task := partThreeATask("Order heading", "build", []string{detailPath})
	added := lead.call("add_tasks", uiArgs{"sprint_id": sprint.SprintId, "tasks": []uiArgs{task}}).GetAddTasks()
	if len(added.Tasks) != 1 || added.Tasks[0].TaskId == "" {
		t.Fatal("missing detail task", added)
	}
	args := partThreeAStartOnTask(added.Tasks[0].TaskId)
	lead.refused("start_worker", args, "Before editing")
	before := lead.call("read_design_record", uiArgs{"kind": "preview", "screen_id": "detail", "screenshot": true, "viewport": "desktop"}).GetReadDesignRecord()
	if _, err := jpeg.Decode(bytes.NewReader(before.ScreenshotJpeg)); err != nil || !strings.Contains(before.Fragment, "Order 42") {
		t.Fatalf("missing original: %v, %.500s", err, before.Fragment)
	}
	original := func() {
		got := lead.call("read_design_record", uiArgs{"kind": "original", "screen_id": "detail"}).GetReadDesignRecord()
		if !bytes.Equal(got.ScreenshotJpeg, before.ScreenshotJpeg) || !strings.Contains(got.Fragment, head) || !strings.Contains(got.Fragment, detailPath) {
			t.Fatal("wrong original", got.Fragment)
		}
	}
	original()
	worker := lead.call("start_worker", args).GetStartWorker()
	builder := f.actor(worker.WorkerId)
	if !bytes.Equal(uiRead(t, builder.dir, detailPath), uiRead(t, f.checkout, detailPath)) {
		t.Fatal("premature edit")
	}
	f.release(t, builder.start, "edit")
	f.waitMarker(t, builder.start, "edited")
	if !strings.Contains(string(uiRead(t, builder.dir, detailPath)), "Edited order") {
		t.Fatal("builder did not edit the deferred screen")
	}
	original()
	t.Logf("Captured %d bytes before the edit", len(before.ScreenshotJpeg))
}
