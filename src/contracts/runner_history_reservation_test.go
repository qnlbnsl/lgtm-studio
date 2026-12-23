package contracts_test

import (
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"
)

func TestRunnerHistoryFieldIsReserved(t *testing.T) {
	t.Parallel()
	client := newMessage(t, "lgtm.v1.Runner").Descriptor()
	fields := client.Fields()
	if fields.ByNumber(19) != nil {
		t.Error("Runner must have no field at tag 19")
	}
	if fields.ByName("event_history_needs_recovery") != nil {
		t.Error("Runner must have no field named event_history_needs_recovery")
	}
	requireRunnerHistoryReservation(t, client)
	requests := fields.ByNumber(20)
	if requests == nil || requests.Name() != "failed_requests" || !requests.IsList() ||
		requests.Message() == nil || requests.Message().FullName() != "lgtm.v1.FailedRunnerRequest" {
		t.Error("Runner.failed_requests must be a repeated lgtm.v1.FailedRunnerRequest at tag 20")
	}
}

func requireRunnerHistoryReservation(t *testing.T, client protoreflect.MessageDescriptor) {
	t.Helper()
	if !client.ReservedRanges().Has(19) {
		t.Error("Runner must reserve tag 19")
	}
	if !client.ReservedNames().Has("event_history_needs_recovery") {
		t.Error("Runner must reserve the name event_history_needs_recovery")
	}
}
