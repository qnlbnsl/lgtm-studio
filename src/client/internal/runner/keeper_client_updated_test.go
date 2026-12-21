package runner

import (
	"testing"
)

// The recovery reports "client updated" only as AgentEnded, also for a keeper of another protocol
// version whose AgentStarted no client took. The server's inbox admits "client updated" only for
// AgentEnded, so an AgentStartFailed with it was dropped, and the agent's release was never
// applied (finding m1 of the conformance review of full survival). A start that had not started
// when the machine restarted is still reported as AgentStartFailed.
func TestRecoveryReportsClientUpdatedAsAnEnd(t *testing.T) {
	t.Parallel()
	r := &Runner{dir: t.TempDir()}
	// A record that a keeper wrote, with no report of it taken by any client.
	record := guardJournal{
		AgentID: "lead-updated", StartID: "start-updated", Phase: guardKept,
		KeeperPID: 2, KeeperStartTime: 1, KeeperBoot: "boot", KeeperDir: t.TempDir(), KeeperSocket: "socket",
	}
	if !record.kept() || r.readTaken(record) != 0 {
		t.Fatal("the record is not a kept start without a taken report")
	}
	if evidence := r.recoveryEvidence(record, reasonClientUpdated); evidence.Reason != reasonClientUpdated || evidence.BeforeStart {
		t.Fatalf("the recovery named %+v for a keeper of another protocol version, want AgentEnded with client updated", evidence)
	}
	if evidence := r.recoveryEvidence(record, reasonMachineRestarted); evidence.Reason != reasonMachineRestarted || !evidence.BeforeStart {
		t.Fatalf("the recovery named %+v for an unstarted start after a restart of the machine, want AgentStartFailed", evidence)
	}
}
