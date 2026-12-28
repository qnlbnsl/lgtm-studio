package contracts_test

import (
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"
)

func requireRunnerHistoryReservation(t *testing.T, client protoreflect.MessageDescriptor) {
	t.Helper()
	fields := client.Fields()
	if fields.ByNumber(19) != nil {
		t.Error("Runner must have no field at tag 19")
	}
	if fields.ByName("event_history_needs_recovery") != nil {
		t.Error("Runner must have no field named event_history_needs_recovery")
	}

	if !client.ReservedRanges().Has(19) {
		t.Error("Runner must reserve tag 19")
	}
	if !client.ReservedNames().Has("event_history_needs_recovery") {
		t.Error("Runner must reserve the name event_history_needs_recovery")
	}
}
