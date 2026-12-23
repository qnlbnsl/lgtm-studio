package link

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// maskBytewise masks text one byte at a time through a stream, as an agent's output arrives.
func maskBytewise(filter *OutgoingFilter, text string) string {
	stream := filter.NewTextStream()
	var out strings.Builder
	for i := range len(text) {
		out.WriteString(stream.Push([]byte(text[i : i+1])))
	}
	out.WriteString(stream.Flush())
	return out.String()
}

// maskSplit masks text in two pieces, cut at the byte cut.
func maskSplit(filter *OutgoingFilter, text string, cut int) string {
	stream := filter.NewTextStream()
	return stream.Push([]byte(text[:cut])) + stream.Push([]byte(text[cut:])) + stream.Flush()
}

// Issue 1212: a base64 value written with escaped slashes or with some of its plus, slash and
// equals signs percent-escaped is still the value.
func TestOutgoingFilterEscapedBase64Spellings(t *testing.T) {
	t.Parallel()
	value := "fixture-???>?>-token"
	encoded := base64.StdEncoding.EncodeToString([]byte(value))
	if !strings.Contains(encoded, "/") || !strings.Contains(encoded, "+") || !strings.Contains(encoded, "=") {
		t.Fatalf("the fixture's base64 %q lacks a slash, a plus or an equals sign", encoded)
	}
	spellings := map[string]string{
		"escaped slashes":              strings.ReplaceAll(encoded, "/", `\/`),
		"percent-escaped slashes":      strings.ReplaceAll(encoded, "/", "%2F"),
		"every sign percent-escaped":   strings.NewReplacer("/", "%2f", "+", "%2B", "=", "%3d").Replace(encoded),
		"one plus and one equals sign": strings.Replace(strings.Replace(encoded, "+", "%2b", 1), "=", "%3D", 1),
	}
	for name, spelling := range spellings {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			filter := NewOutgoingFilter()
			filter.AddSecrets(encoded)
			text := `{"token":"` + spelling + `"} done`
			want := `{"token":"[redacted]"} done`
			if !filter.ContainsSecret(text) {
				t.Errorf("the filter does not find the spelling %q of a registered value", spelling)
			}
			if got := filter.MaskText(text); got != want {
				t.Errorf("whole-text masking gave %q, want %q", got, want)
			}
			if got := maskBytewise(filter, text); got != want {
				t.Errorf("byte-by-byte masking gave %q, want %q", got, want)
			}
		})
	}
}

// Issue 1697, point 3: when two registered values overlap, one mask covers both.
func TestOutgoingFilterOverlappingValues(t *testing.T) {
	t.Parallel()
	filter := NewOutgoingFilter()
	filter.AddSecrets("alpha-BETA", "BETA-gamma")
	text := "before alpha-BETA-gamma after"
	want := "before [redacted] after"
	if got := filter.MaskText(text); got != want {
		t.Errorf("whole-text masking gave %q, want %q", got, want)
	}
	if got := maskSplit(filter, text, len("before alpha-BETA")); got != want {
		t.Errorf("masking split after the first value gave %q, want %q", got, want)
	}
	if got := maskBytewise(filter, text); got != want {
		t.Errorf("byte-by-byte masking gave %q, want %q", got, want)
	}
}

// Issue 1697, point 1: the marker that replaces one value does not join the text around it into
// another registered value.
func TestOutgoingFilterMarkerDoesNotJoinAValue(t *testing.T) {
	t.Parallel()
	const joined = "fixture-[redacted]-value"
	filter := NewOutgoingFilter()
	filter.AddSecrets("fixture-first-secret", joined)
	text := "before fixture-fixture-first-secret-value after"
	outputs := map[string]string{
		"whole text":   filter.MaskText(text),
		"byte by byte": maskBytewise(filter, text),
		"two pieces":   maskSplit(filter, text, len("before fixture-fixture-first-secret")),
	}
	for name, got := range outputs {
		if strings.Contains(got, joined) {
			t.Errorf("%s: the masked text %q holds the registered value %q", name, got, joined)
		}
		if !strings.Contains(got, "before fixture-"+redactedText) {
			t.Errorf("%s: the masked text %q lost the text before the join", name, got)
		}
	}
}

// Issue 1697, point 2: a scan whose identifier becomes a registered value while it runs does not
// write its finished receipt under that identifier, and its result is not handed to the sender.
func TestCommandScanIdentifierLearnedWhileRunning(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		folder, _ := newState(t)
		store := mustCreate(t, folder, StoreOptions{})
		scan, starts, release := blockScan(t)
		f := newCommandFixture(t, store, scan, nil, nil)
		f.handler.filter = NewOutgoingFilter()
		cmd := scanCommand(41, 1, tNow.Add(time.Minute))
		requireContinues(t, f, cmd)
		expectScan(t, starts)
		f.handler.filter.AddSecrets(cmd.GetId())
		release()
		if err := completeScan(t, f); !errors.Is(err, ErrInvalidCommand) {
			t.Errorf("the scan's completion returned %v, want the invalid-command error", err)
		}
		f.noReply(t)
		requireReceipt(t, store, receiptCommand(cmd), DecisionRunning, nil)
	})
}
