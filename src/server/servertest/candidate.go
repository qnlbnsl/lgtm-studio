package servertest

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/app"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/config"
)

// PrepareCandidate keeps the port, disposable database and test vault in the
// browser fixture while the actual server can be killed and relaunched.
func PrepareCandidate(t testing.TB, password, website string, log io.Writer) *Server {
	s := prepare(t, Options{Local: os.Getenv("LGTM_TEST_POSTGRES") == "", Password: password, Log: log})
	s.env["LGTM_ALLOWED_ORIGINS"] = website
	if s.keys != nil {
		s.keys.file = filepath.Join(filepath.Dir(s.cfg.DataFolder), "test-key")
	}
	return s
}

// ServeCandidate runs only in the child, with settings supplied over a pipe.
// The local fixture never goes through the operating system's keyring.
func ServeCandidate(ctx context.Context, env map[string]string) error {
	cfg, err := config.Load(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	if err != nil {
		return err
	}
	cfg.DisplayPorts = make([]int, len(cfg.DisplayPorts))
	var seams app.LinkSeams
	if cfg.Profile == config.Local {
		seams.LocalKeys = &userKeys{file: filepath.Join(filepath.Dir(cfg.DataFolder), "test-key")}
	}
	server, err := app.StartWithLinkSeams(ctx, cfg, slog.New(slog.NewTextHandler(os.Stderr, nil)), seams)
	if err != nil {
		return err
	}
	defer server.Close()
	return server.Wait()
}
