package designroom

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/designsession"
)

type fixture struct {
	t *testing.T
	*Manager
	opened *checkout.Checkout
	file   string
	seed   []byte
}

func start(t *testing.T) *fixture {
	t.Helper()
	worker := os.Getenv("LGTM_TEST_OPENPENCIL_WORKER")
	if worker == "" {
		t.Skip("Set LGTM_TEST_OPENPENCIL_WORKER to the installed helper")
	}
	engine := designsession.New([]string{worker})
	t.Cleanup(func() { engine.Close() })
	locator := checkout.Locator{Workspace: t.TempDir(), StateDir: t.TempDir()}
	root := filepath.Join(locator.Workspace, "repo")
	if out, err := exec.Command("git", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	opened, err := locator.Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { opened.Close() })
	name := "../../../../design/lgtm.fig"
	if t.Name() == "TestMeasure" {
		name = os.Getenv("ROOM_FIXTURE")
	}
	seed, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t, New(engine, locator), opened, filepath.Join(root, "shop.fig"), seed}
	t.Cleanup(func() { f.Close() })
	if err = os.WriteFile(f.file, seed, 0600); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) join(n int) (*Member, string, []byte) {
	f.t.Helper()
	p, err := f.Join(f.t.Context(), f.opened, &linkv1.JoinDesignRoom{Path: "shop.fig", MemberId: fmt.Sprint(n), ReadOnly: n == 8})
	if err != nil {
		f.t.Fatal(err)
	}
	w := receive(f.t, p).GetWelcome()
	vector := receive(f.t, p).GetStateVector()
	if w.GetFileName() != "shop.fig" || len(vector) == 0 || w.ReadOnly != (n == 8) {
		f.t.Fatal(w)
	}
	return p, w.Generation, vector
}

func receive(t *testing.T, p *Member) *v1.DesignRoomFrame {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	r := p.Receive(ctx)
	if r == nil {
		t.Fatal("missing frame")
	}
	return r
}

func (f *fixture) tool(tool string, base []byte) ([]byte, string) {
	f.t.Helper()
	req := &linkv1.PrepareDesign{Path: "shop.fig", Actor: "Agent", Tool: tool, ArgumentsJson: "{}", BaseSha256: base}
	if tool == "create_page" {
		req.ArgumentsJson = `{"name":"New page"}`
	}
	b, result, proposal, err := f.Prepare(f.t.Context(), f.opened, req)
	if err != nil {
		f.t.Fatal(err)
	}
	if proposal == nil {
		return b, string(result)
	}
	version := sha256.Sum256(proposal.Data)
	err = f.Commit(f.t.Context(), f.opened, &linkv1.CommitDesign{Path: req.Path, Actor: req.Actor, BaseSha256: b, UpdatedSha256: version[:]}, proposal)
	if err != nil {
		f.t.Fatal(err)
	}
	return version[:], string(result)
}

func (f *fixture) crash(p *Member) {
	d := p.drawing
	d.mu.Lock()
	d.stop() // Kill the real process before a save, without draining the room.
	d.mu.Unlock()
	f.Close()
	f.Manager = New(f.engine, f.locator)
}

// A Yjs V2 update from an independent editor setting meta.name to Draft.
func edit() *v1.DesignRoomFrame {
	data := []byte{0, 0, 2, 146, 19, 0, 0, 1, 40, 11, 8, 109, 101, 116, 97, 110, 97, 109, 101, 68, 0, 1, 1, 0, 1, 1, 1, 1, 0, 119, 5, 68, 114, 97, 102, 116, 0}
	return &v1.DesignRoomFrame{Kind: &v1.DesignRoomFrame_Edit{Edit: &v1.DesignRoomEdit{Number: 1, Data: data}}}
}

func TestRecovery(t *testing.T) {
	f := start(t)
	p, gen, _ := f.join(1)
	original, _ := f.tool("list_pages", nil)
	version, _ := f.tool("create_page", original)
	for receive(t, p).GetEdit() == nil {
	}
	if err := p.Send(t.Context(), edit()); err != nil {
		t.Fatal(err)
	}
	for receive(t, p).GetAccepted() != 1 {
	}
	_, _, vector := f.join(2)
	dir := p.drawing.log.dir
	for _, name := range []string{"current", "owner", "dirty"} {
		fi, err := os.Stat(filepath.Join(dir, name))
		if err != nil || fi.Mode().Perm() != 0600 {
			t.Fatal(name, err)
		}
	}
	f.crash(p)
	p, newGen, after := f.join(3)
	if newGen != gen || !bytes.Equal(vector, after) {
		t.Fatalf("lost state across crash: %s %x vs %s %x", gen, vector, newGen, after)
	}
	if _, pages := f.tool("list_pages", nil); !strings.Contains(pages, "New page") {
		t.Fatal(pages)
	}
	for receive(t, p).GetSaved() == nil {
	}
	saved, err := os.ReadFile(f.file)
	if err != nil || bytes.Equal(saved, f.seed) {
		t.Fatal("no export", err)
	}
	f.tool("create_page", original)
	f.tool("create_page", version)
	f.crash(p)
	_, again, _ := f.join(4)
	_, pages := f.tool("list_pages", nil)
	if again != gen || strings.Count(pages, "New page") != 3 {
		t.Fatal(again, pages)
	}
}

func TestReplacementAndRemoval(t *testing.T) {
	f := start(t)
	p, gen, _ := f.join(1)
	original, _ := f.tool("list_pages", nil)
	f.tool("create_page", original)
	// ZIP readers allow a trailing byte. This is a different valid checkout file.
	external := append(bytes.Clone(f.seed), 0)
	if err := os.WriteFile(f.file, external, 0600); err != nil {
		t.Fatal(err)
	}
	next, newGen, _ := f.join(2)
	if newGen == gen {
		t.Fatal("generation survived replacement")
	}
	select {
	case <-p.Done():
	default:
		t.Fatal("old join still active")
	}
	dir := next.drawing.log.dir
	if _, err := os.Stat(filepath.Join(dir, "unsaved-"+gen)); err != nil {
		t.Fatal(err)
	}
	if _, pages := f.tool("list_pages", nil); strings.Contains(pages, "New page") {
		t.Fatal(pages)
	}
	if b, err := os.ReadFile(f.file); err != nil || !bytes.Equal(b, external) {
		t.Fatal("external file changed")
	}
	if err := os.Rename(f.opened.Path, f.opened.Path+"-gone"); err != nil {
		t.Fatal(err)
	}
	d := next.drawing
	d.mu.Lock()
	d.inspect()
	d.mu.Unlock()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("orphan state", err)
	}
}

func TestSlowMemberAndViewer(t *testing.T) {
	f := start(t)
	slow, _, _ := f.join(1)
	quick, _, _ := f.join(2)
	for i := 3; i < 8; i++ {
		p, _, _ := f.join(i)
		_ = p
	}
	viewer, _, _ := f.join(8)
	if _, err := f.Join(t.Context(), f.opened, &linkv1.JoinDesignRoom{Path: "shop.fig", MemberId: "ninth"}); err != busy {
		t.Fatal(err)
	}
	if err := viewer.Send(t.Context(), edit()); err != nil || receive(t, viewer).GetRefused().GetReason() != 1 {
		t.Fatal("viewer", err)
	}
	d := slow.drawing
	d.mu.Lock()
	for i := 0; i < cap(slow.queue)+1; i++ {
		slow.offer(edit())
	}
	d.mu.Unlock()
	select {
	case <-slow.Done():
	default:
		t.Fatal("slow reader survived")
	}
	if err := quick.Send(t.Context(), &v1.DesignRoomFrame{Kind: &v1.DesignRoomFrame_StateVector{StateVector: []byte{0}}}); err != nil || receive(t, quick).GetSync() == nil {
		t.Fatal(err)
	}
	f.Close()
	if data, err := os.ReadFile(f.file); err != nil || !bytes.Equal(data, f.seed) {
		t.Fatal("clean editor wrote file")
	}
}

func TestMeasure(t *testing.T) {
	if os.Getenv("ROOM_FIXTURE") == "" {
		t.Skip("Set ROOM_FIXTURE to a generated drawing")
	}
	f := start(t)
	begin := time.Now()
	p, _, _ := f.join(1)
	opened := time.Since(begin)
	q, _, _ := f.join(2)
	if err := q.Send(t.Context(), &v1.DesignRoomFrame{Kind: &v1.DesignRoomFrame_StateVector{StateVector: []byte{0}}}); err != nil {
		t.Fatal(err)
	}
	sync := receive(t, q).GetSync()
	base, _ := f.tool("list_pages", nil)
	f.tool("create_page", base)
	for receive(t, q).GetEdit() == nil {
	}
	d := p.drawing
	d.mu.Lock()
	start := time.Now()
	d.last = time.Time{} // Make the regular save due on the next maintenance tick.
	d.mu.Unlock()
	time.Sleep(400 * time.Millisecond)
	at := time.Now()
	if err := p.Send(t.Context(), edit()); err != nil {
		t.Fatal(err)
	}
	for receive(t, q).GetEdit() == nil {
	}
	latency := time.Since(at)
	for {
		d.mu.Lock()
		saved := d.log.saved
		d.mu.Unlock()
		if saved > 0 {
			break
		}
		if time.Since(start) > 20*time.Second {
			t.Fatal("save did not finish")
		}
		time.Sleep(10 * time.Millisecond)
	}
	b, _ := json.Marshal(map[string]any{"open": opened.String(), "syncBytes": len(sync.Data), "editDuringSave": latency.String(), "save": time.Since(start).String()})
	t.Log(string(b))
}

// Stop the real editor after the log's intent and on either side of the
// checkout exchange. On restart only a matching intent can advance the disk
// digest without creating a generation.
func TestRealHelperSaveBoundaries(t *testing.T) {
	for _, step := range []string{"open", "intent", "replaced", "saved", "compacted"} {
		t.Run(step, func(t *testing.T) {
			t.Parallel()
			f := start(t)
			p, generation, _ := f.join(1)
			if step != "open" {
				base, _ := f.tool("list_pages", nil)
				f.tool("create_page", base)
			}
			d := p.drawing
			func() {
				d.mu.Lock()
				defer d.mu.Unlock()
				must := func(err error) {
					if err != nil {
						t.Fatal(err)
					}
				}
				if step != "open" {
					current, err := d.call(command{"op": "snapshot"})
					must(err)
					export, err := d.call(command{"op": "export", "data": current.Snapshot})
					must(err)
					digest := sha256.Sum256(export.Document)
					must(d.log.append(record{Saving: digest[:], Saved: d.log.revision}))
					if step != "intent" {
						_, err = f.opened.WriteFile(&linkv1.WriteFile{Path: d.Path, BaseSha256: d.log.disk, DesignFile: true, Size: uint64(len(export.Document))}, export.Document)
						must(err)
					}
					if step == "saved" || step == "compacted" {
						must(d.log.append(record{Disk: digest[:], Saved: d.log.revision}))
					}
					if step == "compacted" {
						must(d.log.checkpoint(current.Snapshot))
					}
				}
				d.stop()
			}()
			f.Close()
			f.Manager = New(f.engine, f.locator)
			_, after, _ := f.join(2)
			_, pages := f.tool("list_pages", nil)
			if generation != after || strings.Contains(pages, "New page") != (step != "open") {
				t.Fatal(step, after, pages)
			}
		})
	}
}

func TestTeamSavesShareOneExport(t *testing.T) {
	f := start(t)
	p, _, _ := f.join(1)
	base, _ := f.tool("list_pages", nil)
	f.tool("create_page", base)
	save := func() saveResult {
		b, result, proposal, err := f.Prepare(t.Context(), f.opened, &linkv1.PrepareDesign{Path: "shop.fig", Actor: "team", Save: true})
		if len(result) != 0 || proposal != nil {
			t.Error("unexpected tool result")
		}
		return saveResult{b, err}
	}
	replies := make(chan saveResult, 8)
	for range cap(replies) {
		go func() { replies <- save() }()
	}
	for range cap(replies) {
		reply := <-replies
		data, err := os.ReadFile(f.file)
		sum := sha256.Sum256(data)
		if err != nil || reply.err != nil || bytes.Equal(data, f.seed) || !bytes.Equal(sum[:], reply.digest) {
			t.Fatal(reply, err)
		}
	}
	clean := save()
	if clean.err != nil {
		t.Fatal(clean.err)
	}
	d := p.drawing
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.log.versions[[32]byte(clean.digest)] || !bytes.Equal(clean.digest, d.log.disk) {
		t.Fatal("unusable save digest")
	}
	file, err := os.Open(filepath.Join(d.log.dir, "current"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	exports := 0
	for {
		r, err := nextRecord(file)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if r.Saving != nil {
			exports++
		}
	}
	if exports != 1 {
		t.Fatalf("got %d exports", exports)
	}
}

func TestSaveWaitsForItsOwnRevision(t *testing.T) {
	first, second := make(chan saveResult, 1), make(chan saveResult, 1)
	d := drawing{waiters: map[chan saveResult]uint64{first: 1, second: 2}, log: journal{revision: 2, saved: 1, disk: []byte("first")}}
	d.completeSaves(nil)
	if len(first) != 1 || len(second) != 0 || string((<-first).digest) != "first" {
		t.Fatal("completed the wrong save")
	}
	d.stop()
	if len(second) != 1 || (<-second).err == nil {
		t.Fatal("helper failure stranded a caller")
	}
}

func TestMemberGetsOnlyCorrectionsToOwnEdits(t *testing.T) {
	f := start(t)
	sender, _, _ := f.join(1)
	peer, _, _ := f.join(2)
	if err := sender.Send(t.Context(), edit()); err != nil {
		t.Fatal(err)
	}
	if receive(t, sender).GetAccepted() != 1 || receive(t, peer).GetEdit() == nil {
		t.Fatal("unexpected echo or missing edit")
	}
	d := sender.drawing
	d.mu.Lock()
	err := d.accept(response{Update: edit().GetEdit().Data, Corrected: true}, nil, sender)
	d.mu.Unlock()
	if err != nil || receive(t, sender).GetEdit() == nil || receive(t, peer).GetEdit() == nil {
		t.Fatal("missing correction", err)
	}
}

func TestInspectUsesFileMetadata(t *testing.T) {
	f := start(t)
	p, _, _ := f.join(1)
	d := p.drawing
	d.mu.Lock()
	defer d.mu.Unlock()
	original := d.fileInfo
	d.inspect()
	if original == nil || d.fileInfo != original || d.worker == nil {
		t.Fatal("unchanged file was read again")
	}
	when := original.ModifiedAt.AsTime().Add(time.Minute)
	if err := os.Chtimes(f.file, when, when); err != nil {
		t.Fatal(err)
	}
	d.inspect()
	if d.fileInfo == original || d.worker == nil {
		t.Fatal("missed time change")
	}
	if err := os.WriteFile(f.file, append(f.seed, 0), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(f.file, when, when); err != nil {
		t.Fatal(err)
	}
	d.inspect()
	if d.worker != nil {
		t.Fatal("missed size change")
	}
}

func TestDrawingCapacityWaitsForAnIdleDrawing(t *testing.T) {
	f := start(t)
	p, _, _ := f.join(1)
	for i := 2; i <= 5; i++ {
		name := fmt.Sprintf("%d.fig", i)
		if err := os.WriteFile(filepath.Join(f.opened.Path, name), f.seed, 0600); err != nil {
			t.Fatal(err)
		}
		if i < 5 {
			if _, err := f.Join(t.Context(), f.opened, &linkv1.JoinDesignRoom{Path: name, MemberId: "member"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	started := time.Now()
	if _, err := f.acquire(t.Context(), f.opened, "5.fig", false); err != busy || time.Since(started) < ProposalWait {
		t.Fatal("expected a bounded wait", err, time.Since(started))
	}
	time.AfterFunc(100*time.Millisecond, p.Close)
	next, err := f.acquire(t.Context(), f.opened, "5.fig", false)
	if err != nil {
		t.Fatal("could not reclaim idle editor", err)
	}
	next.mu.Unlock()
}

func TestPressureWakesOnlyAnUnoccupiedDrawing(t *testing.T) {
	m := Manager{active: make(map[key]*drawing)}
	d := &drawing{first: time.Now(), last: time.Now(), members: map[string]*Member{"person": {}}, wake: make(chan struct{}, 1)}
	m.active[key{}] = d
	if m.evictIdle() || len(d.wake) != 0 {
		t.Fatal("requested a save with a member present")
	}
	delete(d.members, "person")
	if m.evictIdle() || len(d.wake) != 1 {
		t.Fatal("idle save was not expedited")
	}
}

func TestAcquireRetriesRetiringDrawing(t *testing.T) {
	f := start(t)
	k := key{f.opened.Path, "shop.fig"}
	retiring := &drawing{closed: true}
	f.mu.Lock()
	f.active[k] = retiring
	f.mu.Unlock()
	// Hold the retiring entry visible through lookup, then complete removal.
	time.AfterFunc(time.Millisecond, func() {
		f.mu.Lock()
		delete(f.active, k)
		f.mu.Unlock()
	})
	p, _, _ := f.join(1)
	if p.drawing == retiring {
		t.Fatal("reused a retired editor")
	}
}

func TestSaveDoesNotConfirmAnExternalReplacement(t *testing.T) {
	f := start(t)
	p, gen, _ := f.join(1)
	base, _ := f.tool("list_pages", nil)
	f.tool("create_page", base)
	external := append(bytes.Clone(f.seed), 0)
	if err := os.WriteFile(f.file, external, 0600); err != nil {
		t.Fatal(err)
	}
	_, _, _, err := f.Prepare(t.Context(), f.opened, &linkv1.PrepareDesign{Path: "shop.fig", Actor: "team", Save: true})
	if err == nil {
		t.Fatal("confirmed someone else's file")
	}
	if data, err := os.ReadFile(f.file); err != nil || !bytes.Equal(data, external) {
		t.Fatal("external file changed", err)
	}
	if _, err := os.Stat(filepath.Join(p.drawing.log.dir, "unsaved-"+gen)); err != nil {
		t.Fatal(err)
	}
}

func TestFileOnlyAfterSizeRefusal(t *testing.T) {
	f := start(t)
	// Only the room is too large. The ordinary tool worker remains installed.
	f.engine = designsession.New([]string{"sh", "-c", `if [ "$1" = --room ]; then read line; echo '{"refused":3}'; exit 0; fi; exec "$0"`, os.Getenv("LGTM_TEST_OPENPENCIL_WORKER")})
	defer f.engine.Close()
	_, err := f.Join(t.Context(), f.opened, &linkv1.JoinDesignRoom{Path: "shop.fig", MemberId: "one"})
	if checkout.AsCallError(err).Kind != linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE {
		t.Fatal(err)
	}
	base, _ := f.tool("list_pages", nil)
	version, _ := f.tool("create_page", base)
	data, err := os.ReadFile(f.file)
	if err != nil || sha256.Sum256(data) != [32]byte(version) {
		t.Fatal("file-only commit did not reach disk", err)
	}
	digest, _, _, err := f.Prepare(t.Context(), f.opened, &linkv1.PrepareDesign{Path: "shop.fig", Actor: "Agent", Save: true})
	if err != nil || !bytes.Equal(digest, version) {
		t.Fatal(err)
	}
}

func TestOpeningRetriesAfterWorkerFailure(t *testing.T) {
	f := start(t)
	engine := f.engine
	f.engine = designsession.New([]string{"sh", "-c", `read line; exit 1`})
	defer f.engine.Close()
	_, err := f.Join(t.Context(), f.opened, &linkv1.JoinDesignRoom{Path: "shop.fig", MemberId: "one"})
	if err == nil || checkout.AsCallError(err).Kind != linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER {
		t.Fatal("a stopped helper is a transient failure", err)
	}
	f.engine = engine
	f.join(2)
}

func TestFailedRestoreProtectsUnsavedWork(t *testing.T) {
	for _, dirty := range []bool{false, true} {
		t.Run(fmt.Sprintf("dirty=%t", dirty), func(t *testing.T) {
			f := start(t)
			member, generation, _ := f.join(1)
			if dirty {
				if err := member.Send(t.Context(), edit()); err != nil {
					t.Fatal(err)
				}
			}
			f.Close()
			engine := f.engine
			unavailable := designsession.New(nil)
			defer unavailable.Close()
			f.Manager = New(unavailable, f.locator)
			_, err := f.Join(t.Context(), f.opened, &linkv1.JoinDesignRoom{Path: "shop.fig", MemberId: "next"})
			if err == nil || checkout.AsCallError(err).Kind != linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER {
				t.Fatal("unexpected file fallback", err)
			}
			f.engine = engine
			if _, recovered, _ := f.join(2); recovered != generation {
				t.Fatal("restore lost the original generation")
			}
		})
	}
}

func TestOpeningSurvivesCanceledJoin(t *testing.T) {
	f := start(t)
	marker := filepath.Join(t.TempDir(), "opening")
	f.engine = designsession.New([]string{"sh", "-c", `echo opening >> "$1"; sleep .25; exec "$0" "$2"`, os.Getenv("LGTM_TEST_OPENPENCIL_WORKER"), marker})
	defer f.engine.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := f.Join(ctx, f.opened, &linkv1.JoinDesignRoom{Path: "shop.fig", MemberId: "one"})
		done <- err
	}()
	waitForOpening(t, marker)
	cancel()
	f.join(2)
	if err := <-done; err != context.Canceled {
		t.Fatal(err)
	}
	if calls, err := os.ReadFile(marker); err != nil || string(calls) != "opening\n" {
		t.Fatal("started the same drawing twice", string(calls), err)
	}
}

func TestCloseInterruptsOpeningWorker(t *testing.T) {
	f := start(t)
	marker := filepath.Join(t.TempDir(), "opening")
	f.engine = designsession.New([]string{"sh", "-c", `echo opening > "$0"; exec sleep 120`, marker})
	defer f.engine.Close()
	done := make(chan error, 1)
	go func() {
		_, err := f.Join(context.Background(), f.opened, &linkv1.JoinDesignRoom{Path: "shop.fig", MemberId: "one"})
		done <- err
	}()
	waitForOpening(t, marker)
	go f.Close()
	select {
	case err := <-done:
		if err != context.Canceled {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("worker outlived shutdown")
	}
}

func TestAgentPresenceLifetime(t *testing.T) {
	f := start(t)
	p, _, _ := f.join(1)
	base, _ := f.tool("list_pages", nil)
	f.tool("create_page", base)
	d := p.drawing
	d.mu.Lock()
	actor := d.agents["Agent"]
	d.refreshAgents(actor.expires.Add(-time.Second), "")
	stayed := len(d.agents) == 1 && !bytes.Equal(actor.data, d.agents["Agent"].data)
	d.refreshAgents(actor.expires, "")
	expired := len(d.agents) == 0
	d.mu.Unlock()
	if !stayed || !expired {
		t.Fatal("presence did not last exactly one minute")
	}
	f.tool("create_page", base)
	f.EndAgent("Agent")
	deadline := time.Now().Add(time.Second)
	for {
		d.mu.Lock()
		left := len(d.agents) == 0
		d.mu.Unlock()
		if left {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("session end left the agent visible")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestOversizePageFallsBackOnRejoin(t *testing.T) {
	f := start(t)
	p, _, _ := f.join(1)
	d := p.drawing
	d.mu.Lock()
	err := d.publishPage(response{Refused: v1.DesignRoomRefusalReason_DESIGN_ROOM_REFUSAL_REASON_TOO_LARGE})
	d.mu.Unlock()
	if err == nil {
		t.Fatal("the oversized page entered the room")
	}
	_, err = f.Join(t.Context(), f.opened, &linkv1.JoinDesignRoom{Path: "shop.fig", MemberId: "next"})
	if err == nil || checkout.AsCallError(err).Kind != linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE {
		t.Fatal("reopened an oversized room", err)
	}
	f.Close()
	f.Manager = New(f.engine, f.locator)
	_, err = f.Join(t.Context(), f.opened, &linkv1.JoinDesignRoom{Path: "shop.fig", MemberId: "again"})
	if err == nil || checkout.AsCallError(err).Kind != linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE {
		t.Fatal("lost size decision after restart", err)
	}
	if err := os.WriteFile(f.file, append(f.seed, 0), 0600); err != nil {
		t.Fatal(err)
	}
	f.join(3)
}

func waitForOpening(t *testing.T, marker string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("worker never opened")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
