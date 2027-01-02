package mockups

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/previews"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

// The machine remembers a write by call ID. Give each rebuilt upload a
// fresh ID while the tool receipt and staged intent keep their originals.
const uiWriteAttempts = 3

var errUIWriteChanged = store.NewDomainError("The drawing changed during the import.")

const uiBytes = 16 << 20

var errUIMaster = store.NewDomainError("The component master and a fresh instance must pass before the screen check.")
var errUIPath = store.NewDomainError("Ask the Import lead to register an unchanged copy of the shared drawing at a deliverable path such as " + importpaths.DefaultDrawing + " with record_design before capturing another state.")
var errUISave = store.NewDomainError("Studio cannot save the shared drawing at the current permission level. Pause the edit until the owner allows edits without a prompt.")
var errUIStopping = store.NewDomainError("This agent is stopping. No further tool call is accepted.")
var errUIUnconfirmed = store.NewDomainError("The machine did not confirm that it saved the drawing. Try again.")
var errUIScope = store.NewDomainError("The interface item, assignment or drawing is unavailable. The item must belong to the selected import and its components must be drawn first.")

const uiUnapproved = "The owner must approve the work before this import can register or change assets."

var errUIUnapproved = store.NewDomainError(uiUnapproved)
var errUIComponent = store.NewDomainError("The team lead captures the components. Capture the pages that your task names.")
var errUIOtherTask = store.NewDomainError("Another open task captured this item. Capture the pages that your own task names, and tell your team lead when two tasks name the same page.")

var errUIReleased = store.NewDomainError("The source of this item changed since its evidence was recorded. Declare it again with record_ui_inventory, then capture it.")

var errUIPreview = store.NewDomainError("This preview does not run the code of the import's source commit. Update its worktree to that commit, then start the preview again with start_import_preview.")

type uiCapture struct {
	Catalog                        json.RawMessage `json:"catalog,omitempty"`
	Defines                        []string        `json:"defines,omitempty"`
	Watches                        []string        `json:"watches,omitempty"`
	Observations                   json.RawMessage `json:"observations,omitempty"`
	Questions                      json.RawMessage `json:"questions,omitempty"`
	Blocked                        bool            `json:"blocked,omitempty"`
	Explanation                    string          `json:"explanation,omitempty"`
	comparator                     string
	Preserved, Recreated, Fallback bool
	Preview                        string               `json:"preview"`
	State                          json.RawMessage      `json:"state"`
	Instances                      []*pb.UiInstanceNode `json:"placements,omitempty"`
	Layers                         map[string]string    `json:"layers,omitempty"`
	Repeated                       map[string][]string  `json:"repeated,omitempty"`
	Spec                           json.RawMessage      `json:"spec"`
	Browser                        []byte               `json:"browser"`
	Fonts                          json.RawMessage      `json:"fonts"`
	Script                         *pb.UiPageScript     `json:"script"`
	Landed                         string               `json:"landed"`
	BlockedFrames                  []int                `json:"blockedFrames,omitempty"`
	// Task is the task of the builder that captured the item last. A capture of a lead leaves it.
	Task string `json:"task,omitempty"`
}
type uiJob struct {
	definitions                             map[string][]string
	applyIntent                             string
	project                                 string
	inventory                               []byte
	permitted                               map[string]string
	Redraw                                  *uiRedraw `json:",omitempty"`
	repo                                    string
	LayerCounts                             map[string]int `json:",omitempty"`
	Action, Key, Node, Snapshot, Kind, Path string
	Label                                   *pb.ImportLabel `json:",omitempty"`
	PendingSnapshot                         string
	fallback                                bool
	Masters                                 map[string]string
	Links                                   map[string]string
	Retired, Deferred                       map[string]string
	Targets                                 map[string]string
	previous                                []uiLinkCheck
	captureHash                             [32]byte
	Flow                                    *pb.AddUiFlowRequest
	Capture                                 uiCapture
	destinations                            map[string]uiDestination
	prepared                                []string
	pending                                 []byte
	blocked                                 *web.ImportPreviewFailure
	owner                                   place
	machine                                 string
	launch                                  previews.Launch
}
type uiDrawing struct {
	Composition     *placementCounts
	Reused, Redrawn bool
	Error           string
	Unchanged       []string
	// The accepted snapshots of each other drawing that this one changed,
	// and its new snapshot at the end.
	Moved                map[string][]string
	Node, Snapshot       string
	MissingDestinations  []string
	Layers               map[string][]string
	Instances            []*pb.UiInstanceNode
	Preserved, Recreated bool
}

func (d uiDrawing) validIdentity(j *uiJob) bool {
	if d.Reused || d.Redrawn {
		return j.Redraw != nil && !d.Preserved && !d.Recreated && d.Node == j.Node && d.Reused != d.Redrawn && d.Reused == (j.Redraw.Layer == "") && (!d.Reused || d.Snapshot == j.Snapshot)
	}
	if d.Recreated {
		return j.Action == "capture" && j.Node != ""
	}
	return j.Node == "" || j.Node == d.Node
}

func selectedUI(extras *web.ImportExtras, cell, source string) bool {
	if source != "" {
		return cell != "" && uiOwner(extras, source) == cell
	}
	for _, c := range extras.GetCells() {
		if c.Part == web.ImportPart_IMPORT_PART_INTERFACE && c.Timing == web.ImportExtraChoice_TIMING_NOW && c.Component == cell {
			return true
		}
	}
	return false
}

type uiInventoryItem struct {
	*pb.UiItem
	cell, screenIDs, agreedStates string
}

func uiItem(ctx context.Context, tx *store.Tx, repo, project, key string, extras *web.ImportExtras) (*uiInventoryItem, string, string, bool, error) {
	item := &uiInventoryItem{UiItem: &pb.UiItem{Key: key}}
	var path, snap string
	var checked, released bool
	err := tx.QueryRow(ctx, `SELECT cell,screen_ids,agreed_states,source_path,component_name,route,state,node_id,design_path,snapshot,
 checked AND placement_ok AND interaction_ok AND visual_ok,source_commit='' FROM ui_items WHERE repository_id=$1 AND item_key=$2 AND inventory_project=$3`, repo, key, project).Scan(&item.cell, &item.screenIDs, &item.agreedStates, &item.SourcePath, &item.Name, &item.Route, &item.State, &item.NodeId, &path, &snap, &checked, &released)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !selectedUI(extras, item.cell, item.SourcePath) {
		err = errUIScope
	} else if err == nil && released {
		err = errUIReleased
	}
	return item, path, snap, checked, err
}

type uiPreviewFailure struct{ failure *web.ImportPreviewFailure }

func (e *uiPreviewFailure) Error() string { return e.failure.Sentence }

// Resolve the same drawing for registration and capture, even before the
// first state is drawn. Separate team registrations cannot redirect captures.
func sharedUIPath(ctx context.Context, q querier, c caller) (string, bool, error) {
	var file string
	err := q.QueryRow(ctx, "SELECT design_path FROM ui_items WHERE repository_id=$1 AND design_path<>'' LIMIT 1", c.repositoryID).Scan(&file)
	if !errors.Is(err, pgx.ErrNoRows) {
		return file, false, err
	}
	var data []byte
	err = q.QueryRow(ctx, `SELECT d.record FROM design_file_revisions d
 WHERE d.repository_id=$1 AND NOT EXISTS(SELECT 1 FROM agents a
 WHERE a.id=d.agent_id AND a.role='team_lead')
 ORDER BY d.revision DESC LIMIT 1`, c.repositoryID).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return importpaths.DefaultDrawing, false, nil
	}
	if err != nil {
		return "", false, err
	}
	var record pb.RecordDesignRequest
	if err = proto.Unmarshal(data, &record); err != nil {
		return "", false, err
	}
	if !strings.HasSuffix(record.File, ".fig") || !importpaths.Deliverable(record.File) {
		return importpaths.DefaultDrawing, true, nil
	}
	return record.File, false, nil
}

type flowProblem string

func (e flowProblem) Error() string { return string(e) }

func layerProblem(i int, name string, clicks map[string][]string) error {
	if n := len(clicks[name]); n > 0 {
		return flowProblem(fmt.Sprintf("For link %d, layer_name %.80q occurs %d times. Give layer_number from 1 to %d in drawing order.", i, name, n, n))
	}
	var names []string
	for candidate := range clicks {
		if strings.TrimSpace(candidate) != "" {
			names = append(names, candidate)
		}
	}
	lower := strings.ToLower(name)
	score := func(candidate string) int {
		c := strings.ToLower(candidate)
		if c == lower {
			return 1000
		}
		if strings.Contains(c, lower) || strings.Contains(lower, c) {
			return 500
		}
		i := 0
		for i < len(c) && i < len(lower) && c[i] == lower[i] {
			i++
		}
		return min(i, 499)
	}
	slices.SortFunc(names, func(a, b string) int {
		if d := score(b) - score(a); d != 0 {
			return d
		}
		return strings.Compare(a, b)
	})
	msg := fmt.Sprintf("For link %d, no layer has layer_name %.80q.", i, name)
	var choices []string
	size := len(msg) + 26
	for _, candidate := range names[:min(10, len(names))] {
		part := fmt.Sprintf("%q", candidate)
		if size+len(part) > 1024 {
			continue
		}
		choices = append(choices, part)
		size += len(part) + 2
	}
	if len(choices) > 0 {
		msg += " Possible names include " + strings.Join(choices, ", ") + "."
	}
	return flowProblem(msg)
}

func (j *uiJob) planFlows(ctx context.Context, tx *store.Tx, c caller, extras *web.ImportExtras) error {
	flow := j.Flow
	if j.Kind != "screen" || len(flow.Links) < 1 || len(flow.Links) > 384 {
		return flowProblem("Give a captured screen_key and between 1 and 384 links from that screen.")
	}
	type source struct {
		name, instance string
		number         uint32
	}
	seen := make(map[source]bool)
	// Older captures have a drawing tree but no layer index. The editor
	// resolves each name on the saved frame and verifies the same count.
	clicks := pageClicks(j.Capture.Spec)
	j.Targets = make(map[string]string)
	j.LayerCounts = make(map[string]int)
	for i, edit := range flow.Links {
		instance := edit.GetInstanceId()
		layer := edit.GetLayerName()
		if (instance == "") == (layer == "") || instance != "" && (strings.TrimSpace(instance) == "" || edit.LayerNumber != 0) {
			return flowProblem(fmt.Sprintf("For link %d, give either a layer_name on this page or a placed component's instance_id.", i+1))
		}
		key := source{edit.LayerName, edit.InstanceId, edit.LayerNumber}
		if edit.LayerName != "" {
			n := len(clicks[edit.LayerName])
			j.LayerCounts[edit.LayerName] = n
			if n == 1 && key.number == 0 {
				key.number = 1
			}
			if key.number == 0 || int(key.number) > n {
				return layerProblem(i+1, edit.LayerName, clicks)
			}
		}
		if seen[key] || edit.Remove != (edit.DestinationKey == "") {
			return flowProblem(fmt.Sprintf("For link %d, name each source once and give either destination_key or remove=true.", i+1))
		}
		seen[key] = true
		if edit.Remove || j.Targets[edit.DestinationKey] != "" {
			continue
		}
		dest, file, _, _, err := uiItem(ctx, tx, c.repositoryID, c.projectID, edit.DestinationKey, extras)
		if err == errUIScope || err == nil && (dest.Route == "" || dest.NodeId == "" || file != j.Path) {
			return flowProblem(fmt.Sprintf("For link %d, give the destination_key of a captured screen in this drawing.", i+1))
		}
		if err != nil {
			return err
		}
		j.Targets[edit.DestinationKey] = dest.NodeId
	}
	return nil
}

func uiPlan(ctx context.Context, tx *store.Tx, c caller, role string, req *pb.CallToolRequest) (*uiJob, error) {
	extras, err := uiScope(ctx, tx, c, role)
	if err != nil {
		return nil, err
	}
	if extras == nil || c.kind != "import" {
		return nil, errUIScope
	}
	// A list goes on after its idle lead gave the process back, and then the lead has no run.
	var current bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM agents WHERE id=$1 AND start_id=$2 AND role=$3 AND (run_id=$4 OR idle_release='released'))", c.agent, req.StartId, role, req.RunId).Scan(&current); err != nil {
		return nil, err
	}
	if !current {
		return nil, errUIScope
	}
	capReq, check, flow := req.GetCaptureUiPage(), req.GetCheckUiItem(), req.GetAddUiFlow()
	// Checks and links stay with the lead of the team.
	if role == "builder" && capReq == nil {
		return nil, errUIScope
	}
	team, err := uiTeam(ctx, tx, c, role)
	if err != nil {
		return nil, err
	}
	job := &uiJob{project: c.projectID, repo: c.repositoryID, Action: "check", Key: check.GetKey(), Flow: flow, Masters: map[string]string{}, Links: map[string]string{}, machine: c.machine}
	// A team supplies its preview and script. All drawing I/O goes to the
	// project's lead, including rechecks after the team's sprint closes.
	if err := tx.QueryRow(ctx, `SELECT a.machine_id, a.worktree_path, a.id
 FROM projects p JOIN agents a ON a.id=p.lead_agent_id AND a.project_id=p.id
 WHERE p.id=$1 AND a.worktree_path<>''`, c.projectID).Scan(&job.owner.machine, &job.owner.checkout, &job.owner.agent); err != nil {
		return nil, err
	}
	if capReq != nil || flow != nil {
		// EffectiveLevel includes the Import lead ceiling for team leads.
		level, err := agents.EffectiveLevel(ctx, tx, c.agent)
		if err != nil {
			return nil, err
		}
		if !agents.CanSaveDrawing(level) {
			return nil, errUISave
		}
		if failure, err := previews.AssignmentFailure(ctx, tx, c.projectID, team); err != nil {
			return nil, err
		} else if failure != nil {
			return nil, &uiPreviewFailure{failure}
		}
		if capReq != nil {
			job.Action, job.Key = "capture", capReq.Key
		} else {
			job.Action, job.Key = "flow", flow.ScreenKey
		}
	}
	item, path, snap, _, err := uiItem(ctx, tx, c.repositoryID, c.projectID, job.Key, extras)
	if err != nil {
		return nil, err
	}
	if role != "lead" {
		var own bool
		if err := tx.QueryRow(ctx, "SELECT inventory_team=$3 FROM ui_items WHERE repository_id=$1 AND item_key=$2", c.repositoryID, job.Key, team).Scan(&own); err != nil {
			return nil, err
		}
		if !own {
			return nil, errUIScope
		}
	}
	job.Node, job.Snapshot, job.Path = item.NodeId, snap, path
	if err := job.drawingFacts(ctx, tx, c.target, item); err != nil {
		return nil, err
	}
	if job.Path == "" {
		if capReq == nil {
			return nil, errUIScope
		}
		job.Path, job.fallback, err = sharedUIPath(ctx, tx, c)
		if err != nil {
			return nil, err
		}
	}
	if !importpaths.Deliverable(job.Path) {
		return nil, errUIPath
	}
	if !validPath(job.Path) || !strings.HasSuffix(job.Path, ".fig") {
		return nil, errUIScope
	}
	if capReq != nil {
		if capReq.Script == nil || capReq.Script.Observe {
			return nil, errInvalid
		}
		job.Capture.Preview = capReq.PreviewId
		job.Capture.Script = capReq.Script
		if job.Capture.Task, err = captureTask(ctx, tx, c, role, item.UiItem); err != nil {
			return nil, err
		}
		job.Capture.Landed = item.Route
		if item.Route == "" {
			job.Capture.Landed = capReq.Script.Route
		}
	} else {
		var data, checks []byte
		if err = tx.QueryRow(ctx, "SELECT capture,link_checks FROM ui_items WHERE repository_id=$1 AND item_key=$2", c.repositoryID, job.Key).Scan(&data, &checks); err != nil {
			return nil, err
		}
		if check != nil {
			job.captureHash = sha256.Sum256(data)
			if len(checks) > 0 && json.Unmarshal(checks, &job.previous) != nil {
				return nil, errUIScope
			}
		}
		if item.NodeId == "" || json.Unmarshal(data, &job.Capture) != nil || job.Capture.Script == nil || job.Capture.Script.Observe {
			return nil, errUIScope
		}
	}
	if capReq != nil || check != nil && check.Offset == 0 {
		if check.GetPreviewId() != "" {
			job.Capture.Preview = check.PreviewId
		}
		job.launch, err = previews.DrawingLaunch(ctx, tx, job.Capture.Preview, c.agent)
		if errors.Is(err, pgx.ErrNoRows) {
			if failure, err := previews.StoppedDrawingLaunch(ctx, tx, job.Capture.Preview, c.agent); err != nil {
				return nil, err
			} else if failure != nil {
				return nil, &uiPreviewFailure{failure}
			}
			return nil, errUIScope
		}
		if err != nil {
			return nil, err
		}
		// The pages must come from the code whose components and routes were declared.
		var shown bool
		if err = tx.QueryRow(ctx, `SELECT $3<>'' AND (i.source_commit=$3 OR `+importscope.SourceCommit+`=$3) FROM ui_items i JOIN projects p ON p.id=i.inventory_project
 WHERE i.repository_id=$1 AND i.item_key=$2`, c.repositoryID, job.Key, job.launch.SourceCommit).Scan(&shown); err != nil {
			return nil, err
		}
		if !shown {
			return nil, errUIPreview
		}
		if err = tx.QueryRow(ctx, `SELECT v.machine_id FROM previews v JOIN import_preview_launches b ON b.preview_id=v.id
 WHERE v.id=$1 AND v.project_id=$2 AND (b.agent_id=$3 OR $4='lead' OR b.agent_id=$5)`, job.Capture.Preview, c.projectID, team, role, job.owner.agent).Scan(&job.machine); err != nil {
			return nil, err
		}
	}
	for _, inst := range job.Capture.Script.Instances {
		if inst.GetKey() == "" {
			return nil, errUIScope
		}
		if _, ok := job.Masters[inst.Key]; ok {
			continue
		}
		master, file, _, passed, e := uiItem(ctx, tx, c.repositoryID, c.projectID, inst.Key, extras)
		if check != nil && e == errUIScope {
			return nil, errUIMaster
		}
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
		if err := job.planFlows(ctx, tx, c, extras); err != nil {
			return nil, err
		}
	} else if item.Route != "" {
		rows, err := tx.Query(ctx, `SELECT f.instance_id,d.node_id,d.route,d.capture,d.inventory_project,d.cell,d.retired_project FROM ui_flows f JOIN ui_items d ON d.repository_id=f.repository_id AND d.item_key=f.destination_key WHERE f.repository_id=$1 AND f.screen_key=$2`, c.repositoryID, job.Key)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var id, node, route, project, cell, retired string
			var data []byte
			if err := rows.Scan(&id, &node, &route, &data, &project, &cell, &retired); err != nil {
				return nil, err
			}
			if project != c.projectID || !selectedUI(extras, cell, "") {
				// A destination from an earlier import may still be declared.
				// Only an explicit retirement here permits deleting its link.
				ignored := &job.Deferred
				if retired == c.projectID {
					ignored = &job.Retired
				}
				if *ignored == nil {
					*ignored = map[string]string{}
				}
				(*ignored)[id] = node
				continue
			}
			job.Links[id] = node
			if check != nil {
				var dest uiCapture
				if json.Unmarshal(data, &dest) != nil {
					return nil, errUIScope
				}
				if job.destinations == nil {
					job.destinations = map[string]uiDestination{}
				}
				job.destinations[id] = uiDestination{route, dest.State, sha256.Sum256(data)}
			}
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		if len(job.destinations) > 0 && strings.Contains(item.Route, "?") {
			inventory, err := tx.Query(ctx, `SELECT DISTINCT route FROM ui_items WHERE repository_id=$1 AND inventory_project=$2 AND route<>''`, c.repositoryID, c.projectID)
			if err != nil {
				return nil, err
			}
			routes, err := pgx.CollectRows(inventory, pgx.RowTo[string])
			if err != nil {
				return nil, err
			}
			job.prepared = preparedParameters(routes)
		}
	}
	if capReq != nil || check != nil && check.Offset == 0 {
		if err := job.captureInventory(ctx, tx, c.projectID, extras); err != nil {
			return nil, err
		}
	}
	return job, nil
}

// captureTask returns the task that the capture of an item belongs to. A builder captures the pages of its own
// task, so an item of another task stays until that task is over. The next holder of a released task has the
// same task, and a lead can capture every item.
func captureTask(ctx context.Context, tx *store.Tx, c caller, role string, item *pb.UiItem) (string, error) {
	var data, pending []byte
	if err := tx.QueryRow(ctx, "SELECT capture,pending_save FROM ui_items WHERE repository_id=$1 AND item_key=$2", c.repositoryID, item.Key).Scan(&data, &pending); err != nil {
		return "", err
	}
	var last uiCapture
	var unfinished uiSaveIntent
	if len(data) > 0 && json.Unmarshal(data, &last) != nil || len(pending) > 0 && json.Unmarshal(pending, &unfinished) != nil {
		return "", errUIScope
	}
	if role != "builder" {
		return last.Task, nil
	}
	if item.Route == "" {
		return "", errUIComponent
	}
	var task string
	if err := tx.QueryRow(ctx, "SELECT id FROM tasks WHERE holder_agent_id=$1 AND state='claimed'", c.agent).Scan(&task); err != nil {
		return "", err
	}
	var taken bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM tasks WHERE project_id=$4 AND id IN ($1,$2) AND id<>$3 AND state NOT IN ('done','dropped'))", last.Task, unfinished.Capture.Task, task, c.projectID).Scan(&taken); err != nil {
		return "", err
	}
	if taken {
		return "", errUIOtherTask
	}
	return task, nil
}

func (s *Service) uiExchange(ctx context.Context, machine string, req *pb.HttpExchange, body []byte, out any) error {
	if len(body) > 8<<20 || s.options.Machines == nil {
		return errMachineReply
	}
	result, err := s.options.Machines.Call(ctx, machine, machinecalls.Request{Call: &pb.MachineCall{Kind: &pb.MachineCall_HttpExchange{HttpExchange: req}}, Upload: body, Download: uiBytes})
	if connect.CodeOf(err) == connect.CodeUnavailable {
		return errUIOffline
	}
	for _, failure := range []*pb.CallError{result.Reply.GetError(), result.EndError} {
		if detail := failure.GetDetail(); detail != "" && len(detail) <= 1024 {
			return errors.New(detail)
		}
	}
	var version string
	for _, header := range result.Reply.GetHttpExchange().GetHeaders() {
		if header.Name == "X-Studio-Comparator" && len(header.Value) == 64 {
			version = header.Value
		}
	}
	switch v := out.(type) {
	case *uiCapture:
		v.comparator = version
	case *uiComparison:
		v.Version = version
		out = &v.Regions
	}
	if err != nil || result.EndError != nil || result.Reply.GetHttpExchange().GetStatus() != 200 || len(result.Data) > uiBytes || json.Unmarshal(result.Data, out) != nil {
		return errors.New("The runner could not capture or compare this page. The managed sample preview, selectors, Node and Chromium must be available.")
	}
	return nil
}

// StatFile hashes the entire working file on the runner. Recheck that
// digest for each result without transferring the drawing again.
func (s *Service) uiFileDigest(ctx context.Context, j *uiJob) ([]byte, error) {
	result, err := s.call(ctx, j.owner, machinecalls.Request{Call: &pb.MachineCall{Kind: &pb.MachineCall_StatFile{StatFile: &pb.StatFile{Path: j.Path}}}})
	if connect.CodeOf(err) == connect.CodeUnavailable {
		return nil, errUIOffline
	}
	if err != nil || result.EndError != nil {
		return nil, errDesignUnread
	}
	if result.Reply.GetError().GetKind() == pb.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND {
		if j.Action == "capture" && len(j.Masters) == 0 {
			return nil, nil
		}
		return nil, errNoDesign
	}
	info := result.Reply.GetStatFile()
	if len(info.GetSha256()) != sha256.Size || info.Size > maxFrameFile {
		return nil, errDesignUnread
	}
	return info.Sha256, nil
}

func (s *Service) uiDocument(ctx context.Context, j *uiJob, calls ...*uiFlowCall) ([]byte, error) {
	digest, err := s.uiFileDigest(ctx, j)
	if err != nil || digest == nil {
		return nil, err
	}
	if err = s.recoverFlows(ctx, j, digest, calls); err != nil {
		return nil, err
	}
	if err = s.carryDesignEdits(ctx, j, digest); err != nil {
		return nil, err
	}
	return digest, nil
}

// The design tool, the owner's editor and Git change the file without the proof that an import save
// gives. Compare the drawing with what each check saw before any caller relies on the new digest, so
// that only the edited pages and the pages that depend on them lose their checks.
func (s *Service) carryDesignEdits(ctx context.Context, j *uiJob, digest []byte) error {
	var head []byte
	proofs := map[string]string{}
	err := s.options.Store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		e := tx.QueryRow(ctx, "SELECT digest FROM ui_drawing_heads WHERE repository_id=$1 AND design_path=$2", j.repo, j.Path).Scan(&head)
		if errors.Is(e, pgx.ErrNoRows) || e == nil && bytes.Equal(head, digest) {
			head = nil
			return nil
		}
		if e != nil {
			return e
		}
		rows, e := tx.Query(ctx, `SELECT i.node_id,i.checked_proof FROM ui_items i JOIN ui_item_proofs p ON p.repository_id=i.repository_id AND p.item_key=i.item_key
 WHERE i.repository_id=$1 AND i.design_path=$2 AND i.checked_proof<>'' AND (p.current_digest=$3 OR p.baseline_digest=$3)`, j.repo, j.Path, head)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var node, proof string
			if e = rows.Scan(&node, &proof); e != nil {
				return e
			}
			proofs[node] = proof
		}
		return rows.Err()
	})
	if err != nil || head == nil {
		return err
	}
	var result struct{ Unchanged []string }
	if len(proofs) > 0 {
		args, err := json.Marshal(map[string]any{"Action": "prove", "Proofs": proofs})
		if err != nil || len(args) > uiBytes {
			return errInvalid
		}
		raw, updated, err := s.renderDrawing(ctx, j, digest, args, false)
		if errors.Is(err, errPencilUnavailable) && ctx.Err() == nil {
			// Try one fresh worker before discarding evidence for this digest.
			raw, updated, err = s.renderDrawing(ctx, j, digest, args, false)
		}
		switch {
		case ctx.Err() != nil || errors.Is(err, errUIWriteChanged) || errors.Is(err, errUIOffline) || errors.Is(err, errEditorWait) || errors.Is(err, errDrawingSetup) || errors.Is(err, errUIUnapproved):
			return err
		case err != nil:
			// A drawing that cannot be compared gives no evidence. Its checks must not block the work.
			result.Unchanged = nil
		case updated != nil || json.Unmarshal(raw, &result) != nil:
			return errMachineReply
		}
	}
	moved := false
	err = s.options.Store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		// The lock covers one checkout. A save in another one can move the head during the comparison.
		tag, e := tx.Exec(ctx, "UPDATE ui_drawing_heads SET digest=digest WHERE repository_id=$1 AND design_path=$2 AND digest=$3", j.repo, j.Path, head)
		if moved = e == nil && tag.RowsAffected() == 0; e != nil || moved {
			return e
		}
		return carryUIChecks(ctx, tx, j.repo, &uiJob{Path: j.Path}, head, digest, result.Unchanged)
	})
	if err == nil && moved {
		return s.carryDesignEdits(ctx, j, digest)
	}
	return err
}

type uiFile struct {
	machine, checkout, path string
	upload                  bool
}
type uiQueue struct {
	waiting []chan struct{}
	flows   []*uiFlowCall
	users   int
}

// Wait outside the link transaction. The changes, flow edits and checks of one
// drawing share a queue. Owner saves still use the final digest comparison.
func (s *Service) lockUI(ctx context.Context, job *uiJob) (func(), error) {
	call, _ := ctx.Value(drawingContext{}).(*drawingCall)
	if call != nil {
		s.uiMu.Lock()
		call.running = false
		s.uiMu.Unlock()
	}
	unlock, err := s.lockFile(ctx, uiFile{machine: job.owner.machine, checkout: job.owner.checkout, path: job.Path})
	if call != nil && err == nil {
		s.uiMu.Lock()
		call.running = true
		s.uiMu.Unlock()
	}
	return unlock, err
}

// The frame and agents serialize only the final upload. The owner can
// still save while an agent renders a drawing from an earlier digest.
func (s *Service) lockUpload(ctx context.Context, p place, name string) (func(), error) {
	return s.lockFile(ctx, uiFile{machine: p.machine, checkout: p.checkout, path: name, upload: true})
}

// All changes of the queue, including the handoff, hold uiMu. Only one
// bounded round can run ahead of a waiter of the other kind.
func (s *Service) joinUI(key uiFile) *uiQueue {
	if s.uiQueues == nil {
		s.uiQueues = make(map[uiFile]*uiQueue)
	}
	q := s.uiQueues[key]
	if q == nil {
		q = &uiQueue{}
		s.uiQueues[key] = q
	}
	q.users++
	return q
}

func (s *Service) releaseUI(key uiFile, count int, wasFlow bool) {
	s.uiMu.Lock()
	defer s.uiMu.Unlock()
	q := s.uiQueues[key]
	q.users -= count
	switch {
	case q.users == 0:
		delete(s.uiQueues, key)
	case len(q.waiting) > 0 && (wasFlow || len(q.flows) == 0):
		close(q.waiting[0])
		q.waiting = q.waiting[1:]
	default:
		s.startFlows(key, q)
	}
}

func (s *Service) lockFile(ctx context.Context, key uiFile) (func(), error) {
	s.uiMu.Lock()
	q := s.joinUI(key)
	unlock := sync.OnceFunc(func() { s.releaseUI(key, 1, false) })
	if q.users == 1 {
		s.uiMu.Unlock()
		return unlock, nil
	}
	ready := make(chan struct{})
	q.waiting = append(q.waiting, ready)
	s.uiMu.Unlock()
	select {
	case <-ready:
		return unlock, nil
	case <-ctx.Done():
		s.uiMu.Lock()
		if i := slices.Index(q.waiting, ready); i >= 0 {
			q.waiting = slices.Delete(q.waiting, i, i+1)
			q.users--
			s.uiMu.Unlock()
		} else {
			// The handoff raced cancellation.
			s.uiMu.Unlock()
			unlock()
		}
		return nil, ctx.Err()
	}
}

// captureUI reads one state of the running application in the browser of its machine.
func (s *Service) captureUI(ctx context.Context, job *uiJob, c caller, role string, req *pb.CallToolRequest) (*uiCapture, error) {
	r := req.GetCaptureUiPage()
	capture := new(uiCapture)
	if err := s.uiExchange(ctx, job.machine, &pb.HttpExchange{PreviewId: r.PreviewId, Capture: r.Script, ComponentCapture: job.Kind == "component", ItemKey: job.Key}, job.inventory, capture); err != nil {
		return nil, err
	}
	if capture.Blocked {
		if len(capture.Questions) > 0 {
			if err := s.recordMappingQuestions(ctx, c, role, req, job, capture); err != nil {
				return nil, err
			}
		}
		return nil, job.useCapture(capture)
	}
	if capture.Landed != job.Capture.Landed || !sameNavigation(r.Script, capture.Script) || len(capture.Spec) == 0 || !uiPNG(capture.Browser) {
		return nil, errors.New("The capture did not reach the recorded route and state.")
	}
	capture.Preview, capture.Task = r.PreviewId, job.Capture.Task
	return capture, nil
}

type uiWork = func(context.Context) (*pb.CallToolResponse, error)
type deferUI func(context.Context, uiWork) (*pb.CallToolResponse, error)

// A list reschedules a wait without charging an attempt. A single call
// has no worker to reschedule it, so explain the wait to the agent.
func singleUIJob(ctx context.Context, work uiWork) (*pb.CallToolResponse, error) {
	return link.PreparePreview(ctx, func(ctx context.Context) (*pb.CallToolResponse, error) {
		reply, err := work(ctx)
		if errors.Is(err, errUIUnconfirmed) {
			return uiRefusal(err)
		}
		if errors.Is(err, errEditorWait) {
			return pencilRefusal(err)
		}
		return reply, err
	})
}

func (s *Service) prepareUI(ctx context.Context, tx *store.Tx, c caller, role string, req *pb.CallToolRequest, schedule deferUI) (*pb.CallToolResponse, error) {
	job, err := uiPlan(ctx, tx, c, role, req)
	if e := beginUICheck(ctx, tx, c, req, err); e != nil {
		return nil, e
	}
	if err != nil {
		return uiRefusal(err)
	}
	if check := req.GetCheckUiItem(); check.GetOffset() > 0 {
		return uiPage(ctx, tx, c.repositoryID, job.Key, check.Offset)
	}
	// An unfinished save can already hold the capture of this call.
	var unfinished bool
	if err := tx.QueryRow(ctx, "SELECT pending_save IS NOT NULL FROM ui_items WHERE repository_id=$1 AND item_key=$2", c.repositoryID, job.Key).Scan(&unfinished); err != nil {
		return nil, err
	}
	return schedule(ctx, func(ctx context.Context) (*pb.CallToolResponse, error) {
		ctx, cancel := s.watchUIStop(ctx, c.machine, c.agent, req.StartId)
		defer cancel()
		// No capture, render or comparison holds the link's machine lock.
		var captured *uiCapture
		if job.Action == "capture" && !unfinished {
			// The browser does not touch the drawing, so the captures of several agents run at the same time. Only
			// the changes of the drawing wait for each other.
			if captured, err = s.captureUI(ctx, job, c, role, req); err != nil {
				return uiWorkRefusal(err)
			}
		}
		unlock, err := s.lockUI(ctx, job)
		if err != nil {
			return nil, err
		}
		defer unlock()
		attempts := 0
	retry:
		attempts++
		base, err := s.uiDocument(ctx, job)
		if errors.Is(err, errUIWriteChanged) && attempts < uiWriteAttempts {
			goto retry
		}
		if job.Action == "check" && drawingKnown(err) {
			if e := s.invalidateUI(ctx, c, role, req, job, base); e != nil {
				return uiRefusal(e)
			}
		}
		if err != nil {
			return uiWorkRefusal(err)
		}
		work := *job
		var drawing uiDrawing
		var updated []byte
		var recovered bool
		if job.Action != "check" {
			drawing, recovered, err = s.recoverUIDrawing(ctx, c, req, &work, base)
			if err != nil {
				return uiRefusal(err)
			}
		}
		if !recovered {
			if job.Action == "capture" {
				if captured == nil {
					if captured, err = s.captureUI(ctx, job, c, role, req); err != nil {
						return uiWorkRefusal(err)
					}
				}
				if err = work.useCapture(captured); err != nil {
					return uiWorkRefusal(err)
				}
				if err = s.planRedraw(ctx, &work, base); err != nil {
					return nil, err
				}
			}
			input := work
			input.Capture.Browser = nil
			args, err := json.Marshal(input)
			if err != nil || len(args) > uiBytes {
				return toolRefusal(errInvalid)
			}
			var raw []byte
			raw, updated, err = s.renderDrawing(ctx, job, base, args, job.Action != "check")
			if errors.Is(err, errUIWriteChanged) && attempts < uiWriteAttempts {
				goto retry
			}
			if err != nil {
				if errors.Is(context.Cause(ctx), errUIStopping) {
					return pencilRefusal(errUIStopping)
				}
				return uiWorkRefusal(err)
			}
			if job.Action == "check" {
				if updated != nil {
					return toolRefusal(errMachineReply)
				}
				unlock()
				return s.finishUICheck(ctx, c, role, req, job, base, raw, checkOrigin{})
			}

			if json.Unmarshal(raw, &drawing) != nil || drawing.Node == "" || !drawing.validIdentity(&work) || drawing.Snapshot == "" || len(updated) == 0 && !drawing.Preserved && !drawing.Reused {
				return toolRefusal(errMachineReply)
			}

			if !drawing.Preserved && !drawing.Reused {
				if err = s.stageUIDrawing(ctx, c, role, req, job, &work, drawing, updated); err != nil {
					return job.saveRefusal(err)
				}
			}
		}
		var reply *pb.CallToolResponse
		err = s.options.Store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			// Serialize the final plan check and capture with recordDesign moving the drawing.
			if _, e := resolveTarget(ctx, tx, target{repositoryID: c.repositoryID}, true); e != nil {
				return e
			}
			fresh, e := toolCaller(ctx, tx, c.machine, c.agent)
			if e != nil || fresh != c {
				return errUIScope
			}
			if e := revalidateUISave(ctx, tx, c, role, req, job, &work); e != nil {
				return e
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
			if e = swapUIIntent(ctx, tx, c.repositoryID, job.Key, work.pending, nil); e != nil {
				return e
			}
			if drawing.Preserved || drawing.Reused {
				return nil
			}
			// A recovered write has no trusted pre-edit file in memory.
			// Keep the conservative invalidation in that case.
			digest := updated
			if recovered {
				digest = base
				drawing.Unchanged = nil
			}
			if e = carryUIChecks(ctx, tx, c.repositoryID, job, base, digest[:], drawing.Unchanged); e != nil {
				return e
			}
			if e = publishDesignSave(tx, target{repositoryID: c.repositoryID}); e != nil {
				return e
			}
			if recovered {
				return nil
			}
			switch s.applyDrawing(ctx, tx, job, req, base, updated) {
			case http.StatusNoContent:
				return nil
			case http.StatusPreconditionFailed:
				return errUIWriteChanged
			case http.StatusBadGateway:
				// The file may be saved. The kept intent lets the next attempt find out.
				return errUIUnconfirmed
			default:
				return errPencilChanged
			}
		})
		if errors.Is(err, errUIWriteChanged) && attempts < uiWriteAttempts {
			goto retry
		}
		if errors.Is(err, errUIUnconfirmed) {
			return nil, err
		}
		if err != nil {
			return job.saveRefusal(err)
		}
		return reply, nil
	})
}

// The store sanitizes arbitrary callback errors. Keep the typed refusal
// outside the rollback and let only the domain sentinel cross that boundary.
func revalidateUISave(ctx context.Context, tx *store.Tx, c caller, role string, req *pb.CallToolRequest, job, work *uiJob) error {
	now, err := authorizedUIPlan(ctx, tx, c, role, req, job)
	if err != nil {
		return err
	}
	if !sameUICapturePlan(now, job, work) {
		return errUIScope
	}
	return nil
}

func authorizedUIPlan(ctx context.Context, tx *store.Tx, c caller, role string, req *pb.CallToolRequest, job *uiJob) (*uiJob, error) {
	// The agent can work until its machine reports the end of a stop. The save waits for a machine, so this
	// check holds no lock of it. A stop that this check does not see came after the save began.
	if stopping, err := agents.Stopping(ctx, tx, c.machine, c.agent, req.GetStartId()); err != nil {
		return nil, err
	} else if stopping {
		return nil, errUIStopping
	}
	// The owner can end the import while the browser works.
	if job.Action != "check" {
		if allowed, err := projects.ImportWorkApproved(ctx, tx, c.projectID, false); err != nil {
			return nil, err
		} else if !allowed {
			return nil, errUIUnapproved
		}
	}
	now, err := uiPlan(ctx, tx, c, role, req)
	if failed, ok := err.(*uiPreviewFailure); ok {
		job.blocked = failed.failure
	}
	if err != nil {
		return nil, errUIScope
	}
	return now, nil
}

func (j *uiJob) saveRefusal(err error) (*pb.CallToolResponse, error) {
	if j.blocked != nil {
		return previewBlocked(j.blocked), nil
	}
	return uiRefusal(err)
}

// A lost connection must survive a fast reconnect between the machine
// call and the worker checking which machines are online.
func uiWorkRefusal(err error) (*pb.CallToolResponse, error) {
	if err == errUIOffline || err == errEditorWait {
		return nil, err
	}
	return pencilRefusal(err)
}

func uiRefusal(err error) (*pb.CallToolResponse, error) {
	if problem, ok := err.(flowProblem); ok {
		return pencilRefusal(problem)
	}
	if failed, ok := err.(*uiPreviewFailure); ok {
		return previewBlocked(failed.failure), nil
	}
	switch err {
	case errDrawingSetup, errUIWriteChanged, errUIUnapproved, errUIComponent, errUIOtherTask, errUIPath, errUIMaster, errUIScope, errUIReleased, errUIPreview, errPencilChanged, errUIUnconfirmed, errInvalid, errUISave, errUIStopping, errMachineReply, previews.ErrImportStarting:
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
	return err == nil && cfg.Width <= 4096 && cfg.Height <= 16384 && cfg.Width*cfg.Height <= 4096*2048
}

func (c *uiCapture) indexLayers(layers map[string][]string) {
	clicks := pageClicks(c.Spec)
	c.Layers = make(map[string]string)
	c.Repeated = make(map[string][]string)
	for name, ids := range layers {
		if len(ids) == 0 || len(ids) != len(clicks[name]) {
			continue
		}
		if len(ids) == 1 {
			c.Layers[name] = ids[0]
		} else {
			c.Repeated[name] = ids
		}
	}
}

func saveUIDrawing(ctx context.Context, tx *store.Tx, repo string, j *uiJob, d uiDrawing) (*pb.CallToolResponse, error) {
	if f := j.Flow; f != nil {
		if d.Preserved {
			return nil, errPencilChanged
		}
		result := &pb.AddUiFlowResult{}
		for _, edit := range f.Links {
			source := edit.InstanceId
			if edit.LayerName != "" {
				ids := d.Layers[edit.LayerName]
				pos := int(max(1, edit.LayerNumber)) - 1
				if pos >= len(ids) || ids[pos] == "" {
					return nil, errMachineReply
				}
				source = ids[pos]
			}
			var err error
			if edit.Remove {
				_, err = tx.Exec(ctx, "DELETE FROM ui_flows WHERE repository_id=$1 AND screen_key=$2 AND instance_id=$3", repo, j.Key, source)
			} else {
				_, err = tx.Exec(ctx, `INSERT INTO ui_flows(repository_id,screen_key,instance_id,destination_key) VALUES ($1,$2,$3,$4)
 ON CONFLICT(repository_id,screen_key,instance_id) DO UPDATE SET destination_key=excluded.destination_key`, repo, j.Key, source, edit.DestinationKey)
			}
			if err != nil {
				return nil, err
			}
			result.Links = append(result.Links, &pb.UiFlowNode{SourceNodeId: source, DestinationNodeId: j.Targets[edit.DestinationKey]})
		}
		j.Capture.indexLayers(d.Layers)
		data, err := json.Marshal(j.Capture)
		if err != nil {
			return nil, err
		}
		_, err = tx.Exec(ctx, `UPDATE ui_items SET snapshot=$3,interaction_ok=false,checked=false,valid_digest=NULL,capture=$4 WHERE repository_id=$1 AND item_key=$2`, repo, j.Key, d.Snapshot, data)
		return &pb.CallToolResponse{Result: &pb.CallToolResponse_AddUiFlow{AddUiFlow: result}}, err
	}
	result := &pb.CaptureUiPageResult{NodeId: d.Node, DesignPath: j.Path, UsedFallback: j.fallback, PreservedEdit: d.Preserved, Recreated: d.Recreated, Instances: d.Instances}
	if d.Preserved {
		d.Snapshot = j.Snapshot
		if d.Snapshot == "" {
			d.Snapshot = j.PendingSnapshot
		}
	}
	if !d.Preserved {
		remove := make([]string, 0, len(j.Retired)+len(d.MissingDestinations))
		for id := range j.Retired {
			remove = append(remove, id)
		}
		for _, id := range d.MissingDestinations {
			if _, ok := j.Deferred[id]; !ok {
				return nil, errMachineReply
			}
			remove = append(remove, id)
		}
		for _, id := range remove {
			if _, err := tx.Exec(ctx, "DELETE FROM ui_flows WHERE repository_id=$1 AND screen_key=$2 AND instance_id=$3", repo, j.Key, id); err != nil {
				return nil, err
			}
		}
	}
	if d.Recreated {
		// The deleted source's placements no longer exist in the drawing.
		if _, err := tx.Exec(ctx, "DELETE FROM ui_flows WHERE repository_id=$1 AND screen_key=$2", repo, j.Key); err != nil {
			return nil, err
		}
	}
	j.Capture.Preserved, j.Capture.Recreated, j.Capture.Fallback = d.Preserved, d.Recreated, j.fallback
	j.Capture.Instances = d.Instances
	j.Capture.indexLayers(d.Layers)
	data, err := json.Marshal(j.Capture)
	if err != nil {
		return nil, err
	}
	script, err := json.Marshal(j.Capture.Script)
	if err != nil {
		return nil, err
	}
	evidence, err := captureEvidence(j.Key, &j.Capture, d.Composition)
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `UPDATE ui_items SET node_id=$3,design_path=$4,snapshot=$5,capture=$6,catalog=$10,observations=$7,capture_script=$8,composition=$9,blocked_composition=NULL,checked=false,valid_digest=NULL,prior_digest=NULL,placement_ok=false,interaction_ok=false,visual_ok=false WHERE repository_id=$1 AND item_key=$2`, repo, j.Key, d.Node, j.Path, d.Snapshot, data, []byte(j.Capture.Observations), script, evidence, []byte(j.Capture.Catalog))
	if err != nil {
		return nil, err
	}
	if err = saveObservationKeys(ctx, tx, repo, j); err != nil {
		return nil, err
	}
	// A person's edit has another snapshot, and stays protected.
	for node, snaps := range d.Moved {
		if len(snaps) < 2 {
			return nil, errMachineReply
		}
		last := len(snaps) - 1
		if _, err := tx.Exec(ctx, "UPDATE ui_items SET snapshot=$5 WHERE repository_id=$1 AND design_path=$2 AND node_id=$3 AND snapshot=ANY($4::text[])", repo, j.Path, node, snaps[:last], snaps[last]); err != nil {
			return nil, err
		}
	}
	// The recorded destination can change even if the editor kept the
	// drawing byte for byte. This also applies to a single recapture.
	if j.Kind == "screen" {
		if _, err := tx.Exec(ctx, `UPDATE ui_items SET checked=false,valid_digest=NULL WHERE repository_id=$1 AND (checked OR valid_digest IS NOT NULL)
 AND item_key IN (SELECT screen_key FROM ui_flows WHERE repository_id=$1 AND destination_key=$2)`, repo, j.Key); err != nil {
			return nil, err
		}
	}
	if j.Kind == "component" && d.Preserved {
		if err := invalidateDependents(ctx, tx, repo, j.Key); err != nil {
			return nil, err
		}
	}
	return placementPage(result, 0)
}

// A machine can install the file and then disconnect before the database
// commits. Keep one intent per item until the receipt and the item commit.
// The checkout digest proves which side of the write a retry is observing.
type uiSaveIntent struct {
	Flows              []uiSavedFlow `json:",omitempty"`
	Request, Digest    []byte
	Checkout, Snapshot string
	Launch             previews.Launch
	Capture            uiCapture
	Drawing            uiDrawing
}

func (s *Service) recoverUIDrawing(ctx context.Context, c caller, req *pb.CallToolRequest, j *uiJob, base []byte) (uiDrawing, bool, error) {
	var data []byte
	err := s.options.Store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, "SELECT pending_save FROM ui_items WHERE repository_id=$1 AND item_key=$2", c.repositoryID, j.Key).Scan(&data)
	})
	if err != nil || len(data) == 0 {
		return uiDrawing{}, false, err
	}
	j.pending = data
	var intent uiSaveIntent
	if json.Unmarshal(data, &intent) != nil {
		return uiDrawing{}, false, errUIScope
	}
	hash, err := uiSaveHash(req)
	if err != nil {
		return uiDrawing{}, false, err
	}
	// A changed launch or script requires a fresh capture. Keep the staged
	// snapshot as an edit guard even if a different item changed the file.
	// The next stage replaces the obsolete intent by compare-and-swap.
	if intent.Checkout != j.owner.checkout || intent.Snapshot != j.Snapshot {
		return uiDrawing{}, false, nil
	}
	if !bytes.Equal(base, intent.Digest) || !bytes.Equal(intent.Request, hash) || intent.Launch != j.launch {
		j.PendingSnapshot = intent.Drawing.Snapshot
		return uiDrawing{}, false, nil
	}
	if j.Action == "capture" {
		if err := j.useCapture(&intent.Capture); err != nil {
			return uiDrawing{}, false, err
		}
	} else {
		j.Capture = intent.Capture
	}
	return intent.Drawing, true, nil
}

// A fresh call identifier can retry the same operation after a lost reply.
// The ordinary tool receipt still uses the full request including the call ID.
func uiSaveHash(req *pb.CallToolRequest) ([]byte, error) {
	retry := proto.Clone(req).(*pb.CallToolRequest)
	retry.CallId = ""
	return link.ToolRequestHash(retry)
}

func swapUIIntent(ctx context.Context, tx *store.Tx, repo, key string, previous, next []byte) error {
	tag, err := tx.Exec(ctx, `UPDATE ui_items SET pending_save=$3 WHERE repository_id=$1 AND item_key=$2 AND pending_save IS NOT DISTINCT FROM $4`, repo, key, next, previous)
	if err == nil && tag.RowsAffected() != 1 {
		return errPencilChanged
	}
	return err
}

func (s *Service) stageUIDrawing(ctx context.Context, c caller, role string, req *pb.CallToolRequest, job, work *uiJob, d uiDrawing, updated []byte) error {
	digest := updated
	data, err := uiIntent(req, job, work, d, digest[:])
	if err != nil {
		return err
	}
	err = s.options.Store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if e := revalidateUISave(ctx, tx, c, role, req, job, work); e != nil {
			return e
		}
		return swapUIIntent(ctx, tx, c.repositoryID, job.Key, work.pending, data)
	})
	if err == nil {
		work.pending = data
	}
	return err
}

// Proving an external edit can clear checks on unrelated components after
// capture. Keep the original matching evidence and scope guards. Reauthorize
// both the declared and the runner-selected references against the fresh plan.
func sameUICapturePlan(now, plan, work *uiJob) bool {
	if plan.Action != "capture" {
		return sameUIPlan(now, plan)
	}
	for _, refs := range []map[string]string{plan.Masters, work.Masters} {
		for key, node := range refs {
			if node == "" || now.permitted[key] != node {
				return false
			}
		}
	}
	checked := *now
	if !sameCatalog(now, plan, work) {
		return false
	}
	checked.inventory, checked.definitions = plan.inventory, plan.definitions
	checked.permitted = plan.permitted
	return sameUIPlan(&checked, plan)
}

// Protobuf reflection lazily populates internal fields. Compare only the
// application values when reauthorizing a call after the browser returns.
func sameUIPlan(a, b *uiJob) bool {
	left, right := *a, *b
	// A sibling in the same batch can complete its check first. The
	// current plan already reauthorized every reference in Masters.
	if left.Action == "check" && right.Action == "check" {
		if !sameCatalog(a, b, b) {
			return false
		}
		left.definitions, right.definitions = nil, nil
		left.permitted, right.permitted = nil, nil
		left.inventory, right.inventory = nil, nil
	}
	// The first queued writer can establish the fallback path. Its origin
	// is informational, while the path itself must still match.
	left.fallback, right.fallback = false, false
	left.Capture.Script, right.Capture.Script = nil, nil
	left.Capture.Instances, right.Capture.Instances = nil, nil
	left.Flow, right.Flow = nil, nil
	left.Label, right.Label = nil, nil
	if !reflect.DeepEqual(left, right) || !proto.Equal(a.Label, b.Label) || !proto.Equal(a.Flow, b.Flow) || !proto.Equal(a.Capture.Script, b.Capture.Script) || len(a.Capture.Instances) != len(b.Capture.Instances) {
		return false
	}
	for i, n := range a.Capture.Instances {
		if !proto.Equal(n, b.Capture.Instances[i]) {
			return false
		}
	}
	return true
}

func invalidateDependents(ctx context.Context, tx *store.Tx, repo string, masters ...string) error {
	// A cleared check does not remove the dependency. Walk through such
	// intermediates as well, without decoding screenshots or fonts into Go.
	rows, e := tx.Query(ctx, `SELECT item_key,capture_script
 FROM ui_items WHERE repository_id=$1 AND capture_script IS NOT NULL`, repo)
	if e != nil {
		return e
	}
	users := map[string][]string{}
	for rows.Next() {
		var key string
		var raw []byte
		if e = rows.Scan(&key, &raw); e != nil {
			rows.Close()
			return e
		}
		var script pb.UiPageScript
		if e = json.Unmarshal(raw, &script); e != nil {
			rows.Close()
			return e
		}
		for _, ref := range script.Instances {
			users[ref.GetKey()] = append(users[ref.GetKey()], key)
		}
	}
	rows.Close()
	if e = rows.Err(); e != nil {
		return e
	}
	seen := map[string]bool{}
	for _, master := range masters {
		seen[master] = true
	}
	pending := slices.Clone(masters)
	for i := 0; i < len(pending); i++ {
		for _, key := range users[pending[i]] {
			if !seen[key] {
				seen[key] = true
				pending = append(pending, key)
			}
		}
	}
	stale := pending[len(masters):]
	for _, key := range stale {
		if _, e = tx.Exec(ctx, "UPDATE ui_items SET checked=false,valid_digest=NULL WHERE repository_id=$1 AND item_key=$2", repo, key); e != nil {
			return e
		}
	}
	return nil
}

// Both running and completed checks need an unbroken chain of proofs from
// the rendered file (checked_digest). Lose the chain if the editor cannot
// vouch for the page and its masters, or the save touched a click target.
func carryUIChecks(ctx context.Context, tx *store.Tx, repo string, j *uiJob, base, next []byte, unchanged []string, otherKeys ...string) error {
	if len(base) == 0 || len(next) == 0 || len(unchanged) == 0 {
		_, err := tx.Exec(ctx, `UPDATE ui_items SET checked=false,valid_digest=NULL,prior_digest=NULL
 WHERE repository_id=$1 AND design_path=$2 AND (checked OR valid_digest IS NOT NULL OR prior_digest IS NOT NULL)`, repo, j.Path)
		if err != nil || len(next) == 0 {
			return err
		}
		return setDrawingHead(ctx, tx, repo, j.Path, next)
	}
	changed := append([]string{j.Key}, otherKeys...)
	// Resolve both kinds of proof against the old head before advancing
	// it. A missed save breaks the chain even if a later save returns
	// to a previously seen digest.
	if _, err := tx.Exec(ctx, `UPDATE ui_items SET checked=false,valid_digest=NULL
 WHERE repository_id=$1 AND item_key IN (SELECT item_key FROM ui_item_proofs
 WHERE repository_id=$1 AND design_path=$2 AND (checked OR valid_digest IS NOT NULL)
 AND (current_digest IS DISTINCT FROM $3 OR NOT (node_id=ANY($4::text[])) OR item_key=ANY($5::text[])
 OR item_key IN (SELECT f.screen_key FROM ui_flows f
 LEFT JOIN ui_items d ON d.repository_id=f.repository_id AND d.item_key=f.destination_key AND d.design_path=$2
 WHERE f.repository_id=$1 AND (f.destination_key=ANY($5::text[]) OR d.node_id IS NULL OR NOT (d.node_id=ANY($4::text[]))))))`, repo, j.Path, base, unchanged, changed); err != nil {
		return err
	}
	// A baseline only proves the page and its masters. Link verdicts
	// are always checked again during a redraw.
	if _, err := tx.Exec(ctx, `UPDATE ui_items SET prior_digest=NULL
 WHERE repository_id=$1 AND item_key IN (SELECT item_key FROM ui_item_proofs
 WHERE repository_id=$1 AND design_path=$2 AND prior_digest IS NOT NULL
 AND (baseline_digest IS DISTINCT FROM $3 OR NOT prior_checked OR capture IS NOT NULL
 OR NOT (node_id=ANY($4::text[])) OR item_key=ANY($5::text[])))`, repo, j.Path, base, unchanged, changed); err != nil {
		return err
	}
	// Only newly proven checks need to join the head. All unchanged
	// followers retain their stored markers and their rendered digest.
	if _, err := tx.Exec(ctx, `UPDATE ui_items SET
 valid_digest=CASE WHEN valid_digest=$3 THEN $4 ELSE valid_digest END,
 prior_digest=CASE WHEN prior_digest=$3 THEN $4 ELSE prior_digest END
 WHERE repository_id=$1 AND design_path=$2 AND (valid_digest=$3 OR prior_digest=$3)`, repo, j.Path, base, []byte{}); err != nil {
		return err
	}
	return setDrawingHead(ctx, tx, repo, j.Path, next)
}

func setDrawingHead(ctx context.Context, tx *store.Tx, repo, path string, digest []byte) error {
	_, err := tx.Exec(ctx, `INSERT INTO ui_drawing_heads (repository_id,design_path,digest) VALUES ($1,$2,$3)
 ON CONFLICT (repository_id,design_path) DO UPDATE SET digest=excluded.digest`, repo, path, digest)
	return err
}

func beginUICheck(ctx context.Context, tx *store.Tx, c caller, req *pb.CallToolRequest, err error) error {
	check := req.GetCheckUiItem()
	if check == nil || check.Offset != 0 || err != nil && err != errUIMaster {
		return nil
	}
	return clearUIChecks(ctx, tx, c.repositoryID, []string{check.Key}, nil)
}

func clearUIChecks(ctx context.Context, tx *store.Tx, repo string, keys []string, base []byte) error {
	if len(keys) == 0 {
		return nil
	}
	// A new check changes no master or capture. Only the states being checked lose their pass.
	// A refusal or lost browser after this point cannot leave an earlier pass.
	// A list supplies its rendering digest before it releases the file.
	_, e := tx.Exec(ctx, "UPDATE ui_items SET checked=false,checked_digest=$3,valid_digest=$3,checked_proof='' WHERE repository_id=$1 AND item_key=ANY($2::text[])", repo, keys, base)
	return e
}

func uiIntent(req *pb.CallToolRequest, job, work *uiJob, d uiDrawing, digest []byte) ([]byte, error) {
	hash, err := uiSaveHash(req)
	if err != nil {
		return nil, err
	}
	d.Unchanged = nil
	return json.Marshal(uiSaveIntent{Request: hash, Digest: digest, Checkout: job.owner.checkout, Snapshot: job.Snapshot, Launch: job.launch, Capture: work.Capture, Drawing: d})
}
