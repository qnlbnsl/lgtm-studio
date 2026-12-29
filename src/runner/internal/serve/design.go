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
	"unicode/utf8"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/designsession"
)

// DesignEditor has no checkout access. A worker receives a snapshot and returns a proposal.
type DesignEditor interface {
	Call(ctx context.Context, key string, document []byte, actor, tool string, arguments json.RawMessage, canSave bool) (json.RawMessage, []byte, error)
}

const designResultLimit = 48 << 10

// Bound the combined number of edits in progress and proposals awaiting
// permission. A nil value reserves a slot until the worker returns.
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

// Reserve space before executing a tool. Reads, failures and unsupported
// operations release their reservation without waiting for the expiry timer.
func (d *designProposals) reserve() (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.pending) >= 2 {
		return "", &checkout.Error{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_BUSY, Detail: detailBusy}
	}
	if d.pending == nil {
		d.pending = make(map[string]*designProposal)
	}
	var nonce [16]byte
	rand.Read(nonce[:])
	token := hex.EncodeToString(nonce[:])
	d.pending[token] = nil
	return token, nil
}

func (d *designProposals) releaseReservation(token string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.pending[token] == nil {
		delete(d.pending, token)
	}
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
	d := &s.designs
	var token string
	if canSave {
		token, err = d.reserve()
		if err != nil {
			return nil, err
		}
		defer d.releaseReservation(token)
	}
	result, updated, err := s.opts.Designs.Call(ctx, opened.Path+"\x00"+req.Path, file.Data, req.Actor, req.Tool, args, canSave)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if errors.Is(err, designsession.ErrUnsupported) {
		return nil, unsupported
	}
	var refusal designsession.ToolError
	if errors.As(err, &refusal) {
		// Only an explicit tool error may leave the runner. Never expose
		// process errors, paths or diagnostics from a failed exchange.
		message, screenErr := s.screen([]byte(refusal))
		if screenErr != nil || !utf8.Valid(message) {
			return nil, invalid
		}
		if len(message) > 1024 {
			message = message[:1024]
			for !utf8.Valid(message) {
				message = message[:len(message)-1]
			}
		}
		detail := strings.TrimSpace(string(message))
		if detail == "" || strings.ContainsRune(detail, 0) {
			return nil, invalid
		}
		return &linkv1.PreparedDesign{BaseSha256: file.Info.Sha256, ToolError: detail}, nil
	}
	if err != nil || len(result) > designResultLimit {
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

	digest := sha256.Sum256(updated)
	p := &designProposal{checkout: opened.Path, path: req.Path, actor: req.Actor, base: file.Info.Sha256, updated: digest[:], document: updated, expires: s.opts.Now().Add(changeLimit)}
	d.mu.Lock()
	defer d.mu.Unlock()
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

// Both commit and discard must name the exact edit. Racing requests may
// consume it once. An already released proposal makes another discard a no-op.
func (d *designProposals) take(checkout string, req *linkv1.CommitDesign) (*designProposal, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	p := d.pending[req.GetToken()]
	if p == nil {
		return nil, nil
	}
	if checkout != p.checkout || req.Path != p.path || req.Actor != p.actor ||
		!bytes.Equal(req.BaseSha256, p.base) || !bytes.Equal(req.UpdatedSha256, p.updated) {
		return nil, designChanged()
	}
	delete(d.pending, req.Token)
	p.timer.Stop()
	return p, nil
}

// A repeated commit with the same call ID is answered from the existing receipt.
// Different IDs cannot redeem the same proposal. WriteFile checks the disk again.
func (s *Server) commitDesign(opened *checkout.Checkout, req *linkv1.CommitDesign) (*linkv1.WriteFileReply, error) {
	p, err := s.designs.take(opened.Path, req)
	if err != nil || p == nil || !s.opts.Now().Before(p.expires) {
		return nil, designChanged()
	}
	return opened.WriteFile(&linkv1.WriteFile{
		Path: p.path, BaseSha256: p.base, Size: uint64(len(p.document)), DesignFile: true,
	}, p.document)
}
