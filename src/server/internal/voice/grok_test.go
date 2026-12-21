package voice

import (
	"encoding/json"
	"strings"
	"testing"

	v "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/voice/v1"
)

func configuredGrok(t *testing.T) codec {
	t.Helper()
	c := newGrok()
	config := &v.Configure{VoiceId: "eve", SampleRateHz: 24000, Instructions: "Use plain words.", Tools: []*v.ToolDescription{
		{Name: "get_status", Description: "Read progress.", InputSchemaJson: `{"type":"object","properties":{"lead_ref":{"type":"string"}}}`},
	}}
	out, err := c.encode(&v.HostFrame{Payload: &v.HostFrame_Configure{Configure: config}})
	if err != nil || len(out) != 2 || out[0]["type"] != "session.update" || out[1]["item"].(packet)["type"] != "force_message" {
		t.Fatal(out, err)
	}
	raw, _ := json.Marshal(out)
	for _, expected := range []string{`"voice":"eve"`, `"parameters":{"properties"`, `"rate":24000`, `"server_vad"`, `"get_status"`} {
		if !strings.Contains(string(raw), expected) {
			t.Fatal(string(raw))
		}
	}
	if frames, err := c.decode([]byte(`{"type":"session.updated"}`)); err != nil || len(frames) != 1 || frames[0].GetReady() == nil {
		t.Fatal(frames, err)
	}
	return c
}

func TestGrokSpeech(t *testing.T) {
	t.Parallel()
	c := configuredGrok(t)
	sent, err := c.encode(&v.HostFrame{Payload: &v.HostFrame_Audio{Audio: &v.InputAudio{Pcm: []byte{0, 1}}}})
	if err != nil || len(sent) != 1 || sent[0]["type"] != "input_audio_buffer.append" || sent[0]["audio"] != "AAE=" {
		t.Fatal(sent, err)
	}
	feed := func(s string) []*v.ProviderFrame {
		t.Helper()
		f, err := c.decode([]byte(s))
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	feed(`{"type":"response.created","response":{"id":"r1"}}`)
	if a := feed(`{"type":"response.output_audio.delta","response_id":"r1","delta":"AAE="}`)[0].GetAudio(); a.GetResponseId() != "r1" || len(a.GetPcm()) != 2 {
		t.Fatal(a)
	}
	feed(`{"type":"response.output_audio_transcript.delta","response_id":"r1","delta":"Two "}`)
	tr := feed(`{"type":"response.output_audio_transcript.delta","response_id":"r1","delta":"left."}`)[0].GetTranscript()
	if tr.GetText() != "Two left." || tr.GetResponseId() != "r1" || tr.GetFinal() {
		t.Fatal(tr)
	}
	feed(`{"type":"response.done","response":{"id":"r1","status":"completed"}}`)
	if interrupt := feed(`{"type":"input_audio_buffer.speech_started","item_id":"u1"}`)[0].GetInterrupt(); interrupt.GetResponseId() != "r1" {
		t.Fatal(interrupt)
	}
	if frames := feed(`{"type":"response.output_audio.delta","response_id":"r1","delta":"AAE="}`); len(frames) != 0 {
		t.Fatal("late audio")
	}
	tr = feed(`{"type":"conversation.item.input_audio_transcription.completed","item_id":"u1","transcript":"Start over."}`)[0].GetTranscript()
	if tr.GetText() != "Start over." || tr.GetResponseId() != "" || tr.GetUtteranceId() != "u1" || !tr.GetFinal() {
		t.Fatal(tr)
	}
	if a := feed(`{"type":"response.audio.delta","response_id":"r2","delta":"AAE="}`)[0].GetAudio(); a.GetResponseId() != "r2" {
		t.Fatal(a)
	}
}

func TestGrokToolBatch(t *testing.T) {
	t.Parallel()
	c := configuredGrok(t)
	for _, id := range []string{"a", "b"} {
		frames, err := c.decode([]byte(`{"type":"response.function_call_arguments.done","response_id":"r","call_id":"` + id + `","name":"get_status","arguments":"{\"lead_ref\":\"lead\"}"}`))
		if err != nil || len(frames) != 0 {
			t.Fatal(frames, err)
		}
	}
	frames, err := c.decode([]byte(`{"type":"response.done","response":{"id":"r","status":"completed"}}`))
	if err != nil || len(frames) != 2 || frames[0].GetToolCall().GetGetStatus().GetLeadRef() != "lead" {
		t.Fatal(frames, err)
	}
	reply := func(id string) []packet {
		t.Helper()
		out, err := c.encode(&v.HostFrame{Payload: &v.HostFrame_Result{Result: &v.ToolResult{RequestId: id, Outcome: &v.ToolResult_Answer{Answer: &v.Answer{Text: "Tests passed."}}}}})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if out := reply("b"); len(out) != 1 || out[0]["type"] != "conversation.item.create" {
		t.Fatal(out)
	}
	out := reply("a")
	raw, _ := json.Marshal(out)
	if len(out) != 2 || out[1]["type"] != "response.create" || !strings.Contains(string(raw), `"call_id":"a"`) || !strings.Contains(string(raw), "function_call_output") {
		t.Fatal(out)
	}
	raw, _ = json.Marshal(reply(""))
	if !strings.Contains(string(raw), "force_message") || !strings.Contains(string(raw), `"role":"assistant"`) || strings.Contains(string(raw), "response.create") {
		t.Fatal(string(raw))
	}
}

func TestGrokRefusals(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{
		`{"type":"error","error":{"message":"private"}}`,
		`{"type":"response.output_audio.delta","response_id":"r","delta":"?"}`,
		`{"type":"response.function_call_arguments.done","response_id":"r","call_id":"a","name":"approve","arguments":"{}"}`,
		`{"type":"response.function_call_arguments.done","response_id":"r","call_id":"a","name":"send_instruction","arguments":"{}"}`,
		`{"type":"response.function_call_arguments.done","response_id":"r","call_id":"a","name":"get_status","arguments":"{\"approve\":true}"}`,
		`{"type":"response.function_call_arguments.done","response_id":"r","call_id":"a","name":"get_status","arguments":"null"}`,
	} {
		frames, err := configuredGrok(t).decode([]byte(raw))
		if len(frames) != 0 || err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal(frames, err)
		}
	}
}

func TestGrokOnlyDispatchesTheCompletedTurn(t *testing.T) {
	t.Parallel()
	for _, end := range []string{
		`{"type":"response.done","response":{"id":"r","status":"cancelled"}}`,
		`{"type":"response.done","response":{"id":"another","status":"completed"}}`,
	} {
		c := configuredGrok(t)
		_, err := c.decode([]byte(`{"type":"response.function_call_arguments.done","response_id":"r","call_id":"c","name":"get_status","arguments":"{}"}`))
		if err != nil {
			t.Fatal(err)
		}
		if frames, _ := c.decode([]byte(end)); len(frames) != 0 {
			t.Fatal("released a tool for the wrong turn")
		}
	}
}
