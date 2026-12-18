package voice

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"

	v "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/voice/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// Grok emits a separate arguments event for each tool in a response. Hold
// these until the turn completes so a cancelled turn cannot dispatch work.
type grokCodec struct {
	tools                        map[string]protoreflect.FieldDescriptor
	batch                        []*v.ProviderFrame
	pending                      map[string]bool
	active, playing, interrupted string
	output                       string
}

func newGrok() codec { return &grokCodec{pending: make(map[string]bool)} }

func (*grokCodec) hello(f *v.HostFrame, names []string) *v.ProviderFrame {
	return builtInOffer(f, names, true, false)
}

func (c *grokCodec) encode(f *v.HostFrame) ([]packet, error) {
	switch x := f.Payload.(type) {
	case *v.HostFrame_Configure:
		cfg := x.Configure
		fields := (&v.ToolCall{}).ProtoReflect().Descriptor().Fields()
		c.tools = make(map[string]protoreflect.FieldDescriptor)
		tools := make([]packet, 0, len(cfg.Tools))
		for _, tool := range cfg.Tools {
			fd := fields.ByName(protoreflect.Name(tool.Name))
			var schema packet
			if fd == nil || fd.ContainingOneof() == nil || c.tools[tool.Name] != nil || json.Unmarshal([]byte(tool.InputSchemaJson), &schema) != nil || schema == nil {
				return nil, errors.New("invalid Grok tool definition")
			}
			c.tools[tool.Name] = fd
			tools = append(tools, packet{"type": "function", "name": tool.Name, "description": tool.Description, "parameters": schema})
		}
		format := packet{"format": packet{"type": "audio/pcm", "rate": cfg.SampleRateHz}}
		return []packet{{"type": "session.update", "session": packet{
			"voice": cfg.VoiceId, "instructions": cfg.Instructions, "tools": tools,
			"turn_detection": packet{"type": "server_vad"},
			"audio":          packet{"input": format, "output": format},
		}}}, nil
	case *v.HostFrame_Audio:
		return []packet{{"type": "input_audio_buffer.append", "audio": base64.StdEncoding.EncodeToString(x.Audio.Pcm)}}, nil
	case *v.HostFrame_Result:
		result := x.Result
		if result.RequestId == "" {
			// A proactive status update is spoken verbatim. Never feed agent
			// output back into the model as if it were an owner's instruction.
			text := result.GetAnswer().GetText()
			if text == "" {
				return nil, errors.New("missing spoken update")
			}
			return []packet{{"type": "conversation.item.create", "item": packet{
				"type": "force_message", "role": "assistant", "interruptible": true,
				"content": []packet{{"type": "output_text", "text": text}},
			}}}, nil
		}
		if !c.pending[result.RequestId] || result.Outcome == nil {
			return nil, errors.New("unexpected Grok tool result")
		}
		raw, err := (protojson.MarshalOptions{UseProtoNames: true}).Marshal(result)
		if err != nil {
			return nil, errors.New("invalid Grok tool result")
		}
		delete(c.pending, result.RequestId)
		out := []packet{{"type": "conversation.item.create", "item": packet{
			"type": "function_call_output", "call_id": result.RequestId, "output": string(raw),
		}}}
		if len(c.pending) == 0 {
			out = append(out, packet{"type": "response.create"})
		}
		return out, nil
	case *v.HostFrame_Interrupt:
		if c.active == "" || c.active != x.Interrupt.ResponseId {
			return nil, nil
		}
		c.interrupted, c.playing = c.active, ""
		return []packet{{"type": "response.cancel"}}, nil
	case *v.HostFrame_Close:
		// Closing the transport ends the session.
		return nil, nil
	default:
		return nil, errors.New("unsupported Grok command")
	}
}

func (c *grokCodec) decode(raw []byte) ([]*v.ProviderFrame, error) {
	var e struct {
		Type, Name, Delta, Arguments, Transcript string
		ResponseID                               string `json:"response_id"`
		ItemID                                   string `json:"item_id"`
		CallID                                   string `json:"call_id"`
		Response                                 struct{ ID, Status string }
	}
	if json.Unmarshal(raw, &e) != nil || e.Type == "" {
		return nil, errors.New("invalid Grok event")
	}
	id := e.ResponseID
	if id == "" {
		id = e.Response.ID
	}
	if id == "" {
		id = c.active
	}
	var frame v.ProviderFrame
	switch e.Type {
	case "session.updated":
		frame.Payload = &v.ProviderFrame_Ready{Ready: &v.Ready{}}
	case "response.created":
		if c.active != "" && c.active != id {
			// A new turn supersedes an unfinished batch.
			c.batch = nil
		}
		c.active, c.output = id, ""
	case "input_audio_buffer.speech_started":
		if c.playing != "" {
			c.interrupted, c.playing = c.playing, ""
			frame.Payload = &v.ProviderFrame_Interrupt{Interrupt: &v.Interrupt{ResponseId: c.interrupted}}
		}
	case "response.output_audio.delta", "response.audio.delta":
		if id == "" {
			return nil, errors.New("missing Grok response identifier")
		}
		if id == c.interrupted {
			return nil, nil
		}
		pcm, err := base64.StdEncoding.DecodeString(e.Delta)
		if err != nil || len(pcm) == 0 || len(pcm)%2 != 0 {
			return nil, errors.New("invalid Grok audio")
		}
		c.playing = id
		frame.Payload = &v.ProviderFrame_Audio{Audio: &v.OutputAudio{ResponseId: id, Pcm: pcm}}
	case "conversation.item.input_audio_transcription.completed", "conversation.item.input_audio_transcription.updated":
		if len(e.Transcript) > 32768 {
			return nil, errors.New("Grok input too long")
		}
		frame.Payload = &v.ProviderFrame_Transcript{Transcript: &v.Transcript{
			UtteranceId: e.ItemID, Text: e.Transcript, Final: strings.HasSuffix(e.Type, ".completed"),
		}}
	case "response.output_audio_transcript.delta", "response.audio_transcript.delta", "response.output_audio_transcript.done", "response.audio_transcript.done":
		if id == "" {
			return nil, errors.New("missing Grok transcript identifier")
		}
		if id == c.interrupted {
			return nil, nil
		}
		final := strings.HasSuffix(e.Type, ".done")
		if !final {
			c.output += e.Delta
		} else if e.Transcript != "" {
			c.output = e.Transcript
		}
		if len(c.output) > 65536 {
			return nil, errors.New("Grok output too long")
		}
		frame.Payload = &v.ProviderFrame_Transcript{Transcript: &v.Transcript{
			UtteranceId: id, ResponseId: id, Text: c.output, Final: final,
		}}
	case "response.function_call_arguments.done":
		if id != "" && id == c.interrupted {
			return nil, nil
		}
		if id == "" || c.active != "" && id != c.active {
			return nil, errors.New("unexpected Grok tool turn")
		}
		c.active = id
		fd := c.tools[e.Name]
		if fd == nil || e.CallID == "" || len(e.CallID) > 256 || len(e.Arguments) > 65536 || len(c.pending)+len(c.batch) >= 16 || c.pending[e.CallID] {
			return nil, errors.New("invalid Grok tool call")
		}
		for _, prior := range c.batch {
			if prior.GetToolCall().RequestId == e.CallID {
				return nil, errors.New("duplicate Grok tool call")
			}
		}
		call := &v.ToolCall{RequestId: e.CallID}
		args := call.ProtoReflect().Mutable(fd).Message().Interface()
		if protojson.Unmarshal([]byte(e.Arguments), args) != nil {
			return nil, errors.New("invalid Grok tool arguments")
		}
		frame.Payload = &v.ProviderFrame_ToolCall{ToolCall: call}
		c.batch = append(c.batch, &frame)
		return nil, nil
	case "response.done":
		if c.active != "" && id != c.active {
			return nil, nil
		}
		batch := c.batch
		c.batch, c.active, c.output = nil, "", ""
		if e.Response.Status == "failed" {
			return nil, errors.New("Grok response failed")
		}
		if e.Response.Status != "completed" || id != "" && id == c.interrupted {
			return nil, nil
		}
		for _, f := range batch {
			c.pending[f.GetToolCall().RequestId] = true
		}
		return batch, nil
	case "error", "session.error":
		return nil, errors.New("Grok session failed")
	}
	if frame.Payload == nil {
		return nil, nil
	}
	return []*v.ProviderFrame{&frame}, nil
}
