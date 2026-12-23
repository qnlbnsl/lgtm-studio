package agents

import (
	"bytes"
	"context"
	"crypto/sha256"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// StartInstructions is the caller of LinkService.GetStartInstructions that the link offers the
// runner. It presents the connection token of the machine's current stream. It returns the
// server's error as a connect error, so that its code tells a final refusal from a passing one.
type StartInstructions interface {
	GetStartInstructions(context.Context, *linkv1.GetStartInstructionsRequest) (*linkv1.GetStartInstructionsResponse, error)
}

const (
	// maxInstructionsBytes is 53,248 bytes: the role instructions and the guardrail text of every
	// level (stage 2, part 10, rule 17).
	maxInstructionsBytes = 52 << 10
	instructionsFirstGap = 200 * time.Millisecond
	instructionsLastGap  = 5 * time.Second
)

var errInstructionsMissing = acpStartError(linkv1.AgentReportReason_AGENT_REPORT_REASON_INSTRUCTIONS_MISSING)

// fetchInstructions fetches the composed role instructions of one start and checks them against
// StartAgent.instructions_sha256. A start without a hash has no instructions and fetches none.
//
// A refusal that does not pass, such as failed_precondition, fails at once. Any other error, such
// as unavailable or unauthenticated while the link waits for its next Welcome, is tried again
// until ctx ends; the caller bounds ctx by the start's 120 seconds. Every failure, including the
// end of ctx, is errInstructionsMissing, so that the start fails with the reason "instructions
// missing". gap returns the pause before the next attempt; nil means the production gaps.
func fetchInstructions(ctx context.Context, caller StartInstructions, request *linkv1.StartAgent, startID string,
	gap func(attempt int) time.Duration,
) (string, error) {
	want := request.GetInstructionsSha256()
	if len(want) == 0 {
		return "", nil
	}
	if len(want) != sha256.Size || caller == nil {
		return "", errInstructionsMissing
	}
	if gap == nil {
		gap = instructionsGap
	}
	call := &linkv1.GetStartInstructionsRequest{AgentId: request.GetAgentId(), StartId: startID}
	for attempt := 0; ; attempt++ {
		reply, err := caller.GetStartInstructions(ctx, call)
		if err == nil {
			text := reply.GetText()
			sum := sha256.Sum256([]byte(text))
			if len(text) > maxInstructionsBytes || !utf8.ValidString(text) || !bytes.Equal(sum[:], want) {
				return "", errInstructionsMissing
			}
			return text, nil
		}
		if ctx.Err() != nil || finalStartRefusal(ctx, err) {
			return "", errInstructionsMissing
		}
		timer := time.NewTimer(gap(attempt))
		select {
		case <-ctx.Done():
			timer.Stop()
			return "", errInstructionsMissing
		case <-timer.C:
		}
	}
}

type adoptionPendingKey struct{}

// awaitAdoption marks the calls of a keeper handover. After a client restart the server refuses the
// calls of a kept start with failed_precondition until it applies the inventory that names the new
// run, so those calls try again until ctx ends.
func awaitAdoption(ctx context.Context) context.Context {
	return context.WithValue(ctx, adoptionPendingKey{}, true)
}

// finalStartRefusal reports whether another attempt of a start's call cannot change err.
func finalStartRefusal(ctx context.Context, err error) bool {
	if ctx.Value(adoptionPendingKey{}) != nil && connect.CodeOf(err) == connect.CodeFailedPrecondition {
		return false
	}
	return finalInstructionsRefusal(err)
}

// finalInstructionsRefusal names the codes that another attempt cannot change.
func finalInstructionsRefusal(err error) bool {
	switch connect.CodeOf(err) {
	case connect.CodeInvalidArgument, connect.CodeFailedPrecondition, connect.CodeUnimplemented,
		connect.CodeNotFound, connect.CodePermissionDenied, connect.CodeAlreadyExists, connect.CodeOutOfRange:
		return true
	default:
		return false
	}
}

func instructionsGap(attempt int) time.Duration {
	gap := instructionsFirstGap
	for range attempt {
		gap *= 2
		if gap >= instructionsLastGap {
			return instructionsLastGap
		}
	}
	return gap
}
