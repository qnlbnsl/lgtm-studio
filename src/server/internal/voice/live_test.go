package voice

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	v "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/voice/v1"
)

func TestLiveLongLeadReport(t *testing.T) {
	for _, id := range []string{"", "request-1"} {
		text := strings.Repeat("The lead reports that all tests passed. 🎉 日本語\n", 155)
		packets, err := newLive().encode(answer(id, text))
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
			if p["type"] != want || !ok || (id == "" && d != nil) || (id != "" && d != id) {
				t.Fatal("unexpected context routing")
			}
			combined.WriteString(part)
		}
		if combined.String() != text {
			t.Fatal("the lead report changed")
		}
	}
}

func TestLiveDelegationAtLastWord(t *testing.T) {
	for _, tc := range []struct{ offset, want string }{
		{"4400", "Ask the lead about the tests"},
		{"4600", "Ask the lead about the tests"},
		{"4000", ""}, {"10000", ""},
	} {
		c := newLive()
		c.decode([]byte(`{"type":"session.input_transcript.delta","delta":"Ask the lead about the","start_ms":3600,"end_ms":4200}`))
		c.decode([]byte(`{"type":"session.input_transcript.delta","delta":" tests","start_ms":4400,"end_ms":4600}`))
		frames, err := c.decode([]byte(`{"type":"session.delegation.created","offset_ms":` + tc.offset + `,"delegation":{"id":"a","target":"client"}}`))
		if err != nil || len(frames) != 2 || frames[0].GetTranscript().Text != tc.want {
			t.Fatalf("offset %s: %v %v", tc.offset, frames, err)
		}
	}
}

func TestLiveSpeechAndDelegation(t *testing.T) {
	c := newLive()
	out, err := c.encode(&v.HostFrame{Payload: &v.HostFrame_Configure{Configure: &v.Configure{VoiceId: "marin", SampleRateHz: 24000}}})
	if err != nil || len(out) != 1 || out[0]["type"] != "session.start" {
		t.Fatal(out, err)
	}
	b, _ := json.Marshal(out)
	if !strings.Contains(string(b), `"delegation":{"type":"client"}`) {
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
	fs = feed(`{"type":"session.delegation.created","offset_ms":55,"delegation":{"id":"abc","target":"client"}}`)
	if len(fs) != 2 || !fs[0].GetTranscript().Final || fs[1].GetDelegation().RequestId != "abc" || fs[1].GetDelegation().UtteranceId != fs[0].GetTranscript().UtteranceId {
		t.Fatal(fs)
	}
	fs = feed(`{"type":"session.output_audio.delta","delta":"AAA="}`)
	if len(fs[0].GetAudio().Pcm) != 2 {
		t.Fatal(fs)
	}
	fs = feed(`{"type":"session.input_transcript.delta","delta":"wait","start_ms":400,"end_ms":500}`)
	if len(fs) != 2 || fs[0].GetInterrupt() == nil {
		t.Fatal(fs)
	}
	if fs := feed(`{"type":"session.output_audio.delta","delta":"AAA="}`); len(fs) != 0 {
		t.Fatal("late audio resumed the interrupted reply")
	}
	feed(`{"type":"session.output_transcript.delta","start_ms":530,"end_ms":640,"delta":"Okay"}`)
	if fs := feed(`{"type":"session.output_audio.delta","delta":"AAA="}`); len(fs) != 1 || fs[0].GetAudio().GetResponseId() != "out-1" {
		t.Fatal("new reply was muted")
	}
	if _, err := c.decode([]byte(`{"type":"session.output_audio.delta","delta":"?!"}`)); err == nil {
		t.Fatal("bad audio accepted")
	}
	if _, err := c.decode([]byte(`{"type":"error","error":{"message":"a private value"}}`)); err == nil || strings.Contains(err.Error(), "private") {
		t.Fatal("bad error handling")
	}
}
