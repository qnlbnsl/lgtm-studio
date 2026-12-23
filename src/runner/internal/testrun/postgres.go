package testrun

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// The disposable PostgreSQL of a part (rule 46).
const (
	// postgresImage is the image of deploy/test/with-postgres.sh.
	postgresImage  = "postgres:16.16-alpine@sha256:f2f98726820d0342055351c6e9d36e705f5bfffb3dd53ff556325114b08afb6d"
	postgresLogin  = "postgres"
	postgresDB     = "postgres"
	postgresReady  = 90 * time.Second
	dockerLimit    = 2 * time.Minute
	postgresLabel  = "lgtm.test.job"
	memoryFolderOf = "lgtm-pg-"
)

var (
	errNoPostgres   = errors.New("testrun: the runner has neither Docker nor the PostgreSQL programs")
	dockerPortRegex = regexp.MustCompile(`^127\.0\.0\.1:([1-9][0-9]{0,4})$`)
)

// database is the disposable PostgreSQL of one part.
type database struct {
	// url is the address that the suite's variable receives.
	url    string
	socket string
	stop   func()
}

// postgresStarter starts the database of a part: with Docker when the runner has it, and otherwise
// with the PostgreSQL programs on a memory file system. Both run with fsync, synchronous_commit and
// full_page_writes off, listen on loopback only, and have one login that may create databases.
type postgresStarter struct {
	databaseLimit uint64
	launch        *launcher
	env           []string
	tools         map[string]string
}

// start starts the database of the job. A suite with network loopback reaches it through a socket
// in a folder, because its processes cannot reach the loopback of the machine.
func (s postgresStarter) start(ctx context.Context, jobID string, folders partFolders, loopback bool) (*database, error) {
	password, err := randomHex(24)
	if err != nil {
		return nil, err
	}
	var dockerErr error
	if _, ok := s.tools["docker"]; ok {
		db, err := s.startDocker(ctx, jobID, password, loopback)
		if err == nil {
			return db.forSuite(ctx)
		}
		dockerErr = err
	}
	if _, ok := s.tools["postgres"]; ok {
		db, err := s.startPrograms(ctx, jobID, password, folders, loopback)
		if err == nil {
			return db.forSuite(ctx)
		}
		return nil, errors.Join(dockerErr, err)
	}
	if dockerErr != nil {
		return nil, dockerErr
	}
	return nil, errNoPostgres
}

// forSuite gives tests a disposable database and a login that may create
// databases, as in deploy/test/with-postgres.sh. The bootstrap superuser can
// access the host when the runner runs PostgreSQL outside a container.
func (db *database) forSuite(ctx context.Context) (*database, error) {
	ctx, cancel := context.WithTimeout(ctx, postgresReady)
	defer cancel()
	ready := false
	defer func() {
		if !ready {
			db.stop()
		}
	}()
	login, err := url.Parse(db.url)
	if err != nil {
		return nil, errors.New("testrun: invalid database address")
	}
	conn, err := pgx.Connect(ctx, db.url)
	if err != nil {
		return nil, errors.New("testrun: could not open the disposable database")
	}
	defer conn.Close(ctx)
	password, err := randomHex(24)
	if err != nil {
		return nil, err
	}
	// The password contains only hexadecimal digits.
	if _, err := conn.Exec(ctx, "CREATE ROLE lgtm_test LOGIN CREATEDB NOSUPERUSER NOCREATEROLE PASSWORD '"+password+"'"); err != nil {
		return nil, errors.New("testrun: could not create the test login")
	}
	if _, err := conn.Exec(ctx, "CREATE DATABASE lgtm_store_test OWNER lgtm_test"); err != nil {
		return nil, errors.New("testrun: could not create the test database")
	}
	login.User = url.UserPassword("lgtm_test", password)
	login.Path = "/lgtm_store_test"
	db.url = login.String()
	ready = true
	return db, nil
}

func (s postgresStarter) docker(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, dockerLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", args...)
	if path := lookPath("docker", s.env); path != "" {
		cmd.Path = path
	}
	cmd.Env = s.env
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("testrun: docker %s: %w: %s", args[0], err, strings.TrimSpace(tailText(string(out), 1024)))
	}
	return strings.TrimSpace(string(out)), nil
}

func (s postgresStarter) startDocker(ctx context.Context, jobID, password string, loopback bool) (*database, error) {
	args := []string{"run", "--detach", "--label", postgresLabel + "=" + jobID,
		"--publish", "127.0.0.1::5432",
		"--env", "POSTGRES_USER=" + postgresLogin, "--env", "POSTGRES_PASSWORD=" + password,
		"--env", "POSTGRES_DB=" + postgresDB,
		"--env", "POSTGRES_INITDB_ARGS=--auth-host=scram-sha-256 --auth-local=scram-sha-256",
		"--mount", "type=tmpfs,destination=/var/lib/postgresql/data,tmpfs-size=8g"}
	var cap *memoryCap
	if s.launch != nil && s.launch.cap != nil {
		cap = s.launch.cap
		if s.databaseLimit != 0 {
			limit := strconv.FormatUint(s.databaseLimit, 10)
			args = append(args, "--memory", limit, "--memory-swap", limit)
		} else {
			args = append(args, "--cgroup-parent", cap.dockerParent())
		}
	}
	var socket string
	if loopback {
		dir, err := os.MkdirTemp(shortTempRoot(), "lgtm-pgsock-")
		if err != nil {
			return nil, err
		}
		// The server's user inside the container writes its socket here.
		if err := os.Chmod(dir, 0o777); err != nil {
			_ = os.RemoveAll(dir)
			return nil, err
		}
		socket = dir
		args = append(args, "--mount", "type=bind,source="+dir+",target=/var/run/postgresql")
	}
	args = append(args, postgresImage,
		"-c", "fsync=off", "-c", "synchronous_commit=off", "-c", "full_page_writes=off", "-c", "max_connections=1000")
	container, err := s.docker(ctx, args...)
	stop := func() {
		_, _ = s.docker(context.WithoutCancel(ctx), "rm", "--force", "--volumes", container)
		if socket != "" {
			_ = os.RemoveAll(socket)
		}
	}
	if err != nil {
		removeJobContainers(context.WithoutCancel(ctx), s.env, jobID)
		if socket != "" {
			_ = os.RemoveAll(socket)
		}
		return nil, err
	}
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(container) {
		removeJobContainers(context.WithoutCancel(ctx), s.env, jobID)
		if socket != "" {
			_ = os.RemoveAll(socket)
		}
		return nil, fmt.Errorf("testrun: docker did not name the container of the database")
	}
	if cap != nil {
		// The Docker daemon starts PostgreSQL outside the runner's process tree. Verify which
		// group owns it before giving the suite the database.
		pid, err := s.docker(ctx, "inspect", "--format", "{{.State.Pid}}", container)
		if err != nil || !cap.databaseCapped(pid, s.databaseLimit) {
			stop()
			return nil, fmt.Errorf("testrun: the Docker database is outside the memory cap")
		}
	}
	deadline := time.Now().Add(postgresReady)
	for {
		_, err := s.docker(ctx, "exec", container, "pg_isready", "-q", "-h", "127.0.0.1", "-U", postgresLogin, "-d", postgresDB)
		if err == nil {
			break
		}
		if ctx.Err() != nil || time.Now().After(deadline) {
			stop()
			return nil, fmt.Errorf("testrun: the database did not become ready: %w", err)
		}
		time.Sleep(500 * time.Millisecond)
	}
	if socket != "" {
		return &database{url: socketURL(password, socket), socket: socket, stop: stop}, nil
	}
	binding, err := s.docker(ctx, "port", container, "5432/tcp")
	match := dockerPortRegex.FindStringSubmatch(strings.TrimSpace(strings.SplitN(binding, "\n", 2)[0]))
	if err != nil || match == nil {
		stop()
		return nil, fmt.Errorf("testrun: the database published no loopback port")
	}
	return &database{url: tcpURL(password, match[1]), stop: stop}, nil
}

func (s postgresStarter) startPrograms(ctx context.Context, jobID, password string, folders partFolders, loopback bool) (*database, error) {
	root, release, err := memoryFolder(ctx, s.env, memoryFolderOf+jobID)
	if err != nil {
		return nil, err
	}
	data, socket := filepath.Join(root, "data"), filepath.Join(root, "sock")
	cleanup := func() {
		stopPrograms(context.WithoutCancel(ctx), s.env, data)
		release()
	}
	if err := os.MkdirAll(socket, 0o700); err != nil {
		cleanup()
		return nil, err
	}
	passwordFile := filepath.Join(folders.tmp, "postgres.password")
	if err := os.WriteFile(passwordFile, []byte(password+"\n"), 0o600); err != nil {
		cleanup()
		return nil, err
	}
	defer os.Remove(passwordFile)
	initdb := s.launch.run(ctx, process{
		argv: []string{"initdb", "-D", data, "-U", postgresLogin, "--pwfile=" + passwordFile,
			"--auth=scram-sha-256", "-E", "UTF8", "--no-sync"},
		dir: folders.tmp, env: s.env, limit: postgresReady,
	})
	if initdb.failed() {
		cleanup()
		return nil, fmt.Errorf("testrun: initdb failed: %s", tailText(initdb.failureOutput(), 2048))
	}
	port, err := freePort()
	if err != nil {
		cleanup()
		return nil, err
	}
	options := fmt.Sprintf("-F -c synchronous_commit=off -c full_page_writes=off -c listen_addresses=127.0.0.1 -p %d -k %s -c max_connections=1000", port, socket)
	start := s.launch.run(ctx, process{
		argv: []string{"pg_ctl", "-D", data, "-l", filepath.Join(root, "server.log"), "-w", "-t", strconv.Itoa(int(postgresReady.Seconds())),
			"-o", options, "start"},
		dir: folders.tmp, env: s.env, limit: postgresReady + 10*time.Second, detach: true,
	})
	if start.failed() {
		log, _ := os.ReadFile(filepath.Join(root, "server.log"))
		cleanup()
		return nil, fmt.Errorf("testrun: the database did not start: %s %s", tailText(string(log), 1024), tailText(start.failureOutput(), 1024))
	}
	if loopback {
		return &database{url: socketURL(password, socket) + "&port=" + strconv.Itoa(port), socket: socket, stop: cleanup}, nil
	}
	return &database{url: tcpURL(password, strconv.Itoa(port)), stop: cleanup}, nil
}

// stopPrograms stops a server of the PostgreSQL programs at once. Its data is thrown away.
func stopPrograms(ctx context.Context, env []string, data string) {
	if _, err := os.Stat(filepath.Join(data, "postmaster.pid")); err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "pg_ctl", "-D", data, "-m", "immediate", "-w", "stop")
	if path := lookPath("pg_ctl", env); path != "" {
		cmd.Path = path
	}
	cmd.Env = env
	cmd.WaitDelay = time.Second
	_ = cmd.Run()
}

// removeJobContainers removes every container of a job, also one that a runner before a restart
// left behind.
func removeJobContainers(ctx context.Context, env []string, jobID string) {
	if lookPath("docker", env) == "" {
		return
	}
	s := postgresStarter{env: env}
	ids, err := s.docker(ctx, "ps", "--all", "--quiet", "--filter", "label="+postgresLabel+"="+jobID)
	if err != nil || ids == "" {
		return
	}
	_, _ = s.docker(ctx, append([]string{"rm", "--force", "--volumes"}, strings.Fields(ids)...)...)
}

func tcpURL(password, port string) string {
	u := url.URL{Scheme: "postgresql", User: url.UserPassword(postgresLogin, password),
		Host: "127.0.0.1:" + port, Path: "/" + postgresDB, RawQuery: "sslmode=disable"}
	return u.String()
}

func socketURL(password, socket string) string {
	query := url.Values{"host": {socket}, "sslmode": {"disable"}}
	u := url.URL{Scheme: "postgresql", User: url.UserPassword(postgresLogin, password),
		Host: "", Path: "/" + postgresDB, RawQuery: query.Encode()}
	return u.String()
}

func freePort() (int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port, nil
}

func randomHex(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// shortTempRoot is a folder whose paths stay short enough for a socket's name.
func shortTempRoot() string {
	if info, err := os.Stat("/dev/shm"); err == nil && info.IsDir() {
		return "/dev/shm"
	}
	return "/tmp"
}
