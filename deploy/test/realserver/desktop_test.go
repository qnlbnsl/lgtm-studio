package realserver

import (
	"io"
	"os"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

// TestDesktopServer serves deploy/test/desktop-real.sh. It writes the server's address to the named
// file and runs until its standard input ends.
func TestDesktopServer(t *testing.T) {
	file := os.Getenv("LGTM_DESKTOP_SERVER_FILE")
	if file == "" {
		t.Skip("deploy/test/desktop-real.sh runs this server")
	}
	server := servertest.Start(t, servertest.Options{Password: os.Getenv("LGTM_DESKTOP_SERVER_PASSWORD"), EphemeralDisplayPorts: true, Log: os.Stdout})
	if err := os.WriteFile(file, []byte(server.URL), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, os.Stdin)
}
