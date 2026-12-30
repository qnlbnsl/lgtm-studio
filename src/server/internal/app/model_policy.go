package app

import (
	"context"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/usage"
)

// modelPolicyUsage keeps account interpretation in the usage service while supplying the
// resolver with transaction-consistent quota facts for the exact credential binding.
func modelPolicyUsage(ctx context.Context, q modelpolicy.Querier, machine, harness, signIn string) (modelpolicy.UsageState, bool, error) {
	var account usage.Account
	var exists bool
	var err error
	if strings.HasPrefix(signIn, "local:") {
		account, exists, err = usage.ReadAccount(ctx, q, machine, harness)
	} else {
		account, _, exists, err = usage.ReadSignInAccount(ctx, q, machine, signIn)
	}
	return modelpolicy.UsageState{Revision: account.ObservationRevision, Blocks: account.Blocks, BlocksContinuation: account.BlocksContinuation}, exists, err
}
