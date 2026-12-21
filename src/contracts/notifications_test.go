package contracts_test

import (
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestNotificationEmailContract(t *testing.T) {
	t.Parallel()
	settings := (&lgtmv1.NotificationSettings{}).ProtoReflect().Descriptor()
	request := (&lgtmv1.SetNotificationSettingsRequest{}).ProtoReflect().Descriptor()
	email := settings.Fields().ByName("email")
	if email == nil || email.Number() != 5 {
		t.Fatal("The settings need an email carrier.")
	}
	for _, name := range []protoreflect.Name{"username", "password"} {
		if email.Message().Fields().ByName(name) != nil || request.Fields().ByName("smtp_"+name) == nil {
			t.Fatalf("SMTP %s must be write-only.", name)
		}
	}
	for enum, name := range map[protoreflect.EnumDescriptor]protoreflect.Name{
		lgtmv1.NotifyEvent(0).Descriptor():   "NOTIFY_EVENT_NIGHTLY_RUN",
		lgtmv1.NotifyCarrier(0).Descriptor(): "NOTIFY_CARRIER_EMAIL",
		lgtmv1.DeliveryState(0).Descriptor(): "DELIVERY_STATE_UNCERTAIN",
	} {
		if enum.Values().ByName(name) == nil {
			t.Fatalf("%s is missing.", name)
		}
	}
}
