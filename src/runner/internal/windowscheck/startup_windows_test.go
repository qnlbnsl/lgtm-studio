// Package windowscheck exercises the Windows client startup path with a
// synthetic profile and a loopback-only enrollment server.
package windowscheck

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"golang.org/x/sys/windows"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/app"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/config"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/enroll"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/state"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/statetest"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/sysinfo"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func openState(t *testing.T, dir string) *state.Folder {
	t.Helper()
	f, err := statetest.Folder(t, dir)
	check(t, err)
	t.Cleanup(func() { check(t, f.Close()) })
	return f
}

func TestWindowsPrivateStateAndRestart(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "private state")
	first := openState(t, dir)
	paths := first.Paths()
	if other, err := state.Open(dir); !errors.Is(err, state.ErrFolderLocked) {
		if other != nil {
			other.Close()
		}
		t.Fatalf("second client was not refused as locked: %v", err)
	}
	key, err := enroll.Create(paths.Key)
	check(t, err)
	if _, err := enroll.Create(paths.Key); !errors.Is(err, enroll.ErrKeyExists) {
		t.Fatalf("key replacement should fail: %v", err)
	}
	store, err := statetest.Store(t, link.CreateStore, first, link.StoreOptions{})
	check(t, err)
	t.Cleanup(func() { _ = store.Close() })
	payload := []byte("durable fixture event")
	number, err := store.Append(payload)
	check(t, err)
	if number != 1 {
		t.Fatal("unexpected initial sequence")
	}
	if err := first.Close(); !errors.Is(err, state.ErrStoreOpen) {
		t.Fatalf("state released with the store open: %v", err)
	}
	check(t, store.Close())
	check(t, first.Close())
	for _, path := range []string{dir, paths.Lock, paths.Key, paths.Store} {
		info, err := os.Lstat(path)
		check(t, err)
		if !platform.PrivatePath(path, info) {
			t.Fatalf("unprotected %s", filepath.Base(path))
		}
	}
	second := openState(t, dir)
	reloaded, err := enroll.LoadVerified(second.Paths().Key, key.PublicKey(), nil)
	check(t, err)
	if !ed25519.Verify(key.PublicKey(), payload, reloaded.Sign(payload)) {
		t.Fatal("machine identity changed")
	}
	reopened, err := statetest.Store(t, link.OpenStore, second, link.StoreOptions{})
	check(t, err)
	defer reopened.Close()
	events, err := reopened.Read(number, 1)
	check(t, err)
	if len(events) != 1 || events[0].Seq != number || !bytes.Equal(events[0].Payload, payload) || reopened.Next() != 2 {
		t.Fatal("the event did not survive reopening client.db")
	}
	check(t, reopened.Ack(number))
	if reopened.Len() != 0 {
		t.Fatal("acknowledged event retained")
	}
}

// Grant read access only to a fictitious non-owner SID on a throwaway
// fixture. No real profile or client state is involved.
func allowForeignReader(t *testing.T, path string) {
	t.Helper()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	check(t, err)
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;SY)(A;;FA;;;" + user.User.Sid.String() + ")(A;;FR;;;S-1-5-21-111111111-222222222-333333333-444444444)")
	check(t, err)
	acl, _, err := sd.DACL()
	check(t, err)
	check(t, windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil))
	runtime.KeepAlive(sd)
}

func TestWindowsRefusesExposedState(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "private")
	folder := openState(t, dir)
	paths := folder.Paths()
	_, err := enroll.Create(paths.Key)
	check(t, err)
	store, err := statetest.Store(t, link.CreateStore, folder, link.StoreOptions{})
	check(t, err)
	check(t, store.Close())
	allowForeignReader(t, paths.Key)
	if _, err := enroll.Load(paths.Key); !errors.Is(err, enroll.ErrKeyExposed) {
		t.Fatalf("unexpected key policy result: %v", err)
	}
	allowForeignReader(t, paths.Store)
	if db, err := statetest.Store(t, link.OpenStore, folder, link.StoreOptions{}); !errors.Is(err, link.ErrStoreUnsafe) {
		if db != nil {
			db.Close()
		}
		t.Fatalf("unexpected store policy result: %v", err)
	}
	check(t, folder.Close())
	allowForeignReader(t, dir)
	if exposed, err := state.Open(dir); !errors.Is(err, state.ErrFolderExposed) {
		if exposed != nil {
			exposed.Close()
		}
		t.Fatalf("unexpected folder policy result: %v", err)
	}
}

func TestWindowsFactsAndLoad(t *testing.T) {
	t.Parallel()
	facts, err := sysinfo.ReadFacts("1.0.0-test")
	check(t, err)
	if facts.OS != sysinfo.OSWindows || facts.Arch != runtime.GOARCH || facts.Cores == 0 || facts.MemoryBytes == 0 || facts.Hostname == "" || facts.ClientVersion != "1.0.0-test" {
		t.Fatal("incomplete Windows machine facts")
	}
	for range 2 {
		load, err := sysinfo.ReadLoad()
		check(t, err)
		if load.CPUPercent > 100 || load.MemoryPercent > 100 {
			t.Fatal("machine load outside percentage range")
		}
	}
}

const machineID = "0195977c-0000-7000-8000-000000000008"
const tokenID = "0195977c-0000-7000-8000-000000000009"

type peer struct {
	linkv1connect.UnimplementedLinkServiceHandler
	key    ed25519.PrivateKey
	secret []byte
	mu     sync.Mutex
	client ed25519.PublicKey
}

func (p *peer) Join(_ context.Context, req *connect.Request[linkv1.JoinRequest]) (*connect.Response[linkv1.JoinResponse], error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	msg := req.Msg
	if p.client != nil || msg.GetTokenId() != tokenID || !bytes.Equal(msg.GetTokenSecret(), p.secret) || len(msg.GetMachinePublicKey()) != ed25519.PublicKeySize {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("unexpected enrollment request"))
	}
	p.client = bytes.Clone(msg.GetMachinePublicKey())
	return connect.NewResponse(&linkv1.JoinResponse{MachineId: machineID, ServerPublicKey: p.key.Public().(ed25519.PublicKey)}), nil
}

func (p *peer) Open(ctx context.Context, stream *connect.BidiStream[linkv1.OpenRequest, linkv1.OpenResponse]) error {
	frame, err := stream.Receive()
	if err != nil {
		return err
	}
	hello := frame.GetHello()
	if hello.GetMachineId() != machineID || len(hello.GetMachineNonce()) != 32 || hello.GetFirstEventNumber() == 0 {
		return errors.New("invalid client hello")
	}
	nonce := make([]byte, 32)
	rand.Read(nonce)
	proof := func(role string) []byte {
		return bytes.Join([][]byte{[]byte("lgtm-link-v1 " + role), {0, byte(len(machineID))}, []byte(machineID), hello.GetMachineNonce(), nonce}, nil)
	}
	challenge := &linkv1.Challenge{ServerNonce: nonce, ServerSignature: ed25519.Sign(p.key, proof("server"))}
	if err := stream.Send(&linkv1.OpenResponse{Kind: &linkv1.OpenResponse_Challenge{Challenge: challenge}}); err != nil {
		return err
	}
	frame, err = stream.Receive()
	if err != nil {
		return err
	}
	p.mu.Lock()
	client := p.client
	p.mu.Unlock()
	if len(client) != ed25519.PublicKeySize || !ed25519.Verify(client, proof("machine"), frame.GetProof().GetMachineSignature()) {
		return errors.New("client proof failed")
	}
	// Wait for approval. No harness scans or job dispatch are needed for this check.
	welcome := &linkv1.Welcome{LinkRevision: hello.GetLinkRevision(), ServerTime: timestamppb.Now(), State: &linkv1.MachineState{Approval: linkv1.Approval_APPROVAL_WAITING, Revision: 1}}
	if err := stream.Send(&linkv1.OpenResponse{Kind: &linkv1.OpenResponse_Welcome{Welcome: welcome}}); err != nil {
		return err
	}
	<-ctx.Done()
	return ctx.Err()
}

func TestWindowsJoinAndReconnect(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	local := filepath.Join(home, "Local App Data")
	getenv := func(name string) string {
		switch name {
		case "HOME", "USERPROFILE":
			return home
		case "LOCALAPPDATA":
			return local
		}
		return ""
	}
	dir, err := config.StateDir(getenv)
	check(t, err)
	if dir != filepath.Join(local, "LGTM Studio", "client") {
		t.Fatal("unexpected Windows state directory")
	}
	if _, err := config.StateDir(func(name string) string {
		if name == "HOME" {
			return home
		}
		return ""
	}); err == nil {
		t.Fatal("unexpected fallback to HOME")
	}
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	check(t, err)
	p := &peer{key: key, secret: make([]byte, 32)}
	rand.Read(p.secret)
	_, handler := linkv1connect.NewLinkServiceHandler(p)
	server := httptest.NewUnstartedServer(handler)
	server.Config.Protocols = new(http.Protocols)
	server.Config.Protocols.SetUnencryptedHTTP2(true)
	server.Start()
	defer server.Close()
	pin := sha256.Sum256(pub)
	wire, err := proto.Marshal(&linkv1.JoinToken{TokenId: tokenID, Secret: p.secret, Address: server.URL, ServerKeySha256: pin[:]})
	check(t, err)
	invitation := "lgtm1_" + base64.RawURLEncoding.EncodeToString(wire)
	var logs bytes.Buffer
	opts := app.Options{Getenv: getenv, Stderr: &logs, Version: "1.0.0-test"}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	check(t, app.Join(ctx, opts, server.URL, invitation))
	paths := state.PathsIn(dir)
	info, err := os.Lstat(paths.Identity)
	check(t, err)
	if !platform.PrivatePath(paths.Identity, info) {
		t.Fatal("unprotected identity")
	}
	for attempt := range 2 {
		run, stop := context.WithCancel(ctx)
		var adopted atomic.Bool
		opts.AfterHistoryAdoption = func(context.Context) { adopted.Store(true); stop() }
		status := app.Run(run, opts)
		stop()
		if status != 0 || !adopted.Load() || ctx.Err() != nil {
			t.Fatalf("startup %d did not finish reconciliation, exit %d", attempt+1, status)
		}
	}
	if strings.Contains(logs.String(), invitation) || strings.Contains(logs.String(), "PRIVATE KEY") {
		t.Fatal("credential material reached client logs")
	}
}
