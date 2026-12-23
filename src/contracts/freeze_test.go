package contracts_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// The tests of this file hold the freeze of the link (plan go-s0-contract, amendment "The freeze of
// the link", item F5). The record testdata/link-frozen.json is an array with one object per
// revision, each on one line: "revision", and "files", which maps the name of each file of
// proto/lgtm/link/v1/ (such as "link.proto") to its SHA-256 in lowercase hexadecimal.

const frozenRecord = "testdata/link-frozen.json"

type frozenRevision struct {
	Revision int               `json:"revision"`
	Files    map[string]string `json:"files"`
}

// TestLinkIsFrozenAtItsRevision holds every file in the link source directory to the last revision of the record.
func TestLinkIsFrozenAtItsRevision(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(frozenRecord)
	if err != nil {
		t.Fatalf("the record of the frozen link is missing: %v", err)
	}
	var revisions []frozenRevision
	if err := json.Unmarshal(raw, &revisions); err != nil {
		t.Fatalf("the record of the frozen link does not parse: %v", err)
	}
	if len(revisions) == 0 {
		t.Fatalf("the record of the frozen link holds no revision")
	}
	// Each entry is on one line, because the check of the history compares lines.
	if n := strings.Count(string(raw), `"revision"`); n != len(revisions) {
		t.Errorf("the record holds %d entries and %d lines with \"revision\", want one line for each entry", len(revisions), n)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.Contains(line, `"revision"`) && !strings.Contains(line, `"files"`) {
			t.Errorf("an entry of the record is not on one line: %q", line)
		}
	}
	for i, r := range revisions {
		if r.Revision != i+1 {
			t.Errorf("entry %d is revision %d, want %d", i, r.Revision, i+1)
		}
	}
	last := revisions[len(revisions)-1]

	onDisk, err := filepath.Glob(filepath.Join(linkDir, "*"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range onDisk {
		names = append(names, filepath.Base(p))
	}
	sort.Strings(names)
	var recorded []string
	for n := range last.Files {
		recorded = append(recorded, n)
	}
	sort.Strings(recorded)
	if strings.Join(names, ",") != strings.Join(recorded, ",") {
		t.Errorf("revision %d names the files %v, but %s holds %v", last.Revision, recorded, linkDir, names)
	}
	for _, n := range names {
		body, err := os.ReadFile(filepath.Join(linkDir, n))
		if err != nil {
			t.Fatalf("cannot read %s: %v", n, err)
		}
		sum := sha256.Sum256(body)
		if got, want := hex.EncodeToString(sum[:]), last.Files[n]; got != want {
			t.Errorf("%s has the SHA-256 %s, but the reviewed record for revision %d has %q", n, got, last.Revision, want)
		}
	}

	// The revision that both programs name is the last revision of the record.
	link := strings.Join(readLines(t, "link.proto"), "\n")
	named := regexp.MustCompile(`speaks, which is (\d+)\.`).FindAllStringSubmatch(link, -1)
	if len(named) != 2 {
		t.Errorf("link.proto names the revision of the client and of the server %d times with \"which is N\", want 2", len(named))
	}
	for _, m := range named {
		if n, _ := strconv.Atoi(m[1]); n != last.Revision {
			t.Errorf("link.proto says \"which is %s\", but the last revision of the record is %d", m[1], last.Revision)
		}
	}
	readme, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatalf("cannot read README.md: %v", err)
	}
	says := regexp.MustCompile("is frozen at revision (\\d+)").FindAllStringSubmatch(string(readme), -1)
	if len(says) != 1 {
		t.Fatalf("README.md says \"is frozen at revision N\" %d times, want once", len(says))
	}
	if n, _ := strconv.Atoi(says[0][1]); n != last.Revision {
		t.Errorf("README.md says the link is frozen at revision %s, but the last revision of the record is %d", says[0][1], last.Revision)
	}
}

const frozenMessage = "The link is frozen, so set LGTM_LINK_BASE to the commit of the freeze."
const frozenLineMessage = "The frozen link record must keep every revision line from LGTM_LINK_BASE in place."
const frozenCommaMessage = "A new revision goes on its own line, and that line starts with the comma."
const frozenFirstMessage = "The frozen link record must keep the line of revision 1 from the commit that first recorded it."

// newFreezeCheck runs the real history gate in a scratch repository with a minimal Go module.
func newFreezeCheck(t *testing.T) (
	write func(string, string, os.FileMode), git func(...string) string,
	expect func(string, string, int, string),
) {
	t.Helper()
	script, err := os.ReadFile("../../scripts/check-go.sh")
	if err != nil {
		t.Fatalf("cannot read scripts/check-go.sh: %v", err)
	}
	// The gate runs its tests through the pool script, so the scratch repository needs it too.
	pool, err := os.ReadFile("../../scripts/go-test-pool.sh")
	if err != nil {
		t.Fatalf("cannot read scripts/go-test-pool.sh: %v", err)
	}
	rootMod, err := os.ReadFile("../../go.mod")
	if err != nil {
		t.Fatalf("cannot read go.mod: %v", err)
	}
	goLine := regexp.MustCompile(`(?m)^go \S+$`).FindString(string(rootMod))
	if goLine == "" {
		t.Fatalf("go.mod has no go line")
	}

	dir := t.TempDir()
	var env []string
	for _, e := range os.Environ() {
		if strings.HasPrefix(e, "LGTM_LINK_BASE=") || strings.HasPrefix(e, "GIT_") {
			continue
		}
		env = append(env, e)
	}
	run := func(extra []string, name string, args ...string) (string, int) {
		cmd := exec.Command(name, args...)
		cmd.Dir = dir
		cmd.Env = append(append([]string{}, env...), extra...)
		out, err := cmd.CombinedOutput()
		var ee *exec.ExitError
		switch {
		case err == nil:
			return string(out), 0
		case errors.As(err, &ee):
			return string(out), ee.ExitCode()
		default:
			t.Fatalf("cannot run %s: %v", name, err)
			return "", -1
		}
	}
	git = func(args ...string) string {
		t.Helper()
		out, code := run(nil, "git", append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.invalid",
			"-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...)
		if code != 0 {
			t.Fatalf("git %v failed: %s", args, out)
		}
		return strings.TrimSpace(out)
	}
	write = func(rel, body string, mode os.FileMode) {
		t.Helper()
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	check := func(base string) (string, int) {
		var extra []string
		if base != "" {
			extra = []string{"LGTM_LINK_BASE=" + base}
		}
		return run(extra, "bash", "scripts/check-go.sh")
	}
	expect = func(what string, base string, wantCode int, wantText string) {
		t.Helper()
		out, code := check(base)
		if code != wantCode {
			t.Errorf("%s: scripts/check-go.sh exited %d, want %d. Output:\n%s", what, code, wantCode, out)
			return
		}
		if wantText != "" && !strings.Contains(out, wantText) {
			t.Errorf("%s: the output does not hold %q. Output:\n%s", what, wantText, out)
		}
	}

	git("init", "-q")
	write("go.mod", "module example.test/scratch\n\n"+goLine+"\n", 0o644)
	write("scratch.go", "package scratch\n", 0o644)
	// The gate also checks the scripted agent of the client, which the pattern ./... skips.
	write("src/runner/runnertest/testdata/scripted-agent/main.go", "package main\n\nfunc main() {}\n", 0o644)
	write("scripts/check-go.sh", string(script), 0o755)
	write("scripts/go-test-pool.sh", string(pool), 0o755)
	git("add", "-A")
	git("commit", "-q", "-m", "before the freeze")
	return write, git, expect
}

// TestFreezeCheckFailsClosed checks that a missing or invalid baseline cannot bypass the freeze.
func TestFreezeCheckFailsClosed(t *testing.T) {
	t.Parallel()
	write, git, expect := newFreezeCheck(t)
	before := git("rev-parse", "HEAD")

	one := strings.Repeat("a", 64)
	record := "[\n{\"revision\": 1, \"files\": {\"commands.proto\": \"" + one + "\", \"events.proto\": \"" + one + "\", \"link.proto\": \"" + one + "\"}}\n]\n"
	write("src/contracts/testdata/link-frozen.json", record, 0o644)

	// The build of item F5 adds the record, first in the working tree and then in HEAD itself.
	expect("the record is only in the working tree", "", 0, "")
	git("add", "-A")
	git("commit", "-q", "-m", "freeze the link at revision 1")
	freeze := git("rev-parse", "HEAD")
	expect("the commit of the freeze itself, with no baseline", "", 0, "")

	// A later commit has a commit before HEAD that holds the record.
	write("notes.txt", "later work\n", 0o644)
	git("add", "-A")
	git("commit", "-q", "-m", "later work")
	expect("a later commit with no baseline", "", 1, frozenMessage)
	expect("a later commit with the baseline of the freeze", freeze, 0, "")
	expect("a baseline before the freeze, which holds no record", before, 1, "")

	// A branch that changes a hash of revision 1 fails against the baseline.
	changed := strings.Replace(record, "\"link.proto\": \""+one, "\"link.proto\": \""+strings.Repeat("b", 64), 1)
	write("src/contracts/testdata/link-frozen.json", changed, 0o644)
	git("add", "-A")
	git("commit", "-q", "-m", "change the hash of revision 1")
	expect("a changed line of revision 1", freeze, 1, "")
	expect("a changed line of revision 1 with no baseline", "", 1, frozenMessage)
	// A branch that passes its own tip as the base still keeps the revision 1 of the first record
	// (issue 1657).
	expect("a changed line of revision 1 against its own tip", git("rev-parse", "HEAD"), 1, frozenFirstMessage)

	// A shallow boundary hides the earlier freeze from the search of HEAD's parents.
	tip := git("rev-parse", "HEAD")
	write(".git/shallow", tip+"\n", 0o644)
	if git("rev-parse", "--is-shallow-repository") != "true" {
		t.Fatal("the scratch repository is not shallow")
	}
	expect("a shallow repository with an explicit baseline", tip, 0, "")
	expect("a shallow repository with no baseline", "", 1, frozenMessage)
}

func TestLinkFreezeAppendIsDocumented(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ToLower(spaces.ReplaceAllString(strings.ReplaceAll(string(raw), "`", ""), " "))
	amendedRevisionTwo := `(amended revision 2|amendment (of|to) revision 2)`
	for _, rule := range []struct{ name, pattern string }{
		{"hashes include comments", `(hash|digest)[^.]*includ[^.]*comment`},
		{"old lines keep their bytes and positions", `(old|prior|previous|existing|frozen)[^.]*line[^.]*byte[- ]for[- ]byte[^.]*original line number`},
		{"the new line carries the comma", `(comma|separator) (goes|belongs|starts|appears|is placed) (on|at)[^.]*(the )?new (revision['’]s )?line|new (revision['’]s )?line[^.]* (starts|begins) with[^.]*(comma|separator)|start[^.]*new (revision['’]s )?line with[^.]*(comma|separator)`},
		{"review uses the previous reviewed commit", `previous reviewed (commit|baseline)`},
		{"the baseline advances after review", `(advance|move|update)[^.]*baseline[^.]*after (the )?review|after (the )?review[^.]*(advance|move|update)[^.]*baseline|baseline[^.]* (advances|moves)[^.]*after (the )?review`},
		{"the 2026-11-28 exception amends revision 2 in place", `2026-11-28[^.]*(amend[^.]*revision 2|revision 2[^.]*amend)[^.]*in place|revision 2[^.]*amend[^.]*in place[^.]*2026-11-28`},
		{"the gate uses the exact reviewed amendment commit as its base", `lgtm_link_base[^.]*exact reviewed amendment commit|exact reviewed amendment commit[^.]*lgtm_link_base`},
		{"the shared base pointer moves when the amendment lands", `(move|update|advance)[^.]*(shared (base|baseline)|link-base\.txt)[^.]*(when|after)[^.]*amendment[^.]*lands|(shared (base|baseline)|link-base\.txt)[^.]*(moves|advances)[^.]*(when|after)[^.]*amendment[^.]*lands`},
		{"revision 3 is compared against amended revision 2", `revision 3[^.]*(against|base)[^.]*` + amendedRevisionTwo + `|(against|base)[^.]*` + amendedRevisionTwo + `[^.]*revision 3|` + amendedRevisionTwo + `[^.]*base[^.]*revision 3`},
		{"the baseline moves to revision 3 after the reviewed freeze lands", `(move|advance|update)[^.]*base[^.]*revision 3[^.]*after[^.]*reviewed[^.]*land|base[^.]*(moves|advances)[^.]*revision 3[^.]*after[^.]*reviewed[^.]*land|after[^.]*reviewed[^.]*revision 3[^.]*land[^.]*(move|advance|update)[^.]*base`},
		{"the exact landed commit passes the gate against amended revision 2 before the shared baseline moves",
			`for revision 3, set lgtm_link_base to [^.]*` + amendedRevisionTwo + `[^.]*\.(?: [^.]+\.)* ` +
				`run the gate again against (the same base|` + amendedRevisionTwo + `) on the exact landed commit\. ` +
				`move the shared baseline to [^.]*revision 3[^.]*only after [^.]*that check passes`},
		{"the gate is rerun after moving to the new baseline", `move the shared baseline to [^.]*revision 3[^.]*\. rerun the gate with the new baseline`},
	} {
		if !regexp.MustCompile(rule.pattern).MatchString(text) {
			t.Errorf("README.md does not explain that %s", rule.name)
		}
	}
}

func TestLinkFreezeAppendAgainstPriorBaseline(t *testing.T) {
	t.Parallel()
	write, git, expect := newFreezeCheck(t)
	path := "src/contracts/" + frozenRecord
	one := `  {"revision": 1, "files": {"link.proto": "` + strings.Repeat("a", 64) + `"}}`
	two := `  ,{"revision": 2, "files": {"link.proto": "` + strings.Repeat("b", 64) + `"}}`
	record := func(lines ...string) string {
		return "[\n" + strings.Join(lines, "\n") + "\n]\n"
	}
	writeRecord := func(body string) {
		t.Helper()
		if !json.Valid([]byte(body)) {
			t.Fatalf("the scratch freeze record is not valid JSON:\n%s", body)
		}
		write(path, body, 0o644)
	}

	writeRecord(record(one))
	git("add", path)
	git("commit", "-q", "-m", "freeze revision 1")
	revisionOne := git("rev-parse", "HEAD")

	writeRecord(record(one, two))
	expect("the leading-comma append", revisionOne, 0, "")
	git("add", path)
	git("commit", "-q", "-m", "freeze revision 2")
	revisionTwo := git("rev-parse", "HEAD")
	expect("the revision 2 commit", revisionTwo, 0, "")
	git("commit", "--allow-empty", "-q", "-m", "later work")
	expect("the later unchanged commit", revisionTwo, 0, "")

	changedOne := strings.Replace(one, strings.Repeat("a", 64), strings.Repeat("c", 64), 1)
	changedTwo := strings.Replace(two, strings.Repeat("b", 64), strings.Repeat("d", 64), 1)
	for _, tc := range []struct{ name, base, body string }{
		{"a revision 1 hash edit", revisionOne, record(changedOne, two)},
		{"a trailing comma on the old line", revisionOne, record(one+",", "  "+strings.TrimPrefix(two, "  ,"))},
		{"a moved revision 1 line", revisionOne, record("", one, two)},
		{"a revision 2 hash rewrite", revisionTwo, record(one, changedTwo)},
	} {
		writeRecord(tc.body)
		expect(tc.name, tc.base, 1, frozenLineMessage)
	}
	// The refusal of a comma at the end of an old line says where the comma goes (issue 1657).
	writeRecord(record(one+",", "  "+strings.TrimPrefix(two, "  ,")))
	expect("the place of the comma", revisionOne, 1, frozenCommaMessage)

	writeRecord(record(one, changedTwo))
	git("add", path)
	git("commit", "-q", "-m", "record the reviewed amendment of revision 2")
	amendment := git("rev-parse", "HEAD")
	expect("the amendment against the previous reviewed base", revisionTwo, 1, frozenLineMessage)
	git("commit", "--allow-empty", "-q", "-m", "later candidate with the reviewed amendment")
	expect("the unchanged candidate against the exact amendment", amendment, 0, "")

	for _, tc := range []struct{ name, body string }{
		{"a revision 1 hash edit after the amendment", record(changedOne, changedTwo)},
		{"a moved revision 1 line after the amendment", record("", one, changedTwo)},
		{"an edit to the amended revision 2 line", record(one, two)},
	} {
		writeRecord(tc.body)
		expect(tc.name, amendment, 1, frozenLineMessage)
	}

	three := `  ,{"revision": 3, "files": {"link.proto": "` + strings.Repeat("e", 64) + `"}}`
	writeRecord(record(one, changedTwo, three))
	git("add", path)
	git("commit", "-q", "-m", "freeze revision 3")
	revisionThree := git("rev-parse", "HEAD")
	expect("a leading-comma revision 3 against amended revision 2", amendment, 0, "")
	expect("the same revision 3 against unamended revision 2", revisionTwo, 1, frozenLineMessage)

	for _, tc := range []struct{ name, body string }{
		{"a trailing comma on amended revision 2", record(one, changedTwo+",", "  "+strings.TrimPrefix(three, "  ,"))},
		{"a moved revision 1 line before revision 3", record("", one, changedTwo, three)},
		{"a moved amended revision 2 line before revision 3", record(one, "", changedTwo, three)},
		{"a replaced revision 1 line before revision 3", record(changedOne, changedTwo, three)},
		{"a replaced amended revision 2 line before revision 3", record(one, two, three)},
	} {
		writeRecord(tc.body)
		expect(tc.name, amendment, 1, frozenLineMessage)
	}
	writeRecord(record(one, changedTwo, three))

	expect("the reviewed revision 3 commit against itself", revisionThree, 0, "")
	git("commit", "--allow-empty", "-q", "-m", "later work after revision 3")
	expect("a descendant against the reviewed revision 3 commit", revisionThree, 0, "")
	changedThree := strings.Replace(three, strings.Repeat("e", 64), strings.Repeat("f", 64), 1)
	writeRecord(record(one, changedTwo, changedThree))
	expect("a changed revision 3 line after advancing the base", revisionThree, 1, frozenLineMessage)
}
