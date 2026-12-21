package agents

import (
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// TestShownDialogDoesNotOutliveARestart checks review round 2, finding 2, of issue 1931: a restart
// of the server removes the machine's connection before the link's end of a stream can forget the
// dialog. The server's start and each sweep then forget it, and it counts again only once the
// machine is connected again and its inventory has checked it again.
func TestShownDialogDoesNotOutliveARestart(t *testing.T) {
	t.Parallel()
	f, _, native, start := newChangedInteractiveAgent(t)
	f.caughtUp(t, native, true)
	reportDialog(t, f, native, start, linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WAITING, dialogFirst)
	storetest.Exec(t, f.observer, "UPDATE agents SET terminal_waiting_since = terminal_waiting_since - interval '1 minute' WHERE id = $1", native.agent)
	if _, err := f.service.confirmDialogs(t.Context(), "", nil); err != nil {
		t.Fatal(err)
	}
	if !f.storedDialog(t, native.agent).shown {
		t.Fatal("The dialog did not count on a current connection.")
	}

	// The restart: the connection's row goes without the link's end of the stream.
	storetest.Exec(t, f.observer, "CREATE TEMP TABLE saved_connection AS SELECT * FROM link_connections WHERE machine_id = $1", native.machine)
	storetest.Exec(t, f.observer, "DELETE FROM link_connections WHERE machine_id = $1", native.machine)
	if err := f.service.ForgetUnconnectedDialogs(t.Context()); err != nil {
		t.Fatal(err)
	}
	if d := f.storedDialog(t, native.agent); d.shown || d.text == nil || f.dialogRecord(t, native.agent).TerminalDialog != nil {
		t.Fatalf("After the restart, with the machine away, the dialog is %+v and on the record.", d)
	}
	sweep := func() {
		t.Helper()
		if err := f.service.Sweep(t.Context(), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	sweep()
	if f.storedDialog(t, native.agent).shown {
		t.Fatal("A sweep counted the dialog while its machine was away.")
	}

	// The machine connects again and replays: the dialog still does not count.
	storetest.Exec(t, f.observer, "INSERT INTO link_connections SELECT * FROM saved_connection")
	f.caughtUp(t, native, false)
	sweep()
	if f.storedDialog(t, native.agent).shown {
		t.Fatal("A sweep counted the dialog before the machine's inventory.")
	}

	// A sweep also forgets a dialog that is shown while its machine's stream has not caught up.
	storetest.Exec(t, f.observer, "UPDATE agents SET terminal_dialog_shown = true WHERE id = $1", native.agent)
	sweep()
	if f.storedDialog(t, native.agent).shown {
		t.Fatal("A sweep left a dialog shown while its machine's stream had not caught up.")
	}

	// The inventory has checked the machine: the dialog that still waits counts again.
	f.caughtUp(t, native, true)
	sweep()
	if !f.storedDialog(t, native.agent).shown || f.dialogRecord(t, native.agent).TerminalDialog == nil {
		t.Fatal("The dialog that still waits did not count after the machine's inventory.")
	}
}
