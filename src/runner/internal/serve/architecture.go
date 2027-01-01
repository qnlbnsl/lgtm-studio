package serve

import (
	"context"
	"errors"
	"sync"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/architecture"
	// The analyzers of the languages other than Go, Protocol Buffers and SQL register themselves.
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	_ "github.com/qnlbnsl/lgtm-studio/src/runner/internal/architecture/langs"
)

// The Architecture call (decision of 2026-12-15) measures and scans a checkout for the
// Architecture page. It never changes the checkout, so it takes the path of a reading call. The
// runner scans only when the server sends this call, and the server sends it only when a person
// asked for it on the Architecture page. Nothing here runs when the runner starts.

const (
	detailArchitecturePart   = "The part is larger than 1 MiB."
	detailArchitectureResult = "The scan has no result to read."
	detailArchitectureFolder = "The folder is not a Git checkout."
	detailArchitectureFailed = "The checkout could not be measured."
)

// architectureJobs holds the scans of this runner. The manager is made by the first call, and it
// outlives a service stream, so a scan goes on while the runner reconnects.
type architectureJobs struct {
	once    sync.Once
	manager *architecture.Manager
}

func (s *Server) architectureManager() *architecture.Manager {
	s.architecture.once.Do(func() {
		manager := architecture.NewManager(s.opts.Locator.StateDir)
		// The sentences that the scan takes from comments leave the machine, so they pass the
		// outgoing filter like every text that the runner sends.
		manager.Screen = s.opts.Screen
		s.architecture.manager = manager
	})
	return s.architecture.manager
}

// architectureCall answers one action of the Architecture call on the checkout at root.
func (s *Server) architectureCall(c *call, root string, request *linkv1.ArchitectureCall, send func(*linkv1.CallReply)) {
	refuse := func(kind linkv1.CallErrorKind, detail string) {
		send(&linkv1.CallReply{Result: &linkv1.CallReply_Error{Error: &linkv1.CallError{Kind: kind, Detail: detail}}})
	}
	failed := func(err error) {
		switch {
		case errors.Is(err, architecture.ErrBadJob):
			refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, detailBadCall)
		case errors.Is(err, architecture.ErrPartTooLarge):
			refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE, detailArchitecturePart)
		case errors.Is(err, architecture.ErrNoResult):
			refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, detailArchitectureResult)
		case errors.Is(err, architecture.ErrNoState):
			refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED, detailUnsupported)
		case errors.Is(err, architecture.ErrNotCheckout):
			refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, detailArchitectureFolder)
		case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
			// The stream ended or the server ended the call. Nobody waits for a reply.
		default:
			refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, detailArchitectureFailed)
		}
	}
	answer := func(result *linkv1.ArchitectureCallReply) {
		send(&linkv1.CallReply{Result: &linkv1.CallReply_Architecture{Architecture: result}})
	}
	manager := s.architectureManager()
	switch action := request.GetAction().(type) {
	case *linkv1.ArchitectureCall_Probe:
		if action.Probe.GetRefreshSize() > 0 {
			reply, body, err := s.refreshImport(c, root, action.Probe)
			if err != nil {
				failed(err)
				return
			}
			answer(&linkv1.ArchitectureCallReply{Result: &linkv1.ArchitectureCallReply_Probe{Probe: reply}})
			c.finishBytes(0, body)
			return
		}
		probed, err := manager.Probe(c.ctx, root, action.Probe)
		if err != nil {
			failed(err)
			return
		}
		answer(&linkv1.ArchitectureCallReply{Result: &linkv1.ArchitectureCallReply_Probe{Probe: probed}})
	case *linkv1.ArchitectureCall_Start:
		status, err := manager.Start(root, action.Start)
		if err != nil {
			failed(err)
			return
		}
		answer(&linkv1.ArchitectureCallReply{Result: &linkv1.ArchitectureCallReply_Start{Start: status}})
	case *linkv1.ArchitectureCall_Poll:
		status, err := manager.Poll(root, action.Poll.GetJobId())
		if err != nil {
			failed(err)
			return
		}
		answer(&linkv1.ArchitectureCallReply{Result: &linkv1.ArchitectureCallReply_Poll{Poll: status}})
	case *linkv1.ArchitectureCall_Cancel:
		status, err := manager.Cancel(root, action.Cancel.GetJobId())
		if err != nil {
			failed(err)
			return
		}
		answer(&linkv1.ArchitectureCallReply{Result: &linkv1.ArchitectureCallReply_Cancel{Cancel: status}})
	case *linkv1.ArchitectureCall_Read:
		size, part, err := manager.Read(root, action.Read.GetJobId(), action.Read.GetOffset(), action.Read.GetLength())
		if err != nil {
			failed(err)
			return
		}
		// The reply comes first, then the bytes of the part, then the end of the call.
		answer(&linkv1.ArchitectureCallReply{Result: &linkv1.ArchitectureCallReply_Read{Read: &linkv1.ArchitectureScanPart{Size: size}}})
		c.finishBytes(action.Read.GetOffset(), part)
	default:
		refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, detailBadCall)
	}
}
