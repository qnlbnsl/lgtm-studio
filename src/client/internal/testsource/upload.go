package testsource

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// ChunkBytes is the largest piece of a source on the link, by rule 19.
const ChunkBytes = 32 << 10

// ErrNotStored says that the server did not take a source. The agent reads it as the tool's error.
var ErrNotStored = errors.New("The test source could not be sent to LGTM Studio's server, so no run was made.")

// Sender is the pair of link calls that send a source: HasTestSource and PutTestSource. The link's
// caller of the calls beside the stream offers both. PutTestSource calls open once for each try,
// and sends the header and then the pieces of what open returns.
type Sender interface {
	HasTestSource(context.Context, *linkv1.HasTestSourceRequest) (*linkv1.HasTestSourceResponse, error)
	PutTestSource(context.Context, *linkv1.TestSourceHeader, func() (io.ReadCloser, error)) (*linkv1.PutTestSourceResponse, error)
}

// Owner names who sends a source in its header.
type Owner func(*linkv1.TestSourceHeader)

// AgentOwner is the start of an agent that packed its checkout for run_tests.
func AgentOwner(start *linkv1.AgentStartRef) Owner {
	return func(header *linkv1.TestSourceHeader) {
		header.Owner = &linkv1.TestSourceHeader_Agent{Agent: start}
	}
}

// RunOwner is the run whose PackTestSource packed the source.
func RunOwner(runID string) Owner {
	return func(header *linkv1.TestSourceHeader) {
		header.Owner = &linkv1.TestSourceHeader_RunId{RunId: runID}
	}
}

// Header returns the header of a source for owner.
func (s *Source) Header(owner Owner) *linkv1.TestSourceHeader {
	header := &linkv1.TestSourceHeader{TreeId: s.TreeID, SizeBytes: s.Size, Sha256: append([]byte(nil), s.SHA256...)}
	if owner != nil {
		owner(header)
	}
	return header
}

// Upload makes sure that the server holds a source, by rule 19: it asks with HasTestSource, and
// sends the source with PutTestSource when the server lacks it. Every failure is ErrNotStored,
// with the cause beside it.
func Upload(ctx context.Context, sender Sender, source *Source, owner Owner) error {
	if sender == nil || source == nil || source.Archive == "" {
		return ErrNotStored
	}
	header := source.Header(owner)
	has, err := sender.HasTestSource(ctx, &linkv1.HasTestSourceRequest{Header: header})
	if err != nil {
		return fmt.Errorf("%w %w", ErrNotStored, err)
	}
	if has.GetHeld() {
		return nil
	}
	put, err := sender.PutTestSource(ctx, header, func() (io.ReadCloser, error) { return os.Open(source.Archive) })
	switch {
	case err != nil:
		return fmt.Errorf("%w %w", ErrNotStored, err)
	case !put.GetStored():
		return ErrNotStored
	}
	return nil
}

// Chunks reads r to its end and gives yield each piece of 1 to 32 KiB in order.
func Chunks(r io.Reader, yield func([]byte) error) error {
	buffer := make([]byte, ChunkBytes)
	for {
		n, err := io.ReadFull(r, buffer)
		if n > 0 {
			if err := yield(buffer[:n]); err != nil {
				return err
			}
		}
		switch {
		case err == io.EOF || err == io.ErrUnexpectedEOF:
			return nil
		case err != nil:
			return err
		}
	}
}
