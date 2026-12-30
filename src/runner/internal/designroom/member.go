package designroom

import (
	"context"
	"errors"
	"path"
	"sync/atomic"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
	"google.golang.org/protobuf/proto"
)

const MaxFrame = 64 << 20

type Member struct {
	drawing           *drawing
	id                string
	readOnly, refused bool
	next              uint64
	queue             chan *v1.DesignRoomFrame
	queued            atomic.Int64
	done              chan struct{}
}

func (m *Manager) Join(ctx context.Context, opened *checkout.Checkout, req *linkv1.JoinDesignRoom) (*Member, error) {
	d, err := m.acquire(ctx, opened, req.Path, false)
	if err != nil {
		return nil, err
	}
	defer d.mu.Unlock()
	if d.fileOnly != nil {
		return nil, &checkout.Error{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED, Detail: "Live drawing is unavailable."}
	}
	if len(d.members) >= 8 || d.members[req.MemberId] != nil {
		return nil, busy
	}
	r, err := d.call(ctx, command{"op": "join"})
	if err != nil || len(r.Vector) == 0 {
		return nil, errHelper
	}
	p := &Member{drawing: d, id: req.MemberId, readOnly: req.ReadOnly, next: 1, queue: make(chan *v1.DesignRoomFrame, 128), done: make(chan struct{})}
	d.members[p.id] = p
	p.offer(&v1.DesignRoomFrame{Kind: &v1.DesignRoomFrame_Welcome{Welcome: &v1.DesignRoomWelcome{
		MemberId: p.id, Generation: d.log.generation, ReadOnly: p.readOnly, FileName: path.Base(d.Path),
	}}})
	p.offer(&v1.DesignRoomFrame{Kind: &v1.DesignRoomFrame_StateVector{StateVector: r.Vector}})
	if len(r.Presence) > 1 {
		p.offer(&v1.DesignRoomFrame{Kind: &v1.DesignRoomFrame_Presence{Presence: r.Presence}})
	}
	for _, a := range d.agents {
		p.offer(&v1.DesignRoomFrame{Kind: &v1.DesignRoomFrame_Presence{Presence: a.data}})
	}
	return p, nil
}

func (p *Member) Done() <-chan struct{} { return p.done }

func (p *Member) Receive(ctx context.Context) *v1.DesignRoomFrame {
	select {
	case <-p.done:
		return nil
	case <-ctx.Done():
		return nil
	case f := <-p.queue:
		p.queued.Add(-int64(proto.Size(f)))
		return f
	}
}

func (p *Member) disconnect() {
	if p.drawing.members[p.id] != p {
		return
	}
	delete(p.drawing.members, p.id)
	close(p.done)
	p.drawing.used = time.Now()
}

func (p *Member) Close() {
	d := p.drawing
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.members[p.id] != p {
		return
	}
	p.disconnect()
	d.leave(p.id)
}

func (d *drawing) leave(id string) {
	r, err := d.call(context.Background(), command{"op": "leave", "member": id})
	if err == nil {
		d.presence(r.Gone)
	}
}

func (p *Member) offer(f *v1.DesignRoomFrame) {
	if p.drawing.members[p.id] != p {
		return
	}
	size := proto.Size(f)
	if size <= MaxFrame && p.queued.Add(int64(size)) <= MaxFrame+(1<<20) {
		select {
		case p.queue <- f:
			return
		default:
		}
	}
	p.disconnect()
	p.drawing.leave(p.id)
}

func (d *drawing) broadcast(f *v1.DesignRoomFrame) {
	for _, p := range d.members {
		p.offer(f)
	}
}

func (d *drawing) presence(data []byte) {
	if len(data) > 0 {
		d.broadcast(&v1.DesignRoomFrame{Kind: &v1.DesignRoomFrame_Presence{Presence: data}})
	}
}

func (p *Member) Send(ctx context.Context, f *v1.DesignRoomFrame) error {
	d := p.drawing
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.members[p.id] != p || ctx.Err() != nil {
		return context.Canceled
	}
	switch kind := f.Kind.(type) {
	case *v1.DesignRoomFrame_StateVector:
		if len(kind.StateVector) == 0 || len(kind.StateVector) > 1<<20 {
			return errors.New("bad vector")
		}
		r, err := d.call(ctx, command{"op": "sync", "data": kind.StateVector})
		if err != nil || len(r.Sync) == 0 {
			return errHelper
		}
		p.offer(&v1.DesignRoomFrame{Kind: &v1.DesignRoomFrame_Sync{Sync: &v1.DesignRoomEdit{Data: r.Sync}}})
	case *v1.DesignRoomFrame_Presence:
		if len(kind.Presence) == 0 || len(kind.Presence) > 65536 {
			return nil
		}
		r, err := d.call(ctx, command{"op": "presence", "member": p.id, "data": kind.Presence})
		if err != nil {
			return err
		}
		if err := d.publishPage(ctx, r); err != nil {
			return err
		}
		for _, other := range d.members {
			if other != p && len(r.Presence) > 0 {
				other.offer(&v1.DesignRoomFrame{Kind: &v1.DesignRoomFrame_Presence{Presence: r.Presence}})
			}
		}
	case *v1.DesignRoomFrame_Sync:
		return p.edit(ctx, kind.Sync, true)
	case *v1.DesignRoomFrame_Edit:
		return p.edit(ctx, kind.Edit, false)
	default:
		return errors.New("unexpected design frame")
	}
	return nil
}

func (p *Member) edit(ctx context.Context, e *v1.DesignRoomEdit, compressed bool) error {
	if p.refused {
		return nil
	}
	var r response
	var err error
	switch {
	case p.readOnly:
		r.Refused = v1.DesignRoomRefusalReason_DESIGN_ROOM_REFUSAL_REASON_READ_ONLY
	case e.GetNumber() != p.next || len(e.GetData()) == 0:
		r.Refused = v1.DesignRoomRefusalReason_DESIGN_ROOM_REFUSAL_REASON_INVALID
	case len(e.Data) > MaxFrame:
		r.Refused = v1.DesignRoomRefusalReason_DESIGN_ROOM_REFUSAL_REASON_TOO_LARGE
	default:
		r, err = p.drawing.call(ctx, command{"op": "edit", "data": e.Data, "compressed": compressed})
		if err != nil {
			return err
		}
	}
	if r.Refused != 0 {
		p.refused = true
		p.offer(&v1.DesignRoomFrame{Kind: &v1.DesignRoomFrame_Refused{Refused: &v1.DesignRoomRefusal{Number: p.next, Reason: r.Refused}}})
		return nil
	}
	if err = p.drawing.accept(r, nil, p); err != nil {
		return err
	}
	p.offer(&v1.DesignRoomFrame{Kind: &v1.DesignRoomFrame_Accepted{Accepted: p.next}})
	p.next++
	return nil
}

// A file load adds Yjs clocks that later edits depend on. Checkpoint those
// before sharing them. Loading alone never makes the checkout dirty.
func (d *drawing) publishPage(ctx context.Context, page response) error {
	var snapshot []byte
	if page.Refused == 0 {
		if len(page.Sync) == 0 {
			return nil
		}
		r, err := d.call(ctx, command{"op": "snapshot"})
		if err == nil {
			snapshot = r.Snapshot
		}
	}
	if len(snapshot) == 0 {
		// A later page can push the combined checkpoint over the limit.
		// Do not rejoin and request that same page indefinitely.
		d.stop()
		if d.log.saved == d.log.revision {
			d.fileOnly = d.log.disk
		}
		return errHelper
	}
	if err := d.log.checkpoint(snapshot); err != nil {
		d.stop()
		return err
	}
	d.broadcast(&v1.DesignRoomFrame{Kind: &v1.DesignRoomFrame_Sync{Sync: &v1.DesignRoomEdit{Data: page.Sync}}})
	return nil
}
