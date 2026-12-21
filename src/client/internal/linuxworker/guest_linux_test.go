package linuxworker

import (
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/enroll"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/sandbox"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/state"
)

func TestGuestIsolationPrerequisites(t *testing.T) {
	t.Parallel()
	const kernel = "6.6.87.2-microsoft-standard-WSL2"
	const mounts = "1 2 3:4 / / rw - ext4 /dev/sda rw"
	if !guestFiles(kernel, mounts, false) {
		t.Fatal("rejected a dedicated guest")
	}
	if guestFiles("linux", mounts, false) || guestFiles(kernel, "", false) || guestFiles(kernel, mounts, true) || guestFiles(kernel, mounts+"\n0 2 9:9 / /mnt/c rw - 9p drive rw,aname=drvfs", false) {
		t.Fatal("accepted an unsafe guest")
	}
}

func TestGuestEnrollmentStatus(t *testing.T) {
	// Serial. A concurrent fork can inherit the lock until exec, blocking the immediate reopen.
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "state")
	first, err := readStatus(dir)
	if err != nil || first.State != ready || first.Enrolled {
		t.Fatal(first, err)
	}
	f, err := state.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	key, err := enroll.Create(f.Paths().Key)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	pending, err := readStatus(dir)
	if err != nil || pending.Enrolled {
		t.Fatal("pending join cannot retry", err)
	}
	f, err = state.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	saved := enroll.Server{Address: "https://server.invalid", MachineID: "0190aef2-8c33-7547-a204-1a0f4583c82d", PublicKey: pub, ClientPublicKey: key.PublicKey()}
	if err := enroll.SaveServer(f, saved); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := readStatus(dir); err == nil {
		t.Fatal("lost database became a new installation")
	}
	if err := os.WriteFile(f.Paths().Store, []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := readStatus(dir)
	if err != nil || !got.Enrolled || got.Address != saved.Address || got.MachineID != saved.MachineID {
		t.Fatal(got, err)
	}
	raw, _ := json.Marshal(got)
	if strings.Contains(strings.ToLower(string(raw)), "key") {
		t.Fatal("status disclosed key material")
	}
	if err := os.Remove(f.Paths().Key); err != nil {
		t.Fatal(err)
	}
	if _, err := readStatus(dir); err == nil {
		t.Fatal("accepted missing device key")
	}
}

func TestWorkerJobIsolation(t *testing.T) {
	t.Parallel()
	program, ok := sandbox.Choose("")
	if !ok {
		t.Skip("the system bubblewrap installation is unavailable")
	}
	if err := checkJob(t.Context(), program, t.TempDir()); err != nil {
		t.Fatal(err)
	}
}

func TestWorkerLoopbackBeforeEnrollment(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/healthz" || r.Header.Get("Authorization") != "" {
			t.Error("unexpected request")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	if err := checkLoopback(t.Context(), server.URL); err != nil {
		t.Fatal(err)
	}
	redirect := httptest.NewServer(http.RedirectHandler(server.URL+"/healthz", 302))
	defer redirect.Close()
	if checkLoopback(t.Context(), redirect.URL) == nil {
		t.Fatal("followed a redirect")
	}
	for _, target := range []string{"https://server.invalid", "http://server.invalid:1234", "http://user@127.0.0.1:1234", "http://127.0.0.1:1234/path"} {
		if validArgs([]string{"check", target}) {
			t.Fatal("accepted non-local check target")
		}
	}
}
