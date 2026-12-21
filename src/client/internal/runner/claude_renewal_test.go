package runner

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/registryhome"
)

const expiredFixture = `{"claudeAiOauth":{"accessToken":"old-access","refreshToken":"old-refresh","expiresAt":1}}`
const renewedFixture = `{"claudeAiOauth":{"accessToken":"new-access","refreshToken":"new-refresh","expiresAt":4102444800000}}`

func claudeRenewalFixture(t *testing.T, credentials string, revision uint64) *signInFetcherDouble {
	t.Helper()
	doc, err := json.Marshal(registryhome.Document{Agent: "claude-acp", Files: map[string][]byte{registryClaudeAuth: []byte(credentials), "account-id": []byte("original")}})
	if err != nil {
		t.Fatal(err)
	}
	return &signInFetcherDouble{reply: codexSessionReply(doc, revision)}
}

func TestClaudeRenewalBeforeAccountCheck(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	for _, tc := range []struct {
		name                                                      string
		signedOut, mismatch, refuse, stale, warm, resume, cleared bool
		reason                                                    linkv1.AgentReportReason
		detail                                                    string
	}{
		{name: "renew and verify", reason: startPrepared},
		{name: "renew on resume", resume: true, reason: startPrepared},
		{name: "warm account", warm: true, reason: startPrepared},
		{name: "cleared on refresh", cleared: true, reason: startupReason(acpSignedOut)},
		{name: "explicit sign out", signedOut: true, reason: startupReason(acpSignedOut)},
		{name: "different identity", mismatch: true, reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_ACCOUNT_CHANGED, detail: "different account"},
		{name: "server refused write", refuse: true, reason: reasonOther, detail: "could not save"},
		{name: "replaced during probe", stale: true, reason: reasonOther, detail: "sign-in changed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := claimTestRoot(t)
			key, err := loadUsageKey(root)
			if err != nil {
				t.Fatal(err)
			}
			before := expiredFixture
			if tc.warm {
				before = renewedFixture
			}
			fetcher := claudeRenewalFixture(t, before, 7)
			store := &signInStoreDouble{stored: !tc.refuse}
			r := &Runner{opts: Options{StateDir: root, HelperExecutable: build.helper, Env: []string{"HOME=" + root}, Filter: fixtureFilter(), SignIns: fetcher, SignInStore: store}}
			req := signInStartRequest(claudeHarness, proto.String(signInTestID))
			req.AccountId = proto.String(usageAccountID(key, claudeHarness, "email\x00owner@example.test\x00organization\x00Fixture "+acpFixturePrivate))
			if tc.mismatch {
				req.AccountId = proto.String(strings.Repeat("0", 64))
			}
			if tc.resume {
				req.ResumeSessionId = proto.String("prior")
			}
			l := &lead{id: signInTestStart, agent: signInTestAgent, preparing: true}
			original, err := r.leadSignIn(t.Context(), l, req)
			if err != nil {
				t.Fatal(err)
			}
			script := describeACPChoices("fixture", !tc.signedOut).wait("never-release-description")
			launch := build.launch(t, root, "renew.json", "fixture", script)
			addUsageCompanion(t, &launch, root, claudeCompanionLines(usageFixtureEmail)...)
			r.opts.Launch = func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) { return launch, nil }
			var homes []string
			r.opts.StartGuard = func(ctx context.Context, spec guardSpec) (*guardProcess, error) {
				home := spec.Launch.SignIn.Home
				homes = append(homes, home)
				if home == original.Home {
					t.Fatal("probe used the live home")
				}
				if spec.Launch.Program == launch.Program {
					if tc.warm {
						t.Fatal("unexpected expiry probe")
					}
					if tc.cleared {
						if err := prepareClaudeCredentials(home, []byte("{}")); err != nil {
							t.Fatal(err)
						}
					} else if !tc.signedOut {
						if err := prepareClaudeCredentials(home, []byte(renewedFixture)); err != nil {
							t.Fatal(err)
						}
					}
					if tc.stale {
						fetcher.reply = claudeRenewalFixture(t, renewedFixture, 8).reply
					}
				} else {
					data, err := os.ReadFile(filepath.Join(home, ".credentials.json"))
					if err != nil || string(data) != renewedFixture {
						t.Fatal("identity check did not use the renewed profile")
					}
				}
				return startGuard(ctx, spec)
			}
			if got := r.checkStartAccount(t.Context(), l, req); got != tc.reason || !strings.Contains(l.preparationRefusal, tc.detail) {
				t.Fatalf("got %v %q, want %v containing %q", got, l.preparationRefusal, tc.reason, tc.detail)
			}
			for _, home := range homes {
				if _, err := os.Stat(home); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("probe home left behind")
				}
			}
			masked, writes, _ := store.state()
			wantWrites := 0
			wantFile := before
			if !tc.warm && (tc.reason == startPrepared || tc.refuse) {
				wantWrites = 1
			}
			if tc.reason == startPrepared {
				wantFile = renewedFixture
			}
			if len(writes) != wantWrites {
				t.Fatalf("got %d writes, want %d", len(writes), wantWrites)
			}
			if wantWrites > 0 {
				saved, ok := registryhome.Decode(writes[0].GetSessionDocument())
				if !ok || writes[0].BaseRevision != 7 || writes[0].SignInId != signInTestID || string(saved.Files["account-id"]) != "original" || string(saved.Files[registryClaudeAuth]) != renewedFixture || !slices.Contains(masked, "new-refresh") {
					t.Fatal("did not safely rotate only the selected credential")
				}
			}
			data, err := os.ReadFile(filepath.Join(original.Home, ".credentials.json"))
			if err != nil || string(data) != wantFile || l.signIn.CredentialRevision != 7 {
				t.Fatal("unexpected agent file or launch revision")
			}
		})
	}
}

func TestSignInServiceUnavailableIsNotSignOut(t *testing.T) {
	t.Parallel()
	fetcher := &signInFetcherDouble{reply: func(string) (*linkv1.GetSignInResponse, error) {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("sensitive details"))
	}}
	r := &Runner{opts: Options{StateDir: claimTestRoot(t), SignIns: fetcher}}
	l := &lead{}
	reason := r.prepareSignIn(t.Context(), l, signInStartRequest(claudeHarness, proto.String(signInTestID)))
	if reason != reasonOther || l.preparationRefusal != errSignInUnavailable.Error() {
		t.Fatalf("unexpected reason %v, %q", reason, l.preparationRefusal)
	}
}

func TestClaudeProbePublishesBeforeRemovingTemporaryHome(t *testing.T) {
	t.Parallel()
	root := claimTestRoot(t)
	fetcher := claudeRenewalFixture(t, expiredFixture, 7)
	store := &signInStoreDouble{stored: true}
	d := describer{stateDir: root, signIns: fetcher, signInStore: store, filter: fixtureFilter()}
	account, err := fetchHarnessSignIn(t.Context(), fetcher, root, claudeHarness, signInTestID)
	if err != nil {
		t.Fatal(err)
	}
	stale := account.material()
	var home string
	d.start = func(ctx context.Context, spec guardSpec) (*guardProcess, error) {
		home = spec.Launch.SignIn.Home
		if err := prepareClaudeCredentials(home, []byte(renewedFixture)); err != nil {
			t.Fatal(err)
		}
		return nil, context.DeadlineExceeded
	}
	err = d.guarded(t.Context(), adapterLaunch{SignIn: account}, usageProbeLimit, nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("lost original failure")
	}
	if _, err := os.Stat(home); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("profile retained")
	}
	_, writes, _ := store.state()
	if len(writes) != 1 || account.CredentialRevision != 8 || string(account.ClaudeCredentials) != renewedFixture {
		t.Fatal("temporary rotation was lost")
	}
	d.signIns = claudeRenewalFixture(t, renewedFixture, 8)
	if err := d.guarded(t.Context(), adapterLaunch{SignIn: &stale}, usageProbeLimit, nil); !errors.Is(err, errSignInStale) {
		t.Fatal("second probe reused stale credentials")
	}
}

func TestClaudeExpiryRequiresRefreshMaterial(t *testing.T) {
	t.Parallel()
	for _, data := range []string{"", renewedFixture, `{"claudeAiOauth":{"accessToken":"example","expiresAt":1}}`, `{"claudeAiOauth":{"accessToken":"example","refreshToken":"example"}}`} {
		if (&harnessSignIn{ClaudeCredentials: []byte(data)}).needsClaudeRenewal() {
			t.Fatal("unexpected renewal")
		}
	}
}

func TestClaudeRegistryCheckRejectsClearedProfile(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, next string
		signedOut  bool
	}{
		{"cleared", "{}", true},
		{"missing", "", true},
		{"missing access", `{"claudeAiOauth":{"refreshToken":"leftover"}}`, true},
		{"malformed", "{", false},
		{"rotated", renewedFixture, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := &signInStoreDouble{stored: true}
			saved, err := claudeRenewalFixture(t, expiredFixture, 7).GetSignIn(t.Context(), signInTestID)
			if err != nil {
				t.Fatal(err)
			}
			root := t.TempDir()
			if err := restoreRegistryHome(root, "claude-acp", saved.GetSessionDocument()); err != nil {
				t.Fatal(err)
			}
			if err := prepareClaudeCredentials(filepath.Join(root, ".claude"), []byte(tc.next)); err != nil {
				t.Fatal(err)
			}
			flow := registryLogin{runner: &Runner{opts: Options{SignInStore: store}}, launch: adapterLaunch{SignIn: &harnessSignIn{Home: root}}}
			rev, err := flow.syncCheckedRegistryHome(t.Context(), signInTestID, saved)
			_, writes, _ := store.state()
			if tc.next == renewedFixture {
				if err != nil || len(writes) != 1 || rev != 8 {
					t.Fatal("valid renewal not stored")
				}
				return
			}
			if err == nil || errors.Is(err, acpSignedOut) != tc.signedOut || len(writes) != 0 {
				t.Fatalf("unexpected error %v or writes %d", err, len(writes))
			}
		})
	}
}

func TestClaudeProfileReadFailureIsNotSignOut(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	if err := os.Mkdir(filepath.Join(home, ".credentials.json"), 0700); err != nil {
		t.Fatal(err)
	}
	d := describer{stageRenewal: true, signInStore: &signInStoreDouble{}}
	err := d.captureClaudeRenewal(t.Context(), &harnessSignIn{ClaudeCredentials: []byte(expiredFixture)}, home)
	if err == nil || errors.Is(err, acpSignedOut) || !strings.Contains(signInDiagnostic(err), "read") {
		t.Fatalf("wrong diagnostic: %v", err)
	}
}

func TestClaudeCoordinatedRenewal(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	root := claimTestRoot(t)
	grant := claudeRenewalFixture(t, expiredFixture, 7)
	const access = `{"claudeAiOauth":{"accessToken":"new-access","expiresAt":4102444800000}}`
	fresh := claudeRenewalFixture(t, access, 8)
	store := &signInStoreDouble{stored: true}
	r := &Runner{opts: Options{StateDir: root, HelperExecutable: build.helper, Env: []string{"HOME=" + root}, Filter: fixtureFilter(), SignInStore: store}}
	launch := build.launch(t, root, "renew.json", "fixture", describeACPChoices("fixture", true).wait("never-release-description"))
	r.adapter = func(context.Context, bool) (adapterLaunch, error) { return launch, nil }
	var home string
	r.opts.StartGuard = func(ctx context.Context, spec guardSpec) (*guardProcess, error) {
		home = spec.Launch.SignIn.Home
		if err := prepareClaudeCredentials(home, []byte(renewedFixture)); err != nil {
			t.Fatal(err)
		}
		return startGuard(ctx, spec)
	}
	source := &signInFetcherDouble{reply: func(id string) (*linkv1.GetSignInResponse, error) {
		_, puts, _ := store.state()
		if len(puts) == 0 {
			v, err := grant.GetSignIn(t.Context(), id)
			v.RenewalId = strings.Repeat("a", 32)
			v.LoginRevision = 5
			return v, err
		}
		v, err := fresh.GetSignIn(t.Context(), id)
		v.LoginRevision = 5
		return v, err
	}}
	r.opts.SignIns = coordinatedSignIns{source: source, runner: r}
	got, err := fetchHarnessSignIn(t.Context(), r.opts.SignIns, root, claudeHarness, signInTestID)
	if err != nil {
		t.Fatal(err)
	}
	if string(got.ClaudeCredentials) != access || !got.coversRevision(7) || !got.coversRevision(5) || got.coversRevision(4) || got.coversRevision(9) {
		t.Fatal("unexpected login or rotation boundary")
	}
	_, puts, _ := store.state()
	if len(puts) != 1 || puts[0].RenewalId != strings.Repeat("a", 32) || puts[0].BaseRevision != 7 {
		t.Fatal("grant was not used exactly once")
	}
	doc, ok := registryhome.Decode(puts[0].GetSessionDocument())
	if !ok || string(doc.Files[registryClaudeAuth]) != renewedFixture {
		t.Fatal("renewed profile was not published")
	}
	if _, err := os.Stat(home); home == "" || !errors.Is(err, os.ErrNotExist) {
		t.Fatal("probe home was retained")
	}
}

func TestClaudeLiveProfilesShareOneFetchWithinLogin(t *testing.T) {
	t.Parallel()
	const access = `{"claudeAiOauth":{"accessToken":"new-access","expiresAt":4102444800000}}`
	fresh := claudeRenewalFixture(t, access, 8)
	source := &signInFetcherDouble{reply: func(id string) (*linkv1.GetSignInResponse, error) {
		v, err := fresh.GetSignIn(t.Context(), id)
		v.LoginRevision = 5
		return v, err
	}}
	store := &signInStoreDouble{}
	r := &Runner{opts: Options{SignIns: source, SignInStore: store}, leads: map[string]*lead{}}
	for _, id := range []string{"one", "two", "replaced"} {
		s := &harnessSignIn{Home: t.TempDir(), SignInID: signInTestID, ClaudeLoginRevision: 5, CredentialRevision: 7, ClaudeCredentials: []byte(expiredFixture)}
		if id == "replaced" {
			s.ClaudeLoginRevision = 1
			s.CredentialRevision = 4
		}
		if err := prepareClaudeCredentials(s.Home, s.ClaudeCredentials); err != nil {
			t.Fatal(err)
		}
		r.leads[id] = &lead{id: id, signIn: s}
	}
	r.syncLiveClaudeProfiles(t.Context())
	for id, l := range r.leads {
		want := access
		if id == "replaced" {
			want = expiredFixture
		}
		got, err := os.ReadFile(filepath.Join(l.signIn.Home, ".credentials.json"))
		if err != nil || string(got) != want || string(l.signIn.ClaudeCredentials) != want {
			t.Fatalf("wrong credential in %s", id)
		}
	}
	if _, puts, _ := store.state(); len(puts) != 0 || len(source.requests()) != 1 {
		t.Fatal("duplicate renewal or profile uploaded by running agent")
	}
}
