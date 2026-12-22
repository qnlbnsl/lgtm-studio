package link

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestTheReservedTestJobFaultIsRefused: the value 8 refused a folder by its attachment mark and is
// reserved, so a report that carries it is refused (review of issue 2033).
func TestTheReservedTestJobFaultIsRefused(t *testing.T) {
	t.Parallel()
	for fault, want := range map[linkv1.TestJobFault]bool{
		linkv1.TestJobFault_TEST_JOB_FAULT_OTHER:                true,
		linkv1.TestJobFault(8):                                  false,
		linkv1.TestJobFault_TEST_JOB_FAULT_FOLDER_GONE:          true,
		linkv1.TestJobFault_TEST_JOB_FAULT_OTHER_REPOSITORY:     true,
		linkv1.TestJobFault_TEST_JOB_FAULT_OTHER_REPOSITORY + 1: false,
	} {
		if got := validTestJobFault(fault); got != want {
			t.Errorf("validTestJobFault(%d) = %v, want %v", fault, got, want)
		}
	}
}
