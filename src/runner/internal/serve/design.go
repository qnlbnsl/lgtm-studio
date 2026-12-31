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
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/designroom"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/designsession"
)

// DesignEditor holds the shared drawing. Preparation never publishes an edit.
type DesignEditor interface {
	WriteFile(context.Context, *checkout.Checkout, *linkv1.WriteFile, []byte) (*linkv1.WriteFileReply, error)
	Prepare(context.Context, *checkout.Checkout, *linkv1.PrepareDesign) ([]byte, json.RawMessage, *designroom.Proposal, error)
	Commit(context.Context, *checkout.Checkout, *linkv1.CommitDesign, *designroom.Proposal) error
	Join(context.Context, *checkout.Checkout, *linkv1.JoinDesignRoom) (*designroom.Member, error)
}

const (
	designResultLimit  = 48 << 10
	designProposalWait = designroom.ProposalWait
)

// A running slot bounds simultaneous reads and tool calls. An edit slot
// follows a mutation through preparation and the server's permission check.
type designProposals struct {
	running chan struct{}
	edits   chan struct{}
	mu      sync.Mutex
	pending map[string]*designProposal
}

func newDesignProposals() designProposals {
	return designProposals{
		running: make(chan struct{}, 2),
		edits:   make(chan struct{}, 2),
		pending: make(map[string]*designProposal),
	}
}

type designProposal struct {
	checkout, path, actor string
	base, updated         []byte
	proposal              *designroom.Proposal
	expires               time.Time
	timer                 *time.Timer
}

func (d *designProposals) start(ctx context.Context) error {
	select {
	case d.running <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Queue behind ongoing tool calls before counting the short wait for a
// proposal. While waiting for a commit, leave workers available for reads.
func (d *designProposals) acquire(ctx context.Context, edit bool) error {
	if err := d.start(ctx); err != nil || !edit {
		return err
	}
	select {
	case d.edits <- struct{}{}:
		return nil
	default:
		<-d.running
	}

	timer := time.NewTimer(designProposalWait)
	defer timer.Stop()
	select {
	case d.edits <- struct{}{}:
		if err := d.start(ctx); err != nil {
			<-d.edits
			return err
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return &checkout.Error{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_BUSY, Detail: detailBusy}
	}
}

// Transfer the edit slot to the pending proposal until commit, discard
// or expiry. A timer racing a successful take must not release it twice.
func (d *designProposals) stage(p *designProposal) string {
	var nonce [16]byte
	rand.Read(nonce[:])
	token := hex.EncodeToString(nonce[:])
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pending[token] = p
	p.timer = time.AfterFunc(changeLimit, func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.pending[token] == p {
			delete(d.pending, token)
			<-d.edits
		}
	})
	return token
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
	if !strings.EqualFold(path.Ext(req.GetPath()), ".fig") || req.GetActor() == "" || len(req.Actor) > 128 || len(req.ActorName) > 128 || len(req.Tool) > 64 ||
		len(req.ArgumentsJson) > designResultLimit || (canSave && len(req.BaseSha256) != sha256.Size) {
		return nil, invalid
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if req.Save {
		if canSave || req.Tool != "" || req.ArgumentsJson != "" {
			return nil, invalid
		}
		// A save waits for the shared exporter, without taking an edit or tool slot.
		digest, _, _, err := s.opts.Designs.Prepare(ctx, opened, req)
		if err != nil {
			return nil, err
		}
		if len(digest) != sha256.Size {
			return nil, invalid
		}
		return &linkv1.PreparedDesign{BaseSha256: digest}, nil
	}
	args := json.RawMessage(req.ArgumentsJson)
	var object map[string]json.RawMessage
	if req.Tool == "" || json.Unmarshal(args, &object) != nil || object == nil {
		return nil, invalid
	}

	// Acquire before reading the file so a queue cannot hold dozens of 64 MiB copies.
	d := &s.designs
	if err := d.acquire(ctx, canSave); err != nil {
		return nil, err
	}
	reserved := canSave
	defer func() {
		if reserved {
			<-d.edits
		}
		<-d.running
	}()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	base, result, updated, err := s.opts.Designs.Prepare(ctx, opened, req)
	var failure *checkout.Error
	if errors.As(err, &failure) {
		return nil, failure
	}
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
		return &linkv1.PreparedDesign{BaseSha256: base, ToolError: detail}, nil
	}
	if err != nil || len(result) > designResultLimit {
		return nil, invalid
	}
	masked, err := s.screen(result)
	if err != nil || len(masked) > designResultLimit || !json.Valid(masked) {
		return nil, invalid
	}
	reply := &linkv1.PreparedDesign{BaseSha256: base, ResultJson: string(masked)}
	if updated == nil {
		return reply, nil
	}
	if !canSave || len(updated.Data) == 0 || len(updated.Data) > checkout.MaxDesignFileBytes {
		return nil, invalid
	}

	digest := sha256.Sum256(updated.Data)
	p := &designProposal{checkout: opened.Path, path: req.Path, actor: req.Actor, base: base, updated: digest[:], proposal: updated, expires: s.opts.Now().Add(changeLimit)}
	reply.Token = d.stage(p)
	reserved = false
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
	<-d.edits
	return p, nil
}

// A repeated commit with the same call ID is answered from the existing receipt.
// Different IDs cannot redeem the same proposal. WriteFile checks the disk again.
func (s *Server) commitDesign(ctx context.Context, opened *checkout.Checkout, req *linkv1.CommitDesign) (*linkv1.WriteFileReply, error) {
	p, err := s.designs.take(opened.Path, req)
	if err != nil || p == nil || !s.opts.Now().Before(p.expires) {
		return nil, designChanged()
	}
	if err = s.opts.Designs.Commit(ctx, opened, req, p.proposal); err != nil {
		var refusal designsession.ToolError
		if errors.As(err, &refusal) {
			if message, e := s.screen([]byte(refusal)); e == nil && len(message) <= 256 && utf8.Valid(message) && !bytes.ContainsRune(message, 0) {
				return nil, &checkout.Error{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED, Detail: string(message)}
			}
		}
		return nil, err
	}
	// While live, the receipt identifies the accepted proposal. Saved carries
	// the digest of the eventual file, which can include other members' work.
	return &linkv1.WriteFileReply{Sha256: p.updated}, nil
}
