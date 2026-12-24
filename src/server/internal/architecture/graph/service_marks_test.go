package graph

import (
	"strings"
	"testing"
)

// TestCheckServiceMarkRefusesPathsSecretsAndCode covers the check of the name of an outside
// service, which the overview of several repositories shows: a plain name passes, and a path, a
// secret or code is refused.
func TestCheckServiceMarkRefusesPathsSecretsAndCode(t *testing.T) {
	t.Parallel()
	const sentence = "Sends the order confirmation to the phone of the customer."
	for _, name := range []string{"Text messages", "Payment provider", "Maps", "Customer's email"} {
		if reason := CheckServiceMark(name, sentence); reason != "" {
			t.Errorf("The plain name %q was refused: %s", name, reason)
		}
	}
	for name, want := range map[string]string{
		"sms/v2":                                "path",
		`C:\sms`:                                "path",
		"sk_" + "live_4eC39HqLyjWDarjtT1zdp7dc": "key",
		"ghp_" + "abcdefghijklmnopqrstuvwxyz0123": "key",
		"token=abc":                        "key",
		"AKIAIOSFODNN7EXAMPLE":             "key",
		"a8f5f167f44f4964e6c998dee827110c": "key",
		"runner.send()":                    "code",
		"sms(runner)":                      "code",
		"x:npm:sms":                        "code",
		"`sms`":                            "code",
	} {
		if reason := CheckServiceMark(name, sentence); !strings.Contains(reason, want) {
			t.Errorf("The name %q was not refused as %s: %q", name, want, reason)
		}
	}
	if reason := CheckServiceMark("Text messages", "Signs in with password: hunter2 for each message."); reason == "" {
		t.Error("A sentence with a password was accepted.")
	}
}
