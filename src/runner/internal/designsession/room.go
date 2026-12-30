package designsession

import (
	"context"
	"encoding/json"
	"slices"
)

// RoomWorker uses the installed editor and its private environment. The drawing
// owns the process for its lifetime, including recovery after a broken pipe.
type RoomWorker struct{ worker *worker }

func (m *Manager) StartRoom() (*RoomWorker, error) {
	if len(m.command) == 0 || m.ctx.Err() != nil {
		return nil, errClosed
	}
	w, err := startWorker(append(slices.Clone(m.command), "--room"), "")
	if err != nil {
		return nil, err
	}
	return &RoomWorker{w}, nil
}

func (p *RoomWorker) Exchange(ctx context.Context, request, response any) error {
	w := p.worker
	stop := context.AfterFunc(ctx, w.interrupt)
	defer stop()
	if err := json.NewEncoder(w.in).Encode(request); err != nil {
		return err
	}
	// One base64 drawing plus a tool result and bounded presence.
	line, err := readLine(w.out, 92<<20)
	if err != nil {
		return err
	}
	return json.Unmarshal(line, response)
}

func (p *RoomWorker) Close() { p.worker.close() }
