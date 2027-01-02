package mockups

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentactions"
	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/previews"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"google.golang.org/protobuf/proto"
)

// UIListPending keeps a waiting agent out of stall recovery and prevents
// automatic delivery from asking for the same checks again.
func UIListPending(ctx context.Context, tx *store.Tx, agents []string) (bool, error) {
	var waiting bool
	err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM ui_lists WHERE agent_id=ANY($1) AND status='queued')", agents).Scan(&waiting)
	return waiting, err
}

type uiList struct {
	waitingForLead            bool
	original                  []byte
	boundary                  int
	staged                    int
	completed                 map[int]uiFailure
	id, project, agent, start string
	machine, team, role, task string
	tool, status, call        string
	input                     agentactions.UIList
	progress                  uiProgress
}

type uiProgress struct {
	Planned        bool                        `json:"planned,omitempty"`
	Scripts        map[string]*pb.UiPageScript `json:"scripts,omitempty"`
	Requires       map[string][]string         `json:"requires,omitempty"`
	Started        bool                        `json:"started,omitempty"`
	Order          []int                       `json:"order,omitempty"`
	DrawingChanges int                         `json:"drawing_changes,omitempty"`
	Limit          int                         `json:"limit,omitempty"`
	Calls          []string                    `json:"calls"`
	Retries        int                         `json:"retries,omitempty"`
	PreviewWaits   int                         `json:"preview_waits,omitempty"`
	AddressOnly    map[string][]string         `json:"address_only,omitempty"`
	Passed         []string                    `json:"passed"`
	Failed         []uiFailure                 `json:"failed"`
}

type uiFailure struct {
	AddressOnly []string `json:"address_only,omitempty"`
	Key         string   `json:"key"`
	Reason      string   `json:"reason"`
	Evidence    []string `json:"evidence_hashes,omitempty"`
	More        bool     `json:"more_evidence,omitempty"`
}

func (l *uiList) done() int { return len(l.progress.Passed) + len(l.progress.Failed) }

// Keep the notice within the same limit as test runs. A read by list_id
// returns the same account, with a cursor for unusually noisy drawings.
func (l *uiList) account(offset uint32) string {
	p := l.progress
	status := l.status
	if status == "cancel_notice" {
		status = "cancelled"
	}
	result := map[string]any{"list_id": l.input.ID, "tool": l.tool, "status": status, "total": len(l.input.States), "passed_count": len(p.Passed), "failed_count": len(p.Failed)}
	if l.waitingForLead {
		result["wait"] = uiLeadWait
	}
	if l.role == "builder" {
		result["capture_only"] = true
	}
	if offset == 0 {
		result["passed"] = append([]string{}, p.Passed...)
		if len(p.AddressOnly) > 0 {
			result["address_only"] = p.AddressOnly
			if data, _ := json.Marshal(result); len(data) > 26<<10 {
				delete(result, "address_only")
				result["address_only_notice"] = "Use detail_key for the links checked by address only."
			}
		}
	}
	data, _ := json.Marshal(result)
	n := len(data)
	failures := []uiFailure{}
	for i := int(offset); i < len(p.Failed); i++ {
		row, _ := json.Marshal(p.Failed[i])
		n += len(row) + 1
		if n > 30<<10 {
			result["next_offset"] = i
			break
		}
		failures = append(failures, p.Failed[i])
	}
	result["failed"] = failures
	data, _ = json.Marshal(result)
	return string(data)
}

const listColumns = `id,project_id,agent_id,start_id,machine_id,team_id,role,task_id,tool,status,call_id,request,progress,staged`

func (l *uiList) scan(row pgx.Row, extra ...any) error {
	var input, progress []byte
	if err := row.Scan(append([]any{&l.id, &l.project, &l.agent, &l.start, &l.machine, &l.team, &l.role, &l.task, &l.tool, &l.status, &l.call, &input, &progress, &l.staged}, extra...)...); err != nil {
		return err
	}
	if err := json.Unmarshal(input, &l.input); err != nil {
		return err
	}
	l.original = progress
	return json.Unmarshal(progress, &l.progress)
}

func (s *Service) uiListTool(ctx context.Context, tx *store.Tx, c caller, role string, req *pb.CallToolRequest) (*pb.CallToolResponse, error) {
	op := req.GetOpenpencil()
	in, ok := agentactions.ParseUIList(op)
	if !ok || c.kind != "import" || role == "builder" && op.Tool != "capture_ui_page" {
		return toolRefusal(errInvalid)
	}
	team, err := uiTeam(ctx, tx, c, role)
	if err != nil {
		return nil, err
	}
	if in.Cancel || in.Queued {
		return s.controlUIList(ctx, tx, c, role, op.Tool, in)
	}
	if in.Detail != "" {
		if refusal, err := checkImportPreview(ctx, tx, c, req); err != nil || refusal != nil {
			return refusal, err
		}
		return uiDetails(ctx, tx, c, role, team, op.Tool, in)
	}
	var l uiList
	err = l.scan(tx.QueryRow(ctx, "SELECT "+listColumns+","+uiListWaitingForLead+" FROM ui_lists l WHERE project_id=$1 AND agent_id=$2 AND list_id=$3", c.projectID, c.agent, in.ID), &l.waitingForLead)
	if err == nil {
		original, _ := json.Marshal(l.input)
		requested, _ := json.Marshal(in)
		if l.tool != op.Tool || l.team != team || l.role != role || in.States != nil && !bytes.Equal(original, requested) {
			return previewUnavailable("This list_id already names another request. Choose a new list_id for new work."), nil
		}
	} else if errors.Is(err, pgx.ErrNoRows) {
		if in.States == nil {
			return toolRefusal(errInvalid)
		}
		if refusal, err := checkImportPreview(ctx, tx, c, req); err != nil || refusal != nil {
			return refusal, err
		}
		if allowed, err := projects.ImportWorkApproved(ctx, tx, c.projectID, false); err != nil {
			return nil, err
		} else if !allowed {
			return previewUnavailable(uiUnapproved), nil
		}
		if extras, err := uiScope(ctx, tx, c, role); err != nil || extras == nil {
			return uiRefusal(err)
		}
		id, err := store.NewID()
		if err != nil {
			return nil, err
		}
		l = uiList{input: in, status: "queued", role: role, tool: op.Tool}
		if role == "builder" {
			if err := tx.QueryRow(ctx, "SELECT id FROM tasks WHERE holder_agent_id=$1 AND state='claimed'", c.agent).Scan(&l.task); err != nil {
				return uiRefusal(err)
			}
		}
		// Assign the child receipts before acknowledging the list. Splitting
		// a group or replaying it after a crash never changes these IDs.
		l.progress.Calls = []string{id}
		for range in.States[1:] {
			child, err := store.NewID()
			if err != nil {
				return nil, err
			}
			l.progress.Calls = append(l.progress.Calls, child)
		}
		if held, err := previews.HoldForCapture(ctx, tx, c.projectID, in.Preview); err != nil {
			return nil, err
		} else if !held {
			return previewUnavailable("Studio is stopping this team preview. Start a new preview before queuing this list."), nil
		}
		progress, _ := json.Marshal(l.progress)
		data, _ := json.Marshal(in)
		_, err = tx.Exec(ctx, `INSERT INTO ui_lists(id,project_id,agent_id,start_id,machine_id,team_id,role,tool,list_id,request,call_id,progress,task_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$1,$11,$12)`, id, c.projectID, c.agent, req.StartId, c.machine, team, role, op.Tool, in.ID, data, progress, l.task)
		if err != nil {
			return nil, err
		}
	} else {
		return nil, err
	}
	return &pb.CallToolResponse{Result: &pb.CallToolResponse_Openpencil{Openpencil: &pb.OpenPencilResult{ResultJson: l.account(in.Offset)}}}, nil
}

// Keep crops and placement identifiers out of the completion notice. A
// detail read only sees the caller's current inventory and saved check.
func uiDetails(ctx context.Context, tx *store.Tx, c caller, role, team, tool string, in agentactions.UIList) (*pb.CallToolResponse, error) {
	extras, err := uiScope(ctx, tx, c, role)
	if err != nil || extras == nil {
		return uiRefusal(err)
	}
	item, path, _, _, err := uiItem(ctx, tx, c.repositoryID, c.projectID, in.Detail, extras)
	if err != nil {
		return uiRefusal(err)
	}
	var data []byte
	var owner string
	if err = tx.QueryRow(ctx, "SELECT inventory_team,capture FROM ui_items WHERE repository_id=$1 AND item_key=$2", c.repositoryID, item.Key).Scan(&owner, &data); err != nil {
		return nil, err
	}
	if role != "lead" && team != owner {
		return uiRefusal(errUIScope)
	}
	if tool == "check_ui_item" {
		return uiPage(ctx, tx, c.repositoryID, item.Key, in.Offset)
	}
	var capture uiCapture
	if json.Unmarshal(data, &capture) != nil {
		return uiRefusal(errUIScope)
	}
	if role == "builder" {
		task, err := captureTask(ctx, tx, c, role, item.UiItem)
		if err != nil || task != capture.Task {
			return uiRefusal(errUIScope)
		}
	}
	return placementPage(&pb.CaptureUiPageResult{NodeId: item.NodeId, DesignPath: path, Instances: capture.Instances, PreservedEdit: capture.Preserved, Recreated: capture.Recreated, UsedFallback: capture.Fallback}, in.Offset)
}

// Pagination limits the tool reply. The saved capture keeps every placement.
func placementPage(result *pb.CaptureUiPageResult, offset uint32) (*pb.CallToolResponse, error) {
	all := result.Instances
	if offset != 0 && uint64(offset) >= uint64(len(all)) {
		return toolRefusal(errInvalid)
	}
	start := int(offset)
	end := start
	result.Instances = nil
	reply := &pb.CallToolResponse{Result: &pb.CallToolResponse_CaptureUiPage{CaptureUiPage: result}}
	remaining := (60 << 10) - proto.Size(reply) - 16
	for end < len(all) {
		// The repeated field costs a tag and a length prefix.
		remaining -= proto.Size(all[end]) + 6
		if remaining < 0 {
			break
		}
		end++
	}
	if end < len(all) {
		if end == start {
			return nil, errMachineReply
		}
		result.NextOffset = proto.Uint32(uint32(end))
	}
	result.Instances = all[start:end]
	return reply, nil
}

// Keep a live team's cursor and receipts while its drawing writer is away.
// An obsolete task or start still gets a turn to retire its list.
const uiListWaitingForLead = `EXISTS (
 SELECT 1 FROM projects p JOIN agents lead ON lead.id=p.lead_agent_id
 JOIN agents caller ON caller.id=l.agent_id AND caller.project_id=p.id
 WHERE p.id=l.project_id AND l.status='queued' AND p.import_status=1
 AND NOT p.import_end_requested AND NOT p.archived AND NOT p.deleted
 AND caller.start_id=l.start_id AND caller.state IN ('working','idle')
 AND (l.task_id='' OR EXISTS (SELECT 1 FROM tasks WHERE id=l.task_id AND holder_agent_id=caller.id AND state='claimed'))
 AND lead.permission_level>1 AND (lead.state NOT IN ('working','idle') OR lead.writer_closed))`

const uiLeadWait = "This drawing is waiting for the import lead. If the owner stopped the lead, the owner must select Resume. The list continues when the lead returns."

// uiListHeld is the SQL condition that the list l stays in the queue without a turn, because its agent has no
// process and Studio starts it again. A lead that gave its process back while idle holds no list: its lists
// go on, and the notice of a finished one wakes it.
var uiListHeld = "(" + uiListWaitingForLead + " OR EXISTS (SELECT 1 FROM agents a WHERE a.id=l.agent_id AND a.start_id=l.start_id AND " + agents.ContinuesByItself("a") + "))"

// ContinueUILists hands the queued lists of an agent to the start that continues it. Each turn still checks the
// agent's team, role and task, so an agent that lost its task ends its lists.
func ContinueUILists(ctx context.Context, tx *store.Tx, agent, from, to string) error {
	_, err := tx.Exec(ctx, "UPDATE ui_lists SET start_id=$3 WHERE agent_id=$1 AND start_id=$2 AND status='queued'", agent, from, to)
	return err
}

// uiListTurns limits concurrent imports. Each runner also serializes its drawing jobs.
const uiListTurns = 2

// uiTurn is the place of one import in the queue.
type uiTurn struct {
	running bool
	taken   int64
}

// RunUILists gives the imports their turns. Never hold a transaction or an agent's call open between states.
func (s *Service) RunUILists(ctx context.Context) {
	var turns sync.WaitGroup
	for range uiListTurns {
		turns.Go(func() { s.runUILists(ctx) })
	}
	turns.Wait()
}

func (s *Service) runUILists(ctx context.Context) {
	for ctx.Err() == nil {
		busy, err := s.StepUILists(ctx)
		if err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "Running an interface list failed.", "error", err)
		}
		if busy && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

// takeUIList chooses the next list and keeps its import to itself until the turn ends. The lists of one import
// share a drawing and depend on each other, so they never run together. Both the choice and the end of a turn
// hold uiStep, so that a choice never reads a list from before a turn that ended meanwhile.
func (s *Service) takeUIList(ctx context.Context) (*uiList, func(), error) {
	s.uiStep.Lock()
	defer s.uiStep.Unlock()
	var l uiList
	err := s.options.Store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		l = uiList{}
		if err := l.scan(tx.QueryRow(ctx, "SELECT "+listColumns+" FROM ui_lists WHERE status='cancel_notice' AND ready_at<=clock_timestamp() ORDER BY ready_at,id LIMIT 1")); !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		chosen, err := nextUIList(ctx, tx, s.uiTurns)
		if err != nil || chosen == nil {
			return err
		}
		l = *chosen
		rows, err := tx.Query(ctx, "SELECT ordinal,answer FROM ui_list_results WHERE list_id=$1 AND ordinal>=$2", l.id, l.done())
		if err != nil {
			return err
		}
		defer rows.Close()
		l.completed = map[int]uiFailure{}
		for rows.Next() {
			var i int
			var data []byte
			var answer uiFailure
			if e := rows.Scan(&i, &data); e != nil {
				return e
			}
			if e := json.Unmarshal(data, &answer); e != nil {
				return e
			}
			l.completed[i] = answer
		}
		return rows.Err()
	})
	if err != nil || l.id == "" {
		return nil, nil, err
	}
	if l.status == "cancel_notice" {
		return &l, func() {}, nil
	}
	turn := s.uiTurns[l.project]
	if turn == nil {
		turn = new(uiTurn)
		s.uiTurns[l.project] = turn
	}
	turn.running = true
	turn.taken++
	return &l, func() {
		s.uiStep.Lock()
		defer s.uiStep.Unlock()
		turn.running = false
	}, nil
}

// StepUILists runs a ready group and advances the team's turn even on
// failure. Staged saves always recover before fresh work.
func (s *Service) StepUILists(ctx context.Context) (bool, error) {
	l, end, err := s.takeUIList(ctx)
	if err != nil || l == nil {
		return false, err
	}
	defer end()
	if l.status == "cancel_notice" {
		return true, s.sendCancellation(ctx, l)
	}
	if claimed, err := s.claimUIList(ctx, l); err != nil || !claimed {
		return false, err
	}
	// Persist a recovered cursor before staging another group. Its first
	// call ID must still be current if the file write loses its reply.
	planning := false
	start := l.done()
	l.recoverResults()
	if start == l.done() && l.done() < len(l.input.States) {
		work, cancel := s.watchUIStop(ctx, l.machine, l.agent, l.start)
		call := &drawingCall{project: l.project, list: l.id, running: true}
		s.beginDrawing(call)
		planned, e := s.automaticList(work, l)
		planning = planned
		err = e
		if !planned && err == nil {
			err = s.groupTurn(context.WithValue(work, drawingContext{}, call), l)
		}
		s.endDrawing(call, false)
		cancel()
		if errors.Is(context.Cause(work), errUIStopping) {
			err = errUIStopping
		}
	}
	l.recoverResults()
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	delay := time.Duration(0)
	var down *uiPreviewDown
	switch {
	case errors.Is(err, errListStopped), errors.Is(err, errUIStopping):
		// advanceList tells the end of the agent from a pause or a restart, which only holds the list.
	case errors.Is(err, errUIRecheck):
		// Leave the first unfinished state at the cursor. Yield this turn
		// without spending a retry or delaying the next one.
		l.progress.DrawingChanges++
	case errors.As(err, &down):
		delay = previewWait
		if l.progress.PreviewWaits >= maxPreviewWaits {
			// One answer covers the rest of the list. The lead submits it again when it has a preview.
			delay = 0
			for l.done() < len(l.input.States) {
				l.record(l.input.States[l.done()].Key, down.reply)
			}
		}
	case errors.Is(err, errUIOffline), errors.Is(err, errUIUnconfirmed), errors.Is(err, errEditorWait):
		delay = 3 * time.Second
	case err != nil:
		slog.WarnContext(ctx, "Interface state interrupted.", "error", err)
		l.progress.Retries++
		if l.progress.Retries >= 3 && planning {
			// Planning precedes every capture. Advancing a single state here
			// would leave the remainder with no plan or required navigation.
			for l.done() < len(l.input.States) {
				l.record(l.input.States[l.done()].Key, previewUnavailable("The runner could not plan the capture list after three attempts. Retry with a smaller list or supply capture scripts."))
			}
		} else if l.progress.Retries >= 3 {
			l.record(l.input.States[l.done()].Key, previewUnavailable("Studio could not complete this state after three attempts."))
		} else {
			delay = time.Second << l.progress.Retries
		}
	}
	if l.done() == len(l.input.States) && l.status == "queued" {
		l.status = "finished"
	}
	if err = s.advanceList(ctx, l, delay, down); err != nil && ctx.Err() == nil {
		// Even a failed notification or authorization query must give up
		// the turn. The committed answers remain available on the retry.
		pause := time.Now().Add(5 * time.Second)
		if e := s.options.Store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			_, e := tx.Exec(ctx, `UPDATE ui_lists SET ready_at=$2,last_turn=(SELECT max(last_turn)+1 FROM ui_lists)
 WHERE id=$1 AND status='queued' AND call_id=$3 AND start_id=$4`, l.id, pause, l.call, l.start)
			return e
		}); e != nil {
			return false, e
		}
	}
	return true, err
}

func (s *Service) advanceList(ctx context.Context, l *uiList, delay time.Duration, down *uiPreviewDown) error {
	next := l.call
	if l.done() < len(l.input.States) {
		next = l.progress.Calls[l.done()]
	}
	ready := time.Now().Add(delay)
	waits := l.progress.PreviewWaits
	if down != nil && l.status == "queued" {
		l.progress.PreviewWaits++
	}
	progress, _ := json.Marshal(l.progress)
	return s.options.Store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if _, owner, e := l.current(ctx, tx); e != nil {
			return e
		} else if owner == "" {
			var held bool
			if e := tx.QueryRow(ctx, "SELECT "+uiListHeld+" FROM ui_lists l WHERE id=$1", l.id).Scan(&held); e != nil {
				return e
			}
			if !held {
				l.status = "stopped"
			}
		}
		tag, e := tx.Exec(ctx, `UPDATE ui_lists SET progress=$2,status=$3,call_id=$4,ready_at=$5,staged=CASE WHEN call_id=$4 AND $3='queued' THEN staged ELSE 0 END,last_turn=(SELECT max(last_turn)+1 FROM ui_lists)
 WHERE id=$1 AND status='queued' AND call_id=$6 AND start_id=$7`, l.id, progress, l.status, next, ready, l.call, l.start)
		if e != nil || tag.RowsAffected() != 1 {
			return e
		}
		if down != nil && l.status == "queued" {
			return s.askForPreview(ctx, tx, l, down, waits)
		}
		if l.status == "finished" && s.options.UINotice != nil {
			return s.options.UINotice(ctx, tx, l.machine, l.agent, l.account(0))
		}
		return nil
	})
}

func (l *uiList) recoverResults() {
	for {
		f, ok := l.completed[l.done()]
		if !ok {
			return
		}
		l.addResult(f)
	}
}

func (l *uiList) record(key string, reply *pb.CallToolResponse) {
	l.addResult(uiResult(key, reply))
}

func uiResult(key string, reply *pb.CallToolResponse) uiFailure {
	f := uiFailure{Key: key, Reason: uiSentence(reply.GetRefusal().GetSentence())}
	if check := reply.GetCheckUiItem(); check != nil {
		f.AddressOnly = check.AddressOnly
		if check.PlacementOk && check.InteractionOk && check.VisualOk {
			return f
		}
		reasons := check.Problems
		if !check.VisualOk {
			reasons = append(reasons, "The visual check failed. Read detail_key for paired crops and verdicts.")
		}
		f.Reason = uiSentence(strings.Join(reasons, " "))
		f.More = check.NextOffset != nil
		for _, entry := range check.Entries {
			if entry.Verdict == pb.UiVerdict_UI_VERDICT_REVIEW || entry.Verdict == pb.UiVerdict_UI_VERDICT_DEFECT {
				// Even a single noisy state must fit on an account page.
				if len(f.Evidence) == 32 {
					f.More = true
					break
				}
				f.Evidence = append(f.Evidence, entry.EvidenceHash)
			}
		}
	}
	return f
}

func (l *uiList) addResult(f uiFailure) {
	// A smaller group that worked is the ceiling for the rest of this list.
	l.progress.Retries = 0
	l.progress.PreviewWaits = 0
	if len(f.AddressOnly) > 0 {
		if l.progress.AddressOnly == nil {
			l.progress.AddressOnly = make(map[string][]string)
		}
		l.progress.AddressOnly[f.Key] = f.AddressOnly
		f.AddressOnly = nil
	}
	if f.Reason == "" {
		l.progress.Passed = append(l.progress.Passed, f.Key)
	} else {
		l.progress.Failed = append(l.progress.Failed, f)
	}
}

var errListStopped = errors.New("The list no longer belongs to a current agent start.")
var errUIOffline = errors.New("The runner disconnected during the interface list.")

func (s *Service) listOperation(ctx context.Context, l *uiList, index int, check bool, part *uiPart) (*pb.CallToolResponse, error) {
	state := l.input.States[index]
	if !check && l.progress.Planned && proto.Size(state.Script) == 0 {
		return previewUnavailable("The runner needs the route and state actions for " + state.Key + ". Supply a script for this state."), nil
	}
	req := &pb.CallToolRequest{AgentId: l.agent, StartId: l.start, CallId: l.progress.Calls[index]}
	if check {
		request := &pb.CheckUiItemRequest{Key: state.Key}
		if state.Script == nil {
			request.PreviewId = l.input.Preview
		}
		req.Tool = &pb.CallToolRequest_CheckUiItem{CheckUiItem: request}
	} else {
		req.Tool = &pb.CallToolRequest_CaptureUiPage{CaptureUiPage: &pb.CaptureUiPageRequest{Key: state.Key, PreviewId: l.input.Preview, Script: state.Script}}
	}
	var work uiWork
	var reply *pb.CallToolResponse
	var owner string
	var starting bool
	online := func() bool {
		hub, ok := s.options.Machines.(interface{ Online(string) bool })
		return !ok || hub.Online(l.machine) && hub.Online(owner)
	}
	err := s.options.Store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		work, starting = nil, false
		var err error
		req.RunId, owner, err = l.current(ctx, tx)
		if err != nil {
			return err
		}
		if owner == "" {
			return nil
		}
		if refusal, err := workflow.RefuseTool(ctx, tx, req); err != nil {
			return err
		} else if refusal != nil {
			reply = previewUnavailable(refusal.Sentence)
			return nil
		}
		if !online() {
			reply = nil
			return nil
		}
		c, err := toolCaller(ctx, tx, l.machine, l.agent)
		if err != nil {
			reply, err = uiRefusal(err)
			return err
		}
		if team, e := uiTeam(ctx, tx, c, l.role); e != nil {
			return e
		} else if team != l.team {
			owner = ""
			return nil
		}
		if allowed, e := projects.ImportWorkApproved(ctx, tx, l.project, false); e != nil {
			return e
		} else if !allowed {
			reply = previewUnavailable(uiUnapproved)
			return nil
		}
		if reply, err = checkImportPreview(ctx, tx, c, req); err != nil || reply != nil {
			return err
		}
		if !check {
			// This receipt committed atomically with the drawing. A crash between
			// capture and comparison can only repeat the comparison.
			var saved []byte
			err = tx.QueryRow(ctx, "SELECT reply FROM tool_call_receipts WHERE agent_id=$1 AND start_id=$2 AND call_id=$3", l.agent, l.start, req.CallId).Scan(&saved)
			if err == nil {
				reply = new(pb.CallToolResponse)
				return proto.Unmarshal(saved, reply)
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		if part != nil {
			plan, e := uiPlan(ctx, tx, c, l.role, req)
			if e != nil {
				reply, err = uiRefusal(e)
				starting = e == previews.ErrImportStarting
				return err
			}
			var pending bool
			if !check {
				if e = tx.QueryRow(ctx, "SELECT pending_save IS NOT NULL FROM ui_items WHERE repository_id=$1 AND item_key=$2", c.repositoryID, plan.Key).Scan(&pending); e != nil {
					return e
				}
			}
			*part = uiPart{index: index, req: req, c: c, plan: plan, job: *plan, pending: pending}
			return nil
		}
		reply, err = s.prepareUI(ctx, tx, c, l.role, req, func(_ context.Context, fn uiWork) (*pb.CallToolResponse, error) { work = fn; return nil, nil })
		return err
	})
	if err != nil {
		return nil, err
	}
	if owner == "" {
		return nil, errListStopped
	}
	if down := waitsForPreview(reply, starting); down != nil {
		return nil, down
	}
	if work != nil {
		reply, err = work(ctx)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if part != nil && part.plan != nil {
		return nil, nil
	}
	if reply == nil && err == nil || reply.GetRefusal() != nil && !online() {
		return nil, errUIOffline
	}
	return reply, err
}

// Resume a reconnected runner's current run only for the original start,
// team and claimed task. A stopped agent cannot transfer queued writes.
func (l *uiList) current(ctx context.Context, tx *store.Tx) (run, owner string, err error) {
	err = tx.QueryRow(ctx, `SELECT coalesce(a.run_id,''),lead.machine_id FROM agents a JOIN projects p ON p.id=a.project_id JOIN agents lead ON lead.id=p.lead_agent_id
 WHERE a.id=$1 AND a.start_id=$2 AND a.project_id=$3 AND a.machine_id=$4 AND a.role=$5 AND a.state IN ('working','idle')
 AND p.import_status=1 AND NOT p.import_end_requested AND NOT p.archived AND NOT p.deleted
 AND ($6='' OR EXISTS (SELECT 1 FROM tasks WHERE id=$6 AND holder_agent_id=a.id AND state='claimed' AND a.started_by_agent_id=$7))`, l.agent, l.start, l.project, l.machine, l.role, l.task, l.team).Scan(&run, &owner)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	if stopping, e := agents.Stopping(ctx, tx, l.machine, l.agent, l.start); e != nil || stopping {
		return "", "", e
	}
	return run, owner, nil
}

// A stop can arrive while waiting for the drawing lock or during a long
// render. Cancel both waits and the HTTP request, which kills the editor
// child. The ordinary plan and stop checks still authorize every save.
func (s *Service) watchUIStop(parent context.Context, machine, agent, start string) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancelCause(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				var live bool
				err := s.options.Store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
					return tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM agents a WHERE a.machine_id=$1 AND a.id=$2 AND a.start_id=$3
 AND a.state IN ('working','idle') AND NOT EXISTS (SELECT 1 FROM agent_stop_intents WHERE machine_id=$1 AND agent_id=$2 AND start_id=$3))`, machine, agent, start).Scan(&live)
				})
				if err == nil && !live {
					cancel(errUIStopping)
					return
				}
			}
		}
	}()
	return ctx, func() { cancel(nil); <-done }
}
