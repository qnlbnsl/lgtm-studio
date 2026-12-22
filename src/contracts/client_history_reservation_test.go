package contracts_test

import (
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"
)

func TestClientHistoryFieldIsReserved(t *testing.T) {
	t.Parallel()
	client := newMessage(t, "lgtm.v1.Client").Descriptor()
	fields := client.Fields()
	if fields.ByNumber(19) != nil {
		t.Error("Client must have no field at tag 19")
	}
	if fields.ByName("event_history_needs_recovery") != nil {
		t.Error("Client must have no field named event_history_needs_recovery")
	}
	requireClientHistoryReservation(t, client)
	requests := fields.ByNumber(20)
	if requests == nil || requests.Name() != "failed_requests" || !requests.IsList() ||
		requests.Message() == nil || requests.Message().FullName() != "lgtm.v1.FailedClientRequest" {
		t.Error("Client.failed_requests must be a repeated lgtm.v1.FailedClientRequest at tag 20")
	}
}

func requireClientHistoryReservation(t *testing.T, client protoreflect.MessageDescriptor) {
	t.Helper()
	if !client.ReservedRanges().Has(19) {
		t.Error("Client must reserve tag 19")
	}
	if !client.ReservedNames().Has("event_history_needs_recovery") {
		t.Error("Client must reserve the name event_history_needs_recovery")
	}
}
