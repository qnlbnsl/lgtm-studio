//go:build !linux

package agents

import (
	"context"
	"io"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// A remote client must be able to prove ownership of the development socket.
func (*Generator) Exchange(context.Context, *linkv1.HttpExchange, []byte) (*linkv1.HttpResponseHead, io.ReadCloser, *linkv1.CallError) {
	return nil, nil, &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED}
}
