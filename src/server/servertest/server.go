// Package servertest starts the real server application in process, for tests outside the server's internal packages.
// Dedicated fixtures use disposable PostgreSQL and OpenBao. Local fixtures use a private directory and an in-memory key store.
package servertest

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/app"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/config"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/porttest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/vault/vaulttest"
)

// Options configures a fixture.
type Options struct {
	// EphemeralDisplayPorts lets the kernel choose every preview frame port.
	EphemeralDisplayPorts bool
	// Local selects the desktop profile. Its key store outlives every restart of this fixture.
	Local bool
	// Password is the website password the server starts with.
	Password string
	// Log receives application diagnostics in JavaScript Object Notation when set.
	Log io.Writer
	// LinkSeams lets tests observe link phases on start and after restart.
	LinkSeams LinkSeams
	// PreparedSchema starts the fixture with a private copy of an empty, migrated database.
	PreparedSchema bool
	// ConfigurePostgres configures a fresh copy of the pool settings before each launch.
	ConfigurePostgres func(*pgxpool.Config)
	// Limits sets the service time limits for each launch. A zero field uses the production value.
	Limits app.Limits
	// RunnerDownloads is the folder of the runner installer and programs that the server hands out.
	RunnerDownloads string
	// GitHubAPI is the base address of a stand-in of GitHub's API for the Connections service.
	// Empty means GitHub.
	GitHubAPI string
	// GitHubWeb is the base address of a stand-in for GitHub's browser and OAuth routes.
	GitHubWeb string
	// GitHubNow controls the expiry of GitHub App credentials and state across server restarts.
	GitHubNow func() time.Time
	// NotifySMTPRoots trusts the paired SMTP relay's certificate.
	NotifySMTPRoots *x509.CertPool
}

// LinkSeams lets tests observe link phases.
type LinkSeams struct {
	AfterProof, AfterAdmission func(context.Context, string)
	// BeforeEventAck observes each committed mark advance before the acknowledgement.
	BeforeEventAck func(context.Context, string, uint64)
	// BeforeEventCommit can abort the whole event write after report handling and before the mark advances.
	// For a fresh AgentStarts inventory it runs after both inventory hooks and the covered settlements,
	// so an abort also rolls back their effects, the readiness bit and the outbox wake.
	BeforeEventCommit func(context.Context, string, uint64) error
	// BeforeCommandSend runs after the command claim commits and before the send begins.
	BeforeCommandSend func(context.Context, string, string) error
}

// Server is a running fixture. Its runner speaks cleartext HTTP/2 and keeps its cookies across restarts.
// Start, Stop and Restart may run on any goroutine. SigningPublicKey changes only in Start and Restart,
// so a test reads it on the goroutine that restarts, or after the restart has returned.
type Server struct {
	URL              string
	HTTPClient       *http.Client
	SigningPublicKey ed25519.PublicKey

	keys              *userKeys
	env               map[string]string
	cfg               config.Config
	transport         *http.Transport
	log               *slog.Logger
	linkSeams         LinkSeams
	limits            app.Limits
	configurePostgres func(*pgxpool.Config)
	gitHubAPI         string
	gitHubWeb         string
	gitHubNow         func() time.Time
	notifySMTPRoots   *x509.CertPool
	port              *porttest.Port

	// mu guards app, which launch sets and stop clears.
	mu          sync.Mutex
	app         *app.Server
	queuePasses chan chan error
}

// clientTimeout bounds one request from the fixture's website runner. It is a bound for a stuck request, not a
// proof of speed. A sign-in derives a 64-mebibyte scrypt key, which took 1.6 seconds with the race detector on
// 2026-11-29, and sign-ins of many paired cases side by side ran past ten seconds on a loaded host.
const clientTimeout = 30 * time.Second

func dedicatedSettings(t testing.TB, prepared bool) map[string]string {
	t.Helper()
	var database *pgxpool.Config
	if prepared {
		database = postgresTemplate.NewDatabase(t)
	} else {
		database = storetest.NewDatabase(t, "public")
	}
	conn := database.ConnConfig

	// The fixture's credential file is readable only by the process owner.
	passwordFile := filepath.Join(t.TempDir(), "postgres.password")
	if err := os.WriteFile(passwordFile, []byte(conn.Password+"\n"), 0o400); err != nil {
		t.Fatal("The fixture could not write its PostgreSQL password file.")
	}
	vaultAddr, credentialFile := vaulttest.Start(t, fixtureSeed(t))
	return map[string]string{
		"LGTM_POSTGRES_HOST":           conn.Host,
		"LGTM_POSTGRES_PORT":           strconv.Itoa(int(conn.Port)),
		"LGTM_POSTGRES_DATABASE":       conn.Database,
		"LGTM_POSTGRES_USER":           conn.User,
		"LGTM_POSTGRES_PASSWORD_FILE":  passwordFile,
		"LGTM_ALLOW_PRIVATE_STACK":     "false",
		"LGTM_OPENBAO_ADDR":            vaultAddr,
		"LGTM_OPENBAO_CREDENTIAL_FILE": credentialFile,
	}
}

// Start starts the application on a loopback port and stops it before its storage goes away.
func Start(t testing.TB, options Options) *Server {
	t.Helper()
	s := prepare(t, options)
	s.launch(t)
	return s
}

// prepare reserves the port and storage for the lifetime of the owning test.
func prepare(t testing.TB, options Options) *Server {
	t.Helper()
	var env map[string]string
	var keys *userKeys
	if options.Local {
		if options.ConfigurePostgres != nil {
			t.Fatal("A local fixture cannot configure a PostgreSQL pool.")
		}
		keys = &userKeys{values: make(map[[2]string][]byte)}
		env = map[string]string{
			"LGTM_SERVER_PROFILE": "local",
			"LGTM_DATA_FOLDER":    filepath.Join(t.TempDir(), "server"),
		}
		if options.PreparedSchema {
			dir := env["LGTM_DATA_FOLDER"]
			if err := platform.Mkdir(dir); err != nil {
				t.Fatal(err)
			}
			sqliteTemplate(t, filepath.Join(dir, "studio.sqlite"))
		}
	} else {
		env = dedicatedSettings(t, options.PreparedSchema)
	}
	port := porttest.Hold(t)
	listen := port.Address()
	env["LGTM_WEB_PASSWORD"] = options.Password
	env["LGTM_LISTEN_ADDR"] = listen
	env["LGTM_PUBLIC_URL"] = "http://" + listen
	if options.RunnerDownloads != "" {
		env["LGTM_RUNNER_DOWNLOADS"] = options.RunnerDownloads
	}
	cfg, err := config.Load(func(name string) (string, bool) {
		value, ok := env[name]
		return value, ok
	})
	if err != nil {
		t.Fatal("The fixture settings could not be loaded.")
	}
	if options.EphemeralDisplayPorts {
		cfg.DisplayPorts = make([]int, len(cfg.DisplayPorts))
	}

	var protocols http.Protocols
	protocols.SetUnencryptedHTTP2(true)
	transport := &http.Transport{Protocols: &protocols, Proxy: nil}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal("The fixture could not create its cookie jar.")
	}
	output := options.Log
	if output == nil {
		output = io.Discard
	}
	s := &Server{
		keys:              keys,
		URL:               "http://" + listen,
		HTTPClient:        &http.Client{Transport: transport, Jar: jar, Timeout: clientTimeout},
		env:               env,
		cfg:               cfg,
		transport:         transport,
		log:               slog.New(slog.NewJSONHandler(output, nil)),
		linkSeams:         options.LinkSeams,
		limits:            options.Limits,
		configurePostgres: options.ConfigurePostgres,
		gitHubAPI:         options.GitHubAPI,
		gitHubWeb:         options.GitHubWeb,
		gitHubNow:         options.GitHubNow,
		notifySMTPRoots:   options.NotifySMTPRoots,
		port:              port,
	}
	// Registered after the database and the vault, so it runs before their cleanup.
	t.Cleanup(func() { s.stop() })
	return s
}

// Runners signs in through the fixture's cookie jar and returns the website's runner service.
func (s *Server) Clients(t testing.TB) lgtmv1connect.RunnerServiceClient {
	t.Helper()
	session := lgtmv1connect.NewSessionServiceClient(s.HTTPClient, s.URL)
	res, err := session.SignIn(t.Context(), connect.NewRequest(&lgtmv1.SignInRequest{Password: s.cfg.Password}))
	if err != nil || res.Msg.GetResult() != lgtmv1.SignInResult_SIGN_IN_RESULT_SIGNED_IN {
		t.Fatal("The fixture could not sign in to the website.")
	}
	return lgtmv1connect.NewRunnerServiceClient(s.HTTPClient, s.URL)
}

// Link returns a machine-link runner that sends no website cookies and uses caller deadlines.
func (s *Server) Link() linkv1connect.LinkServiceClient {
	client := &http.Client{Transport: s.transport}
	return linkv1connect.NewLinkServiceClient(client, s.URL)
}

// Stop closes the application and its listener. It is safe to call more than once.
func (s *Server) Stop(t testing.TB) {
	t.Helper()
	s.stop()
}

// Restart stops the application if it runs and starts it again at the same address,
// with the same storage, keys and cookie jar.
func (s *Server) Restart(t testing.TB) {
	t.Helper()
	s.stop()
	s.launch(t)
}

// Environment returns a fresh copy of the settings the fixture started with, for command tests.
func (s *Server) Environment() map[string]string {
	return maps.Clone(s.env)
}

// PassQueue waits for the same worker that handles periodic queue passes.
func (s *Server) PassQueue(t testing.TB) {
	t.Helper()
	s.mu.Lock()
	passes := s.queuePasses
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(t.Context(), clientTimeout)
	defer cancel()
	reply := make(chan error, 1)
	select {
	case passes <- reply:
	case <-ctx.Done():
		t.Fatal("The queue did not take a pass.")
	}
	select {
	case err := <-reply:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("The queue did not finish its pass.")
	}
}

func (s *Server) launch(t testing.TB) {
	t.Helper()
	cfg := s.cfg
	if s.configurePostgres != nil {
		cfg.Postgres = cfg.Postgres.Copy()
		s.configurePostgres(cfg.Postgres)
	}
	s.queuePasses = make(chan chan error)
	seams := app.LinkSeams{
		QueuePasses:       s.queuePasses,
		AfterProof:        s.linkSeams.AfterProof,
		AfterAdmission:    s.linkSeams.AfterAdmission,
		BeforeEventAck:    s.linkSeams.BeforeEventAck,
		BeforeEventCommit: s.linkSeams.BeforeEventCommit,
		BeforeCommandSend: s.linkSeams.BeforeCommandSend,
		Limits:            s.limits,
		Listen:            s.port.Listen,
		GitHubAPI:         s.gitHubAPI,
		GitHubWeb:         s.gitHubWeb,
		GitHubNow:         s.gitHubNow,
		NotifySMTPRoots:   s.notifySMTPRoots,
	}
	if s.keys != nil {
		seams.LocalKeys = s.keys
	}
	// The fixture owns the application and ends it in stop, so a restart from a subtest outlives
	// that subtest. The context keeps the values of the caller's test and drops its end.
	server, err := app.StartWithLinkSeams(context.WithoutCancel(t.Context()), cfg, s.log, seams)
	if err != nil {
		t.Fatalf("The fixture application did not start: %v", err)
	}
	s.mu.Lock()
	s.app = server
	s.mu.Unlock()
	s.SigningPublicKey = server.SigningPublicKey()
}

func (s *Server) stop() {
	s.transport.CloseIdleConnections()
	s.mu.Lock()
	server := s.app
	s.app = nil
	s.mu.Unlock()
	if server != nil {
		_ = server.Close()
	}
}

// fixtureSeed draws one random signing seed per fixture. Restarts reuse it through the OpenBao fixture.
func fixtureSeed(t testing.TB) [32]byte {
	t.Helper()
	var seed [32]byte
	if _, err := rand.Read(seed[:]); err != nil {
		t.Fatal("The fixture could not generate a signing seed.")
	}
	return seed
}

// LocalJoinToken uses the same local enrollment path as a desktop launcher.
// Remote website enrollment requires a separate, explicitly enabled listener.
func (s *Server) LocalJoinToken(t testing.TB) string {
	t.Helper()
	if s.keys == nil {
		t.Fatal("The desktop enrollment command requires a local fixture.")
	}
	token, err := app.CreateLocalJoinToken(t.Context(), s.cfg, s.keys, false)
	if err != nil {
		t.Fatalf("Local enrollment failed: %v", err)
	}
	return token
}
