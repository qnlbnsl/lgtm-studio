package runner

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

const (
	antigravityTestURLStart = "https://accounts.google.com/o/oauth2/v2/auth?response_type=code"
	antigravityTestURLTail  = "&client_id=fixture&redirect_uri=https%3A%2F%2Fexample.com&scope=profile&state=fixture"
	antigravityTestURL      = antigravityTestURLStart + antigravityTestURLTail
)

func TestAntigravitySignInPublishesOnlyCompleteAddresses(t *testing.T) {
	t.Parallel()
	const prompt = "Paste the authorization code: "
	for _, test := range []struct {
		name, screen, address string
	}{
		{"plain", "Open: " + antigravityTestURL + "\r\n" + prompt, antigravityTestURL},
		{"wrapped", "Open: " + antigravityTestURLStart + "\r\n  " + antigravityTestURLTail + "\r\n" + prompt, antigravityTestURL},
		{"carriage return wrap", "Open: " + antigravityTestURL + "\r&access_type=offline\r\n" + prompt, antigravityTestURL + "&access_type=offline"},
		{"cursor wrap", "Open: " + antigravityTestURLStart + "\x1b[1E" + antigravityTestURLTail + "\r\n" + prompt, antigravityTestURL},
		{"wrap inside value", antigravityTestURLStart + "&client_id=fix\r\n" + strings.TrimPrefix(antigravityTestURLTail, "&client_id=fix") + "\r\n" + prompt, antigravityTestURL},
		{"value across rows", antigravityTestURLStart + "&client_id=fix\r\ntur\r\n" + strings.TrimPrefix(antigravityTestURLTail, "&client_id=fixtur") + "\r\n" + prompt, antigravityTestURL},
		{"wrap after required parameters", antigravityTestURL + "\r\n  &access_type=offline\r\n" + prompt, antigravityTestURL + "&access_type=offline"},
		{"hyperlink", "Open: \x1b]8;;" + antigravityTestURL + "\x1b\\Open Google\x1b]8;;\x1b\\\r\n" + prompt, antigravityTestURL},
		{"hyperlink over printed label", "Open: \x1b]8;;" + antigravityTestURL + "\a" + antigravityTestURLStart + "\x1b]8;;\a\r\n" + prompt, antigravityTestURL},
		{"incomplete", "Open: " + antigravityTestURLStart + "\r\n" + prompt, ""},
		{"ambiguous wrap", "Open: " + antigravityTestURL + "\r\nambiguous\r\n" + prompt, ""},
		{"with token", "Open: " + antigravityTestURL + "\r\n&access_token=fixture-private\r\n" + prompt, ""},
		{"prompt only", prompt, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			reader, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer writer.Close()
			reports, _, done := startAntigravityTestTerminal(t, reader, "", new(signInStoreDouble))
			// An interactive program stays open while waiting for the owner.
			if _, err := writer.WriteString(test.screen); err != nil {
				t.Fatal(err)
			}
			if test.address != "" {
				select {
				case <-reports.addressReady:
				case <-reports.ctx.Done():
					t.Fatal("The address was not relayed while the program was waiting.")
				}
			}
			_ = writer.Close()
			<-done
			if got := reports.addresses; test.address == "" && len(got) > 0 || test.address != "" && !slices.Equal(got, []string{test.address}) {
				t.Fatalf("Authorization addresses = %q, want %q.", got, test.address)
			}
			scanner := terminalSignInAddress{accept: completeAntigravityAddress}
			var address string
			for i := range len(test.screen) {
				if address = scanner.push(test.screen[i : i+1]); address != "" {
					break
				}
			}
			if address != test.address {
				t.Fatalf("Feeding one byte per read yielded %q, want %q.", address, test.address)
			}
		})
	}
}

func TestAntigravitySignInRelaysTheMaskedProgramScreen(t *testing.T) {
	t.Parallel()
	const code, token, scope = "fixture-authorization-code", "fixture-token-value", "fixture-scope-value"
	home := t.TempDir()
	if err := prepareAntigravityDirectories(home); err != nil {
		t.Fatal(err)
	}
	pair := antigravityPair{token: []byte(token), scope: []byte(scope)}
	if err := restoreAntigravityPair(home, pair); err != nil {
		t.Fatal(err)
	}
	master, terminal, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer terminal.Close()
	if err := disableAntigravityEcho(terminal); err != nil {
		t.Fatal(err)
	}
	store := new(signInStoreDouble)
	reports, attempt, done := startAntigravityTestTerminal(t, master, home, store)
	if !attempt.accept(&linkv1.SignInInput{Sequence: 1, Data: []byte(code + "\r"), AuthorizationCode: true}) {
		t.Fatal("The attempt refused the authorization code.")
	}
	program := make(chan error, 1)
	go func() {
		defer terminal.Close()
		input := make([]byte, 128)
		n, err := terminal.Read(input)
		if err != nil || string(input[:n]) != code+"\n" {
			program <- fmt.Errorf("the program read %d bytes: %v", n, err)
			return
		}
		_, err = fmt.Fprintf(terminal, "\x1b[2J\x1b[HOpen: %s\nPaste the authorization code: %s\nSaved %s and %s.\n", antigravityTestURL, code, token, scope)
		program <- err
	}()
	select {
	case err := <-program:
		if err != nil {
			t.Fatal(err)
		}
	case <-reports.ctx.Done():
		t.Fatal(reports.ctx.Err())
	}
	<-done
	want := "\x1b[2J\x1b[HOpen: " + antigravityTestURL + "\r\nPaste the authorization code: [redacted]\r\nSaved [redacted] and [redacted].\r\n"
	if got := reports.text(t); got != want {
		t.Fatalf("Terminal output = %q, want %q.", got, want)
	}
	if !slices.Equal(reports.addresses, []string{antigravityTestURL}) {
		t.Fatalf("Authorization addresses = %q.", reports.addresses)
	}
	if masked, _, _ := store.state(); slices.Contains(masked, code) {
		t.Fatal("The authorization code was registered beyond its attempt.")
	}
}

type antigravityTestReports struct {
	signInReports
	ctx          context.Context
	addresses    []string
	addressReady chan struct{}
}

func startAntigravityTestTerminal(t *testing.T, master *os.File, home string, store *signInStoreDouble) (*antigravityTestReports, *signInAttempt, <-chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	reports := &antigravityTestReports{ctx: ctx, addressReady: make(chan struct{}, 1)}
	request := terminalBegin()
	request.Harness = antigravityHarness
	attempt := &signInAttempt{
		input: make(chan *linkv1.SignInInput, signInHeldInputs), next: 1,
		held: make(map[uint64]*linkv1.SignInInput),
	}
	conversation := &signInConversation{
		runner: &Runner{opts: Options{SignInStore: store, Filter: OutputFilter{
			NewText: func() TextStream { return &signInMaskStream{store: store} },
		}}},
		request: request, attempt: attempt, master: master, readDone: make(chan struct{}),
		relay: signInRelay{attempt: signInAttemptID, emit: func(ctx context.Context, event *linkv1.Event) (uint64, error) {
			if address := event.GetSignInOutput().GetAuthorizationUrl(); address != "" {
				reports.addresses = append(reports.addresses, address)
				select {
				case reports.addressReady <- struct{}{}:
				default:
				}
			}
			return reports.emit(ctx, event)
		}},
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		conversation.runAntigravity(ctx, home)
	}()
	t.Cleanup(func() {
		cancel()
		_ = master.Close()
		<-done
		conversation.close()
	})
	return reports, attempt, done
}
