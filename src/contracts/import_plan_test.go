package contracts_test

import (
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"
)

func TestImportPlanningCall(t *testing.T) {
	for name, want := range map[string]protoreflect.FullName{
		"MachineCall": "lgtm.link.v1.ImportOperation",
		"CallReply":   "lgtm.link.v1.ImportReceipt",
	} {
		field := newMessage(t, "lgtm.link.v1."+name).Descriptor().Fields().ByName("plan_import")
		if field == nil || field.Number() != 61 || field.ContainingOneof() == nil || field.Message().FullName() != want {
			t.Fatalf("%s does not carry the import planning operation on field 61", name)
		}
	}
	field := newMessage(t, "lgtm.link.v1.UiPageScript").Descriptor().Fields().ByName("observe")
	if field == nil || field.Kind() != protoreflect.BoolKind || field.Default().Bool() {
		t.Fatal("the observation mode must be explicit")
	}
}
