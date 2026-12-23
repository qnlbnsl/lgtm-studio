package link

import (
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/structpb"
	"testing"
)

// Every request field must survive real screening in a populated message.
// In particular, an empty object does not exercise the map filter.
func TestToolFieldsSurviveScreening(t *testing.T) {
	t.Parallel()
	filter := NewOutgoingFilter()
	var walk func(protoreflect.Message)
	seen := map[protoreflect.FullName]bool{}
	walk = func(m protoreflect.Message) {
		if seen[m.Descriptor().FullName()] {
			return
		}
		seen[m.Descriptor().FullName()] = true
		fields := m.Descriptor().Fields()
		for i := 0; i < fields.Len(); i++ {
			field := fields.Get(i)
			obj := m.New()
			switch {
			case field.IsMap():
				values := obj.Mutable(field).Map()
				value := protoreflect.ValueOfString("dark")
				if field.MapValue().Message() != nil {
					if field.MapValue().Message().FullName() != "google.protobuf.Value" {
						t.Fatalf("add representative value for %s", field.FullName())
					}
					value = protoreflect.ValueOfMessage(structpb.NewStringValue("dark").ProtoReflect())
				}
				values.Set(protoreflect.ValueOfString("data-theme").MapKey(), value)
			case field.IsList():
				list := obj.Mutable(field).List()
				value := list.NewElement()
				if field.Message() != nil {
					walk(value.Message())
				}
				list.Append(value)
			case field.Message() != nil:
				walk(obj.Mutable(field).Message())
			case field.Kind() == protoreflect.StringKind:
				obj.Set(field, protoreflect.ValueOfString("display"))
			case field.Kind() == protoreflect.BytesKind:
				obj.Set(field, protoreflect.ValueOfBytes(make([]byte, 32)))
			default:
				obj.Set(field, obj.NewField(field))
			}
			if !filter.reportTextSafe(obj) {
				t.Errorf("safe field rejected: %s", field.FullName())
			}
		}
	}
	walk((&linkv1.CallToolRequest{}).ProtoReflect())
}
