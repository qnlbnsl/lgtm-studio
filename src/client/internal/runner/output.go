package runner

import (
	"bufio"
	"context"
	"encoding/json"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TextStream is a stub of the test writer for the ordered text filter.
type TextStream interface {
	Push([]byte) string
	Flush() string
}

// OutputFilter is a stub of the test writer for the shared display and key filter.
type OutputFilter struct {
	NewText func() TextStream
	Display func(string, int) string
	SafeKey func(string) bool
}

// acpFrameSink is a stub of the test writer for the decoder's credit and delivery boundary.
type acpFrameSink interface {
	Acquire(context.Context, int) error
	Release(int)
	Text([]byte) error
	Record(json.RawMessage) error
}

// readACPFrame is a stub of the test writer. The builder moves it to acp_decode.go.
func readACPFrame(_ context.Context, _ *bufio.Reader, _ string, _ acpFrameSink) error {
	return nil
}

// OutputOptions is a stub of the test writer for the ordered sender's dependencies.
type OutputOptions struct {
	AgentID   string
	StartID   string
	RunID     string
	SessionID string
	Turn      uint64
	Filter    OutputFilter

	// TryEmit returns false when the durable queue has no space. Ready wakes
	// retries after acknowledgement or a credential-source change.
	TryEmit func(context.Context, *linkv1.Event) (bool, error)
	Ready   <-chan struct{}
	Refresh func() error

	Stop      <-chan *linkv1.StopAgent
	StopGroup func(context.Context) error
	End       func(context.Context, linkv1.AgentReportReason) error

	Diagnostic func(string)
	Checkpoint func(context.Context, string, string, string, uint64) error
	Credit     func(int)
}

// RunOutput is a stub of the test writer for running one offline output stream.
func RunOutput(_ context.Context, _ *bufio.Reader, _ OutputOptions) error {
	return nil
}
