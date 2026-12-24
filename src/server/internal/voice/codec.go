// Package voice connects Studio's signed-in website to built-in voice providers.
package voice

import (
	"encoding/json"
	"errors"
	"slices"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/reflect/protoreflect"

	voicev1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/voice/v1"
)

type packet map[string]any

// A codec only translates events. It never receives the provider key, the
// website cookie or the database. One instance serves one speaker connection.
type codec interface {
	hello(*voicev1.HostFrame, []string) *voicev1.ProviderFrame
	// session returns the fixed settings that the server signs in with.
	session(*voicev1.Configure) (packet, error)
	encode(*voicev1.HostFrame) ([]packet, error)
	decode([]byte) ([]*voicev1.ProviderFrame, error)
}

// The built-in provider advertises the voices in its shipped manifest.
// This handshake is local. It sends no audio or lead data over the network.
func builtInOffer(f *voicev1.HostFrame, names []string) *voicev1.ProviderFrame {
	offer := &voicev1.Capabilities{Version: 1, SampleRatesHz: []uint32{24000}, Interruptions: true, ToolCalls: true}
	for _, name := range names {
		offer.Voices = append(offer.Voices, &voicev1.Voice{Id: name, Name: name})
	}
	return &voicev1.ProviderFrame{CallId: f.CallId, Generation: f.Generation, Payload: &voicev1.ProviderFrame_Capabilities{Capabilities: offer}}
}

func (c *call) negotiate() error {
	hello := &voicev1.Hello{Version: 1, SampleRatesHz: []uint32{24000}}
	request := &voicev1.HostFrame{CallId: c.id, Generation: 1, Payload: &voicev1.HostFrame_Hello{Hello: hello}}
	reply := c.codec.hello(request, c.voices)
	offer := reply.GetCapabilities()
	if reply.GetCallId() != c.id || reply.GetGeneration() != request.Generation || offer.GetVersion() != hello.Version ||
		!slices.Contains(offer.SampleRatesHz, uint32(24000)) || !offer.Interruptions ||
		!offer.ToolCalls || c.voice == "" ||
		!slices.ContainsFunc(offer.Voices, func(v *voicev1.Voice) bool { return v.GetId() == c.voice }) {
		return errors.New("incompatible voice provider")
	}
	c.capabilities = offer
	return nil
}

// Only advertised functions can become a typed request on this connection.
type toolSet map[string]protoreflect.FieldDescriptor

func namedTools(descriptions []*voicev1.ToolDescription) (toolSet, []packet, error) {
	fields := (&voicev1.ToolCall{}).ProtoReflect().Descriptor().Fields()
	defs := make(toolSet)
	tools := make([]packet, 0, len(descriptions))
	for _, tool := range descriptions {
		fd := fields.ByName(protoreflect.Name(tool.Name))
		var schema packet
		if fd == nil || fd.ContainingOneof() == nil || defs[tool.Name] != nil || json.Unmarshal([]byte(tool.InputSchemaJson), &schema) != nil || schema == nil {
			return nil, nil, errors.New("invalid voice tool definition")
		}
		defs[tool.Name] = fd
		tools = append(tools, packet{"type": "function", "name": tool.Name, "description": tool.Description, "parameters": schema})
	}

	return defs, tools, nil
}

func (defs toolSet) parse(id, name, args string) (*voicev1.ProviderFrame, error) {
	fd := defs[name]
	if fd == nil || id == "" || len(id) > 256 || len(args) > 65536 {
		return nil, errors.New("invalid voice tool call")
	}
	call := &voicev1.ToolCall{RequestId: id}
	if protojson.Unmarshal([]byte(args), call.ProtoReflect().Mutable(fd).Message().Interface()) != nil {
		return nil, errors.New("invalid voice tool arguments")
	}
	return &voicev1.ProviderFrame{Payload: &voicev1.ProviderFrame_ToolCall{ToolCall: call}}, nil
}
