package testrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

const kindPlaywright = "playwright"

type playwrightKind struct{}

func (playwrightKind) list(ctx context.Context, w *workspace) ([]string, string, error) {
	dir, err := os.MkdirTemp(w.folders.root, "playwright-list-")
	if err != nil {
		return nil, err.Error(), err
	}
	defer os.RemoveAll(dir)
	reportPath := filepath.Join(dir, "report.json")
	env := setVariable(slices.Clone(w.env), "PLAYWRIGHT_JSON_OUTPUT_FILE", reportPath)
	tool := preparedTool(kindPlaywright, filepath.Join(w.folders.source, "node_modules", ".bin", kindPlaywright))
	result := w.launch.run(ctx, process{
		argv: []string{tool, "test", "--list", "--reporter=json", "--pass-with-no-tests"},
		dir:  w.folders.source, env: env, loopback: w.suite.loopback(), limit: defaultPrepareMax,
	})
	if result.failed() {
		return fileListError(kindPlaywright, result)
	}

	items, err := readPlaywrightFiles(w.folders, filepath.Join(filepath.Base(dir), "report.json"))
	if err != nil {
		return nil, withWords(result.output, err.Error()), err
	}
	return items, "", nil
}

func readPlaywrightFiles(folders partFolders, reportPath string) ([]string, error) {
	// The client reads the report outside the sandbox. A repository must not
	// be able to redirect the read to another job or the client's state.
	part, err := os.OpenRoot(folders.root)
	if err != nil {
		return nil, err
	}
	defer part.Close()
	info, err := part.Lstat(reportPath)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("the Playwright list did not produce a regular report")
	}
	source := folders.source
	report, err := part.Open(reportPath)
	if err != nil {
		return nil, fmt.Errorf("the Playwright list did not produce a report: %w", err)
	}
	defer report.Close()
	data, err := io.ReadAll(io.LimitReader(report, listOutputLimit+1))
	if err != nil {
		return nil, err
	}
	var listed struct {
		Config struct {
			RootDir string `json:"rootDir"`
		} `json:"config"`
		Suites []struct {
			File string `json:"file"`
		} `json:"suites"`
	}
	if len(data) > listOutputLimit || json.Unmarshal(data, &listed) != nil || listed.Config.RootDir == "" || listed.Suites == nil {
		return nil, errors.New("the Playwright list produced an invalid report")
	}
	root := listed.Config.RootDir
	if !filepath.IsAbs(root) {
		root = filepath.Join(source, root)
	}
	items := make([]string, 0, len(listed.Suites))
	for _, suite := range listed.Suites {
		name, err := filepath.Rel(source, filepath.Join(root, suite.File))
		if err != nil || suite.File == "" || !validFileItem(name) {
			return nil, fmt.Errorf("the Playwright list reported an invalid test file %q", suite.File)
		}
		items = append(items, filepath.ToSlash(name))
	}
	slices.Sort(items)
	return slices.Compact(items), nil
}

func (playwrightKind) ready(context.Context, *workspace, []string) (string, error) { return "", nil }

func (playwrightKind) run(ctx context.Context, w *workspace, item string, limit time.Duration) itemResult {
	file, exists := sourceTestFile(w, item)
	if !exists {
		return missingTestFile(item)
	}
	out, err := os.MkdirTemp(w.folders.root, "playwright-run-")
	if err != nil {
		return judge(item, processResult{err: err}, false, false)
	}
	defer os.RemoveAll(out)
	tool := preparedTool(kindPlaywright, filepath.Join(w.folders.source, "node_modules", ".bin", kindPlaywright))
	filter := "^" + regexp.QuoteMeta(filepath.ToSlash(file)) + "$"
	result := w.launch.run(ctx, process{
		argv: []string{tool, "test", filter, "--reporter=line", "--workers=1", "--output", out},
		dir:  w.folders.source, env: w.env, loopback: w.suite.loopback(), limit: limit,
	})
	return judge(item, result, result.exitCode == 0, false)
}

// preparedTool uses a tool installed by prepare or a tool already on the runner's search path.
func preparedTool(name string, paths ...string) string {
	for _, path := range paths {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
			return path
		}
	}
	return name
}

func validFileItem(item string) bool {
	return item != "" && item != "." && filepath.IsLocal(item) && filepath.Clean(item) == item &&
		!strings.ContainsAny(item, "\r\n") && validText(item, itemLimit)
}

func sourceTestFile(w *workspace, item string) (string, bool) {
	if !validFileItem(item) {
		return "", false
	}
	path := filepath.Join(w.folders.source, item)
	info, err := os.Stat(path)
	return path, err == nil && info.Mode().IsRegular()
}

func missingTestFile(item string) itemResult {
	return itemResult{item: item, outcome: linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_MISSING, output: "Missing"}
}

func fileListError(name string, result processResult) ([]string, string, error) {
	err := fmt.Errorf("the %s list failed", name)
	output := withWords(result.failureOutput(), err.Error())
	if result.err != nil {
		output = withWords(output, result.err.Error())
	}
	return nil, output, err
}
