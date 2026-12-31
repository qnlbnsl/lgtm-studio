package designroom

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/designsession"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/state"
)

const (
	ProposalWait = 3 * time.Second
	maxDrawings  = 4
	idle         = 2 * time.Minute
	settle       = 750 * time.Millisecond
	maxDelay     = 10 * time.Second
)

var (
	changed   = &checkout.Error{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED, Detail: "The drawing changed."}
	busy      = &checkout.Error{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_BUSY, Detail: "The drawing is busy."}
	errHelper = errors.New("the drawing helper stopped")
)

type key struct{ Checkout, Path string }

func (k key) folder() string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(k.Checkout+"\x00"+k.Path)))
}

type Manager struct {
	locator checkout.Locator
	engine  *designsession.Manager
	root    string
	mu      sync.RWMutex
	active  map[key]*drawing
	life    context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

type drawing struct {
	key
	owner                    *Manager
	mu                       sync.Mutex // Serializes editor commands, log records and membership, never a stream write.
	worker                   *designsession.RoomWorker
	log                      journal
	members                  map[string]*Member
	used, first, last, check time.Time
	agents                   map[string]agentPresence
	fileOnly                 []byte
	closed                   bool
	fileInfo                 *linkv1.FileInfo
	wake                     chan struct{}
	resume                   chan struct{}
	waiters                  map[chan saveResult]uint64
}

type agentPresence struct {
	renewed, expires time.Time
}

type response struct {
	Result                               json.RawMessage
	Error                                string
	Corrected                            bool
	Snapshot, Update, Proposal, Document []byte
	Vector, Presence, Gone, Sync         []byte
	Refused                              v1.DesignRoomRefusalReason
}

type command map[string]any

func New(engine *designsession.Manager, locator checkout.Locator) *Manager {
	m := &Manager{engine: engine, locator: locator, root: filepath.Join(locator.StateDir, "design-rooms"),
		active: make(map[key]*drawing)}
	m.life, m.cancel = context.WithCancel(context.Background())
	m.wg.Add(1)
	go m.sweep()
	return m
}

func (m *Manager) Close() {
	m.mu.Lock()
	m.cancel()
	m.mu.Unlock()
	m.wg.Wait()
}

func (m *Manager) acquire(ctx context.Context, opened *checkout.Checkout, name string, save bool) (*drawing, error) {
	if checkout.ValidPath(name) != nil || !strings.EqualFold(path.Ext(name), ".fig") || !filepath.IsAbs(m.root) {
		return nil, changed
	}
	k := key{opened.Path, name}
	d, err := m.lockDrawing(ctx, k)
	if err != nil {
		return nil, err
	}
	d.used = time.Now()
	// The guarded write will check the disk. A save must never discard the
	// waiting edits and confirm an external replacement as their export.
	if save && d.worker != nil && !d.first.IsZero() {
		return d, nil
	}
	file, err := opened.ReadDesign(name)
	if err == nil && d.worker != nil && !bytes.Equal(d.log.disk, file.Info.Sha256) {
		d.stop()
		err = d.log.setAside()
	}
	if err == nil && d.worker == nil && !bytes.Equal(d.fileOnly, file.Info.Sha256) {
		d.fileOnly = nil
		// The drawing owns the opening. A disconnected caller must not
		// discard the work that another join is waiting for.
		err = d.start(file)
		if m.life.Err() != nil {
			err = m.life.Err()
		}
	}
	if err != nil {
		d.stop()
		d.mu.Unlock()
		return nil, err
	}
	d.fileInfo = file.Info
	if ctx.Err() != nil {
		d.mu.Unlock()
		return nil, ctx.Err()
	}
	return d, nil
}

func (m *Manager) lockDrawing(ctx context.Context, k key) (*drawing, error) {
	deadline := time.Now().Add(ProposalWait)
	for {
		m.mu.Lock()
		select {
		case <-m.life.Done():
			m.mu.Unlock()
			return nil, errHelper
		default:
		}
		d := m.active[k]
		if d == nil {
			if len(m.active) >= maxDrawings && !m.evictIdle() {
				m.mu.Unlock()
				if time.Now().After(deadline) {
					return nil, busy
				}
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-m.life.Done():
					return nil, errHelper
				case <-time.After(25 * time.Millisecond):
					continue
				}
			}
			d = &drawing{key: k, owner: m, log: journal{dir: filepath.Join(m.root, k.folder())},
				members: make(map[string]*Member), wake: make(chan struct{}, 1), waiters: make(map[chan saveResult]uint64)}
			m.active[k] = d
			m.wg.Add(1)
			go d.maintain()
		}
		m.mu.Unlock()
		d.mu.Lock()
		if ctx.Err() != nil {
			d.mu.Unlock()
			return nil, ctx.Err()
		}
		if !d.closed {
			return d, nil
		}
		// Maintenance retired this instance while we waited for its lock.
		d.mu.Unlock()
	}
}

// Called under the manager lock. Never wait for an active editor here.
func (m *Manager) evictIdle() bool {
	var dirty *drawing
	for k, d := range m.active {
		if !d.mu.TryLock() {
			continue
		}
		if len(d.members) == 0 && !d.first.IsZero() && !d.last.After(time.Now()) && (dirty == nil || k.Path < dirty.Path) {
			dirty = d
		}
		if len(d.members) == 0 && d.first.IsZero() && (d.worker != nil || d.fileOnly != nil) {
			d.closed = true
			d.stop()
			delete(m.active, k)
			d.mu.Unlock()
			return true
		}
		d.mu.Unlock()
	}
	if dirty != nil {
		dirty.requestSave()
	}
	return false
}

func (d *drawing) start(file *checkout.FileRead) error {
	dir := d.log.dir
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err := state.SyncDir(d.owner.locator.StateDir); err != nil {
		return err
	}
	if err := state.SyncDir(d.owner.root); err != nil {
		return err
	}
	owner, _ := json.Marshal(d.key)
	if err := state.WriteAtomic(dir, "owner", owner); err != nil {
		return err
	}
	d.log = journal{dir: dir, filename: path.Base(d.Path)}
	d.check = time.Now()
	updates, err := d.log.recover(file.Info.Sha256)
	if err != nil {
		return err
	}
	if d.log.saved == d.log.revision {
		if digest, _ := os.ReadFile(filepath.Join(dir, "oversize")); bytes.Equal(digest, file.Info.Sha256) {
			d.fileOnly = digest
			return nil
		}
	}
	d.worker, err = d.owner.engine.StartRoom()
	if err != nil {
		return err
	}
	if len(updates) == 0 {
		r, err := d.call(command{"op": "open", "data": file.Data, "name": path.Base(d.Path)})
		if r.Refused == v1.DesignRoomRefusalReason_DESIGN_ROOM_REFUSAL_REASON_TOO_LARGE {
			d.oversize(file.Info.Sha256)
			return nil
		}
		if err != nil || len(r.Snapshot) == 0 {
			return errHelper
		}
		d.log.generation = generationID()
		d.log.disk = file.Info.Sha256
		return d.log.checkpoint(r.Snapshot)
	}
	restored, err := d.call(command{"op": "restore", "data": updates[0]})
	if err != nil || restored.Refused != 0 {
		return errHelper
	}
	for _, data := range updates[1:] {
		r, err := d.call(command{"op": "replay", "data": data})
		if err != nil || r.Refused != 0 {
			return errHelper
		}
	}
	if d.log.saved < d.log.revision {
		d.first = time.Now()
	} else {
		_ = os.Remove(filepath.Join(dir, "dirty"))
	}
	return nil
}

// Cache only a positive size decision, never a timeout or a broken pipe.
// The checkout is a safe substitute only when it includes every edit.
func (d *drawing) oversize(digest []byte) {
	d.stop()
	if d.log.saved == d.log.revision {
		d.fileOnly = digest
		_ = state.WriteAtomic(d.log.dir, "oversize", digest)
	}
}

func (d *drawing) stop() {
	d.releaseWrite()
	d.completeSaves(errHelper)
	for _, member := range d.members {
		member.disconnect()
	}
	if d.worker != nil {
		d.worker.Close()
		d.worker = nil
	}
	d.agents = nil
	d.first = time.Time{}
}

func (d *drawing) call(req command) (response, error) {
	var r response
	if d.worker == nil {
		return r, errHelper
	}
	// Once on the pipe, only runner shutdown or a helper timeout can
	// interrupt a command shared by several members.
	ctx, cancel := context.WithTimeout(d.owner.life, 2*time.Minute)
	defer cancel()
	if err := d.worker.Exchange(ctx, req, &r); err != nil {
		d.stop()
		return response{}, errHelper
	}
	return r, nil
}

// A proposal is opaque to the runner. Bind it to this generation even if the
// checkout later returns to a file with the same contents.
type Proposal struct {
	Generation string
	FileBase   []byte
	Data       []byte
}

func (m *Manager) Prepare(ctx context.Context, opened *checkout.Checkout, req *linkv1.PrepareDesign) ([]byte, json.RawMessage, *Proposal, error) {
	d, err := m.acquire(ctx, opened, req.Path, req.Save)
	if err != nil {
		return nil, nil, nil, err
	}
	defer d.mu.Unlock()
	if d.fileOnly != nil {
		if req.Save {
			return d.fileOnly, nil, nil, nil
		}
		file, err := opened.ReadDesign(req.Path)
		if err != nil {
			return nil, nil, nil, err
		}
		base := file.Info.Sha256
		if !bytes.Equal(base, d.fileOnly) {
			return nil, nil, nil, changed
		}
		callCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		stop := context.AfterFunc(m.life, cancel)
		defer stop()
		result, doc, err := m.engine.Call(callCtx, d.key.folder(), file.Data, req.Actor, req.Tool, json.RawMessage(req.ArgumentsJson), req.BaseSha256)
		if errors.Is(err, designsession.ErrChanged) {
			return nil, nil, nil, changed
		}
		if len(req.BaseSha256) > 0 {
			base = req.BaseSha256
		}
		if err != nil || doc == nil {
			return base, result, nil, err
		}
		return base, result, &Proposal{FileBase: file.Info.Sha256, Data: doc}, nil
	}
	// Save carries no base digest. Remember which generation this actor
	// worked on even after maintenance retires the room or the runner restarts.
	binding := fmt.Sprintf("actor-%x", sha256.Sum256([]byte(req.Actor)))
	previous, err := os.ReadFile(filepath.Join(d.log.dir, binding))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil, err
	}
	if req.Save {
		if previous != nil && string(previous) != d.log.generation {
			return nil, nil, nil, changed
		}
		digest, err := d.flush(ctx)
		return digest, nil, nil, err
	}
	base := d.log.head
	if len(req.BaseSha256) != 0 {
		if len(req.BaseSha256) != 32 || !d.log.versions[[32]byte(req.BaseSha256)] {
			return nil, nil, nil, changed
		}
		base = req.BaseSha256
	}
	r, err := d.call(command{"op": "prepare", "actor": req.Actor, "actorName": req.ActorName, "tool": req.Tool, "arguments": json.RawMessage(req.ArgumentsJson), "canSave": len(req.BaseSha256) > 0})
	if err != nil {
		return nil, nil, nil, err
	}
	if err := d.publishPage(r); err != nil {
		return nil, nil, nil, err
	}
	if r.Error == "unsupported" {
		return base, nil, nil, designsession.ErrUnsupported
	}
	if r.Error != "" {
		return base, nil, nil, designsession.ToolError(r.Error)
	}
	if string(previous) != d.log.generation {
		if err := state.WriteAtomic(d.log.dir, binding, []byte(d.log.generation)); err != nil {
			return nil, nil, nil, err
		}
	}
	if len(r.Proposal) == 0 {
		if err := d.log.remember(base); err != nil {
			d.stop()
			return nil, nil, nil, err
		}
		return base, r.Result, nil, nil
	}
	return base, r.Result, &Proposal{Generation: d.log.generation, Data: r.Proposal}, nil
}

func (m *Manager) Commit(ctx context.Context, opened *checkout.Checkout, req *linkv1.CommitDesign, proposal *Proposal) error {
	d, err := m.acquire(ctx, opened, req.Path, false)
	if err != nil {
		return err
	}
	defer d.mu.Unlock()
	if proposal.FileBase != nil && bytes.Equal(proposal.FileBase, d.fileOnly) {
		// A new digest needs a new size decision on the next open.
		_, err := opened.WriteFile(&linkv1.WriteFile{Path: d.Path, BaseSha256: proposal.FileBase, Size: uint64(len(proposal.Data)), DesignFile: true}, proposal.Data)
		return err
	}
	// A commit can hold the server transaction needed by the retry.
	// Refuse an old proposal instead of waiting for the replacement.
	if d.resume != nil || d.fileOnly != nil || d.log.generation != proposal.Generation {
		return changed
	}
	r, err := d.call(command{"op": "commit", "data": proposal.Data})
	if err != nil {
		return err
	}
	if r.Error != "" {
		return designsession.ToolError(r.Error)
	}
	if err = d.accept(r, req.UpdatedSha256, nil); err != nil {
		return err
	}
	if len(r.Presence) > 0 {
		if d.agents == nil {
			d.agents = make(map[string]agentPresence)
		}
		now := time.Now()
		d.agents[req.Actor] = agentPresence{now, now.Add(time.Minute)}
		d.presence(r.Presence)
	}
	return nil
}

func (d *drawing) accept(r response, version []byte, sender *Member) error {
	if len(r.Update) == 0 && len(version) == 0 {
		return nil
	}
	if len(r.Update) > 0 && d.first.IsZero() {
		if err := state.WriteAtomic(d.log.dir, "dirty", nil); err != nil {
			d.stop()
			return err
		}
		d.first = time.Now()
	}
	if err := d.log.append(record{Update: r.Update, Version: version}); err != nil {
		d.stop()
		return err
	}
	if len(r.Update) == 0 {
		return nil
	}
	d.last = time.Now()
	frame := &v1.DesignRoomFrame{Kind: &v1.DesignRoomFrame_Edit{Edit: &v1.DesignRoomEdit{Data: r.Update}}}
	for _, p := range d.members {
		if p != sender || r.Corrected {
			p.offer(frame)
		}
	}
	return nil
}

// State outlives an idle editor. Resume interrupted saves on startup and
// remove state (including set-aside work) when the checkout is gone.
func (m *Manager) sweep() {
	defer m.wg.Done()
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		entries, _ := os.ReadDir(m.root)
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			dir := filepath.Join(m.root, entry.Name())
			b, err := os.ReadFile(filepath.Join(dir, "owner"))
			var k key
			if err != nil || json.Unmarshal(b, &k) != nil || k.folder() != entry.Name() {
				continue
			}
			m.mu.Lock()
			active := m.active[k] != nil
			m.mu.Unlock()
			if active {
				continue
			}
			opened, err := m.locator.Open(context.Background(), k.Checkout)
			if err != nil {
				m.mu.Lock()
				if m.active[k] == nil && m.removed(k.Checkout) {
					_ = os.RemoveAll(dir)
				}
				m.mu.Unlock()
				continue
			}
			if _, err = os.Stat(filepath.Join(dir, "dirty")); err == nil {
				if d, err := m.acquire(context.Background(), opened, k.Path, false); err == nil {
					d.mu.Unlock()
				}
			}
			opened.Close()
		}
		select {
		case <-m.life.Done():
			return
		case <-ticker.C:
		}
	}
}

// A failed Git command by itself is not evidence that work may be deleted.
func (m *Manager) removed(folder string) bool {
	if _, err := os.Stat(filepath.Join(folder, ".git")); errors.Is(err, os.ErrNotExist) {
		return true
	}
	return state.CheckoutPlace(m.locator.Workspace, folder) == state.PlaceUnknown &&
		!state.RepositorySaved(m.locator.StateDir, folder)
}

// The editor drops an awareness client after 30 seconds without a heartbeat.
func (d *drawing) refreshAgents(now time.Time, ended string) {
	for actor, p := range d.agents {
		leave := actor == ended || !now.Before(p.expires)
		if !leave && now.Sub(p.renewed) < 10*time.Second {
			continue
		}
		r, err := d.call(command{"op": "agent", "actor": actor, "leave": leave})
		if err != nil {
			return
		}
		if leave {
			delete(d.agents, actor)
		} else {
			p.renewed = now
			d.agents[actor] = p
		}
		d.presence(r.Presence)
	}
}

func (m *Manager) EndAgent(actor string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.life.Err() != nil {
		return
	}
	for _, d := range m.active {
		// Never hold up an agent release behind an open or an export.
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			d.mu.Lock()
			defer d.mu.Unlock()
			if _, ok := d.agents[actor]; ok {
				d.refreshAgents(time.Now(), actor)
			}
		}()
	}
}

func (d *drawing) maintain() {
	defer d.owner.wg.Done()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		shutdown, urgent := false, false
		select {
		case <-d.owner.life.Done():
			shutdown = true
		case <-d.wake:
			urgent = true
		case <-ticker.C:
		}
		d.mu.Lock()
		// An interrupted save resumes from the durable log on startup.
		if !shutdown && d.worker != nil {
			d.refreshAgents(time.Now(), "")
			requested := urgent && (len(d.waiters) > 0 || len(d.members) == 0)
			if !d.first.IsZero() && (requested || time.Since(d.last) >= settle || time.Since(d.first) >= maxDelay) {
				d.save()
			}
			if d.worker != nil && time.Since(d.check) >= 3*time.Second {
				d.check = time.Now()
				d.inspect()
			}
		}
		if !shutdown && d.worker != nil && d.log.needsCheckpoint() {
			r, err := d.call(command{"op": "snapshot"})
			if err != nil || len(r.Snapshot) == 0 || d.log.checkpoint(r.Snapshot) != nil {
				d.stop()
			}
		}
		if shutdown || (d.worker == nil && d.fileOnly == nil) || (len(d.members) == 0 && d.first.IsZero() && time.Since(d.used) > idle) {
			d.closed = true
			d.stop()
			d.owner.mu.Lock()
			if d.owner.active[d.key] == d {
				delete(d.owner.active, d.key)
			}
			d.owner.mu.Unlock()
			d.mu.Unlock()
			return
		}
		d.mu.Unlock()
	}
}

func (d *drawing) inspect() {
	opened, err := d.owner.locator.Open(context.Background(), d.Checkout)
	if err != nil {
		d.stop()
		if d.owner.removed(d.Checkout) {
			_ = os.RemoveAll(d.log.dir)
		}
		return
	}
	defer opened.Close()
	info, err := os.Lstat(filepath.Join(opened.Path, filepath.FromSlash(d.Path)))
	if err != nil || !info.Mode().IsRegular() || d.fileInfo == nil || uint64(info.Size()) != d.fileInfo.Size || !info.ModTime().Equal(d.fileInfo.ModifiedAt.AsTime()) {
		file, err := opened.ReadDesign(d.Path)
		if err != nil {
			d.stop()
			return
		}
		if !bytes.Equal(file.Info.Sha256, d.log.disk) {
			d.stop()
			_ = d.log.setAside()
			return
		}
		d.fileInfo = file.Info
	}
	_, _ = d.call(command{"op": "ping"})
}

type saveResult struct {
	digest []byte
	err    error
}

func (d *drawing) requestSave() {
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// Only maintenance exports. Wait for the revision at entry, even if more
// edits arrive while the exporter runs.
func (d *drawing) flush(ctx context.Context) ([]byte, error) {
	if d.log.saved == d.log.revision {
		if err := d.log.remember(d.log.disk); err != nil {
			d.stop()
			return nil, err
		}
		return d.log.disk, nil
	}
	reply := make(chan saveResult, 1)
	d.waiters[reply] = d.log.revision
	d.requestSave()
	d.mu.Unlock()
	var result saveResult
	select {
	case result = <-reply:
	case <-ctx.Done():
		result.err = ctx.Err()
	}
	d.mu.Lock()
	delete(d.waiters, reply)
	return result.digest, result.err
}

func (d *drawing) completeSaves(err error) {
	for reply, target := range d.waiters {
		if err != nil || target <= d.log.saved {
			reply <- saveResult{d.log.disk, err}
			delete(d.waiters, reply)
		}
	}
}

// Only encoding the Yjs checkpoint needs the live helper. A separate process
// does layout and export while the next edits enter the log.
func (d *drawing) save() {
	ctx, cancel := context.WithTimeout(d.owner.life, 2*time.Minute)
	defer cancel()
	r, err := d.call(command{"op": "snapshot"})
	if err != nil || len(r.Snapshot) == 0 {
		d.stop()
		return
	}
	revision, worker := d.log.revision, d.worker
	d.mu.Unlock()
	saver, err := d.owner.engine.StartRoom()
	var result response
	if err == nil {
		err = saver.Exchange(ctx, command{"op": "export", "data": r.Snapshot}, &result)
		saver.Close()
	}
	d.mu.Lock()
	if d.worker != worker || d.owner.life.Err() != nil {
		return
	}
	if err == nil && len(result.Document) == 0 {
		err = errHelper
	}
	if err == nil {
		err = d.write(ctx, result.Document, revision)
	}
	if err != nil {
		d.completeSaves(err)
		if d.worker == nil {
			return
		}
		if checkout.AsCallError(err).Kind == linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED {
			d.stop()
			_ = d.log.setAside()
			return
		}
		slog.Warn("design_save_failed", "file", path.Base(d.Path), "kind", checkout.AsCallError(err).Kind)
		d.first = time.Now()
		d.last = d.first.Add(3 * time.Second)
		d.broadcast(&v1.DesignRoomFrame{Kind: &v1.DesignRoomFrame_SaveFailed{SaveFailed: &v1.DesignRoomSaveFailed{}}})
		return
	}
	d.completeSaves(nil)
	if revision == d.log.revision {
		d.first = time.Time{}
		_ = os.Remove(filepath.Join(d.log.dir, "dirty"))
		d.broadcast(&v1.DesignRoomFrame{Kind: &v1.DesignRoomFrame_Saved{Saved: &v1.DesignRoomSaved{Sha256: d.log.disk}}})
	}
}

func (d *drawing) write(ctx context.Context, document []byte, revision uint64) error {
	opened, err := d.owner.locator.Open(ctx, d.Checkout)
	if err != nil {
		return err
	}
	defer opened.Close()
	digest := sha256.Sum256(document)
	if err = d.log.append(record{Saving: digest[:], Saved: revision}); err != nil {
		d.stop()
		return err
	}
	_, err = opened.WriteFile(&linkv1.WriteFile{Path: d.Path, BaseSha256: d.log.disk, Size: uint64(len(document)), DesignFile: true}, document)
	if err != nil {
		return err
	}
	d.fileInfo = nil // Refresh from a verified read after the guarded replacement.
	saved := record{Disk: digest[:], Saved: revision}
	for _, target := range d.waiters {
		if target <= revision {
			saved.Versions = [][]byte{digest[:]}
			break
		}
	}
	if err = d.log.append(saved); err != nil {
		d.stop()
	}
	return err
}
