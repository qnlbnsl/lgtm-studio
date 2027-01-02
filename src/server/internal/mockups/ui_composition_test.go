package mockups

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentactions"
	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/previews"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"google.golang.org/protobuf/proto"
)

func TestUIRunnerComposition(t *testing.T) {
	db := migrated.OpenSQLite(t, agents.Migrations(), projects.Migrations(), board.Migrations(), Migrations())
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO repositories (id,name,main_branch,remote_omitted) VALUES ('r','Repo','main',true)"); err != nil {
			return err
		}
		items := []*pb.UiItem{{Key: "button", SourcePath: "web/button.ts", Name: "Button", State: "Normal"}, {Key: "page", SourcePath: "web/app.ts", Route: "/", State: "Home"}, {Key: "deferred", SourcePath: "web/deferred/other.ts", Name: "Other", State: "Other"}, {Key: "foreign", SourcePath: "web/other.ts", Name: "Other", State: "Default"}}
		if err := saveUIItems(ctx, tx, "r", "p", "web", "", "commit", items, nil); err != nil {
			return err
		}
		obs := []byte(`[{"path":"0","tag":"button","shape":"button","anchors":["css:checked"]}]`)
		if _, err := tx.Exec(ctx, `UPDATE ui_items SET design_path='d.fig',node_id='1:2',catalog=$1,observations=$1,checked=true,placement_ok=true,visual_ok=true,interaction_ok=true WHERE route=''`, obs); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE ui_items SET design_path='another.fig' WHERE item_key='foreign'`); err != nil {
			return err
		}
		extras := &web.ImportExtras{Cells: []*web.ImportExtraChoice{{Component: "web", Timing: web.ImportExtraChoice_TIMING_NOW, Part: web.ImportPart_IMPORT_PART_INTERFACE}, {Component: "web/deferred", Part: web.ImportPart_IMPORT_PART_INTERFACE}}}
		j := &uiJob{Key: "page", Kind: "screen", Path: "d.fig", repo: "r", Masters: map[string]string{}}
		if err := j.captureInventory(ctx, tx, "p", extras); err != nil {
			return err
		}
		var inv pb.ImportInventory
		if proto.Unmarshal(j.inventory, &inv) != nil || len(inv.Items) != 2 || inv.Items[0].Key != "button" || len(inv.Items[0].Observations) != 1 {
			t.Fatal(&inv)
		}
		for _, key := range []string{"foreign", "deferred", "unknown", "page"} {
			if err := j.useCapture(&uiCapture{Script: &pb.UiPageScript{Instances: []*pb.UiInstance{{Key: key}}}}); err == nil {
				t.Fatal(key)
			}
		}
		if err := j.useCapture(&uiCapture{Script: &pb.UiPageScript{Instances: []*pb.UiInstance{{Key: "button", Path: "0/0"}}}}); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE ui_items SET visual_ok=false WHERE item_key='button'`); err != nil {
			return err
		}
		if err := j.captureInventory(ctx, tx, "p", extras); err != nil {
			return err
		}
		if proto.Unmarshal(j.inventory, &inv) != nil || len(inv.Items[0].Observations) != 0 || j.permitted["button"] != "" {
			t.Fatal("unchecked master was offered as checked")
		}
		// The panel was drawn before another team introduced the button.
		// A registered instance of that panel must be checked again too.
		token := strings.Repeat("a", 64)
		if _, err := tx.Exec(ctx, `UPDATE ui_items SET checked=true,design_path='d.fig'`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE ui_items SET capture_script=$1 WHERE item_key='page'`, []byte(`{"instances":[{"key":"deferred"}]}`)); err != nil {
			return err
		}
		if err := saveObservationKeys(ctx, tx, "r", &uiJob{project: "p", Key: "deferred", Path: "d.fig", Capture: uiCapture{Watches: []string{token}}}); err != nil {
			return err
		}
		if err := saveObservationKeys(ctx, tx, "r", &uiJob{project: "p", Key: "button", Path: "d.fig", Capture: uiCapture{Defines: []string{token}}}); err != nil {
			return err
		}
		var stale int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM ui_items WHERE checked<>(item_key IN ('foreign','button'))`).Scan(&stale); err != nil || stale != 0 {
			t.Fatal("incorrect stale proof set", err, stale)
		}
		// A screen can pass after capture, before the master itself passes.
		if _, err := tx.Exec(ctx, "UPDATE ui_items SET checked=true,visual_ok=false"); err != nil {
			return err
		}
		if err := refreshUIVisual(ctx, tx, "r", "button"); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM ui_items WHERE checked<>(item_key IN ('foreign','button'))`).Scan(&stale); err != nil || stale != 0 {
			t.Fatal("missed the late visual verdict", stale, err)
		}
		if j.Masters["button"] != "1:2" {
			t.Fatal(j.Masters)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestReauthorizeRunnerPlacement(t *testing.T) {
	plan := &uiJob{Action: "capture", Key: "page", inventory: []byte("inventory"), permitted: map[string]string{"button": "1:2", "aside": "1:3"}}
	work := *plan
	if err := work.useCapture(&uiCapture{Script: &pb.UiPageScript{Instances: []*pb.UiInstance{{Key: "button"}}}}); err != nil {
		t.Fatal(err)
	}
	now := *plan
	now.permitted = map[string]string{"button": "1:2"}
	if !sameUICapturePlan(&now, plan, &work) {
		t.Fatal("an unrelated component lost its check")
	}
	for _, node := range []string{"", "2:1"} {
		now.permitted["button"] = node
		if sameUICapturePlan(&now, plan, &work) {
			t.Fatal("stale placement authority", node)
		}
	}
	now.permitted["button"] = "1:2"
	now.inventory = []byte("new inventory")
	if sameUICapturePlan(&now, plan, &work) {
		t.Fatal("new matching evidence was ignored")
	}
	now.inventory = plan.inventory
	now.project = "another"
	if sameUICapturePlan(&now, plan, &work) {
		t.Fatal("changed project")
	}
}

func TestAutomaticScriptsMissingNavigation(t *testing.T) {
	l := &uiList{tool: "capture_ui_page", input: agentactions.UIList{States: []agentactions.UIState{{Key: "dropdown.open", Script: &pb.UiPageScript{}}}}}
	if err := l.installPlan(&pb.ImportPlan{Tasks: []*pb.ImportTask{{Key: "dropdown.open"}}}); err != nil {
		t.Fatal(err)
	}
	if err := (&Service{}).groupTurn(context.Background(), l); err != nil {
		t.Fatal(err)
	}
	if len(l.progress.Failed) != 1 || l.progress.Failed[0].Key != "dropdown.open" || !strings.Contains(l.progress.Failed[0].Reason, "Supply a script") {
		t.Fatalf("missing guidance for the unresolved state: %+v", l.progress)
	}
}

func TestImportAssignmentCancelledDuplicate(t *testing.T) {
	s := &Service{}
	release, err := s.waitAssignment(t.Context(), "project", "plan")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for range 2 {
		if _, err := s.waitAssignment(ctx, "project", "plan"); err != context.Canceled {
			t.Fatal("duplicate interrupted active attempt", err)
		}
	}
	other, err := s.waitAssignment(t.Context(), "project", "other")
	if err != nil {
		t.Fatal(err)
	}
	other()
	release()
	next, err := s.waitAssignment(t.Context(), "project", "plan")
	if err != nil {
		t.Fatal(err)
	}
	next()
}

func TestUIConcurrentMasterCheck(t *testing.T) {
	inv := &pb.ImportInventory{Items: []*pb.ImportItem{{Key: "button", Component: true}}}
	raw, err := proto.Marshal(inv)
	if err != nil {
		t.Fatal(err)
	}
	job := &uiJob{Action: "capture", Key: "page", inventory: raw}
	work := *job
	work.Capture.Watches = []string{"button"}
	now := *job
	inv.Items[0].Observations = []*pb.ImportObservation{{Path: "0", Tag: "button", Shape: "same"}}
	now.inventory, err = proto.Marshal(inv)
	if err != nil {
		t.Fatal(err)
	}
	now.permitted = map[string]string{"button": "1:2"}
	now.definitions = map[string][]string{"button": {"other"}}
	if !sameUICapturePlan(&now, job, &work) {
		t.Fatal("unrelated check rejected")
	}
	now.definitions["button"] = []string{}
	if !sameUICapturePlan(&now, job, &work) {
		t.Fatal("known empty definition was treated as missing evidence")
	}
	delete(now.definitions, "button")
	if sameUICapturePlan(&now, job, &work) {
		t.Fatal("missing evidence was treated as a known empty definition")
	}
	now.definitions["button"] = []string{"button"}
	if sameUICapturePlan(&now, job, &work) {
		t.Fatal("newly eligible matching master ignored")
	}
}

func TestUIPlacementPages(t *testing.T) {
	all := make([]*pb.UiInstanceNode, 4096)
	for i := range all {
		all[i] = &pb.UiInstanceNode{Key: strings.Repeat("b", 64), NodeId: strings.Repeat("1", 14)}
	}
	offset := uint32(0)
	for {
		reply, err := placementPage(&pb.CaptureUiPageResult{Instances: all}, offset)
		if err != nil || proto.Size(reply) > 60<<10 || len(reply.GetCaptureUiPage().GetInstances()) == 0 {
			t.Fatal(offset, err)
		}
		page := reply.GetCaptureUiPage()
		for _, n := range page.Instances {
			if n != all[offset] {
				t.Fatal("placement out of order", offset)
			}
			offset++
		}
		if page.NextOffset == nil {
			break
		}
		if page.GetNextOffset() != offset {
			t.Fatal(page.NextOffset, offset)
		}
	}
	if int(offset) != len(all) {
		t.Fatal(offset)
	}
}

func TestPlanListWaitsForLeadRestart(t *testing.T) {
	db := migrated.OpenSQLite(t, projects.Migrations(), workflow.Migrations(), agents.Migrations(), board.Migrations(), previews.Migrations(), Migrations())
	ctx := t.Context()
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if err := setupUIImport(ctx, tx, strings.Repeat("a", 40)); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "UPDATE agents SET state='starting',start_id='restart',run_id=NULL,active_turn=NULL WHERE id='lead'")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	service := New(Options{Store: db})
	job := &uiJob{project: "import", owner: place{machine: "machine", checkout: "/import", agent: "lead"}}
	for _, state := range []string{"starting", "stopped"} {
		if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE agents SET state=$1 WHERE id='lead'", state)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := service.planStates(ctx, job, &pb.ImportInventory{Chunk: true}); !errors.Is(err, errUIOffline) {
			t.Fatalf("restart consumed a retry: %v", err)
		}
	}
}

func TestRenderAfterLeadWake(t *testing.T) {
	db := migrated.OpenSQLite(t, projects.Migrations(), workflow.Migrations(), agents.Migrations(), board.Migrations(), previews.Migrations(), Migrations())
	ctx := t.Context()
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error { return setupUIImport(ctx, tx, strings.Repeat("a", 40)) }); err != nil {
		t.Fatal(err)
	}
	job := &uiJob{project: "import", owner: place{machine: "machine", checkout: "/import", agent: "lead"}}
	calls := 0
	machine := designMachineFunc(func(_ string, r machinecalls.Request) machinecalls.Result {
		calls++
		if calls == 1 {
			if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
				_, err := tx.Exec(ctx, "UPDATE agents SET writer_fence=writer_fence+1 WHERE id='lead'")
				return err
			}); err != nil {
				t.Fatal(err)
			}
		}
		if calls == 2 {
			return machinecalls.Result{Reply: &pb.CallReply{Result: &pb.CallReply_Error{Error: &pb.CallError{Kind: pb.CallErrorKind_CALL_ERROR_KIND_BUSY}}}}
		}
		data, _ := proto.Marshal(&pb.ImportDrawingResult{Result: []byte("{}")})
		hash := sha256.Sum256(data)
		receipt := &pb.ImportReceipt{Operation: r.Call.GetPlanImport(), PlanSha256: hash[:], PlanSize: uint64(len(data))}
		return machinecalls.Result{Data: data, Reply: &pb.CallReply{Result: &pb.CallReply_PlanImport{PlanImport: receipt}}}
	})
	s := New(Options{Store: db, Machines: machine})
	for _, want := range []error{errUIOffline, errEditorWait, nil} {
		_, _, err := s.renderDrawing(ctx, job, nil, []byte("{}"), false)
		if !errors.Is(err, want) {
			t.Errorf("attempt %d got %v, want %v", calls, err, want)
		}
	}
}

func TestDrawingWorkerRecovery(t *testing.T) {
	db := migrated.OpenSQLite(t, projects.Migrations(), workflow.Migrations(), agents.Migrations(), board.Migrations(), previews.Migrations(), Migrations())
	ctx := t.Context()
	job := uiJob{project: "import", repo: "repo", Path: "shared.fig", Action: "capture", owner: place{machine: "machine", checkout: "/import", agent: "lead"}}
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error { return setupUIImport(ctx, tx, strings.Repeat("a", 40)) }); err != nil {
		t.Fatal(err)
	}
	attempts := 0
	kind := pb.CallErrorKind_CALL_ERROR_KIND_WORKER_LOST
	machine := designMachineFunc(func(_ string, r machinecalls.Request) machinecalls.Result {
		if r.Call.GetStatFile() != nil {
			return machinecalls.Result{Reply: &pb.CallReply{Result: &pb.CallReply_Error{Error: &pb.CallError{Kind: pb.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND}}}}
		}
		attempts++
		return machinecalls.Result{Reply: &pb.CallReply{Result: &pb.CallReply_Error{Error: &pb.CallError{Kind: kind}}}}
	})
	s := New(Options{Store: db, Machines: machine})
	p := uiPart{plan: &job, job: job}
	list := &uiList{}
	group := []uiPart{p, p, p, p}
	if err := s.drawGroup(ctx, list, group, func() {}); err != nil || list.progress.Limit != 2 || list.done() != 0 {
		t.Errorf("lost worker should halve the batch: %v %+v", err, list.progress)
	}
	if err := s.drawGroup(ctx, list, group[:1], func() {}); !errors.Is(err, errPencilUnavailable) || list.done() != 0 {
		t.Errorf("a single state should retain its retry: %v", err)
	}
	list.addResult(uiFailure{Key: "one"})
	if list.progress.Limit != 2 {
		t.Errorf("successful result dropped the reduced group size: %+v", list.progress)
	}
	kind = pb.CallErrorKind_CALL_ERROR_KIND_BUSY
	list = &uiList{}
	if err := s.drawGroup(ctx, list, group, func() {}); !errors.Is(err, errEditorWait) || list.progress.Limit != 0 {
		t.Errorf("queued operation spent a retry: %v %+v", err, list.progress)
	}
	old := sha256.Sum256([]byte("old"))
	changed := sha256.Sum256([]byte("changed"))
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if err := setDrawingHead(ctx, tx, "repo", job.Path, old[:]); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO ui_items(repository_id,item_key,cell,source_path,route,state,node_id,design_path,checked,checked_proof,valid_digest)
VALUES ('repo','page','web','web/app.ts','/','ready','page','shared.fig',true,'proof',$1)`, old[:])
		return err
	}); err != nil {
		t.Fatal(err)
	}
	attempts = 0
	if err := s.carryDesignEdits(ctx, &job, changed[:]); !errors.Is(err, errEditorWait) || attempts != 1 {
		t.Errorf("queued proof: %d %v", attempts, err)
	}
	attempts = 0
	kind = pb.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED
	if err := s.carryDesignEdits(ctx, &job, changed[:]); err == nil || attempts != 1 {
		t.Errorf("workspace failure consumed the drawing proof: %d %v", attempts, err)
	}
	attempts = 0
	kind = pb.CallErrorKind_CALL_ERROR_KIND_WORKER_LOST
	if err := s.carryDesignEdits(ctx, &job, changed[:]); err != nil || attempts != 2 {
		t.Errorf("lost proof worker: %d %v", attempts, err)
	}
	if err := db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var stale bool
		if err := tx.QueryRow(ctx, `SELECT checked OR valid_digest IS NOT NULL FROM ui_items WHERE item_key='page'`).Scan(&stale); err != nil {
			return err
		}
		if stale {
			t.Error("retained a check without evidence")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.carryDesignEdits(ctx, &job, changed[:]); err != nil || attempts != 2 {
		t.Errorf("repeated unavailable proof: %d %v", attempts, err)
	}
}

func TestDrawingQueueWaitsForImportLead(t *testing.T) {
	db := migrated.OpenSQLite(t, projects.Migrations(), workflow.Migrations(), agents.Migrations(), board.Migrations(), previews.Migrations(), teams.Migrations(), Migrations())
	ctx := t.Context()
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if err := setupUIImport(ctx, tx, strings.Repeat("a", 40)); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO ui_lists(id,project_id,agent_id,start_id,machine_id,team_id,task_id,role,tool,list_id,request,call_id,progress)
VALUES ('batch','import','first','first-start','machine','first','','team_lead','check_ui_item','batch',$1,'call',$2)`, []byte(`{"list_id":"batch","states":[{"key":"page"}]}`), []byte(`{"calls":["call"]}`))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	s := New(Options{Store: db})
	for _, state := range []string{"stopped", "starting", "working", "idle"} {
		if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, "UPDATE agents SET state=$1,active_turn=CASE WHEN $1='working' THEN 1 END,run_id=CASE WHEN $1 IN ('working','idle') THEN 'run' END WHERE id='lead'", state); err != nil {
				return err
			}
			c := caller{place: place{agent: "first", machine: "machine"}, target: target{projectID: "import", repositoryID: "repo"}, kind: "import"}
			for _, args := range []string{`{"list_id":"batch"}`, `{"list_queued":true}`} {
				req := &pb.CallToolRequest{Tool: &pb.CallToolRequest_Openpencil{Openpencil: &pb.OpenPencilRequest{Operation: "call", Tool: "check_ui_item", ArgumentsJson: args}}}
				reply, err := s.uiListTool(ctx, tx, c, "team_lead", req)
				if err != nil {
					return err
				}
				if strings.Contains(reply.GetOpenpencil().GetResultJson(), "import lead") != (state != "working" && state != "idle") || state == "stopped" && !strings.Contains(reply.GetOpenpencil().GetResultJson(), "owner") {
					t.Errorf("state %s status: %v", state, reply)
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		list, end, err := s.takeUIList(ctx)
		if end != nil {
			end()
		}
		if err != nil || (list != nil) != (state == "working" || state == "idle") {
			t.Errorf("state %s: queued list scheduled=%v err=%v", state, list != nil, err)
		}
	}
}
