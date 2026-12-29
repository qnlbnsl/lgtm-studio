package serve

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path"
	"strings"
	"sync"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/designsession"
)

// DesignEditor has no checkout access. A worker receives a snapshot and returns a proposal.
type DesignEditor interface {
	Call(ctx context.Context, key string, document []byte, actor, tool string, arguments json.RawMessage, canSave bool) (json.RawMessage, []byte, error)
}

const designResultLimit = 48 << 10

// Keep at most two proposals while the server rechecks permission. A disconnected
// or cancelled caller can leave a proposal here, but cannot change the drawing.
type designProposals struct {
	running chan struct{}
	mu      sync.Mutex
	pending map[string]*designProposal
}

type designProposal struct {
	checkout, path, actor string
	base, updated         []byte
	document              []byte
	expires               time.Time
	timer                 *time.Timer
}

func designChanged() error {
	return &checkout.Error{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED, Detail: "The drawing changed or the proposed edit expired. Read the current drawing and try again."}
}

func (s *Server) prepareDesign(ctx context.Context, opened *checkout.Checkout, req *linkv1.PrepareDesign) (*linkv1.PreparedDesign, error) {
	unsupported := &checkout.Error{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED, Detail: detailUnsupported}
	if s.opts.Designs == nil {
		return nil, unsupported
	}
	invalid := &checkout.Error{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, Detail: "OpenPencil could not prepare this edit."}
	canSave := len(req.GetBaseSha256()) != 0
	if !strings.EqualFold(path.Ext(req.GetPath()), ".fig") || req.GetActor() == "" || len(req.Actor) > 128 || len(req.Tool) == 0 || len(req.Tool) > 64 ||
		len(req.ArgumentsJson) > designResultLimit || (canSave && len(req.BaseSha256) != sha256.Size) {
		return nil, invalid
	}
	args := json.RawMessage(req.ArgumentsJson)
	var object map[string]json.RawMessage
	if json.Unmarshal(args, &object) != nil || object == nil {
		return nil, invalid
	}

	// Acquire before reading the file so a queue cannot hold dozens of 64 MiB copies.
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	select {
	case s.designs.running <- struct{}{}:
		defer func() { <-s.designs.running }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	file, err := opened.ReadDesign(req.Path)
	if err != nil {
		return nil, err
	}
	if canSave && !bytes.Equal(req.BaseSha256, file.Info.Sha256) {
		return nil, designChanged()
	}
	result, updated, err := s.opts.Designs.Call(ctx, opened.Path+"\x00"+req.Path, file.Data, req.Actor, req.Tool, args, canSave)
	if errors.Is(err, designsession.ErrUnsupported) {
		return nil, unsupported
	}
	if err != nil || ctx.Err() != nil || len(result) > designResultLimit {
		return nil, invalid
	}
	masked, err := s.screen(result)
	if err != nil || len(masked) > designResultLimit || !json.Valid(masked) {
		return nil, invalid
	}
	reply := &linkv1.PreparedDesign{BaseSha256: file.Info.Sha256, ResultJson: string(masked)}
	if updated == nil {
		return reply, nil
	}
	if !canSave || len(updated) == 0 || len(updated) > checkout.MaxDesignFileBytes {
		return nil, invalid
	}

	var nonce [16]byte
	rand.Read(nonce[:])
	token := hex.EncodeToString(nonce[:])
	digest := sha256.Sum256(updated)
	p := &designProposal{checkout: opened.Path, path: req.Path, actor: req.Actor, base: file.Info.Sha256, updated: digest[:], document: updated, expires: s.opts.Now().Add(changeLimit)}
	d := &s.designs
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.pending) >= 2 {
		return nil, &checkout.Error{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_BUSY, Detail: detailBusy}
	}
	if d.pending == nil {
		d.pending = make(map[string]*designProposal)
	}
	d.pending[token] = p
	p.timer = time.AfterFunc(changeLimit, func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		delete(d.pending, token)
	})
	reply.Token = token
	reply.UpdatedSha256 = digest[:]
	return reply, nil
}

// A repeated commit with the same call ID is answered from the existing receipt.
// Different IDs cannot redeem the same proposal. WriteFile checks the disk again.
func (s *Server) commitDesign(opened *checkout.Checkout, req *linkv1.CommitDesign) (*linkv1.WriteFileReply, error) {
	d := &s.designs
	d.mu.Lock()
	p := d.pending[req.GetToken()]
	if p == nil || opened.Path != p.checkout || req.Path != p.path || req.Actor != p.actor ||
		!bytes.Equal(req.BaseSha256, p.base) || !bytes.Equal(req.UpdatedSha256, p.updated) {
		d.mu.Unlock()
		return nil, designChanged()
	}
	delete(d.pending, req.Token)
	p.timer.Stop()
	d.mu.Unlock()
	if !s.opts.Now().Before(p.expires) {
		return nil, designChanged()
	}
	return opened.WriteFile(&linkv1.WriteFile{
		Path: p.path, BaseSha256: p.base, Size: uint64(len(p.document)), DesignFile: true,
	}, p.document)
}
