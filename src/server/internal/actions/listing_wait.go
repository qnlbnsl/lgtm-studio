package actions

import (
	"context"
	"errors"
	"sync"
	"time"

	"connectrpc.com/connect"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// An agent's run takes its title, its event, its concurrency group and its dispatch defaults from
// the kept listing of its place. The tool run_action runs in the write of the agent's machine, which
// cannot wait for the machine. So when no listing keeps the file, the tool asks the loop to list the
// agent's checkout and answers `unavailable`; the client tries the call again, and the next call
// finds the file in the new listing. The second rehearsal of the move found an agent's first run
// without a title and without an event, because no one had opened the Actions tab before it.

// listingAnswerLife is how long the outcome of an asked listing answers the agent's next calls.
// After it, a call without its file asks for a new listing.
const listingAnswerLife = time.Minute

var (
	errListingPending = connect.NewError(connect.CodeUnavailable,
		errors.New("The server is reading the action files of the checkout."))
	errListingFailed = store.NewDomainError("The machine could not list the action files of the checkout.")
)

// listingWait is a listing of a checkout that a call of run_action asked for.
type listingWait struct {
	where target
	// ended is when the listing ended, and zero while it waits.
	ended time.Time
	err   error
}

// listingWaits holds the asked listings by place, machine and checkout.
type listingWaits struct {
	mu    sync.Mutex
	waits map[string]*listingWait
}

func listingKey(where target) string {
	return where.place.scope() + "\x00" + where.machineID + "\x00" + where.checkoutPath
}

// agentFile reads the kept file of an agent's run. Without it, it asks for a listing of the agent's
// checkout and returns errListingPending until the listing ends. A listing that ended without the
// file gives errNoAction, and a listing that failed gives errListingFailed.
func (p *Part) agentFile(ctx context.Context, tx *store.Tx, where target, filePath string) (cachedFile, error) {
	file, err := readCachedFile(ctx, tx, where.place.scope(), filePath)
	if !errors.Is(err, errNoAction) {
		return file, err
	}
	now := p.limits.Now()
	key := listingKey(where)
	p.listings.mu.Lock()
	defer p.listings.mu.Unlock()
	wait := p.listings.waits[key]
	switch {
	case wait != nil && wait.ended.IsZero():
		return cachedFile{}, errListingPending
	case wait != nil && now.Sub(wait.ended) < listingAnswerLife:
		if wait.err != nil {
			return cachedFile{}, errListingFailed
		}
		return cachedFile{}, errNoAction
	}
	if p.listings.waits == nil {
		p.listings.waits = make(map[string]*listingWait)
	}
	p.listings.waits[key] = &listingWait{where: where}
	p.kick()
	return cachedFile{}, errListingPending
}

// listAsked lists each checkout that a call of run_action asked for, keeps the listing for its
// place, and records the outcome for the next call. An outcome older than listingAnswerLife is
// dropped.
func (p *Part) listAsked(ctx context.Context) error {
	if p.machines == nil {
		return nil
	}
	now := p.limits.Now()
	var asked []target
	p.listings.mu.Lock()
	for key, wait := range p.listings.waits {
		switch {
		case wait.ended.IsZero():
			asked = append(asked, wait.where)
		case now.Sub(wait.ended) >= listingAnswerLife:
			delete(p.listings.waits, key)
		}
	}
	p.listings.mu.Unlock()
	var first error
	for _, where := range asked {
		files, err := p.callListActions(ctx, where)
		if err == nil {
			err = p.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
				return keepListing(ctx, tx, where.place, files, p.limits.Now())
			})
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		p.listings.mu.Lock()
		if wait := p.listings.waits[listingKey(where)]; wait != nil {
			wait.ended, wait.err = p.limits.Now(), err
		}
		p.listings.mu.Unlock()
		if err != nil && first == nil {
			first = err
		}
	}
	return first
}
