package voice

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"

	v "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/voice/v1"
)

// GPT Live speaks while the Responses model selects Studio functions.
// Transcript fragments are captions only and never authorize work.
type liveCodec struct {
	input, output        string
	turn, response       int
	lastEnd              int64
	playing, interrupted bool
	tools                toolSet
	pending              map[string]bool
}

const greeting = "Speak first now in English. Give a warm, casual one-line greeting and ask what's on the caller's mind. Then pause and listen. If they're already talking, listen and answer instead."

func newLive() codec { return &liveCodec{} }

func (*liveCodec) hello(f *v.HostFrame, names []string) *v.ProviderFrame {
	return builtInOffer(f, names)
}

func (c *liveCodec) encode(f *v.HostFrame) ([]packet, error) {
	var p packet
	switch x := f.Payload.(type) {
	case *v.HostFrame_Configure:
		cfg := x.Configure
		defs, tools, err := namedTools(cfg.Tools)
		if err != nil {
			return nil, err
		}
		c.tools, c.pending = defs, map[string]bool{}
		for _, tool := range tools {
			tool["strict"] = false
		}
		p = packet{"type": "session.start", "session": packet{
			"model": "gpt-live-1.2", "instructions": cfg.Instructions,
			"audio": packet{"format": packet{"type": "audio/pcm", "rate": cfg.SampleRateHz}, "output": packet{"voice": cfg.VoiceId}},
			"input": []packet{{"type": "message", "role": "developer", "content": []packet{{"type": "input_text", "text": greeting}}}},
			"delegation": packet{"type": "responses", "responses": packet{
				"model": "gpt-6-luna", "instructions": cfg.Instructions, "tools": tools,
				"tool_choice": "auto", "parallel_tool_calls": false,
			}}}}
	case *v.HostFrame_Audio:
		p = packet{"type": "session.input_audio.append", "audio": x.Audio.Pcm}
	case *v.HostFrame_Result:
		result := x.Result
		text := result.GetAnswer().GetText()
		if text == "" {
			text = "Studio could not complete that request."
		}
		if result.RequestId == "" {
			return liveUpdates(text), nil
		}
		if !c.pending[result.RequestId] {
			return nil, errors.New("unexpected Live tool result")
		}
		delete(c.pending, result.RequestId)
		out := []packet{{"type": "response.item.create", "item": packet{
			"type": "function_call_output", "call_id": result.RequestId, "output": text,
		}}}
		if len(c.pending) == 0 {
			out = append(out, packet{"type": "response.create"})
		}
		return out, nil
	case *v.HostFrame_Close:
		p = packet{"type": "session.close"}
	default:
		return nil, errors.New("unsupported Live command")
	}
	return []packet{p}, nil
}

// Each Live context append allows 500 tokens. Limit UTF-8 bytes instead of
// estimating tokens from word counts, which fails for code and multilingual text.
// Send earlier parts as silent context and ask for a spoken summary only once.
func liveUpdates(text string) []packet {
	var updates []packet
	for len(text) > 0 {
		end := min(480, len(text))
		if end < len(text) {
			for !utf8.RuneStart(text[end]) {
				end--
			}
			if i := strings.LastIndexAny(text[:end], " \n\t"); i > end/2 {
				end = i + 1
			}
		}
		if strings.TrimSpace(text[:end]) != "" {
			updates = append(updates, packet{"type": "session.thinking.append", "content": text[:end], "delegation_id": nil})
		}
		text = text[end:]
	}
	if len(updates) > 0 {
		updates[len(updates)-1]["type"] = "session.commentary.append"
	}
	return updates
}

func (c *liveCodec) decode(raw []byte) ([]*v.ProviderFrame, error) {
	var event struct {
		Type  string
		Delta json.RawMessage
		Start int64 `json:"start_ms"`
		End   int64 `json:"end_ms"`
		Event struct {
			Type string
			Item struct {
				Type, Name, Arguments string
				CallID                string `json:"call_id"`
			}
		}
	}
	if err := json.Unmarshal(raw, &event); err != nil {
		return nil, errors.New("invalid Live event")
	}
	var frames []*v.ProviderFrame
	transcript := func(id, text, response string, final bool) {
		frames = append(frames, &v.ProviderFrame{Payload: &v.ProviderFrame_Transcript{Transcript: &v.Transcript{
			UtteranceId: id, Text: text, ResponseId: response, Final: final}}})
	}
	responseID := func() string { return "out-" + strconv.Itoa(c.response) }
	utteranceID := func() string { return "in-" + strconv.Itoa(c.turn) }
	switch event.Type {
	case "session.started":
		frames = append(frames, &v.ProviderFrame{Payload: &v.ProviderFrame_Ready{Ready: &v.Ready{}}})
	case "session.output_audio.delta":
		var pcm []byte
		if json.Unmarshal(event.Delta, &pcm) != nil || len(pcm) == 0 || len(pcm)%2 != 0 {
			return nil, errors.New("invalid Live audio")
		}
		// Live has a continuous output stream with no response identifiers.
		// Drop the tail of interrupted speech until new assistant words begin.
		if c.interrupted {
			return nil, nil
		}
		c.playing = true
		frames = append(frames, &v.ProviderFrame{Payload: &v.ProviderFrame_Audio{Audio: &v.OutputAudio{ResponseId: responseID(), Pcm: pcm}}})
	case "session.input_transcript.delta", "session.output_transcript.delta":
		var delta string
		if json.Unmarshal(event.Delta, &delta) != nil {
			return nil, errors.New("invalid Live transcript")
		}
		if event.Type == "session.input_transcript.delta" {
			if c.playing || c.output != "" {
				frames = append(frames, &v.ProviderFrame{Payload: &v.ProviderFrame_Interrupt{Interrupt: &v.Interrupt{ResponseId: responseID()}}})
				c.response++
				c.playing = false
				c.interrupted = true
				c.output = ""
				c.input = ""
				c.turn++
			}
			if event.Start > c.lastEnd+1500 {
				c.input = ""
				c.turn++
			}
			c.lastEnd = event.End
			c.input += delta
			transcript(utteranceID(), c.input, "", false)
		} else {
			if c.interrupted && (event.End <= c.lastEnd || strings.TrimSpace(delta) == "") {
				return nil, nil
			}
			c.interrupted = false
			c.output += delta
			transcript(responseID(), c.output, responseID(), false)
		}
		if len(c.input) > 32768 || len(c.output) > 65536 {
			return nil, errors.New("Live transcript limit exceeded")
		}
	case "response.event":
		item := event.Event.Item
		if event.Event.Type != "response.output_item.done" || item.Type != "function_call" {
			break
		}
		if c.pending[item.CallID] || len(c.pending) >= 16 {
			return nil, errors.New("duplicate or excessive Live tool calls")
		}
		frame, err := c.tools.parse(item.CallID, item.Name, item.Arguments)
		if err != nil {
			return nil, err
		}
		c.pending[item.CallID] = true
		frames = append(frames, frame)
	case "error", "session.error", "session.closed":
		return nil, errors.New("Live session ended")
	}
	return frames, nil
}
