package mockups

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"image/png"
	"net/http"
	"reflect"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/previews"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

const uiBytes = 16 << 20

var uiProperty = regexp.MustCompile("^[A-Za-z][A-Za-z0-9_]{0,47}$")
var errUIMaster = errors.New("The component master and a fresh instance must pass before the screen check.")
var errUIScope = errors.New("The interface item, assignment or drawing is unavailable. The item must belong to the selected import and its components must be drawn first.")

type uiCapture struct {
	Spec    json.RawMessage  `json:"spec"`
	Browser []byte           `json:"browser"`
	Fonts   json.RawMessage  `json:"fonts"`
	Script  *pb.UiPageScript `json:"script"`
	Landed  string           `json:"landed"`
}
type uiJob struct {
	Action, Key, Node, Snapshot, Name, Kind, Path string
	Masters                                       map[string]string
	Links                                         map[string]string
	Flow                                          *pb.AddUiFlowRequest
	Capture                                       uiCapture
	machine                                       string
	launch                                        previews.Launch
}
type uiDrawing struct {
	Node, Snapshot string
	Instances      []*pb.UiInstanceNode
	Preserved      bool
}

func selectedUI(extras *web.ImportExtras, cell, source string) bool {
	if source != "" {
		return cell != "" && uiOwner(extras, source) == cell
	}
	for _, c := range extras.GetCells() {
		if c.Part == web.ImportPart_IMPORT_PART_INTERFACE && c.Selected && c.Component == cell {
			return true
		}
	}
	return false
}

func uiItem(ctx context.Context, tx *store.Tx, repo, key string, extras *web.ImportExtras) (*pb.UiItem, string, string, bool, error) {
	item := &pb.UiItem{Key: key}
	var cell, path, snap string
	var checked bool
	err := tx.QueryRow(ctx, `SELECT cell,source_path,component_name,route,state,node_id,design_path,snapshot,
 checked AND placement_ok AND interaction_ok AND visual_ok FROM ui_items WHERE repository_id=$1 AND item_key=$2`, repo, key).Scan(&cell, &item.SourcePath, &item.Name, &item.Route, &item.State, &item.NodeId, &path, &snap, &checked)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !selectedUI(extras, cell, item.SourcePath) {
		err = errUIScope
	}
	return item, path, snap, checked, err
}

func validUIScript(item *pb.UiItem, script *pb.UiPageScript) bool {
	if script.GetRoute() == "" || len(script.Clicks) > 12 || len(script.Instances) > 128 {
		return false
	}
	if _, err := liveRoute(&pb.ReadDesignRecordRequest{PreviewId: proto.String("capture"), Route: &script.Route}); err != nil {
		return false
	}
	if item.Route == "" {
		if strings.TrimSpace(script.Selector) == "" || len(script.Instances) > 0 {
			return false
		}
	} else if script.Selector != "" || len(script.Defaults) > 0 {
		return false
	}
	valid := func(props []*pb.UiText) bool {
		seen := map[string]bool{"of": true, "name": true, "x": true, "y": true, "w": true, "h": true, "position": true, "constructor": true, "prototype": true}
		for _, v := range props {
			if !uiProperty.MatchString(v.GetProperty()) || seen[v.Property] {
				return false
			}
			seen[v.Property] = true
		}
		return len(props) <= 64
	}
	for _, i := range script.Instances {
		if strings.TrimSpace(i.GetSelector()) == "" || i.Key == "" || !valid(i.Overrides) {
			return false
		}
	}
	return valid(script.Defaults)
}

func uiPlan(ctx context.Context, tx *store.Tx, c caller, role string, req *pb.CallToolRequest) (*uiJob, error) {
	extras, err := uiScope(ctx, tx, c, role)
	if err != nil {
		return nil, err
	}
	if extras == nil || c.kind != "import" {
		return nil, errUIScope
	}
	var current bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM agents WHERE id=$1 AND start_id=$2 AND role=$3)", c.agent, req.StartId, role).Scan(&current); err != nil {
		return nil, err
	}
	if !current {
		return nil, errUIScope
	}
	capReq, check, flow := req.GetCaptureUiPage(), req.GetCheckUiItem(), req.GetAddUiFlow()
	job := &uiJob{Action: "check", Key: check.GetKey(), Flow: flow, Masters: map[string]string{}, Links: map[string]string{}, machine: c.machine}
	if capReq != nil || flow != nil {
		level, err := agents.EffectiveLevel(ctx, tx, c.agent)
		if err != nil {
			return nil, err
		}
		if !agents.CanSaveDrawing(level) {
			return nil, errDesignRole
		}
		if failure, err := previews.ImportFailure(ctx, tx, c.projectID); err != nil {
			return nil, err
		} else if failure != nil {
			return nil, errors.New(failure.Sentence)
		}
		if capReq != nil {
			job.Action, job.Key = "capture", capReq.Key
		} else {
			job.Action, job.Key = "flow", flow.ScreenKey
		}
	}
	item, path, snap, _, err := uiItem(ctx, tx, c.repositoryID, job.Key, extras)
	if err != nil {
		return nil, err
	}
	job.Node, job.Snapshot, job.Path = item.NodeId, snap, path
	job.Kind, job.Name = "component", item.Name+" · "+item.State
	if item.Route != "" {
		job.Kind, job.Name = "screen", item.Route+" · "+item.State
	}
	if job.Path == "" {
		if capReq == nil {
			return nil, errUIScope
		}
		err := tx.QueryRow(ctx, "SELECT design_path FROM ui_items WHERE repository_id=$1 AND design_path<>'' LIMIT 1", c.repositoryID).Scan(&job.Path)
		if errors.Is(err, pgx.ErrNoRows) {
			record, e := selectDesign(ctx, tx, c.repositoryID)
			if errors.Is(e, pgx.ErrNoRows) {
				job.Path = "design.fig"
			} else if e != nil {
				return nil, e
			} else {
				job.Path = record.record.File
			}
		} else if err != nil {
			return nil, err
		}
	}
	if !validPath(job.Path) || !strings.HasSuffix(job.Path, ".fig") {
		return nil, errUIScope
	}
	if capReq != nil {
		if !validUIScript(item, capReq.Script) {
			return nil, errInvalid
		}
		job.launch, err = previews.ImportLaunch(ctx, tx, capReq.PreviewId, c.agent)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, errUIScope
		}
		if err != nil {
			return nil, err
		}
		if err = tx.QueryRow(ctx, "SELECT machine_id FROM previews WHERE id=$1 AND project_id=$2", capReq.PreviewId, c.projectID).Scan(&job.machine); err != nil {
			return nil, err
		}
		job.Capture.Script = capReq.Script
		job.Capture.Landed = item.Route
		if item.Route == "" {
			job.Capture.Landed = capReq.Script.Route
		}
	} else {
		var data []byte
		if err = tx.QueryRow(ctx, "SELECT capture FROM ui_items WHERE repository_id=$1 AND item_key=$2", c.repositoryID, job.Key).Scan(&data); err != nil {
			return nil, err
		}
		if item.NodeId == "" || json.Unmarshal(data, &job.Capture) != nil || !validUIScript(item, job.Capture.Script) {
			return nil, errUIScope
		}
	}
	for _, inst := range job.Capture.Script.Instances {
		if _, ok := job.Masters[inst.Key]; ok {
			continue
		}
		master, file, _, passed, e := uiItem(ctx, tx, c.repositoryID, inst.Key, extras)
		if e != nil {
			return nil, e
		}
		if master.Route != "" || master.NodeId == "" || file != job.Path {
			return nil, errUIScope
		}
		if check != nil && !passed {
			return nil, errUIMaster
		}
		job.Masters[inst.Key] = master.NodeId
	}
	if flow != nil {
		dest, file, _, _, err := uiItem(ctx, tx, c.repositoryID, flow.DestinationKey, extras)
		if err != nil {
			return nil, err
		}
		if flow.InstanceId == "" || item.Route == "" || dest.Route == "" || dest.NodeId == "" || file != job.Path {
			return nil, errUIScope
		}
		job.Links[flow.InstanceId] = dest.NodeId
	} else if item.Route != "" {
		rows, err := tx.Query(ctx, `SELECT f.instance_id,d.node_id FROM ui_flows f JOIN ui_items d ON d.repository_id=f.repository_id AND d.item_key=f.destination_key WHERE f.repository_id=$1 AND f.screen_key=$2`, c.repositoryID, job.Key)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var id, node string
			if err := rows.Scan(&id, &node); err != nil {
				return nil, err
			}
			job.Links[id] = node
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return job, nil
}

func (s *Service) uiExchange(ctx context.Context, machine string, req *pb.HttpExchange, body []byte, out any) error {
	if len(body) > 8<<20 || s.options.Machines == nil {
		return errMachineReply
	}
	result, err := s.options.Machines.Call(ctx, machine, machinecalls.Request{Call: &pb.MachineCall{Kind: &pb.MachineCall_HttpExchange{HttpExchange: req}}, Upload: body, Download: uiBytes})
	if err != nil || result.EndError != nil || result.Reply.GetHttpExchange().GetStatus() != 200 || len(result.Data) > uiBytes || json.Unmarshal(result.Data, out) != nil {
		return errors.New("The client could not capture or compare this page. The managed sample preview, selectors, Node and Chromium must be available.")
	}
	return nil
}

func (s *Service) uiDocument(ctx context.Context, c caller, j *uiJob) ([]byte, []byte, error) {
	info, kind := s.statDesignFile(ctx, c.place, j.Path, nil)
	if kind == pb.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND && j.Action == "capture" && j.Node == "" && j.Path == "design.fig" && len(j.Masters) == 0 {
		return nil, nil, nil
	}
	if info == nil {
		return nil, nil, errNoDesign
	}
	doc, err := s.readDesignBytes(ctx, c.place, nil, j.Path)
	if err != nil {
		return nil, nil, err
	}
	sum := sha256.Sum256(doc)
	return doc, sum[:], nil
}

func (s *Service) prepareUI(ctx context.Context, tx *store.Tx, c caller, role string, req *pb.CallToolRequest) (*pb.CallToolResponse, error) {
	job, err := uiPlan(ctx, tx, c, role, req)
	if err != nil {
		return uiRefusal(err)
	}
	if check := req.GetCheckUiItem(); check.GetOffset() > 0 {
		return uiPage(ctx, tx, c.repositoryID, job.Key, check.Offset)
	}
	return link.PreparePreview(ctx, func(ctx context.Context) (*pb.CallToolResponse, error) {
		// No capture, render or comparison holds the link's machine lock.
		work := *job
		if r := req.GetCaptureUiPage(); r != nil {
			var capture uiCapture
			err := s.uiExchange(ctx, job.machine, &pb.HttpExchange{PreviewId: r.PreviewId, Capture: r.Script}, []byte{}, &capture)
			if err != nil {
				return pencilRefusal(err)
			}
			if capture.Landed != job.Capture.Landed || !proto.Equal(capture.Script, r.Script) || len(capture.Spec) == 0 || !uiPNG(capture.Browser) {
				return pencilRefusal(errors.New("The capture did not reach the recorded route and state."))
			}
			work.Capture = capture
		}
		doc, base, err := s.uiDocument(ctx, c, job)
		if err != nil {
			return pencilRefusal(errNoDesign)
		}
		input := work
		input.Capture.Browser = nil
		args, err := json.Marshal(input)
		if err != nil || len(args) > uiBytes {
			return toolRefusal(errInvalid)
		}
		ext := ".fig"
		if base == nil {
			ext = ""
		}
		raw, updated, err := s.runOpenPencil(ctx, openPencilInput{Operation: "ui_import", Arguments: args, CanSave: job.Action != "check"}, ext, doc)
		if err != nil {
			return pencilRefusal(err)
		}
		if job.Action == "check" {
			if updated != nil {
				return toolRefusal(errMachineReply)
			}
			return s.finishUICheck(ctx, c, role, req, job, base, raw)
		}
		var drawing uiDrawing
		if json.Unmarshal(raw, &drawing) != nil || drawing.Node == "" || job.Node != "" && job.Node != drawing.Node || drawing.Snapshot == "" || len(drawing.Instances) > 384 || len(updated) == 0 && !drawing.Preserved {
			return toolRefusal(errMachineReply)
		}
		var reply *pb.CallToolResponse
		err = s.options.Store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			fresh, e := toolCaller(ctx, tx, c.machine, c.agent)
			if e != nil || fresh != c {
				return errUIScope
			}
			now, e := uiPlan(ctx, tx, c, role, req)
			if e != nil || !reflect.DeepEqual(now, job) {
				return errUIScope
			}
			reply, e = saveUIDrawing(ctx, tx, c.repositoryID, &work, drawing)
			if e != nil {
				return e
			}
			if proto.Size(reply) > 60<<10 {
				return errInvalid
			}
			hash, e := link.ToolRequestHash(req)
			if e != nil {
				return e
			}
			if e = link.SaveToolReceipt(ctx, tx, req, hash, reply); e != nil {
				return e
			}
			if drawing.Preserved {
				return nil
			}
			if e = publishDesignSave(tx, target{repositoryID: c.repositoryID}); e != nil {
				return e
			}
			if _, status := s.writeDesignBytes(ctx, c.place, req.CallId, job.Path, base, updated); status != http.StatusNoContent {
				return errPencilChanged
			}
			return nil
		})
		if err != nil {
			return uiRefusal(err)
		}
		return reply, nil
	})
}

func uiRefusal(err error) (*pb.CallToolResponse, error) {
	switch err {
	case errUIMaster, errUIScope, errPencilChanged, errInvalid, errDesignRole, errMachineReply, previews.ErrImportStarting:
		return pencilRefusal(err)
	}
	var db *store.Error
	if errors.As(err, &db) {
		return nil, err
	}
	return pencilRefusal(errUIScope)
}

func uiPNG(data []byte) bool {
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	return err == nil && cfg.Width <= 4096 && cfg.Height <= 4096 && cfg.Width*cfg.Height <= 4096*2048
}

func saveUIDrawing(ctx context.Context, tx *store.Tx, repo string, j *uiJob, d uiDrawing) (*pb.CallToolResponse, error) {
	if f := j.Flow; f != nil {
		if d.Preserved {
			return nil, errPencilChanged
		}
		_, err := tx.Exec(ctx, `INSERT INTO ui_flows(repository_id,screen_key,instance_id,destination_key) VALUES ($1,$2,$3,$4)
 ON CONFLICT(repository_id,screen_key,instance_id) DO UPDATE SET destination_key=excluded.destination_key`, repo, j.Key, f.InstanceId, f.DestinationKey)
		if err != nil {
			return nil, err
		}
		_, err = tx.Exec(ctx, `UPDATE ui_items SET snapshot=$3,interaction_ok=false,checked=false WHERE repository_id=$1 AND item_key=$2`, repo, j.Key, d.Snapshot)
		return &pb.CallToolResponse{Result: &pb.CallToolResponse_AddUiFlow{AddUiFlow: &pb.AddUiFlowResult{InstanceId: f.InstanceId, DestinationNodeId: j.Links[f.InstanceId]}}}, err
	}
	result := &pb.CaptureUiPageResult{NodeId: d.Node, DesignPath: j.Path, PreservedEdit: d.Preserved, Instances: d.Instances}
	if d.Preserved {
		d.Snapshot = j.Snapshot
	}
	data, err := json.Marshal(j.Capture)
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `UPDATE ui_items SET node_id=$3,design_path=$4,snapshot=$5,capture=$6,checked=false,placement_ok=false,interaction_ok=false,visual_ok=false WHERE repository_id=$1 AND item_key=$2`, repo, j.Key, d.Node, j.Path, d.Snapshot, data)
	if err != nil {
		return nil, err
	}
	if j.Kind == "component" {
		// Only dependent screens lose their checks.
		rows, e := tx.Query(ctx, `SELECT item_key,capture FROM ui_items WHERE repository_id=$1 AND route<>'' AND checked`, repo)
		if e != nil {
			return nil, e
		}
		var stale []string
		for rows.Next() {
			var key string
			var capture []byte
			if e = rows.Scan(&key, &capture); e != nil {
				rows.Close()
				return nil, e
			}
			var record uiCapture
			if json.Unmarshal(capture, &record) == nil {
				for _, inst := range record.Script.GetInstances() {
					if inst.Key == j.Key {
						stale = append(stale, key)
						break
					}
				}
			}
		}
		rows.Close()
		if e = rows.Err(); e != nil {
			return nil, e
		}
		for _, key := range stale {
			if _, e = tx.Exec(ctx, "UPDATE ui_items SET checked=false WHERE repository_id=$1 AND item_key=$2", repo, key); e != nil {
				return nil, e
			}
		}
	}
	return &pb.CallToolResponse{Result: &pb.CallToolResponse_CaptureUiPage{CaptureUiPage: result}}, nil
}
