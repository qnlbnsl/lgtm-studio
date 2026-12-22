package contracts_test

import (
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"
)

func TestAntigravitySignInWireShape(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		message string
		removed protoreflect.FieldNumber
		fields  []protoreflect.Name
	}{
		{"lgtm.link.v1.GetSignInResponse", 5, []protoreflect.Name{"revision", "claude_token", "session_document", "api_key", "", "platform"}},
		{"lgtm.link.v1.PutSignInRequest", 0, []protoreflect.Name{"sign_in_id", "base_revision", "attempt_id", "session_document", "claude_token"}},
		{"lgtm.v1.AddSignInRequest", 5, []protoreflect.Name{"harness", "name", "claude_token", "api_key", "", "platform"}},
		{"lgtm.v1.ReplaceSignInSecretRequest", 4, []protoreflect.Name{"sign_in_id", "claude_token", "api_key", "", "platform"}},
	} {
		t.Run(tc.message, func(t *testing.T) {
			t.Parallel()
			message := newMessage(t, tc.message).Descriptor()
			for i, want := range tc.fields {
				number := protoreflect.FieldNumber(i + 1)
				field := message.Fields().ByNumber(number)
				if number == tc.removed {
					if field != nil || !message.ReservedRanges().Has(number) {
						t.Errorf("field %d must be reserved", number)
					}
					continue
				}
				if field == nil || field.Name() != want {
					t.Errorf("field %d must be %s, got %v", number, want, field)
				}
			}
		})
	}
}
