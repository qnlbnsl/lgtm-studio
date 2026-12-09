package store

import (
	"context"
	"errors"
)

// RefusalEvidence is a domain refusal with a bounded, independently valid audit record.
// Its retention must be idempotent and must not queue work or recreate the refused operation.
type RefusalEvidence interface {
	error
	RetainRefusal(context.Context, *Tx) error
}

func retainedRefusal(err error) RefusalEvidence {
	var evidence RefusalEvidence
	if errors.As(err, &evidence) {
		return evidence
	}
	return nil
}
