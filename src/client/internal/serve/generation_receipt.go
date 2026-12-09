package serve

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

type generationReceipt struct {
	RequestHash [32]byte
	Reply       []byte
}

// A governed replay reads the first result. A pending receipt is reconciled through guard
// cleanup and never invokes the generator again, even after a client process restart.
func (s *Server) generateGoverned(c *call, id string, request *linkv1.GenerateText) {
	fail := func() {
		_ = c.session.send(replyError(id, linkv1.CallErrorKind_CALL_ERROR_KIND_MODEL_OUTCOME_UNCERTAIN, "The generation outcome could not be reconciled."))
	}
	if s.opts.GenerationStateDir == "" {
		fail()
		return
	}
	entry, first := s.receipts.begin("generation:" + id)
	if !first {
		s.repeat(c, entry)
		return
	}
	var frames []*linkv1.ServeRequest
	defer func() {
		s.receipts.finish(entry, frames)
		if len(frames) == 0 {
			s.receipts.mu.Lock()
			delete(s.receipts.entries, "generation:"+id)
			s.receipts.mu.Unlock()
		}
	}()
	send := func(answer *linkv1.CallReply) {
		frame := reply(answer)
		frames = []*linkv1.ServeRequest{frame}
		_ = c.session.send(frame)
	}
	raw, err := proto.MarshalOptions{Deterministic: true}.Marshal(request)
	if err != nil {
		fail()
		return
	}
	digest := sha256.Sum256(raw)
	if os.MkdirAll(s.opts.GenerationStateDir, 0700) != nil {
		fail()
		return
	}
	path := filepath.Join(s.opts.GenerationStateDir, id+".json")
	data, err := os.ReadFile(path)
	if err == nil {
		var old generationReceipt
		if len(data) > 64*1024 || json.Unmarshal(data, &old) != nil || !bytes.Equal(old.RequestHash[:], digest[:]) {
			fail()
			return
		}
		if len(old.Reply) > 0 {
			answer := &linkv1.CallReply{}
			if proto.Unmarshal(old.Reply, answer) != nil || answer.CallId != id {
				fail()
				return
			}
			send(answer)
			return
		}
		if s.opts.ReconcileGeneration == nil {
			fail()
			return
		}
		refusal := s.opts.ReconcileGeneration(c.ctx, request)
		if refusal == nil {
			fail()
			return
		}
		answer := &linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_Error{Error: refusal}}
		// Reconciliation returns a fixed refusal after proving cleanup. It cannot infer quota.
		if persistGenerationReply(path, digest, answer) != nil {
			fail()
			return
		}
		send(answer)
		return
	}
	if !errors.Is(err, os.ErrNotExist) {
		fail()
		return
	}
	pending, _ := json.Marshal(generationReceipt{RequestHash: digest})
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		fail()
		return
	}
	_, err = f.Write(pending)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil || closeErr != nil || syncGenerationDir(s.opts.GenerationStateDir) != nil {
		fail()
		return
	}
	s.generateReply(c, id, request, func(answer *linkv1.CallReply) bool {
		if answer.GetError().GetKind() == linkv1.CallErrorKind_CALL_ERROR_KIND_MODEL_OUTCOME_UNCERTAIN {
			s.receipts.mu.Lock()
			delete(s.receipts.entries, "generation:"+id)
			s.receipts.mu.Unlock()
			frames = []*linkv1.ServeRequest{reply(answer)}
			return true
		}
		if persistGenerationReply(path, digest, answer) != nil {
			fail()
			return false
		}
		frames = []*linkv1.ServeRequest{reply(answer)}
		return true
	})
}

func persistGenerationReply(path string, digest [32]byte, answer *linkv1.CallReply) error {
	raw, err := proto.Marshal(answer)
	if err != nil {
		return err
	}
	data, err := json.Marshal(generationReceipt{RequestHash: digest, Reply: raw})
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".generation-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(name, path); err != nil {
		return err
	}
	return syncGenerationDir(filepath.Dir(path))
}
func syncGenerationDir(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

func (s *Server) generationOutcome(c *call, id string, query *linkv1.GenerationOutcome) {
	fail := func() {
		_ = c.session.send(replyError(id, linkv1.CallErrorKind_CALL_ERROR_KIND_MODEL_OUTCOME_UNCERTAIN, "The generation outcome could not be reconciled."))
	}
	original, request := query.GetOriginalCallId(), query.GetOriginalRequest()
	if !validCallID(original) || request.GetLaunchPolicy() == nil || s.opts.GenerationStateDir == "" {
		fail()
		return
	}
	entry, first := s.receipts.begin("generation:" + original)
	if !first {
		select {
		case <-entry.done:
		case <-c.ctx.Done():
			return
		}
		if len(entry.frames) != 1 || entry.frames[0].GetReply() == nil {
			fail()
			return
		}
		answer := proto.CloneOf(entry.frames[0].GetReply())
		answer.CallId = id
		_ = c.session.send(reply(answer))
		return
	}
	var frames []*linkv1.ServeRequest
	defer func() {
		s.receipts.finish(entry, frames)
		if len(frames) == 0 {
			s.receipts.mu.Lock()
			delete(s.receipts.entries, "generation:"+original)
			s.receipts.mu.Unlock()
		}
	}()
	raw, err := proto.MarshalOptions{Deterministic: true}.Marshal(request)
	if err != nil {
		fail()
		return
	}
	digest := sha256.Sum256(raw)
	if os.MkdirAll(s.opts.GenerationStateDir, 0700) != nil {
		fail()
		return
	}
	path := filepath.Join(s.opts.GenerationStateDir, original+".json")
	data, err := os.ReadFile(path)
	var answer *linkv1.CallReply
	if err == nil {
		var saved generationReceipt
		if len(data) > 64*1024 || json.Unmarshal(data, &saved) != nil || saved.RequestHash != digest {
			fail()
			return
		}
		if len(saved.Reply) > 0 {
			answer = &linkv1.CallReply{}
			if proto.Unmarshal(saved.Reply, answer) != nil || answer.CallId != original {
				fail()
				return
			}
		} else {
			if s.opts.ReconcileGeneration == nil {
				fail()
				return
			}
			refusal := s.opts.ReconcileGeneration(c.ctx, request)
			if refusal == nil {
				s.receipts.mu.Lock()
				delete(s.receipts.entries, "generation:"+original)
				s.receipts.mu.Unlock()
				fail()
				return
			}
			answer = &linkv1.CallReply{CallId: original, Result: &linkv1.CallReply_Error{Error: refusal}}
			if persistGenerationReply(path, digest, answer) != nil {
				fail()
				return
			}
		}
	} else if errors.Is(err, os.ErrNotExist) {
		// Reserve a tombstone before reporting no execution. A later original call reads it.
		pending, _ := json.Marshal(generationReceipt{RequestHash: digest})
		f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			fail()
			return
		}
		_, e = f.Write(pending)
		if e == nil {
			e = f.Sync()
		}
		closed := f.Close()
		if e != nil || closed != nil {
			fail()
			return
		}
		answer = &linkv1.CallReply{CallId: original, Result: &linkv1.CallReply_Error{Error: &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, Detail: "The original generation did not execute and is fenced."}}}
		if persistGenerationReply(path, digest, answer) != nil {
			fail()
			return
		}
	} else {
		fail()
		return
	}
	frames = []*linkv1.ServeRequest{reply(proto.CloneOf(answer))}
	answer.CallId = id
	_ = c.session.send(reply(answer))
}
