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
		if got := validTestFault(fault); got != want {
			t.Errorf("validTestFault(%d) = %v, want %v", fault, got, want)
		}
	}
}

// TestThePackReportRefusesTheReservedFault: the report of a test source pack checks its fault as
// every test report does, so the reserved value 8 and an unset fault are refused (review 2 of issue
// 2033).
func TestThePackReportRefusesTheReservedFault(t *testing.T) {
	t.Parallel()
	for fault, want := range map[linkv1.TestJobFault]bool{
		linkv1.TestJobFault_TEST_JOB_FAULT_UNSPECIFIED:      false,
		linkv1.TestJobFault_TEST_JOB_FAULT_PREPARE_FAILED:   true,
		linkv1.TestJobFault(8):                              false,
		linkv1.TestJobFault_TEST_JOB_FAULT_FOLDER_GONE:      true,
		linkv1.TestJobFault_TEST_JOB_FAULT_OTHER_REPOSITORY: true,
	} {
		packed := &linkv1.TestSourcePacked{RunId: sprint5ID(1), Result: &linkv1.TestSourcePacked_Fault{Fault: fault}}
		if got := validTestSourcePacked(packed); got != want {
			t.Errorf("validTestSourcePacked with fault %d = %v, want %v", fault, got, want)
		}
	}
}
