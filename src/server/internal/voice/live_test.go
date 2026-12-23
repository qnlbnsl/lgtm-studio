package voice

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	v "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/voice/v1"
)

func TestLiveLongLeadReport(t *testing.T) {
	t.Parallel()
	text := strings.Repeat("The lead reports that all tests passed. 🎉 日本語\n", 155)
	packets, err := newLive().encode(answer("", text))
	if err != nil || len(packets) < 2 {
		t.Fatal("long report needs multiple updates", err)
	}
	var combined strings.Builder
	for i, p := range packets {
		part := p["content"].(string)
		if len(part) > 500 || !utf8.ValidString(part) || strings.TrimSpace(part) == "" {
			t.Fatal("invalid context fragment")
		}
		want := "session.thinking.append"
		if i == len(packets)-1 {
			want = "session.commentary.append"
		}
		d, ok := p["delegation_id"]
		if p["type"] != want || !ok || d != nil {
			t.Fatal("unexpected context routing")
		}
		combined.WriteString(part)
	}
	if combined.String() != text {
		t.Fatal("the lead report changed")
	}
}

func TestLiveSpeechAndDelegation(t *testing.T) {
	t.Parallel()
	c := newLive()
	settings, err := c.session(&v.Configure{VoiceId: "marin", SampleRateHz: 24000, Tools: toolDescriptions()})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(settings)
	if !strings.Contains(string(b), `"type":"responses"`) || !strings.Contains(string(b), `"name":"consult_lead"`) || !strings.Contains(string(b), "Speak first") {
		t.Fatal(string(b))
	}
	feed := func(raw string) []*v.ProviderFrame {
		t.Helper()
		fs, e := c.decode([]byte(raw))
		if e != nil {
			t.Fatal(e)
		}
		return fs
	}
	if feed(`{"type":"session.started"}`)[0].GetReady() == nil {
		t.Fatal("not ready")
	}
	feed(`{"type":"session.input_transcript.delta","delta":"What's ","start_ms":1,"end_ms":22}`)
	fs := feed(`{"type":"session.input_transcript.delta","delta":"next?","start_ms":22,"end_ms":55}`)
	if fs[len(fs)-1].GetTranscript().Text != "What's next?" {
		t.Fatal(fs)
	}
	if len(feed(`{"type":"session.delegation.created","delegation":{"id":"abc","target":"responses"}}`)) != 0 {
		t.Fatal("guessed a tool from a transcript")
	}
	fs = feed(`{"type":"response.event","event":{"type":"response.output_item.done","item":{"type":"function_call","call_id":"q","name":"get_status","arguments":"{\"lead_ref\":\"current\"}"}}}`)
	if len(fs) != 1 || fs[0].GetToolCall().GetGetStatus().LeadRef != "current" {
		t.Fatal(fs)
	}
	// The provider repeats an event after a reconnect.
	if again := feed(`{"type":"response.event","event":{"type":"response.output_item.done","item":{"type":"function_call","call_id":"q","name":"get_status","arguments":"{\"lead_ref\":\"current\"}"}}}`); len(again) != 0 {
		t.Fatal("a repeated tool call was made twice")
	}
	out, err := c.encode(answer("q", "working"))
	if err != nil || len(out) != 2 || out[0]["type"] != "response.item.create" || out[0]["item"].(packet)["call_id"] != "q" || out[1]["type"] != "response.create" {
		t.Fatal(out, err)
	}
	if _, err = c.encode(answer("q", "duplicate")); err == nil {
		t.Fatal("duplicate reply")
	}
	feed(`{"type":"session.output_transcript.delta","start_ms":100,"end_ms":300,"delta":"It is"}`)
	fs = feed(`{"type":"session.input_transcript.delta","delta":"wait","start_ms":400,"end_ms":500}`)
	if len(fs) != 1 || fs[0].GetTranscript().UtteranceId != "in-1" {
		t.Fatal("an interruption is not a new request", fs)
	}
	if late := feed(`{"type":"session.output_transcript.delta","start_ms":300,"end_ms":420,"delta":" working"}`); len(late) != 0 {
		t.Fatal("late words resumed the interrupted reply")
	}
	fs = feed(`{"type":"session.output_transcript.delta","start_ms":530,"end_ms":640,"delta":"Okay"}`)
	if len(fs) != 1 || fs[0].GetTranscript().ResponseId != "out-1" {
		t.Fatal("the new reply is missing", fs)
	}
	if _, err := c.decode([]byte(`{"type":"error","error":{"message":"a private value"}}`)); err == nil || strings.Contains(err.Error(), "private") {
		t.Fatal("bad error handling")
	}
}
