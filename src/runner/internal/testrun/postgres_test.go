package testrun

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// postgresTools returns the tools with which the runner can start a database here, or skips.
func postgresTools(t *testing.T) map[string]string {
	t.Helper()
	env := testEnv(t)
	tools := map[string]string{}
	if lookPath("docker", env) != "" {
		check := exec.Command("docker", "image", "inspect", postgresImage)
		if check.Run() == nil {
			tools["docker"] = ""
		}
	}
	if lookPath("pg_ctl", env) != "" && lookPath("initdb", env) != "" {
		tools["postgres"] = ""
	}
	if len(tools) == 0 {
		t.Skip("neither the PostgreSQL image nor the PostgreSQL programs are here")
	}
	return tools
}

// A part's database runs without flushes to disk, has one login that may create databases, and is
// gone when the part ends (rule 46). A suite in a namespace with only loopback reaches it through a
// socket in a folder.
func TestPartDatabase(t *testing.T) {
	t.Parallel()
	tools := postgresTools(t)
	env := append(testEnv(t), "HOME=/nonexistent")
	starter := postgresStarter{launch: &launcher{}, env: env, tools: tools}
	for _, loopback := range []bool{false, true} {
		job := newID()
		folders, err := newPartFolders(filepath.Join(t.TempDir(), "part"))
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		db, err := starter.start(ctx, job, folders, loopback)
		if err != nil {
			cancel()
			t.Fatalf("loopback %v: the database did not start: %v", loopback, err)
		}
		if loopback != strings.Contains(db.url, "host=") {
			t.Errorf("loopback %v: the address is %s", loopback, db.url)
		}
		conn, err := pgx.Connect(ctx, db.url)
		if err != nil {
			db.stop()
			cancel()
			t.Fatalf("loopback %v: could not connect: %v", loopback, err)
		}
		if conn.Config().Database != "lgtm_store_test" {
			t.Error("The test login did not open its maintenance database.")
		}
		for setting, want := range map[string]string{"is_superuser": "off", "fsync": "off", "synchronous_commit": "off", "full_page_writes": "off"} {
			var got string
			if err := conn.QueryRow(ctx, "SHOW "+setting).Scan(&got); err != nil || got != want {
				t.Errorf("loopback %v: %s is %q (%v)", loopback, setting, got, err)
			}
		}
		if _, docker := tools["docker"]; docker && leftMemoryFolder(memoryFolderOf+job) == "" {
			out, err := exec.Command("docker", "ps", "--filter", "label="+postgresLabel+"="+job, "--format", "{{.ID}}").Output()
			if err != nil || len(strings.TrimSpace(string(out))) == 0 {
				t.Error("Missing database container")
			} else {
				kind, err := exec.Command("docker", "inspect", "--format", `{{range .Mounts}}{{if eq .Destination "/var/lib/postgresql/data"}}{{.Type}}{{end}}{{end}}`, strings.TrimSpace(string(out))).Output()
				if err != nil || strings.TrimSpace(string(kind)) != "tmpfs" {
					t.Error("Expected a disposable database on tmpfs")
				}
			}
		}
		if _, err := conn.Exec(ctx, "CREATE DATABASE made_by_test"); err != nil {
			t.Errorf("loopback %v: the login may not create a database: %v", loopback, err)
		}
		_ = conn.Close(ctx)
		db.stop()
		cancel()
		if _, ok := tools["docker"]; ok {
			out, _ := exec.Command("docker", "ps", "--all", "--quiet", "--filter", "label="+postgresLabel+"="+job).Output()
			if strings.TrimSpace(string(out)) != "" {
				t.Errorf("loopback %v: the container stayed: %s", loopback, out)
			}
		}
		if dir := leftMemoryFolder(memoryFolderOf + job); dir != "" {
			t.Errorf("loopback %v: the memory folder stayed: %s", loopback, dir)
		}
	}
}

// A suite that asks for PostgreSQL reads the database's address in the variable that it names.
func TestSuiteReadsItsDatabaseVariable(t *testing.T) {
	t.Parallel()
	postgresTools(t)
	source := packSource(t, map[string]string{"x": ""})
	rec := newRecorder()
	r := newTestRunner(t, t.TempDir(), source, rec, func(o *Options) { o.StopMinimum = time.Minute })
	definition := definitionText(t, map[string]any{
		"key": "db", "kind": "command", "services": map[string]any{"postgres": map[string]string{"variable": "LGTM_TEST_POSTGRES"}},
		"command": map[string]string{"whole": `case "$LGTM_TEST_POSTGRES" in postgresql://lgtm_test:*) exit 0 ;; esac; echo "got $LGTM_TEST_POSTGRES"; exit 1`},
	})
	cmd, job := listCommand(source, definition, "db")
	if got := r.Begin(cmd, 1); got != outcomeDone {
		t.Fatalf("Begin answered %v", got)
	}
	part := runListed(t, r, rec, cmd, 1)
	ended := rec.ended(t, part, 2*time.Minute)
	if ended.GetFault() != faultNone {
		t.Fatalf("the part ended %v: %s", ended.GetFault(), ended.GetOutput())
	}
	if result := rec.results(part)["db"]; result.GetOutcome() != outcomePassed {
		t.Errorf("the suite ended %v: %s", result.GetOutcome(), result.GetOutput())
	}
	out, _ := exec.Command("docker", "ps", "--all", "--quiet", "--filter", "label="+postgresLabel+"="+job).Output()
	if strings.TrimSpace(string(out)) != "" {
		t.Errorf("the container stayed after the part: %s", out)
	}
}
