package mockups

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentactions"
	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

type uiFlowCall struct {
	progress drawingCall
	uiPart
	ctx       context.Context
	role      string
	done      chan struct{}
	duplicate *uiFlowCall
	recovered *pb.CallToolResponse
	refusal   *pb.CallToolResponse
	receipted bool
}

// The machine also sees the call ID on upload. Use a deterministic UUID
// in a separate namespace from the runner's version 7 IDs.
func flowPageRequest(req *pb.CallToolRequest, page *pb.UiFlowPage) *pb.CallToolRequest {
	id := sha256.Sum256([]byte(req.CallId + "\x00" + page.GetScreenKey()))
	id[6], id[8] = id[6]&0x0f|0x80, id[8]&0x3f|0x80
	return &pb.CallToolRequest{AgentId: req.AgentId, StartId: req.StartId, RunId: req.RunId,
		CallId: fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:16]),
		Tool:   &pb.CallToolRequest_AddUiFlow{AddUiFlow: &pb.AddUiFlowRequest{ScreenKey: page.GetScreenKey(), Links: page.GetLinks()}},
	}
}

// Plan each page as an ordinary single-screen call. Keep the order here,
// including pages already answered before a lost reply.
func (s *Service) prepareFlows(ctx context.Context, tx *store.Tx, c caller, role string, req *pb.CallToolRequest, blocked *pb.CallToolResponse, schedule deferUI) (*pb.CallToolResponse, error) {
	flow := req.GetAddUiFlow()
	multi := len(flow.Pages) > 0
	if multi {
		if why := agentactions.UIFlowPagesProblem(flow); why != "" {
			return pencilRefusal(errors.New(why))
		}
	}
	calls := make([]*uiFlowCall, max(1, len(flow.Pages)))
	for i := range calls {
		p := &uiFlowCall{uiPart: uiPart{req: req, c: c}, role: role, refusal: blocked}
		calls[i] = p
		if multi {
			p.req = flowPageRequest(req, flow.Pages[i])
			if err := p.readReceipt(ctx, tx); err != nil {
				return nil, err
			}
			if p.receipted {
				continue
			}
		}
		var err error
		if p.refusal == nil {
			p.plan, err = uiPlan(ctx, tx, c, role, p.req)
			if err == nil {
				continue
			}
			p.refusal, err = uiRefusal(err)
			if err != nil {
				return nil, err
			}
		}
		if c.kind == "import" {
			p.plan, err = pendingFlow(ctx, tx, c, p.req)
			if err != nil {
				return nil, err
			}
			if p.plan != nil {
				continue
			}
		}
		if !multi {
			return p.refusal, nil
		}
		p.reply = p.refusal
		if err := saveFlowReceipt(ctx, tx, p.req, p.reply); err != nil {
			return nil, err
		}
	}
	if multi {
		// Count the projected nodes before queueing any writes. Destination
		// node IDs in the drawing can be longer than the keys on the wire.
		if reply, err := flowPagesReply(calls, true); err != nil || reply.GetRefusal() != nil {
			return reply, err
		}
	}
	return schedule(ctx, func(ctx context.Context) (*pb.CallToolResponse, error) {
		ctx, cancel := s.watchUIStop(ctx, c.machine, c.agent, req.StartId)
		defer cancel()
		if err := s.queueFlow(ctx, calls...); err != nil {
			return nil, err
		}
		if !multi {
			return calls[0].reply, calls[0].err
		}
		return flowPagesReply(calls, false)
	})
}

// Before the save, use the capture's layer index. After the save, use
// only the confirmed result, including any editor refusal.
func flowPagesReply(calls []*uiFlowCall, estimate bool) (*pb.CallToolResponse, error) {
	result := &pb.AddUiFlowResult{}
	for _, p := range calls {
		if p.err != nil {
			return nil, p.err
		}
		page := &pb.UiFlowPageResult{ScreenKey: p.req.GetAddUiFlow().ScreenKey}
		switch {
		case p.reply != nil:
			page.Links = p.reply.GetAddUiFlow().GetLinks()
			page.Refusal = p.reply.GetRefusal().GetSentence()
		case !estimate:
			return pencilRefusal(errMachineReply)
		case p.refusal != nil:
			page.Refusal = p.refusal.GetRefusal().GetSentence()
		default:
			for _, edit := range p.plan.Flow.Links {
				source := edit.InstanceId
				if name := edit.LayerName; name != "" {
					source = p.plan.Capture.Layers[name]
					if ids := p.plan.Capture.Repeated[name]; edit.LayerNumber > 0 && int(edit.LayerNumber) <= len(ids) {
						source = ids[edit.LayerNumber-1]
					}
					if source == "" {
						// Older captures lack an index. Reserve two 32-bit node components.
						source = "4294967295:4294967295"
					}
				}
				page.Links = append(page.Links, &pb.UiFlowNode{SourceNodeId: source, DestinationNodeId: p.plan.Targets[edit.DestinationKey]})
			}
			single := &pb.CallToolResponse{Result: &pb.CallToolResponse_AddUiFlow{AddUiFlow: &pb.AddUiFlowResult{Links: page.Links}}}
			if proto.Size(single) > flowReceiptLimit {
				return pencilRefusal(errors.New("A page reply exceeds 60 KiB. Split its links into smaller calls."))
			}
		}
		result.Pages = append(result.Pages, page)
	}
	reply := &pb.CallToolResponse{Result: &pb.CallToolResponse_AddUiFlow{AddUiFlow: result}}
	if proto.Size(reply) > 64<<10 {
		return pencilRefusal(errors.New("The link reply exceeds 64 KiB. Split the pages into smaller calls."))
	}
	return reply, nil
}

// A retry can arrive after the file was installed but before its receipt
// committed. Even if planning now refuses it, check that exact request
// under the drawing lock before recording the refusal. Never reapply it.
func pendingFlow(ctx context.Context, tx *store.Tx, c caller, req *pb.CallToolRequest) (*uiJob, error) {
	j := &uiJob{project: c.projectID, repo: c.repositoryID, Key: req.GetAddUiFlow().ScreenKey, Action: "flow"}
	var data []byte
	err := tx.QueryRow(ctx, `SELECT i.pending_save,i.design_path,a.machine_id,a.worktree_path,a.id
 FROM ui_items i JOIN projects p ON p.id=i.inventory_project JOIN agents a ON a.id=p.lead_agent_id AND a.project_id=p.id
 WHERE i.repository_id=$1 AND i.item_key=$2 AND i.inventory_project=$3 AND i.pending_save IS NOT NULL AND a.worktree_path<>''`, j.repo, j.Key, c.projectID).Scan(&data, &j.Path, &j.owner.machine, &j.owner.checkout, &j.owner.agent)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var intent uiSaveIntent
	if json.Unmarshal(data, &intent) != nil || intent.Checkout != j.owner.checkout || !validPath(j.Path) {
		return nil, nil
	}
	for _, f := range intent.Flows {
		var saved pb.CallToolRequest
		if proto.Unmarshal(f.Request, &saved) == nil && saved.AgentId == req.AgentId && saved.StartId == req.StartId && saved.CallId == req.CallId && proto.Equal(saved.GetAddUiFlow(), req.GetAddUiFlow()) {
			return j, nil
		}
	}
	return nil, nil
}

// Publish the entire call before starting any idle drawing. A round that
// fills up leaves the remaining pages at the front of the same queue.
func (s *Service) queueFlow(ctx context.Context, calls ...*uiFlowCall) error {
	s.uiMu.Lock()
	var start []uiFile
	for _, p := range calls {
		if p.reply != nil {
			continue
		}
		p.ctx, p.done = ctx, make(chan struct{})
		key := uiFile{machine: p.plan.owner.machine, checkout: p.plan.owner.checkout, path: p.plan.Path}
		p.progress = drawingCall{project: p.c.projectID, team: p.c.agent, agent: p.c.agent, tool: "add_ui_flow", key: p.req.GetAddUiFlow().GetScreenKey()}
		s.drawing = append(s.drawing, &p.progress)
		q := s.joinUI(key)
		q.flows = append(q.flows, p)
		if q.users == 1 {
			start = append(start, key)
		}
	}
	for _, key := range start {
		s.startFlows(key, s.uiQueues[key])
	}
	s.uiMu.Unlock()
	for _, p := range calls {
		if p.done == nil {
			continue
		}
		select {
		case <-p.done:
		case <-ctx.Done():
			if !errors.Is(context.Cause(ctx), errUIStopping) {
				return ctx.Err()
			}
			// A stop can race a confirmed upload. Wait for its actual result.
			<-p.done
		}
	}
	return nil
}

// Take only callers already waiting at the handoff. No agent owns the
// shared work, so losing one caller cannot cancel its neighbours.
func (s *Service) startFlows(key uiFile, q *uiQueue) {
	n := min(len(q.flows), captureLimit)
	calls := q.flows[:n:n]
	q.flows = q.flows[n:]
	for _, p := range calls {
		p.progress.running = true
	}
	go func() {
		ctx := context.WithoutCancel(calls[0].ctx)
		var err error
		for range uiWriteAttempts {
			err = s.flowTurn(ctx, calls)
			if !errors.Is(err, errUIWriteChanged) {
				break
			}
		}
		for _, p := range calls {
			if p.reply.GetRefusal() != nil && !p.receipted {
				e := s.options.Store.Write(ctx, func(ctx context.Context, tx *store.Tx) error { return saveFlowReceipt(ctx, tx, p.req, p.reply) })
				if e != nil {
					p.err = e
				}
			}
		}
		for _, p := range calls {
			s.endDrawing(&p.progress, p.reply.GetAddUiFlow() != nil)
		}
		s.releaseUI(key, n, true)
		for _, p := range calls {
			if p.duplicate != nil {
				p.reply, p.err = p.duplicate.reply, p.duplicate.err
			} else if err != nil && p.reply == nil && p.err == nil {
				p.reply, p.err = uiWorkRefusal(err)
			}
			close(p.done)
		}
	}()
}

func (p *uiFlowCall) authorize(ctx context.Context, tx *store.Tx) error {
	if p.ctx.Err() != nil {
		return context.Cause(p.ctx)
	}
	fresh, e := toolCaller(ctx, tx, p.c.machine, p.c.agent)
	if e != nil || fresh != p.c {
		return errUIScope
	}
	now, err := authorizedUIPlan(ctx, tx, p.c, p.role, p.req, p.plan)
	if err != nil {
		return err
	}
	if p.job.Flow == nil {
		// Earlier turns can update the snapshot and derived layer index.
		// Once rendering starts even those fields must match.
		p.plan.Snapshot = now.Snapshot
		p.plan.Capture.Layers, p.plan.Capture.Repeated = now.Capture.Layers, now.Capture.Repeated
	}
	if !sameUIPlan(now, p.plan) {
		return errUIScope
	}
	return nil
}

func (p *uiFlowCall) refuse(err error) {
	// A disconnected caller may retry. Only a decision about the request
	// itself, including a stop, is a lasting refusal.
	if p.ctx.Err() != nil && !errors.Is(context.Cause(p.ctx), errUIStopping) {
		p.err = p.ctx.Err()
		return
	}
	p.reply, p.err = p.plan.saveRefusal(err)
}

func (p *uiFlowCall) readReceipt(ctx context.Context, tx *store.Tx) error {
	var hash, data []byte
	err := tx.QueryRow(ctx, "SELECT request_sha256,reply FROM tool_call_receipts WHERE agent_id=$1 AND start_id=$2 AND call_id=$3", p.req.AgentId, p.req.StartId, p.req.CallId).Scan(&hash, &data)
	if err == nil {
		p.receipted = true
		want, e := link.ToolRequestHash(p.req)
		p.reply = &pb.CallToolResponse{}
		if e != nil || !bytes.Equal(hash, want) || proto.Unmarshal(data, p.reply) != nil {
			p.reply, p.err = uiRefusal(errInvalid)
		}
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	return err
}

// A previous turn may have completed a concurrent retry after Link's
// receipt lookup. It may also have updated this screen's link snapshot.
func (p *uiFlowCall) prepare(ctx context.Context, tx *store.Tx) error {
	if err := p.readReceipt(ctx, tx); err != nil || p.receipted {
		return err
	}
	if p.refusal != nil {
		p.reply = p.refusal
		return nil
	}
	if p.recovered != nil {
		p.reply = p.recovered
		return saveFlowReceipt(ctx, tx, p.req, p.reply)
	}
	if err := p.authorize(ctx, tx); err != nil {
		p.refuse(err)
		return nil
	}
	p.job = *p.plan
	return nil
}

func (s *Service) flowTurn(ctx context.Context, calls []*uiFlowCall) error {
	base, err := s.uiDocument(ctx, calls[0].plan, calls...)
	if err != nil {
		return err
	}
	var active []*uiFlowCall
	seen := map[[3]string]*uiFlowCall{}
	err = s.options.Store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		for _, p := range calls {
			// A disconnected transport cannot represent a live resend.
			if p.ctx.Err() != nil && !errors.Is(context.Cause(p.ctx), errUIStopping) {
				p.err = p.ctx.Err()
				continue
			}
			key := [3]string{p.req.AgentId, p.req.StartId, p.req.CallId}
			if prev := seen[key]; prev != nil {
				if proto.Equal(prev.req.GetAddUiFlow(), p.req.GetAddUiFlow()) {
					p.duplicate = prev
				} else {
					p.receipted = true
					p.reply, p.err = uiRefusal(errInvalid)
				}
				continue
			}
			seen[key] = p
			if e := p.prepare(ctx, tx); e != nil {
				return e
			}
			if p.reply == nil && p.err == nil {
				active = append(active, p)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	active = slices.DeleteFunc(active, func(p *uiFlowCall) bool {
		if _, _, err := s.recoverUIDrawing(ctx, p.c, p.req, &p.job, base); err != nil {
			p.refuse(err)
			return true
		}
		return false
	})
	for len(active) > 0 {
		parts := make([]uiPart, len(active))
		for i, p := range active {
			parts[i] = p.uiPart
		}
		// Retain prompt editor cancellation for the common single-call case.
		renderCtx := ctx
		if len(active) == 1 {
			renderCtx = active[0].ctx
		}
		result, updated, e := s.renderGroup(renderCtx, parts, base, true, false)
		if e != nil {
			for _, p := range active {
				if p.ctx.Err() != nil {
					p.refuse(context.Cause(p.ctx))
				}
			}
			return e
		}
		good := active[:0]
		for i, p := range active {
			p.drawing = result.Drawings[i]
			if p.drawing.Error != "" {
				p.reply, p.err = pencilRefusal(errors.New(p.drawing.Error))
				continue
			}
			good = append(good, p)
		}
		if len(good) == 0 {
			break
		}
		retry, e := s.saveFlows(ctx, good, base, updated, result.Unchanged)
		if e != nil {
			return e
		}
		if !retry {
			break
		}
		// The file contains an edit that has since lost authorization.
		// Discard those bytes and rebuild only the remaining calls.
		active = slices.DeleteFunc(good, func(p *uiFlowCall) bool { return p.reply != nil || p.err != nil })
	}
	return nil
}

// Keep all accepted calls on a screen in order, with just one copy of
// its capture and final layer index. Retrying the last call first must
// never restore an earlier link over the final one.
type uiSavedFlow struct {
	Request []byte
	Targets map[string]string
}

const flowReceiptLimit = 60 << 10

func saveFlowReceipt(ctx context.Context, tx *store.Tx, req *pb.CallToolRequest, reply *pb.CallToolResponse) error {
	if proto.Size(reply) > flowReceiptLimit {
		return errInvalid
	}
	hash, e := link.ToolRequestHash(req)
	if e != nil {
		return e
	}
	return link.InsertToolReceipt(ctx, tx, req, hash, reply)
}

func (s *Service) saveFlows(ctx context.Context, calls []*uiFlowCall, base, updated []byte, unchanged []string) (bool, error) {
	first := calls[0]
	repo := first.c.repositoryID
	digest := updated
	type flowStage struct {
		intent         uiSaveIntent
		previous, data []byte
	}
	screens := map[string]*flowStage{}
	var keys []string
	for _, p := range calls {
		key := p.job.Key
		if screens[key] == nil {
			screens[key] = &flowStage{previous: p.job.pending, intent: uiSaveIntent{
				Checkout: p.job.owner.checkout, Snapshot: p.job.Snapshot, Capture: p.job.Capture, Drawing: p.drawing, Digest: digest[:],
			}}
			keys = append(keys, key)
		}
		data, e := proto.Marshal(p.req)
		if e != nil {
			return false, e
		}
		intent := &screens[key].intent
		intent.Flows = append(intent.Flows, uiSavedFlow{data, p.job.Targets})
	}

	retry := false
	authorize := func(ctx context.Context, tx *store.Tx) error {
		for _, p := range calls {
			if e := p.authorize(ctx, tx); e != nil {
				p.refuse(e)
				retry = true
			}
		}
		if retry {
			return errUIScope
		}
		return nil
	}
	// Save the intents before the conditional upload. As with captures, the
	// final authorization and the upload itself share the receipt transaction.
	for _, stage := range screens {
		data, e := json.Marshal(stage.intent)
		if e != nil {
			return false, e
		}
		stage.data = data
	}
	err := s.options.Store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if e := authorize(ctx, tx); e != nil {
			return e
		}
		for _, key := range keys {
			if e := swapUIIntent(ctx, tx, repo, key, screens[key].previous, screens[key].data); e != nil {
				return e
			}
		}
		return nil
	})
	if err != nil {
		if retry {
			return true, nil
		}
		return false, err
	}

	replies := make([]*pb.CallToolResponse, len(calls))
	err = s.options.Store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if _, e := resolveTarget(ctx, tx, target{repositoryID: repo}, true); e != nil {
			return e
		}
		if e := authorize(ctx, tx); e != nil {
			return e
		}
		for i, p := range calls {
			reply, e := saveUIDrawing(ctx, tx, repo, &p.job, p.drawing)
			if e != nil {
				return e
			}
			if e = saveFlowReceipt(ctx, tx, p.req, reply); e != nil {
				return e
			}
			replies[i] = reply
		}
		for _, key := range keys {
			if e := swapUIIntent(ctx, tx, repo, key, screens[key].data, nil); e != nil {
				return e
			}
		}
		return s.writeUIGroup(ctx, tx, &first.uiPart, base, updated, digest[:], unchanged, keys[1:]...)
	})
	if retry {
		// No upload was attempted. Restore the previous edit guards.
		return true, s.options.Store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			for _, key := range keys {
				if e := swapUIIntent(ctx, tx, repo, key, screens[key].data, screens[key].previous); e != nil {
					return e
				}
			}
			return nil
		})
	}
	if err == nil {
		for i, p := range calls {
			p.reply = replies[i]
		}
	}
	return false, err
}

// Finish a previously authorized upload before any other UI edit can
// advance its digest. The caller holds the drawing lock. A digest mismatch
// leaves the normal pending snapshot guard for the next editor round.
func (s *Service) recoverFlows(ctx context.Context, j *uiJob, base []byte, calls []*uiFlowCall) error {
	type pending struct {
		key    string
		data   []byte
		intent uiSaveIntent
	}
	var saved []pending
	err := s.options.Store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, e := tx.Query(ctx, "SELECT item_key,pending_save,snapshot FROM ui_items WHERE repository_id=$1 AND design_path=$2 AND pending_save IS NOT NULL", j.repo, j.Path)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var p pending
			var snapshot string
			if e = rows.Scan(&p.key, &p.data, &snapshot); e != nil {
				return e
			}
			if json.Unmarshal(p.data, &p.intent) != nil {
				continue // An unreadable intent belongs only to this item.
			}
			if len(p.intent.Flows) > 0 && p.intent.Checkout == j.owner.checkout && snapshot == p.intent.Snapshot && bytes.Equal(p.intent.Digest, base) {
				saved = append(saved, p)
			}
		}
		return rows.Err()
	})
	if err != nil || len(saved) == 0 {
		return err
	}
	return s.options.Store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if _, e := resolveTarget(ctx, tx, target{repositoryID: j.repo}, true); e != nil {
			return e
		}
		for _, p := range saved {
			if e := swapUIIntent(ctx, tx, j.repo, p.key, p.data, nil); e != nil {
				return e
			}
			for _, f := range p.intent.Flows {
				req := new(pb.CallToolRequest)
				if proto.Unmarshal(f.Request, req) != nil || req.GetAddUiFlow().GetScreenKey() != p.key {
					continue
				}
				// A removed destination or a malformed record must not roll
				// back other calls in the installed file.
				var reply *pb.CallToolResponse
				err := tx.Savepoint(ctx, func(child *store.Tx) error {
					job := &uiJob{Key: p.key, Flow: req.GetAddUiFlow(), Capture: p.intent.Capture, Targets: f.Targets}
					var e error
					reply, e = saveUIDrawing(ctx, child, j.repo, job, p.intent.Drawing)
					if e != nil {
						return e
					}
					return restoreFlowReceipt(ctx, child, req, reply)
				})
				if err != nil {
					var db *store.Error
					if err == errMachineReply || err == errPencilChanged || err == errInvalid || errors.As(err, &db) && strings.HasPrefix(db.SQLState, "23") {
						continue
					}
					return err
				}
				for _, call := range calls {
					if call.req.AgentId == req.AgentId && call.req.StartId == req.StartId && call.req.CallId != req.CallId && proto.Equal(call.req.GetAddUiFlow(), req.GetAddUiFlow()) {
						// The same operation may appear more than once. Resolve
						// aliases only after checking the original call receipts.
						call.recovered = reply
					}
				}
			}
		}
		if e := carryUIChecks(ctx, tx, j.repo, j, nil, nil, nil); e != nil {
			return e
		}
		return publishDesignSave(tx, target{repositoryID: j.repo})
	})
}

// The file digest proves the outcome of this exact request. Correct a
// refusal recorded during a retry, but leave a different request alone.
func restoreFlowReceipt(ctx context.Context, tx *store.Tx, req *pb.CallToolRequest, reply *pb.CallToolResponse) error {
	hash, err := link.ToolRequestHash(req)
	if err != nil {
		return err
	}
	data, err := proto.MarshalOptions{Deterministic: true}.Marshal(reply)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO tool_call_receipts(agent_id,start_id,call_id,request_sha256,reply)
 VALUES ($1,$2,$3,$4,$5) ON CONFLICT(agent_id,start_id,call_id) DO UPDATE SET reply=excluded.reply
 WHERE tool_call_receipts.request_sha256=excluded.request_sha256`, req.AgentId, req.StartId, req.CallId, hash, data)
	return err
}
