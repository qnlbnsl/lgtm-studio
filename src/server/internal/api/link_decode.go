package api

import (
	"errors"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentcapacity"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

const linkEventLimit = 48 << 10
const linkDescriptionLimit = 32 << 10
const startWithSkippedFoldersLimit = 60 << 10

var errMalformedLinkFrame = errors.New(messageMalformedJoin)

// linkOpenProto checks the received Event payload after decompression and decoding.
type linkOpenProto struct{}

func (linkOpenProto) Name() string { return "proto" }

func (linkOpenProto) Marshal(message any) ([]byte, error) {
	msg, ok := message.(proto.Message)
	if !ok {
		return nil, errMalformedLinkFrame
	}
	return proto.Marshal(msg)
}

func (linkOpenProto) Unmarshal(data []byte, message any) error {
	msg, ok := message.(*linkv1.OpenRequest)
	if !ok || proto.Unmarshal(data, msg) != nil {
		return errMalformedLinkFrame
	}
	if len(data) > linkReadLimit && msg.GetEvent().GetAgentStarts() == nil {
		return errMalformedLinkFrame
	}
	if event := msg.GetEvent(); event != nil {
		fields := msg.ProtoReflect().Descriptor().Fields()
		eventSize, descriptionSize, err := openEventWireSizes(data, fields)
		if err != nil {
			return err
		}
		eventLimit := linkEventLimit
		if event.GetAgentStarts() != nil {
			eventLimit = agentcapacity.InventoryEventBytes
		} else if len(event.GetAgentStarted().GetSkippedReadOnlyFolders()) > 0 {
			eventLimit = startWithSkippedFoldersLimit
		}
		if eventSize > eventLimit || descriptionSize > linkDescriptionLimit {
			// Keep the inventory arm for the wire-length check. Its missing
			// snapshot is invalid, so only the event number is consumed.
			if event.GetAgentStarts() != nil {
				event.Report = &linkv1.Event_AgentStarts{}
			} else {
				event.Report = nil
			}
		}
	}
	return nil
}

func openEventWireSizes(data []byte, fields protoreflect.FieldDescriptors) (eventSize, descriptionSize int, err error) {
	event := fields.ByName("event")
	report := event.Message().Fields().ByName("harness_described")
	description := report.Message().Fields().ByName("description")

	// Repeated message arms merge until a different arm replaces them.
	err = visitWireArms(data, event.ContainingOneof(), func(arm protoreflect.FieldNumber, body []byte) error {
		if arm != event.Number() {
			eventSize, descriptionSize = 0, 0
			return nil
		}
		eventSize += len(body)
		return visitWireArms(body, report.ContainingOneof(), func(arm protoreflect.FieldNumber, body []byte) error {
			if arm != report.Number() {
				descriptionSize = 0
				return nil
			}
			return visitWireArms(body, description.ContainingOneof(), func(arm protoreflect.FieldNumber, body []byte) error {
				if arm == description.Number() {
					descriptionSize += len(body)
				} else {
					descriptionSize = 0
				}
				return nil
			})
		})
	})
	return eventSize, descriptionSize, err
}

// visitWireArms visits the recognized message and enum arms in wire order.
// The received message has already passed the Protocol Buffers decoder.
func visitWireArms(data []byte, oneof protoreflect.OneofDescriptor, visit func(protoreflect.FieldNumber, []byte) error) error {
	for len(data) > 0 {
		number, wireType, tagSize := protowire.ConsumeTag(data)
		if tagSize < 0 {
			return errMalformedLinkFrame
		}
		data = data[tagSize:]
		field := oneof.Fields().ByNumber(number)
		if field != nil && field.Kind() == protoreflect.MessageKind && wireType == protowire.BytesType {
			value, fieldSize := protowire.ConsumeBytes(data)
			if fieldSize < 0 {
				return errMalformedLinkFrame
			}
			if err := visit(number, value); err != nil {
				return err
			}
			data = data[fieldSize:]
			continue
		}
		fieldSize := protowire.ConsumeFieldValue(number, wireType, data)
		if fieldSize < 0 {
			return errMalformedLinkFrame
		}
		if field != nil && field.Kind() == protoreflect.EnumKind && wireType == protowire.VarintType {
			if err := visit(number, nil); err != nil {
				return err
			}
		}
		data = data[fieldSize:]
	}
	return nil
}
