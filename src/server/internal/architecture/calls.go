package architecture

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
)

// readPart is the most bytes of one read of a scan's result.
const readPart = 1 << 20

// errNoAnswer says that the client did not answer a call: it is offline, its stream ended, or it
// took too long.
var errNoAnswer = errors.New("The client did not answer.")

// errBadReply says that the client answered with something other than the call's reply.
var errBadReply = errors.New("The client answered with an unexpected reply.")

// callFailure is the refusal of a call by the client.
type callFailure struct {
	kind   linkv1.CallErrorKind
	detail string
}

func (f *callFailure) Error() string {
	if f.detail != "" {
		return f.detail
	}
	return "The client could not answer the call."
}

// call sends one Architecture call to the client of a checkout and returns its reply and the
// bytes that followed it. It never changes the checkout.
func (s *Service) call(ctx context.Context, machineID, checkoutPath string, action *linkv1.ArchitectureCall, download int) (*linkv1.ArchitectureCallReply, []byte, error) {
	hub := s.hub()
	if hub == nil {
		return nil, nil, errNoAnswer
	}
	ctx, cancel := context.WithTimeout(ctx, s.limits.CallTimeout)
	defer cancel()
	result, err := hub.Call(ctx, machineID, machinecalls.Request{
		Call: &linkv1.MachineCall{
			CheckoutPath: checkoutPath,
			Kind:         &linkv1.MachineCall_Architecture{Architecture: action},
		},
		Download: download,
	})
	if err != nil {
		if code := connect.CodeOf(err); code == connect.CodeInternal || code == connect.CodeUnimplemented {
			return nil, nil, &callFailure{kind: linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, detail: "The client broke the rules of its connection."}
		}
		return nil, nil, errNoAnswer
	}
	if failure := result.Reply.GetError(); failure != nil {
		return nil, nil, &callFailure{kind: failure.GetKind(), detail: cleanSentence(failure.GetDetail(), 256)}
	}
	if failure := result.EndError; failure != nil {
		return nil, nil, &callFailure{kind: failure.GetKind(), detail: cleanSentence(failure.GetDetail(), 256)}
	}
	reply := result.Reply.GetArchitecture()
	if reply == nil {
		return nil, nil, errBadReply
	}
	return reply, result.Data, nil
}

// probe measures a checkout and compares it with an earlier scan. It reads no file content.
func (s *Service) probe(ctx context.Context, machineID, checkoutPath, fingerprint, revision string) (*linkv1.ArchitectureProbeReply, error) {
	reply, _, err := s.call(ctx, machineID, checkoutPath, &linkv1.ArchitectureCall{
		Action: &linkv1.ArchitectureCall_Probe{Probe: &linkv1.ArchitectureProbe{Fingerprint: fingerprint, Revision: revision}},
	}, 0)
	if err != nil {
		return nil, err
	}
	if reply.GetProbe() == nil {
		return nil, errBadReply
	}
	return reply.GetProbe(), nil
}

// scanStart asks the client to scan for a job. A second start of the same job returns its status.
func (s *Service) scanStart(ctx context.Context, j jobRow) (*linkv1.ArchitectureScanStatus, error) {
	reply, _, err := s.call(ctx, j.machineID, j.checkoutPath, &linkv1.ArchitectureCall{
		Action: &linkv1.ArchitectureCall_Start{Start: &linkv1.ArchitectureScanStart{
			JobId:    j.id,
			Limits:   &linkv1.ArchitectureLimits{MaxResultBytes: uint32(min(s.limits.MaxResultBytes, 64<<20))},
			UseCache: true,
			// The scan lists the commits since the graph before it, so that a recent change can
			// be traced to the task that recorded its commit.
			SinceRevision: s.sinceRevision(ctx, j.repositoryID),
		}},
	}, 0)
	if err != nil {
		return nil, err
	}
	if reply.GetStart() == nil {
		return nil, errBadReply
	}
	return reply.GetStart(), nil
}

// scanPoll asks the client how far the scan of a job is.
func (s *Service) scanPoll(ctx context.Context, j jobRow) (*linkv1.ArchitectureScanStatus, error) {
	reply, _, err := s.call(ctx, j.machineID, j.checkoutPath, &linkv1.ArchitectureCall{
		Action: &linkv1.ArchitectureCall_Poll{Poll: &linkv1.ArchitectureScanPoll{JobId: j.id}},
	}, 0)
	if err != nil {
		return nil, err
	}
	if reply.GetPoll() == nil {
		return nil, errBadReply
	}
	return reply.GetPoll(), nil
}

// scanRead reads one part of the compressed result of a job's scan.
func (s *Service) scanRead(ctx context.Context, j jobRow, offset, length uint64) (uint64, []byte, error) {
	reply, data, err := s.call(ctx, j.machineID, j.checkoutPath, &linkv1.ArchitectureCall{
		Action: &linkv1.ArchitectureCall_Read{Read: &linkv1.ArchitectureScanRead{JobId: j.id, Offset: offset, Length: length}},
	}, int(length))
	if err != nil {
		return 0, nil, err
	}
	if reply.GetRead() == nil {
		return 0, nil, errBadReply
	}
	return reply.GetRead().GetSize(), data, nil
}

// scanCancel asks the client to stop the scan of a job and to drop its result. The client may be
// gone, so nothing depends on the answer.
func (s *Service) scanCancel(ctx context.Context, j jobRow) {
	_, _, _ = s.call(ctx, j.machineID, j.checkoutPath, &linkv1.ArchitectureCall{
		Action: &linkv1.ArchitectureCall_Cancel{Cancel: &linkv1.ArchitectureScanCancel{JobId: j.id}},
	}, 0)
}
