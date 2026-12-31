package serve

import (
	"encoding/binary"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/designroom"
	"google.golang.org/protobuf/proto"
)

func (s *Server) joinDesignRoom(c *call, call *linkv1.MachineCall) {
	req := call.GetJoinDesignRoom()
	if s.opts.Designs == nil {
		_ = c.session.send(replyError(c.id, linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED, detailUnsupported))
		return
	}
	if !validCallID(req.MemberId) || call.Changes {
		_ = c.session.send(replyError(c.id, linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, detailBadCall))
		return
	}
	fail := func(e *linkv1.CallError) {
		_ = c.session.send(reply(&linkv1.CallReply{CallId: c.id, Result: &linkv1.CallReply_Error{Error: e}}))
	}
	opened, refusal := s.open(c.ctx, call)
	if refusal != nil {
		fail(refusal)
		return
	}
	member, err := s.opts.Designs.Join(c.ctx, opened, req)
	opened.Close()
	if err != nil {
		fail(checkout.AsCallError(err))
		return
	}
	defer member.Close()
	head := &linkv1.CallReply{CallId: c.id, Result: &linkv1.CallReply_JoinDesignRoom{JoinDesignRoom: &linkv1.DesignRoomJoined{}}}
	if c.session.send(reply(head)) != nil {
		return
	}

	// Input and output spend credit independently. Ending either half interrupts
	// a sender stuck waiting for credit, including when the room evicts it.
	output := make(chan struct{})
	go func() {
		defer close(output)
		var offset uint64
		for {
			f := member.Receive(c.ctx)
			if f == nil {
				return
			}
			data, err := proto.MarshalOptions{}.MarshalAppend(make([]byte, 4), f)
			if err != nil {
				return
			}
			binary.BigEndian.PutUint32(data, uint32(len(data)-4))
			if c.sendBytes(offset, data) != nil {
				return
			}
			offset += uint64(len(data))
		}
	}()
	var input frameInput
	var offset uint64
	var failure *linkv1.CallError
loop:
	for {
		select {
		case <-c.ctx.Done():
			c.cancel()
			<-output
			return
		case <-output:
			break loop
		case <-member.Done():
			break loop
		case chunk := <-c.input:
			data := chunk.GetData()
			if chunk.Offset != offset || len(data) == 0 || len(data) > ChunkBytes || input.push(data, func(f *v1.DesignRoomFrame) error { return member.Send(c.ctx, f) }) != nil {
				failure = &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, Detail: detailBadCall}
				break loop
			}
			offset += uint64(len(data))
			if c.session.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Credit{Credit: &linkv1.CallCredit{CallId: c.id, Chunks: 1}}}) != nil {
				break loop
			}
		}
	}
	c.cancel()
	<-output
	_ = c.session.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_End{End: &linkv1.CallEnd{CallId: c.id, Error: failure}}})
}

// A chunk can end inside the length, or span multiple complete frames.
type frameInput struct{ data []byte }

func (in *frameInput) push(chunk []byte, accept func(*v1.DesignRoomFrame) error) error {
	in.data = append(in.data, chunk...)
	for len(in.data) >= 4 {
		n := binary.BigEndian.Uint32(in.data)
		if n == 0 || n > designroom.MaxFrame {
			return errBadInput
		}
		if len(in.data) < 4+int(n) {
			break
		}
		var f v1.DesignRoomFrame
		if proto.Unmarshal(in.data[4:4+n], &f) != nil || f.Kind == nil {
			return errBadInput
		}
		if err := accept(&f); err != nil {
			return err
		}
		in.data = in.data[4+n:]
	}
	if len(in.data) == 0 {
		in.data = nil
	}
	return nil
}
