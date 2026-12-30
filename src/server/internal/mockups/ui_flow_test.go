package mockups

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/previews"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

type flowEditor func(*http.Request) (*http.Response, error)

func (edit flowEditor) RoundTrip(req *http.Request) (*http.Response, error) { return edit(req) }

func TestUIFlowQueue(t *testing.T) {
	for _, backend := range []string{"SQLite", "PostgreSQL"} {
		t.Run(backend, func(t *testing.T) {
			parts := []store.Migrations{projects.Migrations(), workflow.Migrations(), agents.Migrations(), board.Migrations(), previews.Migrations(), Migrations()}
			var db *store.Store
			if backend == "SQLite" {
				db = migrated.OpenSQLite(t, parts...)
			} else {
				db = migrated.NewStore(t, "ui_flow", parts...)
			}
			ctx := t.Context()
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			must(db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
				if err := setupUIImport(ctx, tx, strings.Repeat("a", 40)); err != nil {
					return err
				}
				_, err := tx.Exec(ctx, `CREATE TABLE tool_call_receipts(agent_id text,start_id text,call_id text,request_sha256 bytea,reply bytea,PRIMARY KEY(agent_id,start_id,call_id));
 UPDATE agents SET permission_level=3;`)
				if err != nil {
					return err
				}
				for _, team := range []string{"first", "second"} {
					_, err = tx.Exec(ctx, `INSERT INTO ui_items(repository_id,item_key,cell,source_path,route,state,node_id,design_path,snapshot,capture,inventory_project,inventory_team,source_commit)
 VALUES ('repo',$1,'web','web/routes.ts','/','Ready',$1,'design/import-interface.fig','old',$2,'import',$1,'commit')`, team, []byte(`{"script":{"route":"/"},"spec":{"t":"frame"}}`))
					if err != nil {
						return err
					}
				}
				return nil
			}))
			doc := []byte("before")
			writes, reads := 0, 0
			lost, offline := false, false
			machine := designMachineFunc(func(_ string, r machinecalls.Request) machinecalls.Result {
				sum := sha256.Sum256(doc)
				info := &pb.FileInfo{Size: uint64(len(doc)), Sha256: sum[:]}
				answer := &pb.CallReply{}
				result := machinecalls.Result{Reply: answer}
				switch {
				case r.Call.GetStatFile() != nil:
					if offline {
						return result
					}
					answer.Result = &pb.CallReply_StatFile{StatFile: info}
				case r.Call.GetReadFile() != nil:
					reads++
					result.Data = doc
					answer.Result = &pb.CallReply_ReadFile{ReadFile: info}
				case r.Call.GetWriteFile() != nil:
					writes++
					doc = r.Upload
					digest := sha256.Sum256(doc)
					if lost {
						offline = true
					} else {
						answer.Result = &pb.CallReply_WriteFile{WriteFile: &pb.WriteFileReply{Sha256: digest[:]}}
					}
				default:
					t.Error("unexpected call")
				}
				return result
			})
			var groups [][]string
			var during func()
			editor := flowEditor(func(r *http.Request) (*http.Response, error) {
				var meta struct {
					Arguments struct {
						Jobs []uiJob
					}
				}
				if err := json.Unmarshal([]byte(r.FormValue("request")), &meta); err != nil {
					return nil, err
				}
				jobs := meta.Arguments.Jobs
				var names []string
				var drawings []any
				for _, job := range jobs {
					source := job.Flow.Links[0].InstanceId
					names = append(names, source)
					if source == "bad" {
						drawings = append(drawings, map[string]string{"error": "Missing instance."})
					} else {
						drawings = append(drawings, map[string]string{"node": job.Node, "snapshot": fmt.Sprint("new", len(groups))})
					}
				}
				groups = append(groups, names)
				if run := during; run != nil {
					during = nil
					run()
				}
				var b bytes.Buffer
				form := multipart.NewWriter(&b)
				data, _ := json.Marshal(map[string]any{"drawings": drawings})
				form.WriteField("result", string(data))
				form.WriteField("document", fmt.Sprint(len(groups), names))
				form.Close()
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {form.FormDataContentType()}}, Body: io.NopCloser(&b)}, nil
			})
			restart := func() *Service {
				return New(Options{Store: db, Machines: machine, EditorToolsURL: "http://editor", EditorTransport: editor})
			}
			s := restart()
			type edit struct{ id, team, source, dest string }
			batchWithClients := func(count int, clients []context.Context, before func(), edits ...edit) []*pb.CallToolResponse {
				t.Helper()
				key := uiFile{machine: "machine", checkout: "/import", path: "design/import-interface.fig"}
				unlock, err := s.lockFile(ctx, key)
				must(err)
				defer unlock()
				answers := make([]*pb.CallToolResponse, len(edits))
				done := make(chan error, len(edits))
				for i, item := range edits {
					req := &pb.CallToolRequest{AgentId: item.team, StartId: item.team + "-start", RunId: "run", CallId: item.id, Tool: &pb.CallToolRequest_AddUiFlow{AddUiFlow: &pb.AddUiFlowRequest{ScreenKey: item.team, Links: []*pb.UiFlow{{InstanceId: item.source, DestinationKey: item.dest}}}}}
					if count > 1 {
						f := req.GetAddUiFlow()
						for j := range count {
							f.Pages = append(f.Pages, &pb.UiFlowPage{ScreenKey: fmt.Sprint(item.team, j), Links: f.Links})
						}
						f.ScreenKey, f.Links = "", nil
					}
					var work uiWork
					must(db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
						c, e := toolCaller(ctx, tx, "machine", item.team)
						if e != nil {
							return e
						}
						r, e := s.prepareFlows(ctx, tx, c, "team_lead", req, nil, func(_ context.Context, w uiWork) (*pb.CallToolResponse, error) { work = w; return nil, nil })
						if work == nil {
							t.Fatalf("planning failed: %v %v", r, e)
						}
						return e
					}))
					client := ctx
					if i < len(clients) {
						client = clients[i]
					}
					go func() {
						reply, e := work(client)
						answers[i] = reply
						if errors.Is(e, context.Canceled) && client.Err() != nil {
							e = nil
						}
						done <- e
					}()
					deadline := time.Now().Add(3 * time.Second)
					for {
						s.uiMu.Lock()
						n := s.uiQueues[key].users
						s.uiMu.Unlock()
						if n == (i+1)*count+1 {
							break
						}
						if time.Now().After(deadline) {
							t.Fatal("call did not join drawing queue")
						}
						time.Sleep(time.Millisecond)
					}
				}
				if before != nil {
					before()
				}
				unlock()
				for range edits {
					must(<-done)
				}
				return answers
			}
			batch := func(before func(), edits ...edit) []*pb.CallToolResponse {
				return batchWithClients(1, nil, before, edits...)
			}
			a := edit{"a", "first", "button", "second"}
			b := edit{"b", "second", "other", "first"}
			c := edit{"c", "first", "button", "first"}
			bad := edit{"bad", "first", "bad", "second"}
			checkProgress := func(want string, count int) {
				t.Helper()
				must(db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
					rows, err := s.DrawingProgress(ctx, tx, "import")
					if err != nil {
						return err
					}
					if len(rows) != count || rows[0].State != want || rows[0].Tool != "add_ui_flow" || rows[0].TeamId != "first" || rows[0].Key != "first" {
						t.Fatal(rows)
					}
					return nil
				}))
			}
			answers := batch(func() { checkProgress("queued", 4) }, a, b, bad, c)
			checkProgress("finished", 1)
			if fmt.Sprint(groups) != "[[button other bad button]]" || writes != 1 || reads != 1 || answers[2].GetRefusal() == nil {
				t.Fatalf("groups %v, writes %d, reads %d, answers %v", groups, writes, reads, answers)
			}
			for i, want := range []string{"second", "first", "", "first"} {
				if want != "" && answers[i].GetAddUiFlow().GetLinks()[0].DestinationNodeId != want {
					t.Fatal(answers)
				}
			}
			check := func(target string, receipts int) {
				t.Helper()
				must(db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
					var dest string
					var n int
					if err := tx.QueryRow(ctx, "SELECT destination_key,(SELECT count(*) FROM tool_call_receipts) FROM ui_flows WHERE screen_key='first' AND instance_id='button'").Scan(&dest, &n); err != nil {
						return err
					}
					if dest != target || n != receipts {
						t.Errorf("destination %s, receipts %d", dest, n)
					}
					return nil
				}))
			}
			check("first", 4)
			exec := func(sql string) {
				must(db.Write(ctx, func(ctx context.Context, tx *store.Tx) error { _, e := tx.Exec(ctx, sql); return e }))
			}
			stopped := edit{"stop", "second", "stop", "first"}
			good := edit{"good", "first", "ok", "second"}
			answers = batch(func() {
				exec(`INSERT INTO agent_stop_intents(machine_id,agent_id,start_id,requested_at,unknown_start) VALUES ('machine','second','second-start',transaction_timestamp(),false)`)
			}, stopped, good)
			if answers[0].GetRefusal() == nil || answers[1].GetAddUiFlow() == nil || fmt.Sprint(groups[1:]) != "[[ok]]" {
				t.Fatal(groups, answers)
			}
			exec("DELETE FROM agent_stop_intents")
			during = func() { exec("UPDATE teams SET deleted=true WHERE id='second'") }
			answers = batch(nil, edit{"revoked", "second", "revoked", "first"}, edit{"kept", "first", "kept", "second"})
			if answers[0].GetRefusal() == nil || answers[1].GetAddUiFlow() == nil || bytes.Contains(doc, []byte("revoked")) || writes != 3 {
				t.Fatal(groups, answers, writes)
			}
			exec("UPDATE teams SET deleted=false")
			a.id, b.id, c.id = "lost-a", "lost-b", "lost-c"
			lost = true
			twice := c
			twice.id = "also-c"
			answers = batch(nil, c, b, twice, a)
			if answers[0].GetAddUiFlow() != nil || writes != 4 {
				t.Fatal(writes, answers)
			}
			check("first", 8)
			lost, offline = false, false
			s = restart()
			// A retry with a fresh call ID arrives alongside a second copy.
			alias := c
			alias.id = "fresh"
			answers = batch(nil, alias, alias)
			if answers[0].GetAddUiFlow() == nil || answers[1].GetAddUiFlow() == nil || writes != 4 {
				t.Fatal("failed recovery", answers, writes)
			}
			// A subsequent write advances the digest before the other retries.
			if r := batch(nil, edit{"next", "first", "next", "first"})[0]; r.GetAddUiFlow() == nil || writes != 5 {
				t.Fatal(r, writes)
			}
			for _, retry := range []edit{a, b, c, twice} {
				if r := batch(nil, retry)[0]; r.GetAddUiFlow() == nil || writes != 5 {
					t.Fatal("repeated write after restart", writes, r)
				}
			}
			check("second", 14)
			// Both copies reached the queue before the file became available.
			// The first connection dropped while the second was still live.
			dead, disconnect := context.WithCancel(ctx)
			defer disconnect()
			resend := edit{"resent", "first", "button", "first"}
			answers = batchWithClients(1, []context.Context{dead}, disconnect, resend, resend)
			if answers[1].GetAddUiFlow() == nil || writes != 6 {
				t.Fatal("live resend failed", answers, writes)
			}
			check("first", 15)

			// Drop a different connection on each editor attempt. The
			// remaining edits still commit once, in their original order.
			var clients []context.Context
			var cancel []context.CancelFunc
			var queued []edit
			for i := range 3 {
				client, stop := context.WithCancel(ctx)
				defer stop()
				clients = append(clients, client)
				cancel = append(cancel, stop)
				queued = append(queued, edit{fmt.Sprint("dropped", i), "second", "dropped", "first"})
			}
			var drop func()
			drop = func() {
				cancel[0]()
				cancel = cancel[1:]
				if len(cancel) > 0 {
					during = drop
				}
			}
			during = drop
			queued = append(queued, edit{"one", "first", "button", "first"}, edit{"two", "first", "button", "second"})
			answers = batchWithClients(1, clients, nil, queued...)
			if answers[3].GetAddUiFlow() == nil || answers[4].GetAddUiFlow() == nil || writes != 7 || bytes.Contains(doc, []byte("dropped")) {
				t.Fatal("lost surviving calls", answers, writes)
			}
			check("second", 17)

			// Both teams submit twenty pages while the drawing is busy.
			must(db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
				for _, team := range []string{"first", "second"} {
					for i := range 20 {
						if _, err := tx.Exec(ctx, `INSERT INTO ui_items(repository_id,item_key,cell,source_path,route,state,node_id,design_path,snapshot,capture,inventory_project,inventory_team,source_commit)
 SELECT repository_id,$1,cell,source_path,route,state,$1,design_path,snapshot,capture,inventory_project,inventory_team,source_commit FROM ui_items WHERE item_key=$2`, fmt.Sprint(team, i), team); err != nil {
							return err
						}
					}
				}
				return nil
			}))
			groups = nil
			answers = batchWithClients(20, nil, nil, edit{"many1", "first", "left", "second"}, edit{"many2", "second", "right", "first"})
			for _, answer := range answers {
				if len(answer.GetAddUiFlow().GetPages()) != 20 {
					t.Fatal(answer)
				}
				for _, page := range answer.GetAddUiFlow().Pages {
					if len(page.Links) != 1 {
						t.Fatal(page)
					}
				}
			}
			if len(groups) != 2 || len(groups[0]) != 32 || groups[0][19] != "left" || groups[0][20] != "right" || len(groups[1]) != 8 {
				t.Fatal(groups)
			}
		})
	}
}

// A waiting list must enter after one bounded save, even when a second
// batch is already queued. Its own turn gives the file back to the saves.
func TestUIFlowTurns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		turns := make(chan string, captureLimit+3)
		s := New(Options{Machines: designMachineFunc(func(string, machinecalls.Request) machinecalls.Result {
			turns <- "save"
			return machinecalls.Result{Reply: &pb.CallReply{Result: &pb.CallReply_Error{Error: &pb.CallError{Kind: pb.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND}}}}
		})})
		job := &uiJob{Path: "design.fig", owner: place{machine: "machine", checkout: "work"}}
		release, err := s.lockUI(ctx, job)
		if err != nil {
			t.Fatal(err)
		}
		for range captureLimit + 1 {
			go s.queueFlow(ctx, &uiFlowCall{uiPart: uiPart{plan: job}})
		}
		for range 2 {
			go func() {
				unlock, err := s.lockUI(ctx, job)
				if err != nil {
					t.Error(err)
					return
				}
				turns <- "list"
				unlock()
			}()
		}
		synctest.Wait()
		release()
		synctest.Wait()
		close(turns)
		var order []string
		for turn := range turns {
			order = append(order, turn)
		}
		if fmt.Sprint(order) != "[save list save list]" || len(s.uiQueues) != 0 {
			t.Fatal(order)
		}
	})
}
