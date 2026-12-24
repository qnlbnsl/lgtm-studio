package signins

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/usage"
)

func TestWatchSignInMethodsRequiresSession(t *testing.T) {
	t.Parallel()
	s := &Service{}
	err := s.WatchSignInMethods(t.Context(), connect.NewRequest(&lgtmv1.WatchSignInMethodsRequest{}), nil)
	requireCode(t, err, connect.CodeUnauthenticated)
}

func TestServerHeldKeySignIn(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "sign_in_key")
	machineID := f.addMachine(t, "Key machine", HarnessCodex)
	f.service.SetCurrentStart(func(_ context.Context, _ *store.Tx, machine, _ string) (bool, error) {
		return machine == machineID, nil
	})
	const key = "fixture-programming-interface-key-one"
	const replacement = "fixture-programming-interface-key-two"
	added, err := f.service.AddSignIn(t.Context(), request(f, &lgtmv1.AddSignInRequest{
		Harness: HarnessCodex, Name: "Key account", Secret: &lgtmv1.AddSignInRequest_ApiKey{ApiKey: key},
	}))
	if err != nil {
		t.Fatalf("Adding a Codex key failed: %v", err)
	}
	id := added.Msg.GetSignIn().GetId()
	if signIns := f.snapshot(t); len(signIns) != 1 || signIns[0].GetKind() != lgtmv1.SignInKind_SIGN_IN_KIND_KEY {
		t.Fatal("The snapshot did not keep the key kind.")
	}
	checkHandout := func(machine, want string, revision uint64, code connect.Code) {
		t.Helper()
		response, err := f.handOut(t, machine, id)
		if code != 0 {
			requireCode(t, err, code)
			return
		}
		if err != nil || response.GetApiKey() != want || response.GetRevision() != revision {
			t.Fatalf("The handout did not return the key at revision %d: %v", revision, err)
		}
	}
	checkHandout(machineID, key, 1, 0)
	checkHandout("another-machine", "", 0, connect.CodePermissionDenied)
	_, err = f.service.ReplaceSignInSecret(t.Context(), request(f, &lgtmv1.ReplaceSignInSecretRequest{
		SignInId: id, Secret: &lgtmv1.ReplaceSignInSecretRequest_ClaudeToken{ClaudeToken: firstToken},
	}))
	requireCode(t, err, connect.CodeInvalidArgument)
	renewed, err := f.service.ReplaceSignInSecret(t.Context(), request(f, &lgtmv1.ReplaceSignInSecretRequest{
		SignInId: id, Secret: &lgtmv1.ReplaceSignInSecretRequest_ApiKey{ApiKey: replacement},
	}))
	if err != nil {
		t.Fatalf("Replacing the key failed: %v", err)
	}
	public, err := proto.Marshal(renewed.Msg)
	if err != nil {
		t.Fatal(err)
	}
	dump := f.dump(t)
	for _, value := range []string{key, replacement} {
		if strings.Contains(string(public), value) || strings.Contains(dump, value) {
			t.Fatal("A key escaped the vault into a public reply or a database row.")
		}
	}
	checkHandout(machineID, replacement, 2, 0)
	_, err = f.service.SignOut(t.Context(), request(f, &lgtmv1.SignInServiceSignOutRequest{SignInId: id, RunnerId: &machineID}))
	if err != nil {
		t.Fatal(err)
	}
	checkHandout(machineID, "", 0, connect.CodeFailedPrecondition)
	if signIns := f.snapshot(t); len(signIns) != 1 || signIns[0].GetKind() != lgtmv1.SignInKind_SIGN_IN_KIND_KEY {
		t.Fatal("Signing out changed the kind of the sign-in.")
	}
}

func TestWatchSignInMethodsSendsCatalogue(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "sign_in_catalogue")
	password, err := auth.NewPassword("fixture-watch-password")
	if err != nil {
		t.Fatal(err)
	}
	sessions := auth.NewSessions(f.store, password)
	token, err := sessions.Issue(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	origin, err := auth.NewOriginPolicy("http://127.0.0.1", nil)
	if err != nil {
		t.Fatal(err)
	}
	f.service.sessions = sessions
	follower, err := store.StartFollower(t.Context(), f.store, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(follower.Close)
	f.service.follower = follower
	server := httptest.NewServer(api.NewHandler(api.Options{Sessions: sessions, Origins: origin, SignIns: f.service}))
	defer server.Close()
	client := lgtmv1connect.NewSignInServiceClient(server.Client(), server.URL)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req := connect.NewRequest(&lgtmv1.WatchSignInMethodsRequest{})
	req.Header().Set("Cookie", auth.CookieName+"="+token)
	stream, err := client.WatchSignInMethods(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if !stream.Receive() {
		t.Fatalf("No methods snapshot arrived: %v", stream.Err())
	}
	msg := stream.Msg()
	basic := []lgtmv1.SignInKind{
		lgtmv1.SignInKind_SIGN_IN_KIND_SUBSCRIPTION,
		lgtmv1.SignInKind_SIGN_IN_KIND_KEY,
	}
	want := []*lgtmv1.HarnessSignInMethods{
		{Harness: HarnessClaude, Kinds: basic},
		{Harness: HarnessCodex, Kinds: basic},
		{
			Harness: HarnessAntigravity, Kinds: append(basic, lgtmv1.SignInKind_SIGN_IN_KIND_PLATFORM),
			Platforms: []*lgtmv1.PlatformFields{{
				Platform: "vertex", Variables: []string{"GOOGLE_CLOUD_PROJECT", "GOOGLE_CLOUD_LOCATION"},
				CredentialsFile: true,
			}},
		},
		{Harness: HarnessCursor, Kinds: basic},
	}
	methods := msg.GetAll().GetHarnesses()
	if msg.GetPosition() == nil || len(methods) != len(want) {
		t.Fatalf("The methods snapshot was %v.", msg)
	}
	for i, method := range methods {
		if !proto.Equal(method, want[i]) {
			t.Errorf("The method at position %d was %v, want %v.", i, method, want[i])
		}
	}
}

func TestPlatformSignInValidatesAndHandsOutDocument(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "sign_in_platform")
	f.service.platformFields = []*lgtmv1.PlatformFields{{
		Platform: "vertex", Variables: []string{"FIXTURE_PROJECT", "FIXTURE_TOKEN"},
		SecretVariables: []string{"FIXTURE_TOKEN"}, CredentialsFile: true,
	}}
	const secret = "fixture-platform-secret-value"
	const credentials = "fixture-platform-credentials"
	add := func(harness string, platform *lgtmv1.PlatformSecret) (*connect.Response[lgtmv1.AddSignInResponse], error) {
		return f.service.AddSignIn(t.Context(), request(f, &lgtmv1.AddSignInRequest{
			Harness: harness, Name: "Platform account", Secret: &lgtmv1.AddSignInRequest_Platform{Platform: platform},
		}))
	}
	document := &lgtmv1.PlatformSecret{Platform: "vertex", CredentialsFile: []byte(credentials),
		Variables: []*lgtmv1.SecretVariable{{Name: "FIXTURE_PROJECT", Value: "project"}, {Name: "FIXTURE_TOKEN", Value: secret}}}
	_, err := add(HarnessCodex, document)
	requireCode(t, err, connect.CodeInvalidArgument)
	for _, name := range []string{"PATH", "FIXTURE_PROJECT"} {
		invalid := proto.CloneOf(document)
		invalid.Variables = append(invalid.Variables, &lgtmv1.SecretVariable{Name: name, Value: secret})
		_, err = add(HarnessClaude, invalid)
		requireCode(t, err, connect.CodeInvalidArgument)
		if strings.Contains(err.Error(), secret) {
			t.Fatal("The validation error contained a secret value.")
		}
	}
	reply, err := add(HarnessClaude, document)
	if err != nil {
		t.Fatalf("Adding an offered platform failed: %v", err)
	}
	saved := reply.Msg.GetSignIn()
	if saved.GetKind() != lgtmv1.SignInKind_SIGN_IN_KIND_PLATFORM || saved.GetPlatform() != "vertex" {
		t.Fatalf("The public sign-in did not name the Vertex platform: %v", saved)
	}
	machine := f.addMachine(t, "Cloud machine", HarnessClaude)
	f.enqueue(t, machine, describe(HarnessClaude, saved.GetId()), "describe_harness")
	fetched, err := f.handOut(t, machine, saved.GetId())
	if err != nil {
		t.Fatal(err)
	}
	got := fetched.GetPlatform()
	if got.GetPlatform() != "vertex" || string(got.GetCredentialsFile()) != credentials ||
		len(got.GetVariables()) != 2 || got.GetVariables()[1].GetValue() != secret {
		t.Fatal("The authorized machine did not receive the platform document.")
	}
	dump := f.dump(t)
	if strings.Contains(dump, secret) || strings.Contains(dump, credentials) {
		t.Fatal("The database held a platform secret outside OpenBao.")
	}
}

func TestMachineSignInRejectsSharedKey(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "sign_in_key_attempt")
	machine := f.addMachine(t, "Codex machine", HarnessCodex)
	commands := &recordedCommands{online: map[string]bool{machine: true}}
	f.service.commands = commands
	added, err := f.service.AddSignIn(t.Context(), request(f, &lgtmv1.AddSignInRequest{
		Harness: HarnessCodex, Name: "Key", Secret: &lgtmv1.AddSignInRequest_ApiKey{ApiKey: "fixture-key"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.service.StartMachineSignIn(t.Context(), request(f, &lgtmv1.StartMachineSignInRequest{
		SignInId: added.Msg.GetSignIn().GetId(), RunnerId: machine,
		Method: lgtmv1.SignInMethod_SIGN_IN_METHOD_DEVICE_CODE,
	}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || commands.count() != 0 {
		t.Fatalf("An attempt on a key returned %v and enqueued %d commands.", err, commands.count())
	}
}

func TestPlatformCredentialsFitPublicRequestLimits(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "sign_in_platform_body")
	fields := &lgtmv1.PlatformFields{Platform: "vertex", CredentialsFile: true}
	document := &lgtmv1.PlatformSecret{Platform: "vertex", CredentialsFile: make([]byte, 32768)}
	for i := range 16 {
		name := fmt.Sprintf("FIXTURE_%02d", i)
		fields.Variables = append(fields.Variables, name)
		document.Variables = append(document.Variables, &lgtmv1.SecretVariable{Name: name, Value: strings.Repeat("\x01", 4096)})
	}
	f.service.platformFields = []*lgtmv1.PlatformFields{fields}
	password, err := auth.NewPassword("fixture-body-password")
	if err != nil {
		t.Fatal(err)
	}
	sessions := auth.NewSessions(f.store, password)
	token, err := sessions.Issue(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	origins, err := auth.NewOriginPolicy("http://127.0.0.1", nil)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(api.NewHandler(api.Options{Sessions: sessions, Origins: origins, SignIns: f.service}))
	defer server.Close()
	client := lgtmv1connect.NewSignInServiceClient(server.Client(), server.URL, connect.WithProtoJSON())
	add := request(f, &lgtmv1.AddSignInRequest{
		Harness: HarnessClaude, Name: "Large platform", Secret: &lgtmv1.AddSignInRequest_Platform{Platform: document},
	})
	add.Header().Set("Cookie", auth.CookieName+"="+token)
	added, err := client.AddSignIn(t.Context(), add)
	if err != nil {
		t.Fatalf("The router refused a maximum-sized platform sign-in: %v", err)
	}
	id := added.Msg.GetSignIn().GetId()
	replace := request(f, &lgtmv1.ReplaceSignInSecretRequest{
		SignInId: id, Secret: &lgtmv1.ReplaceSignInSecretRequest_Platform{Platform: document},
	})
	replace.Header().Set("Cookie", auth.CookieName+"="+token)
	if _, err := client.ReplaceSignInSecret(t.Context(), replace); err != nil {
		t.Fatalf("The router refused a maximum-sized replacement: %v", err)
	}
	update := request(f, &lgtmv1.UpdateSignInRequest{SignInId: id, Name: proto.String(strings.Repeat("n", 40<<10))})
	update.Header().Set("Cookie", auth.CookieName+"="+token)
	_, err = client.UpdateSignIn(t.Context(), update)
	requireCode(t, err, connect.CodeResourceExhausted)
}

func TestUsageForKeyIgnoresWindows(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "sign_in_key_usage")
	if err := f.store.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(),
		agents.Migrations(), Migrations(), usage.Migrations()); err != nil {
		t.Fatal(err)
	}
	machineID := f.addMachine(t, "Usage machine", HarnessCodex)
	id, err := store.NewID()
	if err != nil {
		t.Fatal(err)
	}
	svc := usage.NewService(f.store, nil, nil, nil)
	start := &linkv1.StartAgent{AgentId: id, Harness: HarnessCodex, SignInId: &id}
	err = f.store.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO sign_ins (id, harness, name, position, added_at, secret_changed_at, kind, has_token)
VALUES ($1, 'codex', 'Usage key', 0, clock_timestamp(), clock_timestamp(), 'key', true)`, id)
		if err != nil {
			return err
		}
		if err := svc.PrepareAgentStart(ctx, tx, machineID, start); err != nil {
			return err
		}
		if err := svc.AgentStartEnqueued(ctx, tx, machineID, id, start); err != nil {
			return err
		}
		var binding string
		if err := tx.QueryRow(ctx, `SELECT account_id FROM usage_starts WHERE start_id = $1`, id).Scan(&binding); err != nil {
			return err
		}
		return svc.ApplyAccountUsageObserved(ctx, tx, machineID, &linkv1.Event{
			Report: &linkv1.Event_AccountUsageObserved{AccountUsageObserved: &linkv1.AccountUsageObserved{
				Harness: HarnessCodex, SignInId: &id, AccountId: binding,
				ObservedAt: timestamppb.Now(), Complete: true,
				Limits: []*linkv1.AccountLimitReading{{Key: "primary", UsedBasisPoints: proto.Uint32(9000)}},
			}},
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	err = f.store.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		account, binding, found, err := usage.ReadSignInAccount(ctx, tx, machineID, id)
		if err != nil {
			return err
		}
		var ledgerBinding string
		if err := tx.QueryRow(ctx, `SELECT account_id FROM usage_starts WHERE start_id = $1`, id).Scan(&ledgerBinding); err != nil {
			return err
		}
		if !found || !account.SignedIn || len(account.Limits) != 0 || binding != "" || account.AccountID != ledgerBinding || ledgerBinding == "" {
			t.Error("The key start did not create a shared usage account with an internal binding and unknown windows.")
		}
		return nil
	})
	if err != nil || start.AccountId != nil {
		t.Fatalf("The key start leaked an internal binding into the start command or could not be read: %v", err)
	}
}
