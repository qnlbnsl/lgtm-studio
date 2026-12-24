package selection

import "testing"

func TestResolveStartModel(t *testing.T) {
	t.Parallel()
	supports := func(model, effort string) bool {
		return (model == "" || model == "registry" || model == "account") && (effort == "" || effort == "low")
	}
	for _, tt := range []struct {
		input  Candidate
		signIn string
		want   string
	}{
		{Candidate{Model: "registry", Effort: "low"}, "account", "registry"},
		{Candidate{}, "account", "account"},
		{Candidate{Effort: "high"}, "account", ""},
		{Candidate{}, "unknown", ""},
		{Candidate{}, "", ""},
	} {
		got := ResolveStartModel(tt.input, tt.signIn, supports)
		if got.Model != tt.want || got.Effort != tt.input.Effort {
			t.Errorf("Resolving %+v with sign-in %q got %+v, want the model %q.", tt.input, tt.signIn, got, tt.want)
		}
	}
}
