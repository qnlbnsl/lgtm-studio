package harnesssettings

import (
	"context"
	"errors"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

// A machine must also advertise the guarded keeper for its pinned installation.
func nativeLifecycleProven(harness string) bool { return harness == "claude" }

func support(harness string, inventory *linkv1.HarnessesFound) webv1.InteractiveSupport {
	if !nativeLifecycleProven(harness) {
		return webv1.InteractiveSupport_INTERACTIVE_SUPPORT_HARNESS_UNPROVEN
	}
	for _, found := range inventory.GetHarnesses() {
		if found.GetName() == harness && found.GetVersion() != "" && found.GetInteractive() {
			return webv1.InteractiveSupport_INTERACTIVE_SUPPORT_AVAILABLE
		}
	}
	return webv1.InteractiveSupport_INTERACTIVE_SUPPORT_MACHINE_UNSUPPORTED
}

// Support reads the capability from the machine's admitted inventory.
func Support(harness string, data []byte) webv1.InteractiveSupport {
	var inventory linkv1.HarnessesFound
	if proto.Unmarshal(data, &inventory) != nil {
		return support(harness, nil)
	}
	return support(harness, &inventory)
}

var ErrInteractiveUnavailable = store.NewDomainError("Interactive is not available on this machine.")

// DefaultRunMode resolves the saved mode for a new agent on its selected machine.
func DefaultRunMode(ctx context.Context, q querier, machineID, harness string) (webv1.RunMode, error) {
	settings, err := readInstalledSettings(ctx, q)
	if err != nil {
		return 0, err
	}
	for _, row := range settings.GetHarnesses() {
		if row.GetHarness() != harness || row.GetRunMode() != webv1.RunMode_RUN_MODE_INTERACTIVE {
			continue
		}
		var inventory []byte
		if err := q.QueryRow(ctx, "SELECT harnesses FROM machines WHERE id = $1", machineID).Scan(&inventory); err != nil {
			return 0, err
		}
		if Support(harness, inventory) != webv1.InteractiveSupport_INTERACTIVE_SUPPORT_AVAILABLE {
			return 0, ErrInteractiveUnavailable
		}
		return row.GetRunMode(), nil
	}
	return webv1.RunMode_RUN_MODE_ACP, nil
}

// RecordCapabilityChange refreshes the settings view when the machine inventory changes.
func RecordCapabilityChange(tx *store.Tx) error {
	return tx.RecordOnce(store.ChangeRef{Topic: settingsTopic, Key: "settings", Change: store.Saved})
}

func showSupport(ctx context.Context, q querier, settings *webv1.HarnessSettings) error {
	var inventories [][]byte
	if err := q.QueryRow(ctx, "SELECT coalesce(array_agg(harnesses), ARRAY[]::bytea[]) FROM machines WHERE approval = 'approved' AND harnesses_scanned").Scan(&inventories); err != nil {
		return err
	}
	for _, row := range settings.GetHarnesses() {
		row.InteractiveSupport = support(row.Harness, nil)
		if row.InteractiveSupport != webv1.InteractiveSupport_INTERACTIVE_SUPPORT_MACHINE_UNSUPPORTED {
			continue
		}
		row.InteractiveSupport = webv1.InteractiveSupport_INTERACTIVE_SUPPORT_NO_MACHINE
		for _, inventory := range inventories {
			if Support(row.Harness, inventory) == webv1.InteractiveSupport_INTERACTIVE_SUPPORT_AVAILABLE {
				row.InteractiveSupport = webv1.InteractiveSupport_INTERACTIVE_SUPPORT_AVAILABLE
				break
			}
		}
	}
	return nil
}

var errUnprovenHarness = errors.New("Interactive is not available for this harness.")
