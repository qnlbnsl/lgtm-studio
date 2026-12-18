package voice

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	v "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/voice/v1"
)

// Live delegates by timestamp, without task text. Keep the input and output
// transcripts separate and never use the assistant's words as an instruction.
type liveCodec struct {
	input, output           string
	turn, response          int
	lastEnd, lastDelegation int64
	playing                 bool
	interrupted             bool
}

func newLive() codec { return &liveCodec{} }

func (*liveCodec) hello(f *v.HostFrame, names []string) *v.ProviderFrame {
	return builtInOffer(f, names, false, true)
}

func (c *liveCodec) encode(f *v.HostFrame) ([]packet, error) {
	var p packet
	switch x := f.Payload.(type) {
	case *v.HostFrame_Configure:
		cfg := x.Configure
		p = packet{"type": "session.start", "session": packet{
			"model": "gpt-live-1.2", "instructions": cfg.Instructions,
			"audio":      packet{"format": packet{"type": "audio/pcm", "rate": cfg.SampleRateHz}, "output": packet{"voice": cfg.VoiceId}},
			"delegation": packet{"type": "client"}}}
	case *v.HostFrame_Audio:
		p = packet{"type": "session.input_audio.append", "audio": x.Audio.Pcm}
	case *v.HostFrame_Result:
		result := x.Result
		text := result.GetAnswer().GetText()
		if text == "" {
			text = "Studio could not complete that request."
		}
		p = packet{"type": "session.commentary.append", "content": text, "delegation_id": nil}
		if result.RequestId != "" {
			p["delegation_id"] = result.RequestId
		}
	case *v.HostFrame_Close:
		p = packet{"type": "session.close"}
	default:
		return nil, errors.New("unsupported Live command")
	}
	return []packet{p}, nil
}

func (c *liveCodec) decode(raw []byte) ([]*v.ProviderFrame, error) {
	var event struct {
		Type       string
		Delta      json.RawMessage
		Start      int64 `json:"start_ms"`
		End        int64 `json:"end_ms"`
		Offset     int64 `json:"offset_ms"`
		Delegation struct{ ID, Target string }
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
			if event.End <= c.lastDelegation && c.lastDelegation > 0 {
				return nil, nil
			}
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
	case "session.delegation.created":
		if event.Delegation.Target != "client" || event.Delegation.ID == "" {
			return nil, errors.New("unexpected delegation")
		}
		// Only finalize text for this offset. If no final text is available,
		// the host can still supply status but must not propose a send.
		text := strings.TrimSpace(c.input)
		if event.Offset < c.lastEnd || event.Offset > c.lastEnd+5000 {
			text = ""
		}
		transcript(utteranceID(), text, "", true)
		frames = append(frames, &v.ProviderFrame{Payload: &v.ProviderFrame_Delegation{Delegation: &v.Delegation{
			RequestId: event.Delegation.ID, UtteranceId: utteranceID()}}})
		c.lastDelegation = event.Offset
		c.turn++
		c.input = ""
	case "error", "session.error", "session.closed":
		return nil, errors.New("Live session ended")
	}
	return frames, nil
}
