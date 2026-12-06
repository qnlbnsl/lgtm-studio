package projects

import (
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// SyncSentenceForTest gives the external tests the sentence of the local sync after a hosted
// merge (issue 2033).
func SyncSentenceForTest(report *linkv1.MergeDone, reason webv1.MergeRefusalReason, commit string) string {
	return syncSentence(report, reason, commit)
}

// NormalizeOriginForTest gives the external tests the comparison form of a remote, so that they can
// expect the remote that an Add refreshes (issue 2033, rule 5).
func NormalizeOriginForTest(origin string) string {
	normalized, _ := normalizeOrigin(origin)
	return normalized
}
