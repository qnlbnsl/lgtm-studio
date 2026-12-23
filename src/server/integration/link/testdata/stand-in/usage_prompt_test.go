package main

import (
	"encoding/json"
	"testing"
)

func TestUsageExhaustionKeepsOnlyScriptedOutput(t *testing.T) {
	t.Parallel()
	var cfg config
	err := json.Unmarshal([]byte(`{
		"turns": [[{"text":"An explicit partial answer."}]],
		"usage": {"turns": [{"no_usage_left": true}, {"no_usage_left": true}]}
	}`), &cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := &standIn{cfg: cfg, session: "fixture", turns: make(chan *turn, 1)}
	prompt := frame{Params: json.RawMessage(`{"sessionId":"fixture","prompt":[{"text":"Retry the work."}]}`)}
	for _, want := range []string{"An explicit partial answer.", "", "answer: Retry the work."} {
		if err := s.prompt(prompt); err != nil {
			t.Fatal(err)
		}
		got := (<-s.turns).actions
		if want == "" && len(got) == 0 {
			continue
		}
		if want == "" || len(got) != 1 || got[0].Text != want {
			t.Fatalf("The prompt produced actions %+v. Want %q.", got, want)
		}
	}
}
