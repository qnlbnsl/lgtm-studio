package mockups

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

// The plan remains immutable for the last authorization, while job receives
// browser pixels and the editor's saved placement identifiers.
type uiPart struct {
	replay  *uiReplay
	redraw  *uiRedraw
	fonts   json.RawMessage // Union for the editor only, on the first part.
	index   int
	req     *pb.CallToolRequest
	c       caller
	plan    *uiJob
	job     uiJob
	pending bool
	drawing uiDrawing
	reply   *pb.CallToolResponse
	err     error
}

type uiBatch struct {
	Action string
	Check  bool
	Jobs   []uiJob
}
type uiBatchResult struct {
	RetryPrefix int
	NextError   string
	Drawings    []uiDrawing
	Checks      []json.RawMessage
	Unchanged   []string
	Moved       map[string][]string
}

const (
	captureLimit = 32
	checkLimit   = 64
)

// Keep the primary faces in capture order. A "from" entry is a fallback
// for a particular family and style. Two subsets from the same face can
// contain different characters, so deduplicate only complete entries.
type uiFonts struct {
	primary []string
	pieces  map[string]bool
	faces   []json.RawMessage
	size    int
}

func (f *uiFonts) add(data json.RawMessage, room int) bool {
	var faces []json.RawMessage
	if len(data) > 0 && json.Unmarshal(data, &faces) != nil {
		return false
	}
	var primary []string
	var extra []json.RawMessage
	size := f.size
	added := map[string]bool{}
	for _, face := range faces {
		var meta struct{ From string }
		if json.Unmarshal(face, &meta) != nil {
			return false
		}
		if meta.From == "" {
			primary = append(primary, string(face))
			if f.pieces == nil {
				size += len(face) + 1
			}
		} else if !f.pieces[string(face)] && !added[string(face)] {
			added[string(face)] = true
			extra = append(extra, face)
			size += len(face) + 1
		}
	}
	if size > room || f.pieces != nil && !slices.Equal(primary, f.primary) {
		return false
	}
	if f.pieces == nil {
		f.pieces = map[string]bool{}
		f.primary = primary
		f.faces = make([]json.RawMessage, 0, len(faces))
		for _, face := range primary {
			f.faces = append(f.faces, json.RawMessage(face))
		}
	}
	for _, face := range extra {
		f.pieces[string(face)] = true
		f.faces = append(f.faces, face)
	}
	f.size = size
	return true
}

// Four live browser requests leave room for other preview work. The runner
// additionally limits CPU-bound comparison work to two processes.
func parallelUI(parts []uiPart, run func(*uiPart)) {
	var wg sync.WaitGroup
	for i := range parts {
		wg.Go(func() { run(&parts[i]) })
	}
	wg.Wait()
}

// Keep a newly drawn master and any of its pages in separate turns. The
// latter must see the former's actual check result before being eligible.
func (s *Service) planGroup(ctx context.Context, l *uiList) ([]uiPart, error) {
	start := l.done()
	capture := l.input.States[start].Script != nil
	parts := make([]uiPart, 0, checkLimit)
	budget := time.Now().Add(45 * time.Second)
	var fonts uiFonts
	size := 0
	limit := checkLimit
	if capture {
		limit = captureLimit
	}
	if l.boundary > 0 {
		limit = min(limit, l.boundary)
	}
	if l.progress.Limit > 0 {
		limit = min(limit, l.progress.Limit)
	}
	if l.progress.Retries > 0 {
		limit = 1
	}
	for index := start; index < min(start+limit, len(l.input.States)); index++ {
		if _, ok := l.completed[index]; ok {
			break
		}
		if len(parts) > 0 && slices.ContainsFunc(parts, func(p uiPart) bool { return slices.Contains(l.progress.Requires[l.input.States[index].Key], p.job.Key) }) {
			break
		}
		var p uiPart
		reply, err := s.listOperation(ctx, l, index, l.input.States[index].Script == nil, &p)
		if err != nil {
			return nil, err
		}
		if reply.GetCaptureUiPage() != nil && l.role != "builder" {
			if len(parts) > 0 && capture {
				break
			}
			capture = false
			reply, err = s.listOperation(ctx, l, index, true, &p)
			if err != nil {
				return nil, err
			}
		}
		if !capture && p.req.GetCaptureUiPage() != nil {
			break
		}
		if reply != nil || capture && p.pending {
			if len(parts) > 0 {
				break
			}
			// An interrupted save has its own staged snapshot. Recover that
			// receipt before accepting another edit, without drawing it again.
			return nil, s.resumeItem(ctx, l, index, capture)
		}
		if len(parts) > 0 {
			first := parts[0].plan
			if p.plan.Path != first.Path || p.plan.owner != first.owner || p.plan.Kind != first.Kind || p.plan.machine != first.machine {
				break
			}
		}
		parts = append(parts, p)
	}

	// A wave never crosses a dependency boundary. Drop an oversized
	// suffix before sending any arguments to the editor.
	for at := 0; at < len(parts); at += 4 {
		end := min(at+4, len(parts))
		if capture {
			parallelUI(parts[at:end], func(p *uiPart) {
				saved, e := s.captureUI(ctx, p.plan, p.c, l.role, p.req)
				if e != nil {
					p.err = e
					return
				}
				p.err = p.job.useCapture(saved)
			})
		}
		for i := at; i < end; i++ {
			p := &parts[i]
			if i == 0 && p.err != nil {
				if errors.Is(p.err, errUIOffline) || ctx.Err() != nil {
					return nil, p.err
				}
				l.record(p.job.Key, previewUnavailable(p.err.Error()))
				return nil, nil
			}
			size += len(p.job.Capture.Spec) + len(p.job.Capture.State)
			if p.err != nil || !fonts.add(p.job.Capture.Fonts, uiBytes-size) {
				if i == 0 {
					return nil, errInvalid
				}
				parts = parts[:i]
				break
			}
		}
		if time.Now().After(budget) {
			parts = parts[:min(end, len(parts))]
			break
		}
	}
	if len(parts) > 0 {
		merged, err := json.Marshal(fonts.faces)
		if err != nil {
			return nil, err
		}
		parts[0].fonts = merged
	}
	return parts, nil
}

var errUIRecheck = errors.New("The drawing changed during a list check.")

func (s *Service) groupTurn(ctx context.Context, l *uiList) error {
	if l.staged > 0 {
		return s.recoverGroup(ctx, l)
	}
	parts, err := s.planGroup(ctx, l)
	if err != nil || len(parts) == 0 {
		return err
	}
	unlock, err := s.lockUI(ctx, parts[0].plan)
	if err != nil {
		return err
	}
	defer unlock()
	// Keep the browser captures, but rebuild the drawing and its checks from
	// the new checkout. A refused upload installed none of its staged intents.
	for attempt := 1; ; attempt++ {
		err = s.drawGroup(ctx, l, parts, unlock)
		if !errors.Is(err, errUIWriteChanged) || attempt+l.progress.Retries >= uiWriteAttempts {
			return err
		}
		if err = s.options.Store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			for i := range parts {
				p := &parts[i]
				if p.job.pending != nil {
					if e := swapUIIntent(ctx, tx, p.c.repositoryID, p.job.Key, p.job.pending, nil); e != nil {
						return e
					}
				}
			}
			return l.setStaged(ctx, tx, 0)
		}); err != nil {
			return err
		}
		for i := range parts {
			parts[i].job.pending = nil
			parts[i].reply = nil
		}
	}
}

func (s *Service) drawGroup(ctx context.Context, l *uiList, parts []uiPart, unlock func()) error {
	start := l.done()
	capture := parts[0].plan.Action == "capture"
	base, err := s.uiDocument(ctx, parts[0].plan)
	if !capture && drawingKnown(err) {
		first := &parts[0]
		if e := s.invalidateUI(ctx, first.c, l.role, first.req, first.plan, base); e != nil {
			return e
		}
	}
	if err != nil {
		return err
	}
	if capture {
		for i := range parts {
			if err := s.planRedraw(ctx, &parts[i].job, base); err != nil {
				return err
			}
		}
	} else {
		if err := s.beginGroupCheck(ctx, l, parts, base); err != nil {
			return err
		}
	}
	// Final checks always replay the selected preview. Start these reads
	// beside the independent editor render and join before comparing.
	var live []uiReplay
	var replays sync.WaitGroup
	if !capture && l.input.Preview != "" {
		live = make([]uiReplay, len(parts))
		reads := parts
		readCtx, cancel := context.WithCancel(ctx)
		defer func() { cancel(); replays.Wait() }()
		replays.Go(func() {
			for i := 0; i < len(reads) && readCtx.Err() == nil; i += 4 {
				parallelUI(reads[i:min(i+4, len(reads))], func(p *uiPart) {
					live[p.index-start] = s.replayUI(readCtx, p.plan)
				})
			}
		})
	}
	// Nothing reached the checkout. Persist a smaller prefix for the
	// next turn so even a slow failing editor cannot monopolize the file.
	result, updated, err := s.renderGroup(ctx, parts, base, capture, l.role != "builder")
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, errUIWriteChanged) || errors.Is(err, errUIOffline) || errors.Is(err, errEditorWait) || errors.Is(err, errDrawingSetup) || errors.Is(err, errUIUnapproved) {
			return err
		}
		if len(parts) > 1 {
			l.progress.Limit = len(parts) / 2
		} else if errors.Is(err, errPencilUnavailable) {
			// A single state may still recover on a fresh worker.
			return err
		} else {
			l.record(parts[0].job.Key, previewUnavailable(err.Error()))
		}
		return nil
	}
	if result.RetryPrefix > 0 {
		l.progress.Limit = result.RetryPrefix
		return nil
	}
	if capture {
		parts = parts[:len(result.Drawings)]
		if len(parts) == 0 {
			l.record(l.input.States[start].Key, previewUnavailable(result.NextError))
			return nil
		}
		for i := range parts {
			parts[i].drawing = result.Drawings[i]
		}
		parts[0].drawing.Moved = result.Moved
		if err = s.saveGroup(ctx, l, parts, base, updated, result.Unchanged, false); err != nil {
			return err
		}
		if len(updated) > 0 {
			base = updated
		}
	}
	if l.role != "builder" {
		parts = parts[:len(result.Checks)]
		if capture && len(parts) > 0 {
			if err := s.prepareCapturedChecks(ctx, l, parts, base); err != nil {
				return err
			}
		}
	}
	// After two interrupted rounds serialize the remaining checks with
	// saves, even if the list yields or the worker restarts.
	locked := l.progress.DrawingChanges >= 2
	if !locked {
		unlock()
	}
	replays.Wait()
	if err := s.checkGroup(ctx, l, parts, base, result.Checks, live, locked); err != nil {
		return err
	}
	if result.NextError != "" && len(parts) == len(result.Drawings) {
		l.record(l.input.States[l.done()].Key, previewUnavailable(result.NextError))
	}
	return nil
}

func (s *Service) beginGroupCheck(ctx context.Context, l *uiList, parts []uiPart, base []byte) error {
	return s.options.Store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		keys := make([]string, 0, len(parts))
		for _, p := range parts {
			if p.reply != nil {
				continue
			}
			if e := revalidateUISave(ctx, tx, p.c, l.role, p.req, p.plan, &p.job); e != nil {
				return e
			}
			keys = append(keys, p.job.Key)
		}
		return clearUIChecks(ctx, tx, parts[0].c.repositoryID, keys, base)
	})
}

func (s *Service) prepareCapturedChecks(ctx context.Context, l *uiList, parts []uiPart, base []byte) error {
	for i := range parts {
		p := &parts[i]
		if p.reply != nil {
			continue
		}
		var fresh uiPart
		reply, e := s.listOperation(ctx, l, p.index, true, &fresh)
		if e != nil {
			return e
		}
		if reply != nil {
			p.reply = reply
			continue
		}
		if fresh.job.Node != p.drawing.Node || fresh.job.Path != p.job.Path || fresh.job.owner != p.job.owner || fresh.job.launch != p.job.launch ||
			!maps.Equal(fresh.job.Masters, p.job.Masters) || !maps.Equal(fresh.job.Links, p.job.Links) {
			return errUIScope
		}
		// The live browser already ran this exact script on the same launch.
		// Still run all link checks against the new capture and destinations.
		if (p.drawing.Redrawn || p.drawing.Reused) && p.job.Redraw != nil && fresh.job.Capture.Preview == p.job.Capture.Preview {
			saved, err := json.Marshal(p.job.Capture)
			if err == nil && sha256.Sum256(saved) == fresh.job.captureHash {
				fresh.replay = &uiReplay{capture: fresh.job.Capture}
				fresh.replay.capture.comparator = p.job.Capture.comparator
				fresh.redraw = p.job.Redraw
			}
		}
		*p = fresh
	}
	return s.beginGroupCheck(ctx, l, parts, base)
}

func (s *Service) checkGroup(ctx context.Context, l *uiList, parts []uiPart, base []byte, checks []json.RawMessage, live []uiReplay, locked bool) error {
	start := l.done()
	if l.role == "builder" {
		for _, p := range parts {
			l.record(p.job.Key, p.reply)
		}
		return nil
	}
	// Yield while the browser starts. The first completed comparison
	// takes the file back for the rest of this turn, across all waves.
	var unlock func()
	defer func() {
		if unlock != nil {
			unlock()
		}
	}()
	var once sync.Once
	var lockErr error
	publish := func() error {
		once.Do(func() { unlock, lockErr = s.lockUI(ctx, parts[0].plan) })
		return lockErr
	}
	limits := make(chan struct{}, 4)
	for at := 0; at < len(parts); at += 4 {
		wave := parts[at:min(at+4, len(parts))]
		parallelUI(wave, func(p *uiPart) {
			if p.reply == nil {
				replay := p.replay
				if live != nil {
					replay = &live[p.index-start]
				}
				p.reply, p.err = s.finishUICheck(ctx, p.c, l.role, p.req, p.plan, base, checks[p.index-start], checkOrigin{list: l.id, index: p.index, replay: replay, redraw: p.redraw, slots: limits, locked: locked, publish: publish})
			}
		})
		for _, p := range wave {
			if p.err != nil {
				return p.err
			}
			l.record(p.job.Key, p.reply)
		}
	}
	return nil
}

func (s *Service) resumeItem(ctx context.Context, l *uiList, index int, capture bool) error {
	reply, err := s.listOperation(ctx, l, index, !capture, nil)
	if err == nil && capture && reply.GetRefusal() == nil && l.role != "builder" {
		// Check the recovered receipt through the normal group path. This
		// keeps the answer in the same transaction as its evidence.
		return nil
	}
	if err == nil {
		l.record(l.input.States[index].Key, reply)
	}
	return err
}

func (s *Service) renderGroup(ctx context.Context, parts []uiPart, base []byte, capture, check bool) (uiBatchResult, []byte, error) {
	batch := uiBatch{Action: parts[0].job.Action, Check: check}
	for _, part := range parts {
		job := part.job
		job.Capture.Fonts = part.fonts
		job.Capture.Browser = nil
		if job.Flow != nil {
			job.Capture = uiCapture{}
		}
		batch.Jobs = append(batch.Jobs, job)
	}
	var result uiBatchResult
	args, e := json.Marshal(batch)
	if e != nil || len(args) > uiBytes {
		return result, nil, errInvalid
	}
	raw, updated, e := s.renderDrawing(ctx, &parts[0].job, base, args, capture)
	if e != nil {
		return result, nil, e
	}
	if json.Unmarshal(raw, &result) != nil || !capture && (updated != nil || result.NextError != "") {
		return result, nil, errMachineReply
	}
	n := len(parts)
	if batch.Action == "flow" {
		if len(result.Drawings) != n {
			return result, nil, errMachineReply
		}
		saved := false
		for i, d := range result.Drawings {
			if d.Error != "" {
				continue
			}
			if !d.validIdentity(parts[i].plan) || d.Snapshot == "" || d.Preserved {
				return result, nil, errMachineReply
			}
			saved = true
		}
		if saved != (len(updated) > 0) {
			return result, nil, errMachineReply
		}
		return result, updated, nil
	}
	if result.RetryPrefix != 0 {
		if !capture || updated != nil || result.RetryPrefix < 1 || result.RetryPrefix >= n || len(result.Drawings)+len(result.Checks) != 0 {
			return result, nil, errMachineReply
		}
		return result, nil, nil
	}
	if capture {
		if len(result.Drawings) > n || result.NextError != "" && len(result.Drawings) >= n {
			return result, nil, errMachineReply
		}
		n = len(result.Drawings)
	}
	if n == 0 && (result.NextError == "" || updated != nil) || check && (len(result.Checks) > n || n > 0 && len(result.Checks) == 0) {
		return result, nil, errMachineReply
	}
	if capture {
		seen := map[string]bool{}
		for i, d := range result.Drawings {
			if d.Node == "" || seen[d.Node] || !d.validIdentity(&parts[i].job) || d.Snapshot == "" || !d.Preserved && !d.Reused && len(updated) == 0 {
				return result, nil, errMachineReply
			}
			seen[d.Node] = true
		}
	}
	return result, updated, nil
}

func recreatedScreenNotice(ctx context.Context, tx *store.Tx, repo string, j *uiJob) (*pb.CallToolResponse, error) {
	// Recreating a deleted frame drops all its outgoing clicks. Keep
	// the repair notice in the receipt, even if the sweep restarts.
	var data []byte
	if e := tx.QueryRow(ctx, "SELECT capture FROM ui_items WHERE repository_id=$1 AND item_key=$2", repo, j.Key).Scan(&data); e != nil {
		return nil, e
	}
	var previous uiCapture
	if json.Unmarshal(data, &previous) != nil {
		return nil, errUIScope
	}
	names := previous.clickTargets(nil)
	var lost []string
	for _, links := range []map[string]string{j.Links, j.Deferred} {
		for id := range links {
			if name := names[id].name; name != "" {
				lost = append(lost, name)
			} else {
				lost = append(lost, id)
			}
		}
	}
	slices.Sort(lost)
	return previewUnavailable(lostLinkNotice(lost)), nil
}

func lostLinkNotice(lost []string) string {
	const prefix = "Studio recreated the missing screen. Use add_ui_flow to restore clicks from "
	n := len(prefix)
	for i, name := range lost {
		n += len(name) + 2
		if n > 1000 {
			suffix := fmt.Sprintf("%d more.", len(lost)-i)
			if i == 0 {
				return prefix + suffix
			}
			return prefix + strings.Join(lost[:i], ", ") + " and " + suffix
		}
	}
	return prefix + strings.Join(lost, ", ") + "."
}

// A late capture must not commit its intents or receipts to a successor's list.
func (l *uiList) setStaged(ctx context.Context, tx *store.Tx, count int) error {
	tag, err := tx.Exec(ctx, "UPDATE ui_lists SET staged=$2 WHERE id=$1 AND start_id=$3 AND call_id=$4 AND status='queued'", l.id, count, l.start, l.call)
	if err == nil && tag.RowsAffected() != 1 {
		return errListStopped
	}
	return err
}

// Each item has an intent and receipt. All receipts, item records and the
// single conditional file replacement share the same commit boundary.
func (s *Service) saveGroup(ctx context.Context, l *uiList, parts []uiPart, base, updated []byte, unchanged []string, recovered bool) error {
	first := &parts[0]
	repo := first.c.repositoryID
	digest := updated
	if len(updated) > 0 {
		for i := range parts {
			p := &parts[i]
			intent, e := uiIntent(p.req, p.plan, &p.job, p.drawing, digest[:])
			if e != nil {
				return e
			}
			p.job.pending = intent
		}
		// Install all intents and their extent together. A restart cannot
		// mistake a partially staged group for an installed document.
		if err := s.options.Store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			for i := range parts {
				p := &parts[i]
				if e := revalidateUISave(ctx, tx, p.c, l.role, p.req, p.plan, &p.job); e != nil {
					return e
				}
				if e := swapUIIntent(ctx, tx, repo, p.job.Key, nil, p.job.pending); e != nil {
					return e
				}
			}
			return l.setStaged(ctx, tx, len(parts))
		}); err != nil {
			return err
		}
	}
	return s.options.Store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if _, e := resolveTarget(ctx, tx, target{repositoryID: repo}, true); e != nil {
			return e
		}
		fresh, e := toolCaller(ctx, tx, l.machine, l.agent)
		if e != nil || fresh != first.c {
			return errUIScope
		}
		for i := range parts {
			p := &parts[i]
			if e := revalidateUISave(ctx, tx, p.c, l.role, p.req, p.plan, &p.job); e != nil {
				return e
			}
		}
		for i := range parts {
			p := &parts[i]
			if p.drawing.Recreated && len(p.job.Links)+len(p.job.Deferred) > 0 {
				p.reply, e = recreatedScreenNotice(ctx, tx, repo, &p.job)
				if e != nil {
					return e
				}
			}
			reply, e := saveUIDrawing(ctx, tx, repo, &p.job, p.drawing)
			if e != nil {
				return e
			}
			if p.reply != nil {
				reply = p.reply
			}
			if proto.Size(reply) > 60<<10 {
				return errInvalid
			}
			hash, e := link.ToolRequestHash(p.req)
			if e != nil {
				return e
			}
			if e = link.SaveToolReceipt(ctx, tx, p.req, hash, reply); e != nil {
				return e
			}
			if e = swapUIIntent(ctx, tx, repo, p.job.Key, p.job.pending, nil); e != nil {
				return e
			}
		}
		if e = l.setStaged(ctx, tx, 0); e != nil {
			return e
		}
		if recovered {
			if e := carryUIChecks(ctx, tx, repo, first.plan, nil, nil, nil); e != nil {
				return e
			}
			return publishDesignSave(tx, target{repositoryID: repo})
		}
		if len(updated) == 0 {
			return nil
		}
		return s.writeUIGroup(ctx, tx, first, base, updated, digest[:], unchanged)
	})
}

// Capture lists and link calls share the same conditional replacement.
// Publish only once for the file, including after a lost acknowledgement.
func (s *Service) writeUIGroup(ctx context.Context, tx *store.Tx, first *uiPart, base, updated, digest []byte, unchanged []string, otherKeys ...string) error {
	repo := first.c.repositoryID
	if e := carryUIChecks(ctx, tx, repo, first.plan, base, digest, unchanged, otherKeys...); e != nil {
		return e
	}
	if e := publishDesignSave(tx, target{repositoryID: repo}); e != nil {
		return e
	}
	switch s.applyDrawing(ctx, tx, &first.job, first.req, base, updated) {
	case http.StatusNoContent:
		return nil
	case http.StatusPreconditionFailed:
		return errUIWriteChanged
	case http.StatusBadGateway:
		// A fast reconnect may let us confirm the whole group immediately.
		if actual, e := s.uiFileDigest(ctx, first.plan); e == nil && bytes.Equal(actual, digest) {
			return nil
		}
		return errUIUnconfirmed
	default:
		return errPencilChanged
	}
}

// Recover the entire uncertain write before another team changes the file.
// Without an exact digest match, keep the per-item edit guards for a normal
// retry. A changed preview or a changed assignment never inherits a receipt.
func (s *Service) recoverGroup(ctx context.Context, l *uiList) error {
	parts := make([]uiPart, l.staged)
	abandon := func() error {
		return s.options.Store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			return l.setStaged(ctx, tx, 0)
		})
	}
	for i := range parts {
		reply, err := s.listOperation(ctx, l, l.done()+i, false, &parts[i])
		if err != nil {
			return err
		}
		if reply != nil || !parts[i].pending {
			return abandon()
		}
	}
	first := parts[0].plan
	unlock, err := s.lockUI(ctx, first)
	if err != nil {
		return err
	}
	defer unlock()
	base, err := s.uiFileDigest(ctx, first)
	if err != nil {
		return err
	}
	for i := range parts {
		p := &parts[i]
		drawing, ok, e := s.recoverUIDrawing(ctx, p.c, p.req, &p.job, base)
		if e != nil {
			return e
		}
		if !ok || p.job.Path != first.Path || p.job.owner != first.owner {
			return abandon()
		}
		p.drawing = drawing
	}
	return s.saveGroup(ctx, l, parts, base, nil, nil, true)
}
